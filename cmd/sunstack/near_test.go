//go:build !windows

package main

import (
	"strings"
	"testing"
)

// spawn --near opens the new pane by splitting the named session's own
// pane, for a free session and for an agent session.
func TestSpawnNearSession(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	at := func(pane, format string) string {
		return s.tmux(t, "display-message", "-p", "-t", pane, "#{"+format+"}")
	}
	r := sh(t, p, s.env, "spawn", "--free", "--tool", "codex", "--name", "billing", "--place", "window")
	expect(t, r, 0, "the session to open beside")
	billing := field(paneRe, r.out)
	win := at(billing, "window_id")
	if win == at(s.pane, "window_id") {
		t.Fatal("the named session shares the caller's window")
	}
	r = sh(t, p, s.env, "spawn", "--free", "--tool", "claude", "--name", "kite", "--near", "billing")
	expect(t, r, 0, "a free session near billing")
	requireContains(t, r.out, "a pane beside the named session")
	kite := field(paneRe, r.out)
	// Two panes side by side in billing's window: the new one starts where billing ends.
	if at(kite, "window_id") != win || at(win, "window_panes") != "2" || at(kite, "pane_top") != at(billing, "pane_top") ||
		at(kite, "pane_left") == at(billing, "pane_left") {
		t.Fatalf("kite is not beside billing: %s", s.tmux(t, "list-panes", "-a", "-F", "#{window_id} #{pane_id} #{pane_left},#{pane_top}"))
	}
	r = sh(t, p, s.env, "spawn", "reviewer", "--task", "demo", "--tool", "claude", "--near", "billing")
	expect(t, r, 0, "an agent session near billing")
	requireContains(t, r.out, "a pane beside the named session")
	agent := field(paneRe, r.out)
	// billing's pane is split again, now top and bottom.
	if at(agent, "window_id") != win || at(agent, "pane_left") != at(billing, "pane_left") || at(agent, "pane_top") == at(billing, "pane_top") {
		t.Fatalf("the agent session is not below billing: %s", s.tmux(t, "list-panes", "-a", "-F", "#{window_id} #{pane_id} #{pane_left},#{pane_top}"))
	}
	if at(s.pane, "window_panes") != "1" {
		t.Error("a pane opened beside the caller")
	}
}

// spawn --near refuses, with a reason code and no new pane, when the named
// session cannot take a pane beside it.
func TestSpawnNearRefusals(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	expect(t, sh(t, p, s.env, "spawn", "--free", "--tool", "codex", "--name", "billing", "--place", "window"), 0, "the named session")
	panes := func() int { return len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))) }
	before := panes()
	refuse := func(reason string, env []string, args ...string) {
		t.Helper()
		r := sh(t, p, env, append([]string{"spawn"}, args...)...)
		if r.code == 0 || !strings.Contains(r.stderr, reason+":") {
			t.Fatalf("%v: exit %d, want %s: %s", args, r.code, reason, r.stderr)
		}
		if panes() != before {
			t.Fatalf("%v: a pane opened", args)
		}
	}
	refuse("not_found", s.env, "--free", "--tool", "claude", "--near", "nosuch")
	refuse("usage", s.env, "--free", "--tool", "claude", "--near", "billing", "--place", "window")
	refuse("usage", s.env, "--free", "--tool", "claude", "--near", s.pane)
	refuse("usage", s.env, "reviewer", "--tool", "claude", "--near", "billing", "--window")
	// The caller sits in another tmux server than the named session.
	far := privateTmux(t, p, isolatedEnv(t))
	elsewhere := append(append([]string{}, s.env...), "TMUX="+far.socket+","+far.pid+",0", "TMUX_PANE="+far.pane)
	refuse("other_server", elsewhere, "reviewer", "--tool", "claude", "--near", "billing")
	// A zoomed window, then a pane too small to split.
	billing := strings.TrimSpace(s.tmux(t, "list-panes", "-a", "-f", "#{==:#{@sunstack_label},billing}", "-F", "#{pane_id}"))
	s.tmux(t, "split-window", "-d", "-v", "-t", billing, "/bin/sh")
	before = panes()
	s.tmux(t, "resize-pane", "-Z", "-t", billing)
	refuse("no_room", s.env, "--free", "--tool", "claude", "--near", "billing")
	s.tmux(t, "resize-pane", "-Z", "-t", billing)
	s.tmux(t, "split-window", "-d", "-h", "-t", billing, "/bin/sh")
	before = panes()
	refuse("no_room", s.env, "reviewer", "--tool", "claude", "--near", "billing")
	// A session whose pane is gone.
	s.tmux(t, "kill-pane", "-t", billing)
	before = panes()
	refuse("not_found", s.env, "--free", "--tool", "claude", "--near", "billing")
}
