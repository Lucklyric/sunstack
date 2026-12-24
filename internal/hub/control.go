package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Control requests (§20.3): spawn, peek and update travel sealed and
// signed like mail, but are never put in an inbox. The receiving host
// checks its grants, records the request before acting, runs one request at
// a time, and answers with a sealed reply that only the asking host, and
// only for a request it still has open, accepts.

// ControlKinds are the requests; each is answered by <kind>-reply.
var ControlKinds = []string{"spawn", "peek", "update", "stream", panesKind}

// Clock skew allowed on a request's expiry.
const skew = 2 * time.Minute

// Control is the body of a control letter.
type Control struct {
	Expires string          `json:"expires,omitempty"` // requests
	Args    json.RawMessage `json:"args,omitempty"`    // requests
	Error   string          `json:"error,omitempty"`   // replies: the refusal or failure
	Result  json.RawMessage `json:"result,omitempty"`  // replies
}

func isControl(typ string) bool { return slices.Contains(ControlKinds, typ) || isReply(typ) }
func isReply(typ string) bool {
	for _, k := range ControlKinds {
		if typ == k+"-reply" {
			return true
		}
	}
	return false
}

func checkControl(l *Letter) error {
	var c Control
	switch {
	case l.From != "user" || l.To != "host":
		return errors.New("a control request is from the user to a host")
	case json.Unmarshal([]byte(l.Body), &c) != nil:
		return errors.New("bad control body")
	case isReply(l.Type) && !core.IsMessageID(l.ReplyTo):
		return errors.New("a reply names the request it answers")
	case !isReply(l.Type) && c.Expires == "":
		return errors.New("a request carries its expiry")
	}
	return nil
}

func askedDir() string   { return filepath.Join(remoteDir(), "asked") }
func repliesDir() string { return filepath.Join(remoteDir(), "replies") }
func journalPath() string {
	return filepath.Join(remoteDir(), "requests.json")
}

// asked is a request this host sent and still waits on.
type asked struct {
	ID, HostID, Host, Kind, Expires string
}

// Request seals a control request for the host called hostName and queues
// it. The caller waits for the reply with Await.
func Request(hostName, kind string, args any, ttl time.Duration) (string, error) {
	return requestOp(hostName, kind, args, ttl, nil, nil)
}

// requestOp is Request for an operation: op says who asks and why it is
// allowed, and line is its begin line in this host's log, whose ID is set.
func requestOp(hostName, kind string, args any, ttl time.Duration, op *core.OpInfo, line *core.OpLine) (string, error) {
	if !slices.Contains(ControlKinds, kind) {
		return "", usageErr("unknown request %s", kind)
	}
	if err := RefuseManaged("asks no other host to " + kind); err != nil {
		return "", err
	}
	// Its reply goes through the hub's can_send check (§20.3).
	if r := cachedHosts(); r != nil {
		if h := r.byName(hostName); h != nil && !h.CanSend && !h.Managed {
			return "", failErr("read_only", "%s is read-only in the org, so it cannot answer requests; on the hub, revoke it and invite it again without --read-only", h.Name)
		}
	}
	cleanAsked()
	b, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	exp := stamp(time.Now().Add(ttl))
	body, _ := json.Marshal(Control{Expires: exp, Args: b})
	// The outbox keeps a command to run only sealed.
	s, err := queueLetter(hostName, &Letter{From: "user", To: "host", Type: kind, Body: string(body), Op: op, log: line}, kind != panesKind)
	if err != nil {
		return "", err
	}
	a := asked{ID: s.Mail.ID, HostID: s.Mail.ToHost, Host: s.ToName, Kind: kind, Expires: exp}
	return a.ID, writeJSON(filepath.Join(askedDir(), a.ID+".json"), a, 0o600)
}

