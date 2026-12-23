package hub

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// snapEvery is how often the connector checks this host's snapshot; tests
// shorten it with SUNSTACK_HUB_SNAP_MS.
func snapEvery() time.Duration {
	if ms, err := strconv.Atoi(os.Getenv("SUNSTACK_HUB_SNAP_MS")); err == nil && ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return 10 * time.Second
}

// ErrRevoked ends the connector: the hub no longer knows this host.
var ErrRevoked = errors.New("this host is no longer in the org; the connector stops")

// errLeft ends a connector whose host left the org it connected for.
var errLeft = errors.New("this host left the org")

// ConnectorRunning reports whether a connector holds the lock on this host.
func ConnectorRunning() bool {
	unlock, err := core.LockDirOnce(connectLock())
	if err != nil {
		return true
	}
	unlock()
	return false
}

// Connect keeps one connection to the hub open, reconnecting with backoff,
// until the hub says this host was revoked (§18.5). On the hub it also runs
// the listener the other hosts call (§19.2).
func Connect(logw io.Writer) error {
	c, cl, err := joined()
	if err != nil {
		return err
	}
	unlock, err := core.LockDirOnce(connectLock())
	if err != nil {
		return &core.Error{Code: core.ExitClaim, Reason: "busy", Msg: "a connector already runs on this host"}
	}
	defer unlock()
	core.KeepLiveLook = true // its look at the processes serves the read commands
	rotateConnectLog()       // only the connector that runs
	if c.IsHub() {
		sv, err := NewServer()
		if err != nil {
			return err
		}
		l, err := Listen(c)
		if err != nil {
			return failErr("listen", "the hub cannot listen: %v", err)
		}
		// The address is written before the connection below reads it.
		if err := sv.Announce(l); err != nil {
			return err
		}
		fmt.Fprintf(logw, "%s hub listening on %s\n", stamp(time.Now()), l.Addr())
		go pullLoop(c, logw) // §25.4
		go func() {
			if err := sv.Serve(l); err != nil {
				fmt.Fprintf(logw, "%s hub listener stopped: %v\n", stamp(time.Now()), err)
				connIssue("connect", "hub listener stopped: "+err.Error())
				os.Exit(1) // the service manager restarts it
			}
		}()
	}
	// Requests a restart cut short get their answer (§20.3).
	RecoverRequests()
	cleanAsked()
	backoff, fails := time.Second, 0
	for {
		var up atomic.Bool
		err := session(cl, logw, &up)
		if errors.Is(err, ErrRevoked) {
			fmt.Fprintf(logw, "%s the hub no longer knows this host; the connector stops and its service is removed (join again with sunstack org join)\n", stamp(time.Now()))
			return err
		}
		if errors.Is(err, errLeft) {
			fmt.Fprintf(logw, "%s this host left its org; the connector stops\n", stamp(time.Now()))
			return nil
		}
		// A stream that worked starts the wait over. How long the attempt
		// took says nothing: a dial that times out takes 30 seconds, and a
		// sleeping laptop stops the clock.
		if up.Load() {
			backoff, fails = time.Second, 0
		}
		fails++
		fmt.Fprintf(logw, "%s hub connection ended (%v); retry in %s\n", stamp(time.Now()), err, backoff)
		// One drop is a laptop waking or the hub restarting. An outage is
		// an issue once, at its third failure in a row.
		if fails == outageAfter {
			connIssue("connect", fmt.Sprintf("hub unreachable for %d tries (%v)", fails, err))
		}
		rotateConnectLog()
		sleepFn(backoff)
		backoff = nextBackoff(backoff)
	}
}

// outageAfter is how many failed tries in a row make an outage worth an
// issue entry.
const outageAfter = 3

var sleepFn = time.Sleep

func nextBackoff(d time.Duration) time.Duration {
	if d *= 2; d > time.Minute {
		d = time.Minute
	}
	return d
}

