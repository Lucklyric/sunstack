package core

import (
	"fmt"
	"testing"
	"time"
)

// What a look that misses a session proves: another host's snapshot lists
// only what runs, so a Codex session that left it is unclear, a Claude Code
// session is gone, and a look that failed changes nothing.
func TestSnapshotLooks(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	look := func(tr *Tracker, sec int, notes []string, ss ...*HostSession) string {
		o := &Org{At: at.Add(time.Duration(sec) * time.Second).Format(time.RFC3339), Notes: notes, Free: []*FreeGroup{{Sessions: ss}}}
		got := ""
		for _, c := range tr.See(LookAt(o, "laptop", tr.Sessions("laptop"))) {
			got += fmt.Sprintf("%s %s %s;", c.Tool, c.Event, c.Reason)
		}
		return got
	}
	claude := func(st string) *HostSession { return &HostSession{Tool: "claude", SessionID: "c1", Status: st} }
	codex := func(st string) *HostSession { return &HostSession{Tool: "codex", SessionID: "x1", Status: st} }
	tr := &Tracker{}
	for i, step := range []struct {
		notes []string
		ss    []*HostSession
		want  string
	}{
		{nil, []*HostSession{claude("busy"), codex("busy")}, ""},
		{nil, []*HostSession{claude("busy"), codex("busy")}, ""},
		{[]string{"Claude Code sessions not listed: exit status 1"}, []*HostSession{codex("idle")}, "codex turn_ended ;"},
		{nil, []*HostSession{claude("busy")}, "codex unclear not_listed;"},
		{nil, []*HostSession{claude("busy")}, ""},
		{nil, []*HostSession{codex("busy")}, "codex clear ;claude gone ;"},
		{nil, []*HostSession{codex("waiting"), claude("idle")}, "codex needs_user ;claude appeared ;"},
		{nil, []*HostSession{codex("waiting"), claude("idle"), {Tool: "claude", SessionID: "c2", Status: "waiting"}}, "claude needs_user ;"},
		{nil, []*HostSession{claude("idle")}, "claude gone ;codex unclear not_listed;"},
		{nil, []*HostSession{claude("idle"), codex("waiting")}, "codex needs_user ;"},
	} {
		if got := look(tr, i, step.notes, step.ss...); got != step.want {
			t.Errorf("look %d: got %q, want %q", i, got, step.want)
		}
	}
}

// The connector writes its look again with panes it read a while ago. Such
// a look does not undo what a newer read of tmux has shown.
func TestOlderPanes(t *testing.T) {
	var tr Tracker
	began := time.Now()
	at := func(n int) time.Time { return began.Add(time.Duration(n) * time.Second) }
	see := func(written, read int, where, window string) string {
		l := Look{Host: "demo", At: at(written), PanesAt: at(read), Panes: []SeenPane{{Pane: "%1", Server: "s", Where: where, Window: window}}}
		out := ""
		for _, c := range tr.SeePanes(l) {
			out += c.Event + " " + c.From + " " + c.Where
		}
		tr.See(l)
		return out
	}
	see(1, 1, "kite:0.1", "@0")
	if got := see(4, 4, "kite:1.0", "@2"); got != "pane_moved kite:0.1 kite:1.0" {
		t.Errorf("the move: %q", got)
	}
	if got := see(5, 2, "kite:0.1", "@0"); got != "" {
		t.Errorf("written later, read before the move: %q", got)
	}
	if got := see(6, 6, "kite:1.0", "@2"); got != "" {
		t.Errorf("the same place again: %q", got)
	}
	if got := see(7, 7, "kite:0.1", "@0"); got != "pane_moved kite:1.0 kite:0.1" {
		t.Errorf("the move back: %q", got)
	}
}