// Await waits up to timeout for the reply to request id, opens it in
// memory and deletes the parked file. A refusal at the hub, or by the
// other host, comes back as an error.
func Await(id string, timeout time.Duration) (*Control, error) {
	if !isFileName(id) {
		return nil, usageErr("invalid request id")
	}
	var a asked
	if readJSON(filepath.Join(askedDir(), id+".json"), &a) != nil {
		return nil, failErr("not_found", "no open request %s", id)
	}
	deadline := time.Now().Add(timeout)
	for {
		var m Mail
		path := filepath.Join(repliesDir(), id+".json")
		if readJSON(path, &m) == nil {
			os.Remove(path)
			os.Remove(filepath.Join(askedDir(), id+".json"))
			pin := loadPins()[a.HostID]
			keys, err := LoadKeys()
			if err != nil || pin == nil {
				return nil, failErr("no_key", "cannot open the reply from %s", a.Host)
			}
			l, err := open(keys, pin.Keys, &m)
			if err != nil || l.Type != a.Kind+"-reply" || l.ReplyTo != id || m.FromHost != a.HostID {
				return nil, failErr("bad_reply", "the reply from %s does not match the request", a.Host)
			}
			var c Control
			if json.Unmarshal([]byte(l.Body), &c) != nil {
				return nil, failErr("bad_reply", "the reply from %s cannot be read", a.Host)
			}
			if c.Error != "" {
				// The other host's restriction keeps its reason code; a host
				// before the code said "not allowed".
				for _, reason := range []string{"restricted", "untrusted", "not_member", "no_control"} {
					if text, ok := strings.CutPrefix(c.Error, reason+": "); ok {
						return &c, failErr(reason, "%s", text)
					}
				}
				if strings.HasPrefix(c.Error, "not allowed: ") {
					return &c, failErr("restricted", "%s: %s", a.Host, c.Error)
				}
				return &c, failErr("refused", "%s: %s", a.Host, c.Error)
			}
			return &c, nil
		}
		var s Sent
		if readJSON(filepath.Join(sentDir(), id+".json"), &s) == nil && s.Status == "refused" {
			os.Remove(filepath.Join(askedDir(), id+".json"))
			hint := ""
			if strings.Contains(s.Reason, "type") {
				hint = " (a host before v0.10 cannot take requests; update it by hand once)"
			}
			return nil, failErr("refused", "%s refused it: %s%s", a.Host, s.Reason, hint)
		}
		if time.Now().After(deadline) {
			return nil, failErr("timeout", "no reply from %s yet (request %s); its connector may be down", a.Host, id)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// takeReply parks a reply, still sealed, for the command waiting on it.
// Anything else is dropped.
func takeReply(m *Mail, l *Letter) (string, string, bool) {
	var a asked
	if !isFileName(l.ReplyTo) || readJSON(filepath.Join(askedDir(), l.ReplyTo+".json"), &a) != nil ||
		a.HostID != m.FromHost || l.Type != a.Kind+"-reply" {
		return "refused", "no open request matches this reply", true
	}
	if t, ok := parseStamp(a.Expires); ok && time.Now().After(t.Add(skew)) {
		os.Remove(filepath.Join(askedDir(), l.ReplyTo+".json")) // nobody waits for it now (§34.12)
		return "refused", "the request this replies to has expired", true
	}
	if err := writeJSON(filepath.Join(repliesDir(), l.ReplyTo+".json"), m, 0o600); err != nil {
		return "", err.Error(), false
	}
	return "delivered", "", true
}

// journal entry: a request this host received.
type received struct {
	From     string `json:"from"`                // the asking host's name
	FromHost string `json:"from_host,omitempty"` // and its ID, where the reply goes
	Kind     string `json:"kind"`
	Digest   string `json:"digest"`
	Status   string `json:"status"` // queued, running, done, uncertain
	Reply    *Mail  `json:"reply,omitempty"`
	Expires  string `json:"expires"`
}

var journalMu sync.Mutex

func loadJournal() map[string]*received {
	j := map[string]*received{}
	_ = readJSON(journalPath(), &j)
	return j
}

// saveJournal keeps entries until a day after they expire.
func saveJournal(j map[string]*received) error {
	for id, e := range j {
		if t, ok := parseStamp(e.Expires); ok && time.Since(t) > 24*time.Hour {
			delete(j, id)
		}
	}
	return writeJSON(journalPath(), j, 0o600)
}

type job struct {
	mail    *Mail
	from    *Pin
	kind    string
	args    json.RawMessage
	expires time.Time
	op      *core.OpInfo
}

// Requests run one at a time, except reads (peek): those change nothing, so
// up to readers of them run beside a slow request and beside each other.
const readers = 4

var (
	jobsOnce sync.Once
	jobs     chan job
	reads    chan job
)

// Handlers run requests on this host; they return the reply's result.
var handlers = map[string]func(from, id string, args json.RawMessage) (any, error){
	"peek":    peekHandler,
	"spawn":   spawnHandler,
	"update":  updateHandler,
	panesKind: panesHandler,
}

// maxRequestTTL is the longest a request may stay valid; Sunstack's own
// requests use at most 10 minutes.
const maxRequestTTL = 15 * time.Minute

// notAllowed is the refusal of a kind this host does not let the host called
// name ask for: the reason code, then who changes it, where and how.
func notAllowed(hostID, name, kind string) error {
	here, reason := core.LocalHostName(), permit(hostID, kind)
	if reason == "" {
		reason = "restricted" // allowed again since the check: ask once more
	}
	return fmt.Errorf("%s: %s does not let %s %s: %s", reason, here, name, kind, permitFix(reason, here, name, kind))
}

// takeRequest records a request, then queues it for the worker. A request
// seen before gets its recorded reply again; it is never run twice.
func takeRequest(m *Mail, pin *Pin, l *Letter) (string, string, bool) {
	var c Control
	_ = json.Unmarshal([]byte(l.Body), &c)
	exp, ok := parseStamp(c.Expires)
	switch {
	case !ok || time.Now().After(exp.Add(skew)):
		return "refused", "the request expired", true
	case exp.After(time.Now().Add(maxRequestTTL + skew)):
		return "refused", "the request stays valid too long", true
	case l.Type != "stream" && !Allowed(m.FromHost, permission(m.FromHost, l.Type, c.Args)): // a stream says no on the stream (terminal.go)
		// Answered at once: an ungranted request takes no journal entry
		// and no worker slot.
		need := permission(m.FromHost, l.Type, c.Args)
		if op, target, ok := logged(l.Type, c.Args); ok {
			line := l.Op.Begin("ran", m.ID, pin.Name, core.LocalHostName(), op, target)
			aboutPane(&line, l.Type, c.Args)
			core.EndOp(line, failErr(permit(m.FromHost, need), "refused"))
		}
		reply(m, pin, l.Type, nil, notAllowed(m.FromHost, pin.Name, need))
		return "delivered", "", true
	}
	sum := sha256.Sum256([]byte(l.Type + "\n" + string(c.Args)))
	digest := hex.EncodeToString(sum[:])
	journalMu.Lock()
	j := loadJournal()
	if e := j[m.ID]; e == nil && pulling() &&
		(time.Now().After(pullDeadline) || pullUpdated > 0 || (l.Type == "update" && pullRequests > 0)) {
		// §25.4: not in this pull; the hub keeps it for the next.
		journalMu.Unlock()
		return "", "left for the next pull", false
	}
	if e := j[m.ID]; e != nil {
		journalMu.Unlock()
		if e.Digest == digest && e.Reply != nil {
			requeue(e.Reply, pin.Name)
		}
		return "delivered", "", true
	}
	j[m.ID] = &received{From: pin.Name, FromHost: m.FromHost, Kind: l.Type, Digest: digest, Status: "queued", Expires: c.Expires}
	err := saveJournal(j)
	journalMu.Unlock()
	if err != nil {
		return "", err.Error(), false
	}
	jb := job{mail: m, from: pin, kind: l.Type, args: c.Args, expires: exp, op: l.Op}
	if pulling() {
		// A managed host has no worker that outlives the pull: run it now.
		pullRequests++
		if l.Type == "update" {
			pullUpdated++
		}
		if err := setStatus(m.ID, "running", nil); err != nil {
			reply(m, pin, l.Type, nil, errors.New("not run: could not record it: "+err.Error()))
			return "delivered", "", true
		}
		res, err := runJob(jb)
		reply(m, pin, l.Type, res, err)
		return "delivered", "", true
	}
	jobsOnce.Do(func() {
		jobs, reads = make(chan job, 8), make(chan job, 32)
		go worker(jobs)
		go worker(layouts)
		for range readers {
			go worker(reads)
		}
	})
	queue := jobs
	if jb.kind == "peek" || jb.kind == "stream" { // a stream runs on beside the queue once it is open
		queue = reads
	}
	if jb.kind == panesKind {
		a := paneAsk(jb.args)
		switch {
		case a.Do != nil && a.Read == "" && core.SessionOps[a.Do.Op] == "":
			queue = layouts
		case a.Wait > 0 || a.Do != nil && a.Read == "": // one of a session takes seconds
			select {
			case waits <- struct{}{}:
				go func() {
					defer func() { <-waits }()
					perform(jb)
				}()
			default:
				reply(m, pin, l.Type, nil, errors.New("this host is busy with other requests; try again"))
			}
			return "delivered", "", true
		default:
			queue = reads
		}
	}
	select {
	case queue <- jb:
	default:
		reply(m, pin, l.Type, nil, errors.New("this host is busy with other requests; try again"))
	}
	return "delivered", "", true
}

// worker runs the requests of one queue in turn, checking the grant again
// just before acting.
func worker(jobs <-chan job) {
	for jb := range jobs {
		perform(jb)
	}
}

func perform(jb job) {
	defer afterReply()
	if err := setStatus(jb.mail.ID, "running", nil); err != nil {
		reply(jb.mail, jb.from, jb.kind, nil, errors.New("not run: could not record it: "+err.Error()))
		return
	}
	res, err := runJob(jb)
	reply(jb.mail, jb.from, jb.kind, res, err)
}

// runJob runs one request, unless it expired while queued or its grant
// was taken back. The grant must be for the key that signed the request:
// one made later for a new key does not cover it.
func runJob(jb job) (any, error) {
	if jb.kind == "stream" {
		return nil, startStream(jb)
	}
	h := handlers[jb.kind]
	cur := loadPins()[jb.mail.FromHost]
	switch {
	case time.Now().After(jb.expires.Add(skew)):
		return nil, errors.New("the request expired before this host got to it")
	case !Allowed(jb.mail.FromHost, permission(jb.mail.FromHost, jb.kind, jb.args)) || cur == nil || cur.Keys.Fingerprint() != jb.from.Keys.Fingerprint():
		return nil, notAllowed(jb.mail.FromHost, jb.from.Name, permission(jb.mail.FromHost, jb.kind, jb.args))
	case h == nil:
		return nil, errors.New(jb.kind + " is not available on this host")
	}
	if jb.kind == "peek" {
		// A session request (sessions.go) records who asks.
		var a peekArgs
		if json.Unmarshal(jb.args, &a) == nil && a.Op == controlKind {
			return map[string]string{"reason": permit(jb.mail.FromHost, controlKind)}, nil
		}
		if json.Unmarshal(jb.args, &a) == nil && a.Op != "" {
			return sessionsHandler(jb.from.Name, a)
		}
	}
	op, target, ok := logged(jb.kind, jb.args)
	if !ok {
		return h(jb.from.Name, jb.mail.ID, jb.args)
	}
	line := jb.op.Begin("ran", jb.mail.ID, jb.from.Name, core.LocalHostName(), op, target)
	aboutPane(&line, jb.kind, jb.args)
	if err := core.RecordOp(line); err != nil {
		return nil, err
	}
	res, err := h(jb.from.Name, jb.mail.ID, jb.args)
	core.EndOp(line, err)
	return res, err
}

// opOf names the operation a spawn request asks for, and what it is for.
func opOf(raw json.RawMessage) (op, target string) {
	var a SpawnArgs
	_ = json.Unmarshal(raw, &a)
	switch {
	case a.Close != "":
		return "close", a.Close
	case a.Resume != "":
		return "resume", a.Resume
	case a.Beside != "":
		return "spawn", a.Beside
	case a.Agent != "":
		return "spawn", a.Team + "/" + a.Agent
	}
	return "spawn", a.Team
}

func setStatus(id, status string, r *Mail) error {
	journalMu.Lock()
	defer journalMu.Unlock()
	j := loadJournal()
	if e := j[id]; e != nil {
		e.Status = status
		if r != nil && e.Kind != "peek" && e.Kind != "stream" && e.Kind != panesKind {
			// A read's reply can be large and is in the outbox: a read that
			// is asked again is simply a new request.
			e.Reply = r
		}
		return saveJournal(j)
	}
	if status == "running" {
		return errors.New("its journal entry is missing")
	}
	return nil
}

// reply seals the outcome to the asking host and queues it; the outbox and
// the journal hold it only sealed.
func reply(req *Mail, to *Pin, kind string, res any, err error) {
	c := Control{}
	if err != nil {
		c.Error = replyText(err.Error())
	} else if res != nil {
		c.Result, _ = json.Marshal(res)
	}
	body, _ := json.Marshal(c)
	// By the asking host's ID, never its name, which the hub controls.
	s, qerr := queueTo(req.FromHost, to.Name, &Letter{From: "user", To: "host", Type: kind + "-reply", ReplyTo: req.ID, Body: string(body)}, false)
	if qerr != nil {
		// It stays "running", so the next start still answers the asker
		// (as uncertain); the lost reply is on record.
		connIssue("reply", fmt.Sprintf("the reply to %s %s could not be queued: %v", kind, req.ID, qerr))
		return
	}
	_ = setStatus(req.ID, "done", &s.Mail)
}

// replyPathRe matches a local path in an error: absolute, or from ~.
var replyPathRe = regexp.MustCompile(`(?:~|/)[^\s"'(),;]*/([^\s"'(),;/]+)`)

// replyText is an error as it goes to the asking host: each local path is
// cut to its last part (…/name), so a failure tells what failed without
// showing this host's folders.
func replyText(s string) string {
	return replyPathRe.ReplaceAllString(s, "…/$1")
}

// requeue sends a recorded reply again.
func requeue(m *Mail, toName string) {
	p := filepath.Join(outboxDir(), m.ID+".json")
	if _, err := os.Stat(p); err == nil {
		return
	}
	os.Remove(filepath.Join(sentDir(), m.ID+".json"))
	_ = writeJSON(p, &Sent{Mail: *m, ToName: toName, Status: "queued", At: stamp(time.Now())}, 0o600)
}

// peekArgs and peekResult are a peek's request and answer.
type peekArgs struct {
	Target string `json:"target,omitempty"`
	Lines  int    `json:"lines,omitempty"`
	// Op: a session request (sessions.go), with its own arguments in Ask.
	// Empty for a pane peek.
	Op  string          `json:"op,omitempty"`
	Ask json.RawMessage `json:"ask,omitempty"`
}

// PeekResult is what a peek returns.
type PeekResult struct {
	Label string `json:"label"`
	Text  string `json:"text"`
	At    string `json:"at"`
}

func peekHandler(_, _ string, raw json.RawMessage) (any, error) {
	var a peekArgs
	if json.Unmarshal(raw, &a) != nil {
		return nil, errors.New("bad peek request")
	}
	if a.Lines < 1 || a.Lines > core.PeekLimit {
		return nil, errors.New("a peek is 1 to 50 lines")
	}
	if !ValidAddress(a.Target) {
		return nil, errors.New("peek <team>/<agent>[_task] or a session ID; pane IDs are refused across hosts")
	}
	label, text, err := core.PeekFor(a.Target, a.Lines)
	if err != nil {
		return nil, err
	}
	return PeekResult{Label: label, Text: text, At: stamp(time.Now())}, nil
}

// Peek asks another host for the tail of a session's pane.
func Peek(hostName, target string, lines int) (*PeekResult, error) {
	id, err := Request(hostName, "peek", peekArgs{Target: target, Lines: lines}, time.Minute)
	if err != nil {
		return nil, err
	}
	if err := FlushOnce(); err != nil {
		// The connector moves it on when one runs.
		_ = err
	}
	c, err := Await(id, 30*time.Second)
	if err != nil {
		return nil, err
	}
	var r PeekResult
	if json.Unmarshal(c.Result, &r) != nil {
		return nil, failErr("bad_reply", "the peek reply cannot be read")
	}
	// Another host's pane text: its control sequences are shown, not run.
	r.Label, r.Text = core.VisibleControls(r.Label), core.VisibleControls(r.Text)
	return &r, nil
}

// RecoverRequests answers the requests a restart cut short: one still
// queued never ran; one that was running may have started, so it is
// reported as uncertain and never run again (§20.3). The connector calls
// it when it starts.
func RecoverRequests() {
	journalMu.Lock()
	j := loadJournal()
	var open []string
	for id, e := range j {
		if e.Status == "queued" || e.Status == "running" {
			open = append(open, id)
		}
	}
	journalMu.Unlock()
	pins := loadPins()
	for _, id := range open {
		e := j[id]
		host := e.FromHost
		if host == "" { // recorded by an older version: by name, when only one pin has it
			for pid, p := range pins {
				if p.Name == e.From {
					if host != "" {
						host = ""
						break
					}
					host = pid
				}
			}
		}
		pin := pins[host]
		if pin == nil {
			continue
		}
		msg := "this host restarted before running it; ask again"
		if e.Status == "running" {
			msg = "this host restarted while running it; the result is uncertain (a session it started carries @sunstack_request " + id + "); it is not run again"
		}
		reply(&Mail{ID: id, FromHost: host}, pin, e.Kind, nil, errors.New(msg))
	}
}

// cleanAsked forgets requests past their expiry and deletes, unopened,
// replies no open request waits for (§20.5).
func cleanAsked() {
	open := map[string]bool{}
	for _, p := range jsonFiles(askedDir()) {
		var a asked
		if readJSON(p, &a) != nil {
			os.Remove(p)
			continue
		}
		if t, ok := parseStamp(a.Expires); ok && time.Now().After(t.Add(skew)) {
			os.Remove(p)
			continue
		}
		open[a.ID] = true
	}
	for _, p := range jsonFiles(repliesDir()) {
		if !open[strings.TrimSuffix(filepath.Base(p), ".json")] {
			os.Remove(p)
		}
	}
}
