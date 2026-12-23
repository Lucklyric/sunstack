package hub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// The session list and one session's details for a session on another host
// (sunstack sessions --host, sunstack session <host>:<id>). The ask travels
// as a peek request with an op, sealed and signed like any control request,
// under the same permission as a pane peek. A host that does not know the op
// answers as it answers a malformed peek, and the caller falls back to its
// last snapshot. Every call is written to the read log (core.RecordRead).

// sessionAsk is the op's own arguments.
type sessionAsk struct {
	Filter *core.SessionFilter `json:"filter,omitempty"` // op sessions
	Ref    string              `json:"ref,omitempty"`    // op session, chat, transcript
	Turns  int                 `json:"turns,omitempty"`
	Count  bool                `json:"count,omitempty"` // op session: count the prompts
	From   int                 `json:"from,omitempty"`
	To     int                 `json:"to,omitempty"`
	By     string              `json:"by,omitempty"`   // the asking session, for the read log
	Since  time.Time           `json:"since,omitzero"` // op review
}

// askedBy names the agent session this command runs in; "" for the user.
func askedBy() string {
	c := core.Caller()
	switch {
	case !c.Agent:
		return ""
	case c.Tool == "" || c.Session == "":
		return strings.TrimSpace(c.Tool + " " + c.By())
	}
	return c.Tool + " session " + c.Session
}

// askWait is how long one host is waited for.
const askWait = 15 * time.Second

// The most a reply carries, so it stays one frame.
const (
	remoteRows  = 300
	remoteBytes = 150 << 10
)

// sessionsHandler answers a peek request that carries an op, from the host
// called from.
func sessionsHandler(from string, a peekArgs) (res any, err error) {
	var ask sessionAsk
	if json.Unmarshal(a.Ask, &ask) != nil {
		return nil, errors.New("bad session request")
	}
	entry := core.ReadEntry{From: from, By: ask.By, Kind: a.Op, Session: ask.Ref}
	defer func() {
		entry.Result = "ok"
		if err != nil {
			entry.Result = "error"
			var e *core.Error
			if errors.As(err, &e) {
				entry.Result = e.Reason
			}
		}
		core.RecordRead(entry)
	}()
	switch a.Op {
	case "sessions":
		f := core.SessionFilter{}
		if ask.Filter != nil {
			f = *ask.Filter
		}
		f.Host = ""
		f.Cached = true // a read: this host's last look serves it, and the answer says so
		if f.Limit <= 0 || f.Limit > remoteRows {
			f.Limit = remoteRows
		}
		return core.ListSessions(f)
	case "session":
		d, err := core.SessionRead(ask.Ref, ask.Count, false)
		if err != nil {
			return nil, err
		}
		entry.Session = d.ID
		return d, nil
	case "chat", "transcript":
		var t *core.SessionTurns
		var err error
		if a.Op == "chat" {
			t, err = core.SessionRecent(ask.Ref, ask.Turns)
		} else {
			t, err = core.SessionRange(ask.Ref, ask.From, ask.To)
		}
		if err != nil {
			return nil, err
		}
		entry.Session = t.SessionID
		// The oldest entries go first when the texts pass one frame.
		size := 0
		for i := len(t.Turns) - 1; i >= 0; i-- {
			if size += len(t.Turns[i].Text); size > remoteBytes {
				t.Turns = t.Turns[i+1:]
				if t.From > 0 {
					t.From += i + 1
				}
				break
			}
		}
		return t, nil
	}
	if a.Op == "review" {
		return reviewFor(from, ask.Since), nil
	}
	return nil, errors.New("unknown session request " + a.Op)
}