// session runs one watch stream until it drops: frames come down the
// stream, and this host's snapshots, pings, mail and acks go up as requests.
func session(cl *client, logw io.Writer, up *atomic.Bool) error {
	// After org leave, or a join to another org, nothing more goes in or
	// out on this membership (§34.7).
	member := func() bool {
		c, err := LoadConfig()
		return err == nil && c != nil && c.OrgID == cl.c.OrgID && c.Token == cl.c.Token
	}
	if !member() {
		return errLeft
	}
	cl.member = member // every request after this checks it, uploads included
	resp, err := cl.request("GET", "/v1/watch", nil, 0)
	if err != nil {
		var rv *revoked
		if errors.As(err, &rv) {
			return ErrRevoked
		}
		return err
	}
	defer resp.Body.Close()
	if !member() { // the user left while the hub kept the request waiting
		return errLeft
	}
	post := func(path string, v any) (*frame, error) {
		b, _ := json.Marshal(v)
		return cl.call("POST", path, b)
	}
	var mu sync.Mutex // one upload at a time
	send := func(f frame) error {
		mu.Lock()
		defer mu.Unlock()
		if f.Op == "ack" {
			_, err := post("/v1/ack", f)
			return err
		}
		return nil
	}
	// sendMail offers one outbox message and returns the hub's answer.
	sendMail := func(m *Mail) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		a, err := post("/v1/mail", m)
		if err != nil {
			return "", err
		}
		settle(m.ID, a.Op, a.Reason)
		return a.Op, nil
	}
	ended := make(chan error, 1)
	// The hub sends the roster at least every 5 seconds; a stream that
	// stays silent for 30 is dead, even if the network never said so.
	dog := time.AfterFunc(30*time.Second, func() { resp.Body.Close() })
	defer dog.Stop()
	go func() {
		br := bufio.NewReaderSize(resp.Body, 64<<10)
		for {
			line, err := readLine(br)
			dog.Reset(30 * time.Second)
			if err != nil {
				ended <- err
				return
			}
			var f frame
			if json.Unmarshal(line, &f) != nil {
				continue
			}
			if !member() {
				ended <- errLeft
				return
			}
			if err := handle(&f, send, logw); err != nil {
				ended <- err
				return
			}
		}
	}()
	inflight := map[string]bool{}
	var lastSum [32]byte
	var lastSent time.Time
	snapTick := time.NewTicker(snapEvery())
	defer snapTick.Stop()
	mailTick := time.NewTicker(time.Second)
	defer mailTick.Stop()
	upload := func(b []byte) error {
		mu.Lock()
		defer mu.Unlock()
		sum := sha256.Sum256(withoutAt(b))
		if sum == lastSum && time.Since(lastSent) <= 5*time.Minute {
			return errSame
		}
		_, err := cl.call("POST", "/v1/push", b)
		if err == nil {
			lastSum, lastSent = sum, time.Now()
		}
		return err
	}
	pushSnap := func() error {
		b, err := Snapshot()
		if err != nil {
			fmt.Fprintf(logw, "%s snapshot: %v\n", stamp(time.Now()), err)
			connIssue("snapshot", err.Error())
		}
		// The time of the scan is not a change.
		if err == nil {
			if err = upload(b); err != errSame {
				return err
			}
		}
		mu.Lock()
		defer mu.Unlock()
		_, err = cl.call("POST", "/v1/ping", nil)
		return err
	}
	flush := func() error {
		for _, p := range jsonFiles(outboxDir()) {
			if inflight[p] {
				continue
			}
			var s Sent
			if readJSON(p, &s) != nil {
				continue
			}
			op, err := sendMail(&s.Mail)
			if err != nil {
				return err
			}
			// A retry answer keeps it queued: it is offered again next tick.
			if op == "stored" || op == "refused" {
				inflight[p] = true
			}
		}
		return nil
	}
	if !member() {
		return errLeft
	}
	// What tmux tells of goes out at once (core.FollowTmux), also what it
	// tells during the first upload. lookBell asks for a whole look now: a
	// session may have started.
	changed, look := bells.wait(syncBell), bells.wait(lookBell)
	if err := pushSnap(); err != nil {
		return err
	}
	if up != nil {
		up.Store(true) // the stream answered and took this host's snapshot
	}
	// A look at the processes takes seconds. Mail does not wait for it.
	pushed := make(chan error, 1)
	pushing := false
	rung := bells.wait(outboxBell)
	quick, quicking, again := make(chan error, 1), false, false
	var looked time.Time
	wanted := false
	for {
		// Not one after another without a pause: a look costs seconds of CPU.
		if wanted && !pushing && time.Since(looked) > snapEvery()/2 {
			wanted, pushing, looked = false, true, time.Now()
			go func() { pushed <- pushSnap() }()
		}
		var err error
		select {
		case err = <-ended:
			return err
		case <-snapTick.C:
			if !member() {
				return errLeft
			}
			connIssues.Flush(time.Now())
			cleanAsked() // requests nobody waits for any more, and their replies (§34.12)
			if !pushing {
				pushing = true
				go func() { pushed <- pushSnap() }()
			}
		case <-changed:
			changed = bells.wait(syncBell)
			if again = quicking; !quicking {
				quicking = true
				go func() { quick <- pushQuick(upload) }()
			}
		case err = <-quick:
			if quicking = again; again {
				again = false
				go func() { quick <- pushQuick(upload) }()
			}
		case <-look:
			look, wanted = bells.wait(lookBell), true
		case err = <-pushed:
			pushing = false
		case <-mailTick.C:
			if !member() {
				return errLeft
			}
			rung = bells.wait(outboxBell)
			err = flush()
		case <-rung:
			if !member() {
				return errLeft
			}
			rung = bells.wait(outboxBell)
			err = flush()
		}
		if err != nil {
			var rv *revoked
			if errors.As(err, &rv) {
				return ErrRevoked
			}
			return err
		}
	}
}

const (
	syncBell = "sync"
	lookBell = "look"
)

