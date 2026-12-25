package hub

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// What a stream carries (stream.go): a terminal, which is a tmux client on
// the asked host with its bytes carried both ways, or a live view, which is
// a pane's screen each time it changed and takes no keys.

// Stream modes.
const (
	ModeTerminal = "terminal"
	ModeFollow   = "follow"
)

// StreamAsk is what the asking host wants.
type StreamAsk struct {
	ID     string `json:"id"`
	Mode   string `json:"mode"`
	Target string `json:"target"` // a pane (%12), a session's ID or name, or <team>/<agent>
	Term   string `json:"term,omitempty"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	// Server: set when the viewer comes back after a lost connection. Target
	// is then the pane it had, on this tmux server.
	Server string `json:"server,omitempty"`
	// Fit: the pane fills its window, and the window takes the viewer's size,
	// until the viewer leaves. A host before this field leaves them as they are.
	Fit bool `json:"fit,omitempty"`
	// Pane: only the pane, at its own size, by tmux's control mode. A size
	// that comes later fits it, and 0 takes that back.
	Pane bool `json:"one_pane,omitempty"`
}

// StreamEnd is why a stream ended, as the side that ended it says.
type StreamEnd struct {
	Reason  string `json:"reason"` // detached, or a refusal's reason code
	Message string `json:"message,omitempty"`
}

// ---- the asked host ----

var streamsHere atomic.Int32

const streamsHereMax = 16

// startStream answers a stream request. Whatever the answer is, it is given
// on the stream, where the asking user waits.
func startStream(jb job) error {
	var a StreamAsk
	if json.Unmarshal(jb.args, &a) != nil || !streamIDRe.MatchString(a.ID) {
		return errors.New("bad stream request")
	}
	if streamsHere.Add(1) > streamsHereMax {
		streamsHere.Add(-1)
		return errors.New("too many streams are open on this host")
	}
	go func() {
		defer streamsHere.Add(-1)
		serveStream(jb, a)
	}()
	return nil
}

func serveStream(jb job, a StreamAsk) {
	_, cl, err := joined()
	if err != nil {
		return
	}
	keys, err := LoadKeys()
	if err != nil {
		return
	}
	conf, err := streamTLS(keys, jb.from.Keys, a.ID)
	if err != nil {
		return
	}
	raw, err := cl.dialStream(a.ID, "")
	if err != nil {
		return // the asking side is gone, or the hub is
	}
	w, err := newWire(raw, conf, true, 10*time.Second)
	if err != nil {
		return
	}
	defer w.close()
	var end StreamEnd
	if a.Mode == ModeFollow {
		end = serveFollow(w, jb, a)
	} else {
		end = serveTerminal(w, jb, a)
	}
	b, _ := json.Marshal(end)
	_ = w.send(frameEnd, b)
	// The other side closes once it has read that.
	if !w.reads {
		go func() { _, _, _ = w.next(); w.close() }()
	}
	select {
	case <-w.stop:
	case <-time.After(5 * time.Second):
	}
}

func endOf(err error) StreamEnd {
	var e *core.Error
	if errors.As(err, &e) {
		return StreamEnd{e.Reason, e.Msg}
	}
	return StreamEnd{"error", err.Error()}
}

// mayStream is the check before a stream opens and again while it is open:
// the key that signed the request is still the pinned one, and the
// permission still stands.
func mayStream(jb job, kind string) error {
	reason := permit(jb.mail.FromHost, kind)
	if p := loadPins()[jb.mail.FromHost]; reason == "" && (p == nil || !p.Keys.equal(jb.from.Keys)) {
		reason = "not_member"
	}
	if reason == "" {
		return nil
	}
	here := core.LocalHostName()
	what := "open a terminal there"
	if kind == "peek" {
		what = "peek"
	}
	return failErr(reason, "%s does not let %s %s: %s", here, jb.from.Name, what, permitFix(reason, here, jb.from.Name, kind))
}

// guard ends the stream when the permission is taken back while it is open.
func guard(w *wire, jb job, kind string, ended func(StreamEnd)) {
	t := time.NewTicker(streamCheck)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			if err := mayStream(jb, kind); err != nil {
				ended(StreamEnd{"revoked", core.LocalHostName() + " took the permission back"})
				return
			}
		}
	}
}

func serveFollow(w *wire, jb job, a StreamAsk) StreamEnd {
	entry := core.ReadEntry{From: jb.from.Name, Kind: ModeFollow, Session: a.Target, Result: "ok"}
	v, err := func() (*core.ViewPane, error) {
		if jb.op == nil || jb.op.By != "user" {
			return nil, failErr("user_only", "a live view of another host is for the user, not an agent's session")
		}
		if err := mayStream(jb, "peek"); err != nil {
			return nil, err
		}
		return core.FindView(nil, a.Target)
	}()
	if err != nil {
		end := endOf(err)
		entry.Result = end.Reason
		core.RecordRead(entry)
		return end
	}
	core.RecordRead(entry)
	opened, _ := json.Marshal(v)
	if w.send(frameOpened, opened) != nil {
		return StreamEnd{Reason: "lost"}
	}
	var once sync.Once
	var end StreamEnd
	stop := func(e StreamEnd) { once.Do(func() { end = e; close(w.ended) }) }
	go guard(w, jb, "peek", stop)
	w.reads = true
	go func() { // it takes no keys: anything but pings ends it
		_, _, _ = w.next()
		stop(StreamEnd{Reason: "detached"})
		w.close()
	}()
	if err := v.Follow(w.ended, func(screen []byte) error { return w.send(frameData, screen) }); err != nil {
		stop(endOf(err))
	}
	<-w.ended
	return end
}

func serveTerminal(w *wire, jb job, a StreamAsk) (end StreamEnd) {
	line := jb.op.Begin("ran", jb.mail.ID, jb.from.Name, core.LocalHostName(), "terminal", a.Target)
	line.Path = "stream"
	if a.Server != "" {
		line.Reason = "reconnect"
	}
	refused := func(err error) StreamEnd {
		core.EndOp(line, err)
		return endOf(err)
	}
	if jb.op == nil || jb.op.By != "user" && !strings.HasPrefix(jb.op.By, "web:") {
		return refused(failErr("user_only", "a terminal on another host is for the user, not an agent's session"))
	}
	if err := mayStream(jb, controlKind); err != nil {
		return refused(err)
	}
	if !a.Pane && (a.Cols < 1 || a.Rows < 1 || a.Cols > 2000 || a.Rows > 2000) {
		return refused(failErr("usage", "bad terminal size"))
	}
	v, err := core.FindView(nil, a.Target)
	if err == nil && a.Server != "" && v.Server != a.Server {
		err = failErr("changed", "tmux was restarted there, so the pane is another one now")
	}
	if err != nil {
		return refused(err)
	}
	var c interface {
		start() error
		copy(show func([]byte) error) StreamEnd
		write(p []byte)
		paste(p []byte)
		resize(cols, rows int)
		sent() int64
		close()
	}
	if a.Pane {
		c, err = newPaneClient(v)
	} else {
		c, err = newTmuxClient(v, a)
	}
	if err != nil {
		return refused(err)
	}
	if err := core.RecordOp(line); err != nil {
		return endOf(err)
	}
	began := time.Now()
	defer func() {
		line.Seconds, line.Typed = int(time.Since(began).Seconds()), c.sent()
		var err error
		if end.Reason != "detached" {
			err = failErr(end.Reason, "%s", end.Message)
		}
		core.EndOp(line, err)
	}()
	defer c.close()
	if err := c.start(); err != nil {
		return endOf(err)
	}
	var once sync.Once
	stop := func(e StreamEnd) { once.Do(func() { end = e; close(w.ended) }) }
	opened, _ := json.Marshal(v)
	if w.send(frameOpened, opened) != nil {
		return StreamEnd{Reason: "lost"}
	}
	go guard(w, jb, controlKind, stop)
	read := make(chan struct{})
	go func() { // tmux to the viewer
		defer close(read)
		stop(c.copy(func(p []byte) error { return w.send(frameData, p) }))
	}()
	w.reads = true
	go func() { // the viewer to tmux
		defer w.close()
		var part []byte
		tooMuch := false
		for {
			kind, p, err := w.next()
			if kind != framePart {
				p, part = append(part, p...), nil
				if tooMuch { // all of it or nothing
					tooMuch = false
					continue
				}
			}
			switch {
			case err != nil || kind == frameEnd:
				if kind == frameEnd {
					stop(StreamEnd{Reason: "detached"})
				}
				stop(StreamEnd{Reason: "lost"}) // no effect after detached
				return
			case kind == framePart:
				if tooMuch = tooMuch || len(part) > pasteMost; tooMuch {
					part = nil
				} else {
					part = append(part, p...)
				}
			case kind == frameData:
				c.write(p)
			case kind == framePaste:
				c.paste(p)
			case kind == frameSize && len(p) == 4:
				c.resize(int(binary.BigEndian.Uint16(p)), int(binary.BigEndian.Uint16(p[2:])))
			}
		}
	}()
	<-w.ended
	if end.Reason == "detached" {
		select { // the last bytes put the viewer's screen back
		case <-read:
		case <-time.After(time.Second):
		}
	}
	return end
}

// ---- the asking host ----

// Remote is an open stream as the asking side holds it.
type Remote struct {
	View core.ViewPane // what is open there
	w    *wire
	line core.OpLine
	from time.Time
	log  bool
	sent atomic.Int64
	done sync.Once
}

// openWait is how long the other host may take to come to the stream.
const openWait = 15 * time.Second

// OpenStream asks the host called name for a stream and waits until it is
// open. The reasons that a caller may take to SSH: hub_unreachable, old_hub.
// no_answer: the hub took it and the host did not come.
func OpenStream(name string, a StreamAsk, op *core.OpInfo) (*Remote, error) {
	_, cl, err := joined()
	if err != nil {
		return nil, err
	}
	if err := RefuseManaged("opens no terminal on another host"); err != nil {
		return nil, err
	}
	id, _, ok := HostID(name)
	if !ok {
		return nil, failErr("no_host", "no host %s in this host's org (sunstack org lists the hosts)", name)
	}
	pin := loadPins()[id]
	if pin == nil || pin.Changed != nil {
		return nil, failErr("key_changed", "%s's key is not trusted here: compare fingerprints (sunstack org keys), then sunstack org trust %s", name, name)
	}
	keys, err := LoadKeys()
	if err != nil {
		return nil, err
	}
	a.ID = newStreamID()
	conf, err := streamTLS(keys, pin.Keys, a.ID)
	if err != nil {
		return nil, err
	}
	raw, err := cl.dialStream(a.ID, id)
	if err != nil {
		return nil, err
	}
	r := &Remote{from: time.Now(), log: a.Mode == ModeTerminal}
	var line *core.OpLine
	if r.log {
		r.line = op.Begin("asked", "", "", name, "terminal", a.Target)
		r.line.Path = "stream"
		if a.Server != "" {
			r.line.Reason = "reconnect"
		}
		line = &r.line
	}
	if _, err := requestOp(name, "stream", a, time.Minute, op, line); err != nil {
		raw.Close()
		return nil, err
	}
	if err := FlushOnce(); err != nil {
		raw.Close()
		err = failErr("hub_unreachable", "%v", err)
		r.End(err)
		return nil, err
	}
	if r.w, err = newWire(raw, conf, false, openWait); err != nil {
		var bad *noTrust
		if errors.As(err, &bad) {
			err = failErr("bad_key", "%s: %v", name, err)
		} else {
			err = failErr("no_answer", "%s did not come to the stream within %s: its connector may be down", name, openWait)
		}
		r.End(err)
		return nil, err
	}
	kind, p, err := r.w.next()
	switch {
	case err != nil:
		err = failErr("lost", "the connection to %s was lost before it opened", name)
	case kind == frameEnd:
		err = endError(name, p)
	case kind != frameOpened || json.Unmarshal(p, &r.View) != nil:
		err = failErr("bad_reply", "%s answered something else", name)
	}
	if err != nil {
		r.End(err)
		return nil, err
	}
	return r, nil
}

func endError(name string, p []byte) error {
	var e StreamEnd
	if json.Unmarshal(p, &e) != nil || e.Reason == "" {
		return failErr("bad_reply", "%s ended it with no reason", name)
	}
	return failErr(core.IssueCode(e.Reason), "%s", core.VisibleControls(e.Message))
}

// Type sends what the user typed.
func (r *Remote) Type(p []byte) error {
	r.sent.Add(int64(len(p)))
	return r.w.send(frameData, p)
}

// pasteMost is the most that one paste can have. A page sends no message that
// is larger, and says so.
const pasteMost = 1 << 20

// Paste sends what the user pasted.
func (r *Remote) Paste(p []byte) error {
	r.sent.Add(int64(len(p)))
	return r.w.send(framePaste, p)
}

// Resize tells the other host the size of the viewer's terminal.
func (r *Remote) Resize(cols, rows int) error {
	var b [4]byte
	binary.BigEndian.PutUint16(b[:], uint16(cols))
	binary.BigEndian.PutUint16(b[2:], uint16(rows))
	return r.w.send(frameSize, b[:])
}

// ErrLost: the connection broke. The terminal there still runs.
var ErrLost = errors.New("the connection was lost")

// Copy hands every piece of output to show until the stream ends: nil when
// the user detached or the session ended, ErrLost, or the reason the other
// host gave. whole says that a piece is complete, which a screen waits for.
func (r *Remote) Copy(show func(p []byte, whole bool)) error {
	for {
		kind, p, err := r.w.next()
		switch {
		case err != nil:
			return ErrLost
		case kind == frameEnd:
			err := endError("the other host", p)
			var e *core.Error
			if errors.As(err, &e) && e.Reason == "detached" {
				return nil
			}
			return err
		case kind == frameData || kind == framePart:
			show(p, kind == frameData)
		}
	}
}

// Leave detaches: the other host ends its tmux client, and the output that
// follows is not waited for.
func (r *Remote) Leave() { _ = r.w.send(frameEnd, nil) }

// End closes the stream and writes the result of a terminal to the log.
func (r *Remote) End(err error) {
	r.done.Do(func() {
		if r.w != nil {
			r.w.close()
		}
		if r.log {
			r.line.Seconds, r.line.Typed = int(time.Since(r.from).Seconds()), r.sent.Load()
			if errors.Is(err, ErrLost) {
				err = failErr("lost", "%v", err)
			}
			core.EndOp(r.line, err)
		}
	})
}

// ---- which way ----

// Way is how to reach a host for a terminal.
type Way struct {
	SSH    string // why SSH is the way; "" for a stream
	Reason string // its reason code
	last   error  // the host's last word, when that was no
}

// Allowed asks a host that is there whether it lets this host's user open a
// terminal, for a way that host does not see. Its answer now counts, also
// when it was another one a moment ago. If it gives none, its last word does.
func (w *Way) Allowed(name string) error {
	if w.SSH != "" {
		return nil // WayTo has checked its last word
	}
	var now struct {
		Reason *string `json:"reason"`
	}
	if err := askHost(name, controlKind, sessionAsk{}, &now); err != nil || now.Reason == nil {
		return w.last
	}
	return notLet(name, *now.Reason)
}

// notLet is a host's no to a terminal, with what changes it; nil for a yes.
func notLet(name, word string) error {
	if word == "" {
		return nil
	}
	return failErr(word, "%s does not let %s open a terminal there: %s", name, core.LocalHostName(), permitFix(word, name, core.LocalHostName(), controlKind))
}

// WayTo decides from what is known before a stream is tried: SSH only when
// no stream can open, and never for a host whose last word was no.
func WayTo(name string) (*Way, error) {
	if _, _, err := joined(); err != nil {
		return nil, err
	}
	_, perr := PullOnce() // the roster and the hosts' last words, now
	v := LoadView(time.Now())
	if v == nil {
		return nil, failErr("no_org", "this host is in no org")
	}
	var h *HostView
	self := core.ThisHost().ID
	for _, x := range v.Hosts {
		if x.Name == name {
			h = x
		}
	}
	switch {
	case h == nil:
		return nil, failErr("no_host", "no host %s in this host's org (sunstack org lists the hosts)", name)
	case h.You:
		return nil, failErr("usage", "%s is this host", name)
	case h.KeyChanged:
		return nil, failErr("key_changed", "%s's key changed: compare fingerprints (sunstack org keys), then sunstack org trust %s", name, name)
	case h.Managed:
		return &Way{SSH: "managed host", Reason: "managed"}, nil
	}
	var said map[string]string
	if h.Org != nil && h.Org.Permits != nil {
		said = h.Org.Permits.Hosts[self]
	}
	word, knows := said[controlKind]
	last := notLet(name, word)
	no := func(w *Way) (*Way, error) {
		if last != nil {
			return nil, last
		}
		return w, nil
	}
	switch {
	case perr != nil:
		return no(&Way{SSH: "hub unreachable", Reason: "hub_unreachable"})
	case h.State != "live":
		return no(&Way{SSH: "no connector answers on " + name, Reason: "no_connector"})
	case h.Org == nil:
		return nil, failErr("no_answer", "%s has sent nothing yet: try again in a moment", name)
	case !knows && (h.Org.Permits == nil || len(said) > 0):
		return &Way{SSH: "old version on " + name, Reason: "old_version"}, nil
	}
	// It is there and knows streams: it gives its own answer.
	return &Way{last: last}, nil
}

// SSHOnly says whether a stream that did not open may be tried over SSH.
func SSHOnly(name string, err error) (*Way, bool) {
	var e *core.Error
	if !errors.As(err, &e) {
		return nil, false
	}
	switch e.Reason {
	case "hub_unreachable":
		return &Way{SSH: "hub unreachable", Reason: e.Reason}, true
	case "old_hub":
		return &Way{SSH: "old version on the hub", Reason: e.Reason}, true
	case "no_answer":
		// Only when the hub, asked again, no longer hears from it.
		if w, werr := WayTo(name); werr == nil && w.SSH != "" {
			return w, true
		}
	}
	return nil, false
}
