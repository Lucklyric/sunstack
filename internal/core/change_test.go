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