// FollowTmux keeps this host's part in step with tmux while the connector
// runs, also while the hub cannot be reached.
func FollowTmux() {
	core.FollowTmux(func() { bells.ring(syncBell) }, func() { bells.ring(lookBell) })
}

var errSame = errors.New("the hub has this snapshot")

func pushQuick(upload func([]byte) error) error {
	b := quickSnapshot()
	if b == nil {
		return nil
	}
	if err := upload(b); err != errSame {
		return err
	}
	return nil
}

// A failed receipt write needs a fresh watch to replay that receipt.
// Only a bye permanently ends the connector.
func handle(f *frame, send func(frame) error, logw io.Writer) error {
	switch f.Op {
	case "roster":
		if f.Roster != nil {
			_ = takeRoster(f.Roster, f.HubTime)
		}
	case "snap":
		if f.Snap != nil {
			_ = saveSnap(f.Snap, f.HubTime)
		}
	case "mail":
		if f.Mail == nil {
			return nil
		}
		status, reason, final := Deliver(f.Mail)
		if final {
			_ = send(frame{Op: "ack", ID: f.Mail.ID, Status: status, Reason: reason})
		} else {
			// The hub sends it again later; say why it waits.
			fmt.Fprintf(logw, "%s mail %s not taken yet: %s\n", stamp(time.Now()), f.Mail.ID, reason)
			connIssue("mail", "mail not taken yet: "+reason)
		}
	case "receipt":
		if f.Receipt != nil {
			if err := record(f.Receipt); err != nil {
				fmt.Fprintf(logw, "sunstack: receipt for %s not recorded: %v\n", f.Receipt.ID, err)
				connIssue("receipt", "receipt not recorded: "+err.Error())
				return fmt.Errorf("record receipt %s: %w", f.Receipt.ID, err)
			}
		}
	case "bye":
		return ErrRevoked
	}
	return nil
}

// withoutAt drops the snapshot's own time, so an unchanged host is not sent
// again every interval.
func withoutAt(b []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return b
	}
	delete(m, "at")
	out, _ := json.Marshal(m)
	return out
}

// connIssues limits the connector's issue entries to one per code every 10
// minutes (§26).
var connIssues core.IssueLimiter

func connIssue(code, msg string) {
	connIssues.Record(core.IssueEntry{Source: "connector", Cmd: "hub connect", Code: code, Msg: msg}, time.Now())
}

// The same trim can last through thousands of scans and connector
// restarts, and its count moves by a few entries with every scan. One issue
// entry is written per change of the cut: when a snapshot is first cut, when
// another kind of entry is cut, or when the count has at least doubled since
// the entry last written. The state is kept across processes. A snapshot
// that fits clears it only after trimQuiet, so a host at the edge of the
// limit does not write an entry each time it crosses it.
const trimQuiet = 24 * time.Hour

var trimCount = regexp.MustCompile(`[0-9]+`)

// trimChanged reports whether msg is another cut than the one last logged.
func trimChanged(logged, msg string) bool {
	if trimCount.ReplaceAllString(logged, "N") != trimCount.ReplaceAllString(msg, "N") {
		return true // "" (nothing logged), or another kind of entry is cut
	}
	// The first number is the limit; the entries cut follow it.
	count := func(s string) (n int) {
		if m := trimCount.FindAllString(s, 2); len(m) == 2 {
			n, _ = strconv.Atoi(m[1])
		}
		return n
	}
	return count(msg) >= 2*count(logged) && count(msg) > count(logged)
}

func snapshotTrimIssue(msg string) {
	path := filepath.Join(core.Home(), "log", "snapshot-trimmed")
	old, rerr := os.ReadFile(path)
	if rerr != nil && msg == "" || rerr == nil && msg != "" && !trimChanged(string(old), msg) {
		return
	}
	unlock, err := core.LockDir(path+".lock", "snapshot trim")
	if err != nil {
		return
	}
	defer unlock()
	old, rerr = os.ReadFile(path)
	if msg == "" {
		if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > trimQuiet {
			_ = os.Remove(path)
		}
		return
	}
	if rerr == nil && !trimChanged(string(old), msg) {
		return
	}
	core.RecordIssue(core.IssueEntry{Source: "connector", Cmd: "hub connect", Code: "snapshot_trimmed", Msg: msg})
	_ = writeFile(path, []byte(msg), 0o600)
}

// connectLogMax bounds hub-connect.log: at start, a larger one moves to
// hub-connect.1.log. It is copied and emptied, not renamed, because the
// service manager keeps it open for appending.
const connectLogMax = 1 << 20

func rotateConnectLog() {
	path := filepath.Join(core.Home(), "log", "hub-connect.log")
	if fi, err := os.Stat(path); err != nil || fi.Size() <= connectLogMax {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil || os.WriteFile(filepath.Join(filepath.Dir(path), "hub-connect.1.log"), b, 0o600) != nil {
		return
	}
	_ = os.Truncate(path, 0)
}
