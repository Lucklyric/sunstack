//go:build !windows

package main

import (
	"strings"
	"testing"
)

// spawn --place session:<name> opens a new window in the named tmux session
// of the caller's server, makes that session when there is none, and refuses
// with a reason code and no new pane when it cannot.
func TestSpawnPlaceSession(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	at := func(pane, format string) string {
		return s.tmux(t, "display-message", "-p", "-t", pane, "#{"+format+"}")
	}
	panes := func() int { return len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))) }
	// A session that does not exist yet is made, with the window's name.
	r := sh(t, p, s.env, "spawn", "--free", "--tool", "codex", "--name", "billing", "--place", "session:demo", "--window-name", "paper")
	expect(t, r, 0, "a free session in a new tmux session")
	billing := field(paneRe, r.out)
	if at(billing, "session_name") != "demo" || at(billing, "window_name") != "paper" {
		t.Fatalf("billing is in %s:%s, want demo:paper", at(billing, "session_name"), at(billing, "window_name"))
	}
	requireContains(t, r.out, "demo:")
	// The session exists now: an agent session gets a new window in it.
	r = sh(t, p, s.env, "spawn", "reviewer", "--task", "kite", "--tool", "claude", "--place", "session:demo")
	expect(t, r, 0, "an agent session in the existing tmux session")
	agent := field(paneRe, r.out)
	if at(agent, "session_name") != "demo" || at(agent, "window_id") == at(billing, "window_id") || at(billing, "session_windows") != "2" {
		t.Fatalf("the agent session is not in a second window of demo: %s", s.tmux(t, "list-panes", "-a", "-F", "#{session_name} #{window_name} #{pane_id}"))
	}
	if at(s.pane, "window_panes") != "1" {
		t.Error("a pane opened beside the caller")
	}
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
	free := []string{"--free", "--tool", "claude", "--name", "ledger"}
	refuse("usage", s.env, append(free, "--place", "session:a.b")...)
	refuse("usage", s.env, append(free, "--place", "session:demo", "--window-name", "a:b")...)
	refuse("usage", s.env, append(free, "--place", "window", "--window-name", "paper")...)
	refuse("usage", s.env, append(free, "--place", "session:demo", "--near", "billing")...)
	refuse("reserved", s.env, append(free, "--place", "session:ss-demo")...)
	// From an agent session another place needs the user's word.
	refuse("confirm", append(append([]string{}, s.env...), "CLAUDECODE=1"), append(free, "--place", "session:demo")...)
	// No verified tmux server of the caller: nothing to fall back to.
	outside := append(append([]string{}, s.env...), "TMUX=", "TMUX_PANE=")
	refuse("caller_unknown", outside, append(free, "--place", "session:demo")...)
	refuse("caller_unknown", outside, "reviewer", "--task", "ledger", "--tool", "claude", "--place", "session:demo")
}
