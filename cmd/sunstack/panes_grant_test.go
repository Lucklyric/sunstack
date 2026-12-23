//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A layout that only the user could confirm in a terminal is open to an
// agent under a grant of the kind layout for that folder, and for no other
// kind.
func TestWorkspaceGrant(t *testing.T) {
	t.Parallel()
	own, other := filepath.Join(t.TempDir(), "kite"), filepath.Join(t.TempDir(), "billing")
	must(t, os.MkdirAll(own, 0o755))
	must(t, os.MkdirAll(other, 0o755))
	s := workspaceFixture(t, other)
	s.tmux(t, "split-window", "-d", "-t", s.pane, "-c", other, "/bin/sh")
	window := s.show(t, s.pane, "#{window_id}")
	me := standInSID(720)
	var rows []map[string]any
	must(t, json.Unmarshal([]byte(readFileOr(envValue(s.env, "SUNSTACK_CLAUDE_AGENTS"))), &rows))
	claudeList(t, s.env, append(rows, map[string]any{"sessionId": me, "pid": os.Getpid(), "cwd": own, "kind": "interactive", "status": "idle"})...)
	env := append(withTTYs(t, s.env), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+me)
	grant := func(kind string) string {
		r := sh(t, own, s.env, "grant", me, "--task", "tidy up", "--to", other, "--kinds", kind, "--json")
		expect(t, r, 0, "grant "+kind)
		var g core.Grant
		must(t, json.Unmarshal([]byte(r.out), &g))
		return g.ID
	}
	layout := func(code int, reason string, more ...string) {
		t.Helper()
		r := sh(t, own, env, append([]string{"tmux", "layout", window, "--layout", "tiled", "--yes", "--json"}, more...)...)
		expect(t, r, code, strings.Join(more, " "))
		if !strings.Contains(r.out, `"reason":"`+reason+`"`) && reason != "" {
			t.Errorf("%v: %s", more, r.out)
		}
	}
	layout(2, "user_only")
	layout(4, "no_grant", "--grant", "g-none")
	layout(4, "out_of_scope", "--grant", grant("send"))
	layout(0, "", "--grant", grant("layout"))
}

func (s *tmuxFixture) show(t *testing.T, pane, format string) string {
	t.Helper()
	return s.tmux(t, "display-message", "-p", "-t", pane, format)
}
