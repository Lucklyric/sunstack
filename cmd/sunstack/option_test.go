//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// The popup writes an option of the last reply into the input box of its
// session, for the user alone. Enter is never pressed, by it or by anything
// after it, and a refusal changes nothing.
func TestOptionIsWritten(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex", "agy"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			a := startAsking(t, tool)
			dir, home := t.TempDir(), t.TempDir()
			a.env = append(a.env, "SUNSTACK_HOME="+home)
			run := func(args ...string) result { t.Helper(); return sh(t, dir, a.env, args...) }
			box := func() string { return a.tm.tmux(t, "capture-pane", "-p", "-t", a.pane) }
			offers := func() []web.Offer {
				t.Helper()
				r := run("tmux", "activity", "--options")
				expect(t, r, 0, "the offers")
				var v []web.Offer
				must(t, json.Unmarshal([]byte(r.out), &v))
				return v
			}
			pick := func(id string) result {
				t.Helper()
				return run("tmux", "option", a.pane, "--session", a.sid, "--pick", id)
			}
			ask := func(prompt string) {
				t.Helper()
				expect(t, run("drive", a.pane, prompt, "--timeout", "20"), 0, "a turn")
			}
			clear := func() {
				a.tm.tmux(t, "send-keys", "-t", a.pane, "-N", "80", "BSpace")
				eventually(t, "the draft to go", func() bool { return !strings.Contains(box(), "my own") })
			}
			refused := func(what, id, why string) {
				t.Helper()
				keys, before := a.tm.noKeys(t), box()
				r := pick(id)
				if r.code == 0 || !strings.Contains(r.stderr, why) || strings.Contains(r.stderr, "Release now") {
					t.Errorf("%s: %d %q, want %q", what, r.code, r.stderr, why)
				}
				keys()
				if now := box(); now != before {
					t.Errorf("%s changed the pane:\n%s\nbefore:\n%s", what, now, before)
				}
			}
			a.begin(t)
			eventually(t, "the first turn", func() bool { return strings.Contains(run("session", a.sid, "--chat").out, "reply: go") })
			if v := offers(); len(v) != 0 {
				t.Fatalf("a reply with no options offers %+v", v)
			}
			ask("Both tests pass. What should I do next?\n\n1. Release now (recommended)\n2. Not now\n3. Mail it to $TEAM")
			var v []web.Offer
			eventually(t, "the offers", func() bool { v = offers(); return len(v) == 1 })
			if len(v) != 1 || v[0].Session != a.sid || v[0].Pane != a.pane || len(v[0].Options) != 3 || !v[0].Options[0].Recommended || v[0].Options[1].Why != "" || v[0].Options[2].Why == "" {
				t.Fatalf("the offers: %+v", v)
			}
			first, second := v[0].Options[0].ID, v[0].Options[1].ID
			sent := submitted(t, a.tm.env)

			// Who may, and when.
			env := a.env
			a.env = append(slices.Clone(env), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=00000000-0000-4000-8000-00000000000f")
			refused("an agent", first, "user_only")
			a.env = env
			refused("an option with a sign of the CLI", v[0].Options[2].ID, "type the answer there")
			refused("another list", "0000000000000000-1", "Its options changed")
			a.tm.tmux(t, "send-keys", "-t", a.pane, "-l", "my own words")
			eventually(t, "the draft", func() bool { return strings.Contains(box(), "my own words") })
			refused("a box with text", first, "already has text")
			clear()

			// A menu that the user opened: a key could choose in it.
			picker := filepath.Join(envValue(a.tm.env, "SUNSTACK_TEST_EVENTS"), "picker")
			must(t, os.WriteFile(picker, nil, 0o600))
			a.tm.tmux(t, "send-keys", "-t", a.pane, "C-e") // it draws again
			eventually(t, "the menu", func() bool { return strings.Contains(box(), "Select a model") })
			refused("a menu", first, "It shows a question or a menu")
			must(t, os.Remove(picker))
			a.tm.tmux(t, "send-keys", "-t", a.pane, "C-e")
			eventually(t, "the input box", func() bool { return core.ReadyForInput(tool, box()) })

			// It is written, and only that.
			r := pick(first)
			expect(t, r, 0, "the option")
			if !strings.Contains(box(), "1. Release now") {
				t.Fatalf("it is not in the box:\n%s", box())
			}
			refused("a second one", second, "already has text")
			// Nothing takes it for its own: no record, no Enter.
			records, _ := filepath.Glob(filepath.Join(home, "drive", "held-*"))
			if len(records) != 0 {
				t.Errorf("it is held: %q", records)
			}
			keys, before := a.tm.noKeys(t), box()
			for _, args := range [][]string{{"drive", a.pane, "1. Release now"}, {"drive", a.pane, "something else"}} {
				if r := run(args...); r.code == 0 {
					t.Errorf("%q went on: %s", args, r.out)
				}
			}
			run("drive", a.pane, "--resume")                                          // it has nothing to go on with
			run("send", a.sid, "look at the orders", "--type", "question", "--nudge") // it waits in the inbox
			keys()
			if got := submitted(t, a.tm.env); !slices.Equal(got, sent) || box() != before {
				t.Errorf("sent %q, was %q\n%s", got, sent, box())
			}
			b, err := os.ReadFile(filepath.Join(home, "log", "ops.jsonl"))
			must(t, err)
			if log := string(b); !strings.Contains(log, `"op":"option"`) || strings.Contains(log, "Release") {
				t.Errorf("the operation log: %s", log)
			}

			// The user sends it, and then its list no longer holds.
			a.tm.tmux(t, "send-keys", "-t", a.pane, "Enter")
			eventually(t, "the option as the prompt", func() bool { return slices.Contains(submitted(t, a.tm.env), "1. Release now") })
			if r := pick(second); r.code == 0 {
				t.Error("written while it works")
			}
			eventually(t, "the turn's end", func() bool { return strings.Contains(run("session", a.sid, "--chat").out, "reply: 1. Release now") })
			time.Sleep(300 * time.Millisecond)
			refused("the old list", second, "Its options changed")

			// A record of drive's own for this very line: --resume would
			// enter it, so it is not written.
			ask("Done. What should I do next?\n\n1. Release now\n2. Not now")
			was, _ := filepath.Glob(filepath.Join(home, "drive", "sent-*.json"))
			if len(was) != 1 {
				t.Fatalf("drive's record: %q", was)
			}
			var held map[string]any
			must(t, json.Unmarshal([]byte(readText(t, was[0])), &held))
			held["stage"], held["text"], held["line"] = "typed", "1. Release now", "1. Release now"
			b, _ = json.Marshal(held)
			must(t, os.WriteFile(strings.Replace(was[0], "sent-", "held-", 1), b, 0o600))
			eventually(t, "the new offers", func() bool { v = offers(); return len(v) == 1 && len(v[0].Options) == 2 })
			refused("a held prompt", v[0].Options[0].ID, "has not finished")
			// Another option is not that line, and --resume leaves it alone.
			sent = submitted(t, a.tm.env)
			expect(t, pick(v[0].Options[1].ID), 0, "the other option")
			if r := run("drive", a.pane, "--resume"); r.code == 0 {
				t.Errorf("--resume went on with the user's draft: %s", r.out)
			}
			if got := submitted(t, a.tm.env); !slices.Equal(got, sent) {
				t.Errorf("sent %q, was %q", got, sent)
			}
		})
	}
}
