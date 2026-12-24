package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// eventsCommand is sunstack events: one line per state change of a session
// on this host and the org's others, until it is stopped.
func eventsCommand(rest []string, stdout, stderr io.Writer) error {
	a, err := parse(rest, "host", "json")
	if err == nil {
		err = a.atMost(0, "events")
	}
	if err != nil {
		return err
	}
	w := &hub.Watcher{History: true}
	if h := a.flags["host"]; a.has("host") && h != "all" {
		if err := knownHost(h); err != nil {
			return err
		}
		w.Hosts = []string{h}
	}
	enc := json.NewEncoder(stdout)
	for first := true; ; first = false {
		changes, panes, hosts := w.Poll()
		for _, c := range hosts {
			if a.has("json") {
				err = enc.Encode(c)
			} else {
				_, err = fmt.Fprintln(stdout, core.VisibleControls(hostLine(c)))
			}
			if err != nil {
				return nil // nobody reads any more
			}
		}
		for _, c := range changes {
			if c.Headless() {
				continue // claude -p: a plugin's helper, or a script's
			}
			if a.has("json") {
				err = enc.Encode(c)
			} else {
				_, err = fmt.Fprintln(stdout, core.VisibleControls(changeLine(c)))
			}
			if err != nil {
				return nil
			}
		}
		for _, c := range panes {
			if a.has("json") {
				err = enc.Encode(c)
			} else {
				_, err = fmt.Fprintln(stdout, core.VisibleControls(paneLine(c)))
			}
			if err != nil {
				return nil
			}
		}
		if first {
			fmt.Fprintln(stderr, "sunstack: watching for changes; the states now are in sunstack sessions (Ctrl-C stops)")
		}
		w.Rest(hub.WatchEvery)
	}
}

func knownHost(name string) error {
	if name == core.LocalHostName() {
		return nil
	}
	_, _, ok := hub.HostID(name)
	if !ok { // it may have joined after the last roster this host has
		_, _ = hub.PullOnce()
		_, _, ok = hub.HostID(name)
	}
	if !ok {
		return &core.Error{Code: core.ExitFail, Reason: "no_host", Msg: fmt.Sprintf("no host %s in this host's org (sunstack org lists the hosts)", name)}
	}
	return nil
}

// eventWords are the events as the text output words them.
var eventWords = map[string]string{
	"appeared": "appeared", "turn_started": "turn started", "turn_ended": "turn ended", "needs_user": "needs you", "answered": "answered, goes on",
	"at_prompt": "back at its prompt", "gone": "gone", "unclear": "state unclear", "clear": "state clear again",
	"pane_opened": "pane opened", "pane_closed": "pane closed", "pane_moved": "pane moved",
	"host_lost": "host cannot be seen", "host_back": "host can be seen again",
}

func stateWords(state, reason string) string {
	if reason != "" {
		return state + ", " + reason
	}
	return state
}

func seenName(s core.SeenSession) string {
	if s.Label != "" {
		return s.Label + " " + s.ID
	}
	return s.ID
}

func changeLine(c core.Change) string {
	return fmt.Sprintf("%s  %s  %s  %s (%s)  %s  %s", c.At, c.Host, c.Tool, eventWords[c.Event], stateWords(c.State, c.Reason), seenName(c.SeenSession), c.Folder)
}

func paneLine(c core.PaneChange) string {
	what := c.Command
	if c.Session != "" {
		what = c.Tool + " " + c.Session
	}
	from := ""
	if c.From != "" {
		from = " (from " + c.From + ")"
	}
	return fmt.Sprintf("%s  %s  tmux  %s  %s %s%s  %s  %s", c.At, c.Host, eventWords[c.Event], c.Pane, c.Where, from, what, c.Folder)
}

func hostLine(c *core.HostChange) string {
	line := fmt.Sprintf("%s  %s  %s", c.At, c.Host, eventWords[c.Event])
	if c.Reason != "" {
		line += " (" + c.Reason + ")"
	}
	return line
}

// waitStates are the states --for takes: unknown is never waited for.
var waitStates = []string{"pending", "active", "idle", "not_running"}

// waitedFor is one session of the wait's answer.
type waitedFor struct {
	Target string `json:"target"` // as the caller named it
	Host   string `json:"host"`
	core.SeenSession
	At      string `json:"at"`              // the look the state is from
	Reached bool   `json:"reached"`         // it is in one of the states
	Changed bool   `json:"changed"`         // it changed state during the wait
	Event   string `json:"event,omitempty"` // its last change during the wait
}

