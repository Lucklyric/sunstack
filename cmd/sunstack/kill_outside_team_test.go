package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// In a folder with no team: a resume that stops at a first screen says that
// the text was not delivered, and sunstack kill closes the pane it left by
// the session ID. A session that runs there in a pane sunstack did not
// launch is closed by session ID or pane: from a terminal after a yes, from
// a Claude Code or Codex session only under a grant that covers resume.
func TestKillOutsideTeam(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, more ...string) (dir string, s *tmuxFixture) {
		env := isolatedEnv(t)
		dir = filepath.Join(envValue(env, "HOME"), "billing")
		must(t, os.MkdirAll(dir, 0o755))
		return dir, privateTmux(t, dir, append(env, more...))
	}
	gone := func(t *testing.T, s *tmuxFixture, pane string) {
		t.Helper()
		if strings.Contains(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")+"\n", pane+"\n") {
			t.Fatalf("pane %s is still there", pane)
		}
	}
	t.Run("resume not confirmed", func(t *testing.T) {
		t.Parallel()
		const sid = "00000000-0000-4000-8000-0000000000e1"
		dir, s := start(t, "SUNSTACK_TEST_MODE=claudetrust", "SUNSTACK_TEST_HOOKS_WAIT=1")
		transcript(t, s.env, "claude", sid, dir)
		r := sh(t, dir, s.env, "send", sid, "count the orders", "--resume", "--place", "here")
		if r.code == 0 {
			t.Fatalf("the resume was confirmed: %s%s", r.out, r.stderr)
		}
		requireContains(t, r.stderr, "unconfirmed", "The pane shows Claude Code's folder trust check", "The text was not delivered", "send it again once the session runs")
		pane := field(paneRe, r.stderr)
		r = sh(t, dir, s.env, "kill", sid, "--yes")
		expect(t, r, 0, "close the pane a resume left")
		gone(t, s, pane)
	})
	t.Run("running", func(t *testing.T) {
		t.Parallel()
		dir, s := start(t)
		pane := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
		eventually(t, "the session shows its input box", func() bool {
			return core.ReadyForInput("claude", s.tmux(t, "capture-pane", "-p", "-t", pane))
		})
		env := withTTYs(t, s.env)
		var list []struct{ SessionID string }
		b, _ := os.ReadFile(envValue(env, "SUNSTACK_CLAUDE_AGENTS"))
		must(t, json.Unmarshal(b, &list))
		if len(list) != 1 {
			t.Fatalf("the stand-in's session list: %s", b)
		}
		sid := list[0].SessionID
		asking := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=00000000-0000-4000-8000-0000000000e2")
		for _, c := range []struct {
			what, want string
			env        []string
			args       []string
		}{
			{"a session with no grant", "a grant that covers resume", asking, []string{"kill", sid, "--yes"}},
			{"a close that expects another session", "changed", env, []string{"kill", sid, "--yes", "--expect", "00000000-0000-4000-8000-0000000000e3"}},
			{"a close with no yes", "confirm", env, []string{"kill", pane}},
		} {
			if r := sh(t, dir, c.env, c.args...); r.code == 0 || !strings.Contains(r.stderr, c.want) {
				t.Fatalf("%s: exit %d %s%s", c.what, r.code, r.out, r.stderr)
			}
		}
		r := sh(t, dir, env, "kill", pane, "--yes")
		expect(t, r, 0, "close a session outside a team by its pane")
		requireContains(t, r.out, "closed claude session "+sid+" (pane "+pane+")")
		gone(t, s, pane)
	})
}
