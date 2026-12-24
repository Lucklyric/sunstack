package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Operations on the panes of another host, and the reads that go with them
// (sunstack tmux ... <host>:, sunstack run, peek). They travel as their own
// request, sealed and signed like any other. An operation needs the control
// that the user there gave this host (org trust --control). A read needs
// peek or control. Who may ask is checked here, before it is sent: a read is
// the user's, and an agent's operation goes under a grant for the host. The
// other host checks again what only it knows: that the pane an agent closes,
// or whose result it reads, is one that agent made.

const panesKind = "tmux"

var reasonRe = regexp.MustCompile(`^[a-z][a-z_]{1,30}$`)

// PaneAsk is the request: one operation (do) or one read.
type PaneAsk struct {
	Do   *core.PaneRequest `json:"do,omitempty"`
	Read string            `json:"read,omitempty"` // tree, panes, asks, peek, hidden, result, or preview (of do)
	By   string            `json:"by,omitempty"`   // the asking agent's session; empty for the user

	Target   string `json:"target,omitempty"` // peek, result
	Lines    int    `json:"lines,omitempty"`
	Wait     int    `json:"wait,omitempty"`     // result: seconds to wait for the command's end
	Sessions bool   `json:"sessions,omitempty"` // tree: without the plain panes
}

// PaneTree makes the answer to a tree read. The command line sets it.
var PaneTree func(sessionsOnly bool) any

// maxWait is how long one request waits for a command. The asking host asks
// again, so nothing is held open for long.
const maxWait = 25

// The operations have a queue of their own, so that a slow request (a
// session that starts) does not hold them up. A wait for a command takes no
// place in any queue.
var (
	layouts = make(chan job, 32)
	waits   = make(chan struct{}, 16)
)

func paneAsk(args json.RawMessage) (a PaneAsk) {
	_ = json.Unmarshal(args, &a)
	return a
}

// permission is the kind of permission a request needs from this host.
func permission(hostID, kind string, args json.RawMessage) string {
	if kind != panesKind {
		return kind
	}
	if a := paneAsk(args); a.Do != nil || !Allowed(hostID, "peek") && Allowed(hostID, controlKind) {
		return controlKind
	}
	return "peek"
}

// logged is the operation a request asks for, for the log. ok is false for
// a read and for what is no operation on a session or pane.
func logged(kind string, args json.RawMessage) (op, target string, ok bool) {
	switch kind {
	case "spawn":
		op, target = opOf(args)
		return op, target, true
	case panesKind:
		if a := paneAsk(args); a.Do != nil && a.Read == "" {
			return a.Do.Op, a.Do.LogTarget(), true
		}
	}
	return "", "", false
}

// aboutPane adds what the line of an answer has more.
func aboutPane(l *core.OpLine, kind string, args json.RawMessage) {
	if a := paneAsk(args); kind == panesKind && a.Do != nil {
		l.About(*a.Do)
	}
}

func panesHandler(from, _ string, raw json.RawMessage) (res any, err error) {
	var a PaneAsk
	if json.Unmarshal(raw, &a) != nil {
		return nil, errors.New("bad panes request")
	}
	c := core.PaneCaller{Session: a.By, From: from}
	if a.Do != nil && a.Read == "" {
		if core.SessionOps[a.Do.Op] != "" {
			return core.SessionAct(*a.Do, c)
		}
		return core.PaneAct(*a.Do, c)
	}
	defer func() {
		e := core.ReadEntry{From: from, By: a.By, Kind: "panes " + a.Read, Session: a.Target, Result: "ok"}
		var ce *core.Error
		if errors.As(err, &ce) {
			e.Result = ce.Reason
		} else if err != nil {
			e.Result = "error"
		}
		core.RecordRead(e)
	}()
	if a.By != "" && a.Read != "result" && a.Read != "preview" {
		return nil, failErr("user_only", "another host's panes are read by the user only")
	}
	switch a.Read {
	case "preview":
		if a.Do == nil {
			break
		}
		r, key, err := core.PanePreview(*a.Do, c)
		return PanePreview{r, key}, err
	case "tree":
		if PaneTree == nil {
			break
		}
		t := PaneTree(a.Sessions)
		if b, _ := json.Marshal(t); len(b) > remoteBytes {
			return nil, failErr("too_large", "the tree of this host is larger than one answer: ask with --sessions")
		}
		return t, nil
	case "panes":
		return core.HostPanes()
	case "asks":
		return core.HostAsks(), nil
	case "hidden":
		ps, err := core.HiddenPanes("")
		return ps, err
	case "peek", "result":
		if a.Read == "result" && a.Wait > 0 && !pulling() {
			if r, err := core.PaneOutcome(a.Target, 1, c); err != nil {
				return nil, err
			} else if _, err := core.PaneEnds(r.Server, r.Pane, time.Duration(min(a.Wait, maxWait))*time.Second); err != nil {
				return nil, err
			}
		}
		r, err := core.PaneOutcome(a.Target, a.Lines, c)
		if err != nil {
			return nil, err
		}
		for b, _ := json.Marshal(r.Lines); len(b) > remoteBytes; b, _ = json.Marshal(r.Lines) {
			r.Lines, r.Cut = r.Lines[len(r.Lines)/10+1:], true
		}
		return r, nil
	}
	return nil, errors.New("unknown panes request " + a.Read)
}

