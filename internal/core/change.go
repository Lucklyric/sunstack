package core

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Session changes: the one place that decides "this session changed state".
// A look is what one host's sessions were at one time. The tracker compares
// each look with the one before it and returns the changes. It reads, prints
// and waits for nothing, so every reader of changes (sunstack events,
// sunstack wait --for) decides by the same rule.
//
// A change carries no text of a conversation. That includes the name the CLI
// reports: Claude Code writes one from the conversation by itself, and
// nothing tells it from a name the user gave. Label is only a name Sunstack
// gave.

// SeenSession is one session in a look.
type SeenSession struct {
	ID     string `json:"session"`
	Tool   string `json:"tool"`
	Folder string `json:"folder,omitempty"`
	Label  string `json:"label,omitempty"` // <id>_<task> of an agent session, or its sunstack name
	State  string `json:"state"`           // see SessionStates
	Reason string `json:"reason,omitempty"`

	row *Session // what the next look at this host starts from
}

// Look is one host's sessions at one time: the ones that run, and what the
// look proves about the ones the tracker saw running before.
type Look struct {
	Host     string
	Began    time.Time // on that host's clock
	At       time.Time // when it was complete
	Sessions []SeenSession
	Panes    []SeenPane // nil: not known
	PanesAt  time.Time  // when tmux was asked for them; zero when that is not known
}

// Change is one line of sunstack events.
type Change struct {
	Schema int    `json:"schema"`
	Event  string `json:"event"` // see ChangeKinds
	Host   string `json:"host"`
	SeenSession
	From string `json:"from,omitempty"` // the state before
	// The change came after After and at or before At: the times of the two
	// looks on either side of it, on the host the session is on.
	After string `json:"after,omitempty"`
	At    string `json:"at"`
}

// PaneChange is a tmux pane that opened, closed or moved, with or without a
// session in it.
type PaneChange struct {
	Schema int    `json:"schema"`
	Event  string `json:"event"` // see PaneKinds
	Host   string `json:"host"`
	SeenPane
	From  string `json:"from,omitempty"` // where it was
	After string `json:"after,omitempty"`
	At    string `json:"at"`
}

// PaneKinds are the events of panes, each with its one rule.
var PaneKinds = [][2]string{
	{"pane_opened", "a tmux pane that was not there at the look before"},
	{"pane_closed", "a tmux pane that is no more"},
	{"pane_moved", "it is in another window, or its window, its tmux session or its place there has another number or name; not when it only moved up for one that opened or closed"},
}

// HostChange is a host whose sessions cannot be seen now, or can be again.
type HostChange struct {
	Schema int    `json:"schema"`
	Event  string `json:"event"` // host_lost or host_back
	Host   string `json:"host"`
	Reason string `json:"reason,omitempty"`
	At     string `json:"at"` // on this host's clock
}

// ChangeKinds are the events, each with its one rule.
var ChangeKinds = [][2]string{
	{"appeared", "a session runs that did not run at the look before, and is active or idle"},
	{"turn_started", "idle to active"},
	{"turn_ended", "active to idle: the turn is over, which does not say that its work succeeded"},
	{"needs_user", "to pending, also for a session not seen before: it waits at an approval prompt, a menu or a question"},
	{"answered", "pending to active: it goes on after the prompt"},
	{"at_prompt", "pending to idle: it is back at its prompt, with no turn seen to end"},
	{"gone", "it runs no more"},
	{"unclear", "its state cannot be told now, and reason says why"},
	{"clear", "its state can be told again, and is active or idle"},
}

func changeKind(from, to string) string {
	switch {
	case to == "not_running":
		return "gone"
	case to == "unknown":
		return "unclear"
	case to == "pending":
		return "needs_user"
	case from == "unknown":
		return "clear"
	case from == "active" && to == "idle":
		return "turn_ended"
	case from == "idle" && to == "active":
		return "turn_started"
	case from == "pending" && to == "active":
		return "answered"
	}
	return "at_prompt"
}

type trackedHost struct {
	at, began time.Time
	sessions  map[string]SeenSession
	panes     map[string]SeenPane // nil: not known yet
	panesAt   time.Time
	lost      string
}

// Tracker holds the last look at each host.
type Tracker struct{ hosts map[string]*trackedHost }

func (t *Tracker) host(name string) *trackedHost {
	if t.hosts == nil {
		t.hosts = map[string]*trackedHost{}
	}
	if t.hosts[name] == nil {
		t.hosts[name] = &trackedHost{}
	}
	return t.hosts[name]
}

