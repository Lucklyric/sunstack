//go:build !windows

package main

import (
	"strings"
	"testing"
)

// peek on a pane with no session gives what is on its screen, and with more
// lines asked for also what scrolled off it.
func TestPeekPlainPane(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, isolatedEnv(t))
	pane := s.tmux(t, "split-window", "-d", "-t", s.pane, "-P", "-F", "#{pane_id}", "seq 1 3000; exec sleep 600")
	eventually(t, "its output", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", pane), "3000") })
	r := sh(t, dir, s.env, "peek", pane, "--lines", "1800")
	expect(t, r, 0, "peek")
	if lines := strings.Split(strings.TrimSpace(r.out), "\n"); len(lines) != 1800 || lines[0] != "1201" || lines[1799] != "3000" {
		t.Errorf("%d lines, from %s", len(lines), lines[0])
	}
	expect(t, sh(t, dir, s.env, "peek", pane, "--lines", "2001"), 2, "too many")
}