// PanePreview is the answer to a preview.
type PanePreview struct {
	*core.PaneResult
	Key string `json:"plan_id"`
}

// askPanes sends a request and decodes its answer into out.
func askPanes(hostName string, a PaneAsk, op *core.OpInfo, wait time.Duration, out any) (id string, err error) {
	old := failErr("old_version", "%s runs a version before operations on panes: upgrade it (on %s, sunstack update)", hostName, hostName)
	if beforePanes(LoadView(time.Now()), hostName) {
		return "", old
	}
	var line *core.OpLine
	if op != nil {
		raw, _ := json.Marshal(a)
		name, target, _ := logged(panesKind, raw)
		l := op.Begin("asked", "", "", hostName, name, target)
		if a.Do != nil {
			l.About(*a.Do)
		}
		line = &l
		defer func() {
			if id != "" {
				core.EndOp(l, err)
			}
		}()
	}
	if id, err = requestOp(hostName, panesKind, a, 2*time.Minute, op, line); err != nil {
		return "", err
	}
	_ = FlushOnce() // the connector moves it on when one runs
	c, err := Await(id, wait)
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) && e.Reason == "refused" {
			if strings.Contains(e.Msg, "before v0.10") || strings.Contains(e.Msg, "message type") || strings.Contains(e.Msg, "unknown panes request") || strings.Contains(e.Msg, `unknown operation "`) {
				return id, old
			}
			// The other host's own refusal, with its reason code again.
			if _, text, ok := strings.Cut(e.Msg, ": "); ok {
				if reason, _, ok := strings.Cut(text, ": "); ok && reasonRe.MatchString(reason) {
					keepReason(e, reason)
				}
			}
			if slices.Contains([]string{"usage", "invalid_name", "no_folder"}, e.Reason) {
				e.Code = core.ExitUsage
			}
		}
		return id, err
	}
	if json.Unmarshal(c.Result, out) != nil {
		return id, failErr("bad_reply", "the answer from %s cannot be read", hostName)
	}
	return id, nil
}

// beforePanes says whether a host's last snapshot shows that its version
// does not know the request.
func beforePanes(v *OrgView, hostName string) bool {
	if v == nil {
		return false
	}
	self := selfID(v)
	for _, h := range v.Hosts {
		if !h.You && strings.EqualFold(h.Name, hostName) && h.Org != nil && h.Org.Permits != nil {
			return len(h.Org.Permits.Hosts[self]) > 0 && !knows(h, self, panesKind)
		}
	}
	return false
}

func selfID(v *OrgView) string {
	for _, h := range v.Hosts {
		if h.You {
			return h.ID
		}
	}
	return ""
}

// PaneDo asks another host for one operation. The caller has checked the
// grant of an agent, which basis names.
func PaneDo(hostName string, r core.PaneRequest, by, basis string) (*core.PaneResult, error) {
	var res core.PaneResult
	id, err := askPanes(hostName, PaneAsk{Do: &r, By: by}, core.NewOpInfo(basis), 45*time.Second, &res)
	if err != nil {
		return nil, err
	}
	res.OpID, res.Host = id, hostName
	if res.Undo != "" {
		res.Undo = fmt.Sprintf("sunstack tmux undo %s:%s", hostName, res.Pane)
	}
	return &res, nil
}

// UserDo is one operation of the user in the web app, here or on another
// host: on a pane, on a session, or the answer to a question. login is who
// did it.
func UserDo(hostName, login string, r core.PaneRequest) (*core.PaneResult, error) {
	by := "web:" + login
	if hostName == core.LocalHostName() {
		if core.SessionOps[r.Op] != "" {
			return core.SessionAct(r, core.PaneCaller{By: by})
		}
		return core.PaneAct(r, core.PaneCaller{By: by})
	}
	op := core.NewOpInfo("user")
	op.By = by
	var res core.PaneResult
	id, err := askPanes(hostName, PaneAsk{Do: &r}, op, 75*time.Second, &res)
	if err != nil {
		return nil, err
	}
	res.OpID, res.Host = id, hostName
	return &res, nil
}

// PaneLook asks another host what an operation would do.
func PaneLook(hostName string, r core.PaneRequest, by string) (*PanePreview, error) {
	var p PanePreview
	_, err := askPanes(hostName, PaneAsk{Do: &r, Read: "preview", By: by}, nil, askWait, &p)
	if err == nil && p.PaneResult == nil {
		err = failErr("bad_reply", "the answer from %s cannot be read", hostName)
	}
	return &p, err
}

// PaneRead asks another host for one read of its panes.
func PaneRead(hostName string, a PaneAsk, out any) error {
	_, err := askPanes(hostName, a, nil, askWait+time.Duration(a.Wait)*time.Second, out)
	return err
}
