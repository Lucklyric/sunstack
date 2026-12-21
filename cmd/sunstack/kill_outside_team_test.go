package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	// The same in a team folder, where the session is none of the team's.
	for _, team := range []bool{false, true} {
		t.Run(fmt.Sprintf("resume not confirmed, team %v", team), func(t *testing.T) {
			t.Parallel()
			const sid = "00000000-0000-4000-8000-0000000000e1"
			dir, s := start(t, "SUNSTACK_TEST_MODE=claudetrust", "SUNSTACK_TEST_HOOKS_WAIT=1")
			if team {
				must(t, os.MkdirAll(filepath.Join(dir, "sunstack"), 0o755))
				must(t, os.WriteFile(filepath.Join(dir, "sunstack", "PROTOCOL.md"), []byte("# Sunstack protocol\n"), 0o644))
			}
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
	}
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
			{"a session with no grant", "sunstack: no_grant: closing a session sunstack did not start", asking, []string{"kill", sid, "--yes"}},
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

// In a team folder the same holds for a session that is none of the team's
// own: one that works as no agent and that sunstack did not start is closed
// by session ID or pane, from a Claude Code or Codex session only under a
// grant that covers resume. An agent session of another team is never closed
// this way, and a named --root keeps the kill inside that team.
func TestKillUnstartedInTeam(t *testing.T) {
	t.Parallel()
	p, other := fixture(t), fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	names := []string{"first", "second", "agent"}
	pane, sid := map[string]string{}, map[string]string{}
	for _, n := range names {
		pane[n] = s.worker(t, "claude", "")
		s.tmux(t, "select-layout", "-t", s.pane, "tiled")
	}
	for _, n := range names {
		eventually(t, "the "+n+" session shows its input box", func() bool {
			return core.ReadyForInput("claude", s.tmux(t, "capture-pane", "-p", "-t", pane[n]))
		})
	}
	env := withTTYs(t, s.env)
	var byPID map[string]string
	must(t, json.Unmarshal([]byte(envValue(env, "SUNSTACK_TEST_PROCESS_TTYS")), &byPID))
	var list []map[string]any
	for _, n := range names {
		tty := strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane[n], "#{pane_tty}"), "/dev/")
		for pid, at := range byPID {
			if at == tty {
				n1, _ := strconv.Atoi(pid)
				sid[n] = standInSID(n1)
				list = append(list, map[string]any{"pid": n1, "sessionId": sid[n], "cwd": p, "kind": "interactive", "status": "idle"})
				transcript(t, env, "claude", sid[n], p)
			}
		}
		if sid[n] == "" {
			t.Fatalf("no stand-in process on the terminal of the %s pane", n)
		}
	}
	claudeList(t, env, list...)
	claim := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid["agent"], "TMUX_PANE="+pane["agent"])
	expect(t, sh(t, other, claim, "as", "builder.alice"), 0, "the other team's agent session takes its identity")

	asking := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=00000000-0000-4000-8000-0000000000e4")
	refused := func(what, want string, env []string, args ...string) {
		t.Helper()
		if r := sh(t, p, env, args...); r.code == 0 || !strings.Contains(r.stderr, want) {
			t.Fatalf("%s: exit %d %s%s", what, r.code, r.out, r.stderr)
		}
	}
	refused("a session with no grant", "sunstack: no_grant: closing a session sunstack did not start", asking, "kill", sid["first"], "--yes")
	refused("a named --root", "invalid id or title", env, "kill", sid["first"], "--yes", "--root", p)
	refused("an agent session of another team", "sunstack: agent_session", env, "kill", sid["agent"], "--yes")
	refused("an agent session of another team, by pane", "sunstack: agent_session", env, "kill", pane["agent"], "--yes")
	r := sh(t, p, env, "kill", sid["first"], "--yes")
	expect(t, r, 0, "close a session the team did not start, by session ID")
	requireContains(t, r.out, "closed claude session "+sid["first"]+" (pane "+pane["first"]+")")
	r = sh(t, p, env, "kill", pane["second"], "--yes")
	expect(t, r, 0, "close a session the team did not start, by pane")
	requireContains(t, r.out, "closed claude session "+sid["second"]+" (pane "+pane["second"]+")")
	left := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}") + "\n"
	if strings.Contains(left, pane["first"]+"\n") || strings.Contains(left, pane["second"]+"\n") || !strings.Contains(left, pane["agent"]+"\n") {
		t.Fatalf("the panes after two closes and two refusals: %s", left)
	}
}