// See takes a look and returns what changed since the look before it at the
// same host. The first look at a host is what later ones compare with, and
// returns nothing. A look older than the last is ignored.
func (t *Tracker) See(l Look) []Change {
	h := t.host(l.Host)
	if l.At.Before(h.at) {
		return nil
	}
	first := h.sessions == nil
	next := map[string]SeenSession{}
	var out []Change
	for _, s := range l.Sessions {
		before, known := h.sessions[s.ID]
		if s.State == "unknown" && s.Reason == "scan_failed" {
			// The look failed, not the session: its last state stands.
			if known {
				next[s.ID] = before
			}
			continue
		}
		if !known && !first && s.State == "unknown" {
			continue // it appears once its state can be told
		}
		if s.State != "not_running" {
			next[s.ID] = s
		}
		c := Change{Schema: 1, Host: l.Host, SeenSession: s, From: before.State, After: liveStamp(h.began), At: liveStamp(l.At)}
		switch {
		case first, !known && (s.State == "not_running" || s.State == "unknown"), known && before.State == s.State:
			continue
		case !known && s.State != "pending":
			c.Event = "appeared"
		default:
			c.Event = changeKind(before.State, s.State)
		}
		out = append(out, c)
	}
	h.at, h.began, h.sessions = l.At, l.Began, next
	return out
}

// SeePanes compares the panes of a look with those of the look before. It
// comes before See, which takes the look's time.
func (t *Tracker) SeePanes(l Look) []PaneChange {
	h := t.host(l.Host)
	// The connector writes a look again with the panes it has. One that this
	// process read itself meanwhile is newer.
	if l.Panes == nil || l.At.Before(h.at) || !l.PanesAt.IsZero() && l.PanesAt.Before(h.panesAt) {
		return nil
	}
	h.panesAt = l.PanesAt
	next, windows, windowsBefore := map[string]SeenPane{}, map[string]int{}, map[string]int{}
	key := func(p SeenPane) string { return p.Server + p.Pane }
	var out []PaneChange
	add := func(event string, p SeenPane, from string) {
		out = append(out, PaneChange{Schema: 1, Event: event, Host: l.Host, SeenPane: p, From: from, After: liveStamp(h.at), At: liveStamp(l.At)})
	}
	for _, p := range h.panes {
		windowsBefore[p.Server+p.Window]++
	}
	for _, p := range l.Panes {
		next[key(p)] = p
		windows[p.Server+p.Window]++
	}
	for _, p := range l.Panes {
		was, known := h.panes[key(p)]
		window := func(where string) string { return where[:max(0, strings.LastIndex(where, "."))] }
		switch w := p.Server + p.Window; {
		case h.panes == nil:
		case !known:
			add("pane_opened", p, "")
		case was.Where == p.Where: // also in another window, when that took the same place
		case was.Window != p.Window || window(was.Where) != window(p.Where) || was.Where != p.Where && windows[w] == windowsBefore[w]:
			add("pane_moved", p, was.Where)
		}
	}
	for k, p := range h.panes {
		if _, still := next[k]; !still {
			add("pane_closed", p, "")
		}
	}
	slices.SortStableFunc(out, func(a, b PaneChange) int { return strings.Compare(a.Event+a.Pane, b.Event+b.Pane) })
	h.panes = next
	return out
}

// Lost records whether a host's sessions can be seen now: reason says why
// not, and "" says they can. It returns the change, if it is one.
func (t *Tracker) Lost(host, reason string, now time.Time) *HostChange {
	h := t.host(host)
	if (h.lost == "") == (reason == "") {
		h.lost = reason
		return nil
	}
	h.lost = reason
	c := &HostChange{Schema: 1, Event: "host_lost", Host: host, Reason: reason, At: liveStamp(now)}
	if reason == "" {
		c.Event = "host_back"
	}
	return c
}

// Seen is a session as the last look at its host had it, with that look's
// time, and why the host cannot be seen now, if it cannot.
func (t *Tracker) Seen(host, id string) (s SeenSession, at time.Time, ok bool, lost string) {
	h := t.host(host)
	s, ok = h.sessions[id]
	return s, h.at, ok, h.lost
}