// waitAnswer is sunstack wait --for --json.
type waitAnswer struct {
	Schema   int          `json:"schema"`
	Result   string       `json:"result"` // reached, or why the wait ended without it
	Reason   string       `json:"reason,omitempty"`
	For      []string     `json:"for"`
	Any      bool         `json:"any"`
	Waited   int          `json:"waited_seconds"`
	Sessions []*waitedFor `json:"sessions"`
}

// waitForCommand is sunstack wait <session>... --for: it returns once all
// the sessions (or with --any one of them) are in one of the states. A
// session that stops, or whose state or host cannot be seen, ends the wait
// with that as its result.
func waitForCommand(a *args, stdout io.Writer) (err error) {
	asJSON := a.has("json")
	defer func() {
		if e, ok := err.(*core.Error); ok && e.Stdout == "" {
			refusal(stdout, err, asJSON)
		}
	}()
	usage := func(format string, v ...any) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf(format, v...)}
	}
	if len(a.pos) < 1 {
		return missing("the sessions (an ID, an agent session's name, a label, a pane, or <host>:<session>)")
	}
	if a.has("any") && a.has("all") {
		return usage("--any and --all do not go together")
	}
	ans := &waitAnswer{Schema: 1, For: strings.Split(a.flags["for"], ","), Any: a.has("any")}
	for _, s := range ans.For {
		if !slices.Contains(waitStates, s) {
			return usage("--for takes one or more of %s, separated by commas; not %q (pending: it waits on the user; idle: at its prompt)", strings.Join(waitStates, ", "), s)
		}
	}
	limit := 300 * time.Second
	if v, ok := a.flags["timeout"]; ok {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || n > 86400 {
			return usage("--timeout with --for is 1 to 86400 seconds")
		}
		limit = time.Duration(n) * time.Second
	}
	root := ""
	if p, _ := core.FindProject(a.flags["root"]); p != nil {
		root = p.Root
	}
	me := core.LocalHostName()
	refs := make([]string, len(a.pos))
	w := &hub.Watcher{Hosts: []string{}}
	for i, target := range a.pos {
		t := &waitedFor{Target: target, Host: me}
		refs[i] = target
		if h, ref, ok := hub.SplitAddress(target); ok {
			if err := knownHost(h); err != nil {
				return err
			}
			t.Host, refs[i] = h, ref
		}
		if !slices.Contains(w.Hosts, t.Host) {
			w.Hosts = append(w.Hosts, t.Host)
		}
		ans.Sessions = append(ans.Sessions, t)
	}
	began := time.Now()
	w.Poll()
	for i, t := range ans.Sessions {
		s, err := findWaited(root, w, t.Host, refs[i])
		if err != nil {
			return err
		}
		t.SeenSession, t.At = s, began.UTC().Format("2006-01-02T15:04:05Z")
	}
	take := func(changes []core.Change) {
		for _, c := range changes {
			for _, t := range ans.Sessions {
				if t.Host == c.Host && t.ID == c.ID {
					t.SeenSession, t.Changed, t.Event, t.At = c.SeenSession, true, c.Event, c.At
				}
			}
		}
	}
	// settle judges, and ends the wait only on a look of its own: the state
	// that the connector keeps can be from before the wait.
	settle := func() {
		if ans.judge(w); ans.Result == "" || ans.Result == "host_lost" || !slices.Contains(w.Hosts, me) {
			return
		}
		changes, ok := w.Confirm()
		take(changes)
		if ans.judge(w); !ok && ans.Result != "host_lost" {
			ans.Result, ans.Reason = "", ""
		}
	}
	settle()
	core.TraceWait()
	for ans.Result == "" {
		if time.Since(began) >= limit {
			ans.Result = "timeout"
			break
		}
		w.Rest(min(hub.WatchEvery, limit-time.Since(began)))
		changes, _, _ := w.Poll()
		take(changes)
		settle()
	}
	ans.Waited = int(time.Since(began).Seconds())
	return ans.end(asJSON, stdout)
}