// askHost sends one op to hostName and decodes its answer into out.
func askHost(hostName, op string, ask sessionAsk, out any) error {
	ask.By = askedBy()
	raw, _ := json.Marshal(ask)
	id, err := Request(hostName, "peek", peekArgs{Op: op, Ask: raw}, time.Minute)
	if err != nil {
		return err
	}
	_ = FlushOnce() // the connector moves it on when one runs
	c, err := Await(id, askWait)
	if err != nil {
		// The other host's own refusal keeps its reason code.
		var e *core.Error
		if errors.As(err, &e) && e.Reason == "refused" {
			if AskReason(err) == "old_version" {
				e.Reason = "old_version"
				e.Msg = hostName + " runs a version before session requests: it lists and reads no sessions for other hosts until it is updated"
			}
			if _, text, ok := strings.Cut(e.Msg, ": "); ok {
				if reason, _, ok := strings.Cut(text, ": "); ok && slices.Contains([]string{"not_found", "ambiguous", "no_record", "usage", "archived"}, reason) {
					e.Reason = reason
				}
			}
		}
		return err
	}
	if json.Unmarshal(c.Result, out) != nil {
		return failErr("bad_reply", "the answer from %s cannot be read", hostName)
	}
	return nil
}

// AskReason is the reason code of a failed ask, for a row that then comes
// from the host's snapshot.
func AskReason(err error) string {
	var e *core.Error
	if !errors.As(err, &e) {
		return "no_answer"
	}
	switch {
	case strings.Contains(e.Msg, "a peek is 1 to 50 lines"), strings.Contains(e.Msg, "bad peek request"),
		strings.Contains(e.Msg, "unknown session request"):
		return "old_version" // a host that does not know the op
	case e.Reason == "timeout":
		return "no_answer"
	}
	return e.Reason
}

// Sessions asks another host for its session list, with the same filters
// as the local list.
func Sessions(hostName string, f core.SessionFilter) (*core.SessionList, error) {
	var l core.SessionList
	f.Host = ""
	if err := askHost(hostName, "sessions", sessionAsk{Filter: &f}, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

// Session asks another host for one session's facts.
func Session(hostName, ref string, countPrompts bool) (*core.SessionDetail, error) {
	var d core.SessionDetail
	if err := askHost(hostName, "session", sessionAsk{Ref: ref, Count: countPrompts}, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// SessionTurns asks another host for a session's recent chat (op chat) or
// a range of its transcript (op transcript).
func SessionTurns(hostName, op, ref string, turns, from, to int) (*core.SessionTurns, error) {
	var t core.SessionTurns
	if err := askHost(hostName, op, sessionAsk{Ref: ref, Turns: turns, From: from, To: to}, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// OtherHosts names the other hosts of this host's org, from the local files.
func OtherHosts() []string {
	v := LoadView(time.Now())
	if v == nil {
		return nil
	}
	var out []string
	for _, h := range v.Hosts {
		if !h.You {
			out = append(out, h.Name)
		}
	}
	return out
}

// SnapshotSessions is the fallback for a host that did not answer: the rows
// of its last snapshot, with reason on each and the snapshot's age.
func SnapshotSessions(hostName string, f core.SessionFilter, reason string) ([]*core.Session, int, core.HostSource) {
	src := core.HostSource{Host: hostName, Source: "none", Reason: reason}
	v := LoadView(time.Now())
	if v == nil {
		return nil, 0, src
	}
	for _, h := range v.Hosts {
		if h.Name != hostName || h.Org == nil {
			continue
		}
		// The data is as old as the host's last contact with the hub: an
		// unchanged snapshot is not sent again.
		age := h.ContactAge
		if age <= 0 || age > h.SnapAge {
			age = h.SnapAge
		}
		asOf := stamp(time.Now().Add(-age))
		rows, total, notRunning, why := core.SnapshotRows(h.Org, hostName, f, reason, asOf)
		src.Source, src.AsOf, src.AgeSeconds, src.NotRunning, src.CountsReason = "snapshot", asOf, int64(age/time.Second), notRunning, why
		return rows, total, src
	}
	return nil, 0, src
}
