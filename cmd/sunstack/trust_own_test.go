package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// sunstack prompts trust-own <pane> goes through Codex's hook review in
// that one pane: it opens "Review hooks", trusts only the hooks whose source
// is the Sunstack plugin and whose command is Sunstack's own hook command,
// leaves a foreign hook, one with Sunstack's source and another command, and
// one with Sunstack's command from another plugin untrusted, reports each,
// and closes the review. It never presses "trust all" or a toggle, changes
// no setting, and is refused where the screen is not the hook review.
func TestPromptsTrustOwn(t *testing.T) {
	t.Parallel()
	// The command the code trusts is the one the plugin installs.
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "sunstack", "hooks", "hooks.json"))
	must(t, err)
	var plugin struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	must(t, json.Unmarshal(raw, &plugin))
	n := 0
	for _, groups := range plugin.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				n++
				if h.Command != core.OwnHookCommand {
					t.Fatalf("the plugin's hook command %q is not the one trust-own trusts", h.Command)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("the plugin's hooks.json lists no hook")
	}

	type hook struct{ Event, Source, Command, Status string }
	const own = "Plugin - sunstack@sunstack"
	// The pages are Codex's real ones: an Issues block above the table of
	// events, a Review column, and lists that show 8 rows at most, so the
	// last event and its last hook are reached only by moving down.
	list := []hook{
		{"UserPromptSubmit", own, core.OwnHookCommand, "new"},
		{"SessionStart", own, core.OwnHookCommand, "modified"},
		{"PreToolUse", "User config - ~/hooks.json", "~/bin/check.sh", "modified"},
		{"UserPromptSubmit", own, "sunstack hook; ~/bin/other.sh", "new"},
		{"SessionStart", "Plugin - kite@demo", core.OwnHookCommand, "new"},
	}
	for range 9 {
		list = append(list, hook{"Stop", "Plugin - kite@demo", "~/bin/done.sh", "trusted"})
	}
	list = append(list, hook{"Stop", own, core.OwnHookCommand, "new"})
	hooks, _ := json.Marshal(list)
	p := fixture(t)
	s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_HOOKS="+string(hooks)))
	w := s.worker(t, "codex", "SUNSTACK_TEST_MODE=codexhooks")
	screen := func() string { return s.tmux(t, "capture-pane", "-p", "-t", w) }
	eventually(t, "the hook review shows", func() bool { return strings.Contains(screen(), "enter confirm · esc skip") })

	r := sh(t, p, s.env, "prompts", "trust-own", s.pane)
	if r.code != 1 || !strings.Contains(r.stderr, "not_codex") {
		t.Fatalf("trust-own on a shell pane: exit %d %s", r.code, r.stderr)
	}
	expect(t, sh(t, p, s.env, "prompts", "trust-own"), 2, "trust-own with no pane")

	r = sh(t, p, s.env, "prompts", "trust-own", w, "--json")
	expect(t, r, 0, "trust-own at the hook review")
	var got core.TrustOwnResult
	must(t, json.Unmarshal([]byte(r.out), &got))
	verdict := map[string]string{}
	for _, h := range got.Hooks {
		verdict[h.Event+" "+h.Source+" "+h.Command] = h.Result + " " + h.Why
	}
	want := map[string]string{
		"UserPromptSubmit " + own + " " + core.OwnHookCommand:        "trusted ",
		"SessionStart " + own + " " + core.OwnHookCommand:            "trusted ",
		"PreToolUse User config - ~/hooks.json ~/bin/check.sh":       "left its source is not the Sunstack plugin",
		"UserPromptSubmit " + own + " sunstack hook; ~/bin/other.sh": "left its command is not Sunstack's hook command",
		"SessionStart Plugin - kite@demo " + core.OwnHookCommand:     "left its source is not the Sunstack plugin",
	}
	want["Stop "+own+" "+core.OwnHookCommand] = "trusted "
	if got.Trusted != 3 || got.Left != 3 || !got.Closed || len(got.Hooks) != 6 {
		t.Fatalf("trust-own: %s", r.out)
	}
	for k, v := range want {
		if verdict[k] != v {
			t.Errorf("hook %s: %q, want %q", k, verdict[k], v)
		}
	}
	// What was pressed in the pane: the two trusts, never "trust all", never
	// a toggle, and the review was closed.
	keys := submitted(t, s.env)
	for _, line := range []string{"choice:Review hooks", "hooks:trusted UserPromptSubmit 1 " + core.OwnHookCommand, "hooks:trusted SessionStart 1 " + core.OwnHookCommand, "hooks:trusted Stop 10 " + core.OwnHookCommand, "hooks:closed"} {
		if !slices.Contains(keys, line) {
			t.Errorf("the pane did not get %q: %v", line, keys)
		}
	}
	for _, line := range keys {
		if strings.HasPrefix(line, "hooks:trust-all") || strings.HasPrefix(line, "hooks:toggled") || strings.Count(strings.Join(keys, "\n"), "hooks:trusted") != 3 {
			t.Fatalf("the pane got a key it must not get: %v", keys)
		}
	}
	eventually(t, "the session goes on to its input box", func() bool { return core.ReadyForInput("codex", screen()) })
	requireContains(t, sh(t, p, s.env, "prompts").out, "codex hooks: ask")

	// The text form, and a pane that no longer shows the review.
	r = sh(t, p, s.env, "prompts", "trust-own", w)
	if r.code != 1 || !strings.Contains(r.stderr, "not_hook_review") || !strings.Contains(r.stderr, "nothing was pressed") {
		t.Fatalf("trust-own where no review shows: exit %d %s", r.code, r.stderr)
	}
	if after := submitted(t, s.env); len(after) != len(keys) {
		t.Errorf("a refused trust-own pressed keys: %v", after[len(keys):])
	}
}
