package main

import "testing"

func TestSpawnDifferentProject(t *testing.T) {
	t.Parallel()
	a, b := fixture(t), fixture(t)
	s := privateTmux(t, a, isolatedEnv(t))
	window := func(pane string) string { return s.tmux(t, "display-message", "-p", "-t", pane, "#{window_id}") }
	current := window(s.pane)
	target := s.tmux(t, "new-window", "-d", "-P", "-F", "#{window_id}", "-n", "work", "-c", b)
	spawn := func(task string) string {
		r := sh(t, b, s.env, "spawn", "reviewer", "--tool", "claude", "--task", task)
		expect(t, r, 0, "spawn across projects")
		return window(field(paneRe, r.out))
	}
	if got := spawn("first"); got != target {
		t.Errorf("got %s, want %s", got, target)
	}
	s.tmux(t, "resize-window", "-t", target, "-x", "160", "-y", "40")
	if got := spawn("next"); got != current {
		t.Errorf("got %s, want %s", got, current)
	}
	if got := s.tmux(t, "display-message", "-p", "#{pane_id}"); got != s.pane {
		t.Errorf("caller lost focus: %s", got)
	}
}
