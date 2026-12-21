package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// With the user's --codex-hooks on, Codex's hook review is answered the
// trust-own way wherever Sunstack starts a session: Sunstack's own hooks
// are trusted, a hook of another source is left, and "Trust all" is never
// picked. A resume gets the answer before the wait for the session, which
// starts only behind the review. With the setting off nothing is pressed,
// and the refusal names the screen.
func TestHookReviewAnsweredOwnOnly(t *testing.T) {
	t.Parallel()
	type hook struct{ Event, Source, Command, Status string }
	const own = "Plugin - sunstack@sunstack"
	hooks, _ := json.Marshal([]hook{
		{"SessionStart", own, core.OwnHookCommand, "modified"},
		{"UserPromptSubmit", own, core.OwnHookCommand, "modified"},
		{"PostToolUse", "Plugin - kite@demo", "~/bin/after.sh", "modified"},
	})
	const sid = "00000000-0000-4000-8000-0000000000d1"
	start := func(t *testing.T, setting string) (p string, s *tmuxFixture) {
		p = fixture(t)
		env := isolatedEnv(t)
		transcript(t, env, "codex", sid, p)
		s = privateTmux(t, p, append(env, "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_MODE=codexhooks", "SUNSTACK_TEST_HOOKS_WAIT=1", "SUNSTACK_TEST_HOOKS="+string(hooks)))
		expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", setting), 0, "the setting")
		return p, s
	}
	answered := func(t *testing.T, s *tmuxFixture, out string) {
		t.Helper()
		requireContains(t, out, "answered Codex's hook review: 2 of Sunstack's own hooks trusted, 1 other left untrusted")
		keys := strings.Join(submitted(t, s.env), "\n")
		if strings.Contains(keys, "hooks:trust-all") || strings.Contains(keys, "Trust all") || strings.Contains(keys, "hooks:toggled") ||
			strings.Count(keys, "choice:") != 1 || !strings.Contains(keys, "choice:Review hooks") ||
			strings.Count(keys, "hooks:trusted") != 2 || strings.Contains(keys, "after.sh") || !strings.Contains(keys, "hooks:closed") {
			t.Fatalf("the keys at the hook review: %s", keys)
		}
	}
	t.Run("resume", func(t *testing.T) {
		t.Parallel()
		p, s := start(t, "on")
		r := sh(t, p, s.env, "reopen", sid, "--place", "here")
		expect(t, r, 0, "a resume behind the hook review")
		requireContains(t, r.out, "reopened codex session "+sid)
		answered(t, s, r.out+r.stderr)
		pane := field(paneRe, r.out)
		eventually(t, "the resumed session shows its input box", func() bool {
			return core.ReadyForInput("codex", s.tmux(t, "capture-pane", "-p", "-t", pane))
		})
	})
	t.Run("spawn", func(t *testing.T) {
		t.Parallel()
		p, s := start(t, "on")
		r := sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review")
		expect(t, r, 0, "a spawn behind the hook review")
		answered(t, s, r.out+r.stderr)
	})
	// A pane too short to show the review's title: the refusal still names
	// the screen, from the pane's history.
	t.Run("short pane", func(t *testing.T) {
		t.Parallel()
		p, s := start(t, "off")
		// Too small to split, and the window opened instead is short.
		s.tmux(t, "set-option", "-t", "tests", "default-size", "80x6")
		s.tmux(t, "resize-window", "-t", s.pane, "-x", "80", "-y", "6")
		r := sh(t, p, s.env, "reopen", sid, "--place", "here")
		if r.code == 0 || !strings.Contains(r.stderr, "unconfirmed") || !strings.Contains(r.stderr, "The pane shows Codex's hook review") {
			t.Fatalf("a resume behind the hook review in a short pane: exit %d %s%s", r.code, r.out, r.stderr)
		}
		if screen := s.tmux(t, "capture-pane", "-p", "-t", field(paneRe, r.stderr)); strings.Contains(screen, "Hooks need review") {
			t.Fatalf("the pane shows the title, so the check above proved nothing: %s\n%s", s.tmux(t, "list-panes", "-a", "-F", "#{pane_id} #{pane_width}x#{pane_height}"), screen)
		}
	})
	t.Run("off", func(t *testing.T) {
		t.Parallel()
		p, s := start(t, "off")
		r := sh(t, p, s.env, "reopen", sid, "--place", "here")
		if r.code == 0 || !strings.Contains(r.stderr, "unconfirmed") || !strings.Contains(r.stderr, "The pane shows Codex's hook review") {
			t.Fatalf("a resume behind the hook review with the setting off: exit %d %s%s", r.code, r.out, r.stderr)
		}
		r = sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review")
		expect(t, r, 0, "a spawn with the setting off")
		requireContains(t, r.out+r.stderr, "waiting at Codex's hook review")
		if keys := strings.Join(submitted(t, s.env), "\n"); strings.Contains(keys, "choice:") || strings.Contains(keys, "hooks:") {
			t.Fatalf("a key was pressed with the setting off: %s", keys)
		}
		if m, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "input-*.jsonl")); len(m) == 0 {
			t.Fatal("no stand-in recorded its input, so the check above saw nothing")
		}
	})
}