// judge sets the result once there is one.
func (ans *waitAnswer) judge(w *hub.Watcher) {
	ans.Result, ans.Reason = "", ""
	n := 0
	why, reason := "", ""
	for _, t := range ans.Sessions {
		_, at, ok, lost := w.Seen(t.Host, t.ID)
		if ok {
			t.At = at.UTC().Format("2006-01-02T15:04:05Z")
		}
		t.Reached = slices.Contains(ans.For, t.State)
		switch {
		case lost != "":
			t.Reached = false // its state is the last known one
			why, reason = "host_lost", lost
		case t.Reached:
			n++
		case t.State == "not_running":
			why, reason = "not_running", ""
		case t.State == "unknown":
			why, reason = "unknown", t.SeenSession.Reason
		}
	}
	switch {
	case n == len(ans.Sessions), ans.Any && n > 0:
		ans.Result = "reached"
	case why != "":
		ans.Result, ans.Reason = why, reason
	}
}

func (ans *waitAnswer) end(asJSON bool, stdout io.Writer) error {
	var b strings.Builder
	if asJSON {
		if err := json.NewEncoder(&b).Encode(ans); err != nil {
			return err
		}
	} else {
		for _, t := range ans.Sessions {
			line := fmt.Sprintf("%s: %s", t.Target, stateWords(t.State, t.SeenSession.Reason))
			if t.Event != "" {
				line += " (" + eventWords[t.Event] + ")"
			}
			if t.Host != core.LocalHostName() || ans.Result == "host_lost" {
				line += ", as of " + t.At
			}
			fmt.Fprintln(&b, core.VisibleControls(line))
		}
	}
	if ans.Result == "reached" {
		_, err := io.WriteString(stdout, b.String())
		return err
	}
	e := &core.Error{Code: core.ExitWait, Reason: ans.Result, Stdout: b.String()}
	switch ans.Result {
	case "timeout":
		e.Msg = fmt.Sprintf("not in %s after %d s; run it again to wait on", strings.Join(ans.For, " or "), ans.Waited)
	case "not_running":
		e.Msg = "a session runs no more, so the wait ended; wait for the others without it, or with --for not_running"
	case "unknown":
		e.Msg = "the state of a session cannot be told (" + ans.Reason + "), so the wait ended: sunstack session <id> shows what is known"
	default:
		e.Msg = "the sessions of a host cannot be seen (" + ans.Reason + "), so the wait ended; the states are the last known ones: sunstack org shows the host"
	}
	return e
}

// findWaited finds the one session ref names on host, from the look the
// watcher has. root is the caller's team, whose sessions come first.
func findWaited(root string, w *hub.Watcher, host, ref string) (core.SeenSession, error) {
	seen := w.Sessions(host)
	none := core.SeenSession{}
	if host == core.LocalHostName() {
		if strings.HasPrefix(ref, "%") {
			socket := tmuxSocket()
			if socket == "" {
				socket, _ = core.DefaultSocket()
			}
			if s, ok := core.PaneSession(seen, ref, socket); ok {
				return s, nil
			}
			return none, &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: fmt.Sprintf("no session with an ID runs in pane %s (a Codex session has one from its first prompt on)", ref)}
		}
		if found := core.FindSeen(seen, ref, root); len(found) == 1 {
			return found[0], nil
		} else if len(found) == 0 {
			// It may be a session that does not run.
			d, err := core.SessionRead(ref, false, false)
			if err != nil {
				return none, err
			}
			return core.SeenSession{ID: d.ID, Tool: d.Tool, Folder: d.Folder, State: d.State, Reason: d.Reason}, nil
		}
	}
	found := core.FindSeen(seen, ref, root)
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if _, _, _, lost := w.Seen(host, ref); lost != "" {
			return none, &core.Error{Code: core.ExitFail, Reason: "host_lost", Msg: fmt.Sprintf("the sessions of %s cannot be seen (%s): sunstack org shows the host", host, lost)}
		}
		return none, &core.Error{Code: core.ExitFail, Reason: "not_found", Msg: fmt.Sprintf("no session %s runs on %s, by its last snapshot (sunstack sessions --host %s lists them)", ref, host, host)}
	}
	e := &core.Error{Code: core.ExitFail, Reason: "ambiguous", Msg: fmt.Sprintf("%d sessions fit %s; use a full session ID", len(found), ref)}
	for _, s := range found {
		e.Candidates = append(e.Candidates, s.Row())
	}
	return none, e
}