// Sessions are the sessions of the last look at a host.
func (t *Tracker) Sessions(host string) []SeenSession {
	var out []SeenSession
	for _, s := range t.host(host).sessions {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b SeenSession) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Seeing are the sessions of every host that can be seen now, by host.
func (t *Tracker) Seeing() map[string][]SeenSession {
	out := map[string][]SeenSession{}
	for name, h := range t.hosts {
		if h.lost == "" {
			out[name] = t.Sessions(name)
		}
	}
	return out
}

// Place is the tmux pane a session of this host runs in, and its server.
func (s SeenSession) Place() (pane, socket string) {
	if s.row == nil || s.row.live == nil {
		return "", ""
	}
	return s.row.live.Pane, s.row.live.socket
}

// LookHere is a look at this host for a tracker that saw the sessions in
// before. It uses the connector's look when that may serve a read and began
// after last, and looks at the processes itself only when own is set. With
// history every look of the connector counts, also one that began before
// Sunstack last typed into, opened or closed a pane: else a session or a
// state that only that look saw is never reported. ok is
// false when it did neither. failed names the tools whose sessions could not
// be listed.
func LookHere(before []SeenSession, last time.Time, own, history bool) (l Look, failed []string, ok bool) {
	lookMu.Lock()
	defer lookMu.Unlock()
	if !own && !lookSeen().After(last) {
		return Look{}, nil, false // a follower asks every second
	}
	kept := keptLook(func(l *liveLook, changed time.Time) bool {
		// What tmux told of is in it at once, and the state of a session
		// that was typed into once its CLI had the time to start.
		return history || l.At.After(changed) || l.Followed && l.Seen.After(changed.Add(settleFor))
	})
	var live []*HostSession
	var notes []string
	if kept != nil && kept.Seen.After(last) {
		live, notes = kept.hostSessions(), kept.Notes
		l.Began, l.At, l.Panes, l.PanesAt = kept.At, kept.Seen, kept.Panes, kept.PanesAt
	} else {
		if !own {
			return Look{}, nil, false
		}
		lookMu.Unlock() // a scan takes seconds
		scanMu.Lock()
		l.Began = time.Now()
		live, notes, _ = scanWithIssues(foundDirs(), nil)
		l.PanesAt = time.Now()
		l.Panes = seenPanes(slices.Collect(maps.Values(tmuxPanes())), live)
		scanMu.Unlock()
		lookMu.Lock()
		publishScan()
		l.At = time.Now()
	}
	classify(live, discoverTeams(live, false))
	// joinRecords says what the look proves about each session that ran.
	var rows []*Session
	for _, s := range before {
		if s.row != nil {
			r := *s.row
			r.live = nil
			rows = append(rows, &r)
		}
	}
	l.Host = localHostName()
	for _, r := range joinRecords(rows, live, notes, nil) {
		if h := r.live; h != nil && h.Transcript != "" {
			r.path = h.Transcript
		}
		s := SeenSession{ID: r.ID, Tool: r.Tool, Folder: r.Folder, State: r.State, Reason: r.Reason, row: r}
		if r.live != nil {
			s.Label = r.live.Label
		}
		if s.Label == "" {
			s.Label = readRan(r.ID).Name
		}
		s.Label = agentLabel(s.Label)
		l.Sessions = append(l.Sessions, s)
	}
	for _, name := range readCLIs() {
		if scanFailed(notes, name) {
			failed = append(failed, name)
		}
	}
	return l, failed, true
}

// agentLabel is an agent session's label without the host.
func agentLabel(label string) string {
	name, _, _ := strings.Cut(label, "@")
	return name
}

// LookAt is the look another host's snapshot holds, for a tracker that saw
// the sessions in before. The snapshot lists only what runs. A Claude Code
// session that left it runs no more. A Codex session that left it may still
// run with no proven window, and the snapshot does not say.
func LookAt(o *Org, host string, before []SeenSession) Look {
	at, _ := time.Parse("2006-01-02T15:04:05Z", o.At)
	l := Look{Host: host, Began: at, At: at, Panes: o.Panes}
	rows, _, _, _ := SnapshotRows(o, host, SessionFilter{}, "", "")
	here := map[string]bool{}
	for _, r := range rows {
		here[r.ID] = true
		l.Sessions = append(l.Sessions, SeenSession{ID: r.ID, Tool: r.Tool, Folder: r.Folder, Label: agentLabel(r.label), State: r.State, Reason: r.Reason, row: r})
	}
	for _, s := range before {
		if here[s.ID] {
			continue
		}
		s.State, s.Reason = "not_running", ""
		switch {
		case cliOf(s.Tool).held != nil:
			s.State, s.Reason = "unknown", "not_listed"
		case scanMissed(o.Notes, s.Tool):
			s.State, s.Reason = "unknown", "scan_failed"
		}
		l.Sessions = append(l.Sessions, s)
	}
	return l
}

// FindSeen finds the session ref names among a look's sessions: its ID, the
// start of one (8 characters or more), its agent label or agent ID (also with
// its team, <team>/<label>), or its name. It returns every session that fits,
// and only those of the team at root when some of them are.
func FindSeen(seen []SeenSession, ref, root string) []SeenSession {
	var out, own []SeenSession
	team, label, inTeam := strings.Cut(ref, "/")
	if !inTeam {
		label = ref
	}
	for _, s := range seen {
		if s.ID == ref {
			return []SeenSession{s}
		}
		name, its, at := "", "", ""
		if r := s.row; r != nil {
			name, its = r.Name, r.Team
			if r.live != nil {
				its, at = r.live.TeamName, r.live.TeamRoot
			}
		}
		labeled := s.Label != "" && (label == s.Label || strings.Contains(label, ".") && strings.HasPrefix(s.Label, label+"_")) && (!inTeam || team == its)
		if len(ref) >= 8 && strings.HasPrefix(s.ID, ref) || name != "" && ref == name || labeled {
			out = append(out, s)
			if root != "" && at == root {
				own = append(own, s)
			}
		}
	}
	if len(own) > 0 {
		return own
	}
	return out
}

// PaneSession is the session of a look that runs in a tmux pane.
func PaneSession(seen []SeenSession, pane, socket string) (SeenSession, bool) {
	for _, s := range seen {
		if s.row != nil && s.row.live != nil && s.row.live.Pane == pane && sameSocket(s.row.live.socket, socket) {
			return s, true
		}
	}
	return SeenSession{}, false
}

// Headless says that it is a run of claude -p, which has no user at it.
func (s SeenSession) Headless() bool { return s.row != nil && s.row.headless }

// Row is the session as a row of the list, for a refusal's candidates.
func (s SeenSession) Row() *Session { return s.row }
