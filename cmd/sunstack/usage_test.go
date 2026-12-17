//go:build !windows

package main

import (
	"encoding/json"
	"github.com/Lucklyric/sunstack/internal/core"
	"testing"
)

func TestUsageCommand(t *testing.T) {
	dir := t.TempDir()
	s := workspaceFixture(t, dir)
	s.tmux(t, "split-window", "-d", "-t", s.pane, "/bin/sh")
	r := sh(t, dir, s.env, "usage", "--since", "7d", "--json")
	expect(t, r, 0, "usage")
	var u core.UsageReport
	must(t, json.Unmarshal([]byte(r.out), &u))
	if u.Tmux == nil || u.Tmux.Sessions != 1 || u.Tmux.Windows != 1 || u.Tmux.Panes != 2 || u.Tmux.Agents != 1 {
		t.Fatalf("tmux: %+v", u.Tmux)
	}
	r = sh(t, dir, s.env, "usage", "--since", "-2d", "--json")
	expect(t, r, 2, "bad period")
	requireContains(t, r.out, `"reason":"usage"`)
}
