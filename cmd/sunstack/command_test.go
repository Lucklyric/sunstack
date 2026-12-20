//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// drive --command types one built-in slash command line as it is and never
// waits for a turn: sent once the line left the input box, blocked when a
// dialog shows afterwards, and no Enter when the popup would run another
// command.
func TestDriveCommand(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			w := s.worker(t, tool, "SUNSTACK_TEST_DRIVE=1")
			count := func(line string) (n int) {
				for _, l := range submitted(t, s.env) {
					if l == line {
						n++
					}
				}
				return n
			}
			held := func() int {
				files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "held-*.json"))
				return len(files)
			}
			// A command with an argument: typed exactly, back at once.
			began := time.Now()
			r := sh(t, p, s.env, "drive", w, "--command", "/rename demo")
			expect(t, r, 0, "a slash command")
			requireContains(t, r.out, "took the command")
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("the command waited %s for a reply that never comes", took)
			}
			if count("/rename demo") != 1 || held() != 0 {
				t.Fatalf("typed %v, %d held record(s)", submitted(t, s.env), held())
			}
			if _, err := os.Stat(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive")); err == nil {
				if files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "*.md")); len(files) != 0 {
					t.Errorf("the command went into a prompt file: %v", files)
				}
			}
			// A bare command by its alias: the popup highlights it, Enter runs it.
			expect(t, sh(t, p, s.env, "drive", w, "--command", "/rc"), 0, "an alias the popup highlights")
			if count("/remote-control") != 1 {
				t.Fatalf("the alias did not run its command: %v", submitted(t, s.env))
			}
			// A partial word would run another command: no Enter, and drive takes
			// its own line out of the box again.
			lines := len(submitted(t, s.env))
			r = sh(t, p, s.env, "drive", w, "--command", "/stat", "--json")
			expect(t, r, 4, "a partial command")
			requireContains(t, r.out, `"reason":"not_exact"`, "/status", "nothing was left in the input box")
			if len(submitted(t, s.env)) != lines || held() != 0 || strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "/stat") {
				t.Fatalf("after a refused partial command: %v, %d held record(s)\n%s", submitted(t, s.env), held(), s.tmux(t, "capture-pane", "-p", "-t", w))
			}
			// The next ordinary prompt finds an empty box: no draft.
			r = sh(t, p, s.env, "drive", w, "hello")
			expect(t, r, 0, "a prompt after a refused command")
			if got := submitted(t, s.env); len(got) != lines+1 || got[lines] != "hello" {
				t.Fatalf("the prompt after a refused command arrived as %v", got)
			}
			// Text the user typed before the call: nothing typed, nothing removed.
			s.tmux(t, "send-keys", "-t", w, "-l", "note")
			eventually(t, "the user's text shows", func() bool {
				return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "note")
			})
			r = sh(t, p, s.env, "drive", w, "--command", "/stat", "--json")
			expect(t, r, 4, "a command over the user's draft")
			requireContains(t, r.out, `"reason":"draft"`)
			if screen := s.tmux(t, "capture-pane", "-p", "-t", w); !strings.Contains(screen, "note") || strings.Contains(screen, "/stat") || held() != 0 || len(submitted(t, s.env)) != lines+1 {
				t.Fatalf("the user's draft changed: %v\n%s", submitted(t, s.env), screen)
			}
			s.tmux(t, "send-keys", "-t", w, "BSpace", "BSpace", "BSpace", "BSpace")
			eventually(t, "the box is empty again", func() bool {
				return !strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "note")
			})
			// A command that opens a dialog: sent, reported blocked with the screen.
			r = sh(t, p, s.env, "drive", w, "--command", "/new")
			expect(t, r, 5, "a command that opens a dialog")
			requireContains(t, r.stderr, "blocked", "Do not send the command again")
			requireContains(t, r.out, "Where should the new conversation run?")
			if count("/new") != 1 || held() != 0 {
				t.Fatalf("typed %v, %d held record(s)", submitted(t, s.env), held())
			}
			// Nothing is typed onto the dialog.
			expect(t, sh(t, p, s.env, "drive", w, "--command", "/rename kite"), 5, "a command at a dialog")
			if count("/rename kite") != 0 || count("choice:dialog") != 0 {
				t.Fatalf("keys went to the dialog: %v", submitted(t, s.env))
			}
			s.tmux(t, "send-keys", "-t", w, "Enter")
			// Ordinary prompts are sent as before.
			r = sh(t, p, s.env, "drive", w, "hello")
			expect(t, r, 0, "an ordinary prompt afterwards")
			requireContains(t, r.out, "hello")
			for _, bad := range []string{"hello", "/rename  demo", "/open @file", "/"} {
				expect(t, sh(t, p, s.env, "drive", w, "--command", bad), 2, "not a command line: "+bad)
			}
			expect(t, sh(t, p, s.env, "drive", w, "--command", "/rename demo", "--wait"), 2, "--command with --wait")
		})
	}
}

// A CLI that ignores Backspace keeps the refused line: the record stays,
// every command that types into the pane says the line is drive's own, and
// --resume takes it out once the keys work.
func TestDriveCommandKeptLine(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			w := s.worker(t, tool, "SUNSTACK_TEST_DRIVE=1")
			held := func() int {
				files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "held-*.json"))
				return len(files)
			}
			shows := func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "/stat") }
			stuck := filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "no-backspace")
			must(t, os.WriteFile(stuck, nil, 0o600))
			r := sh(t, p, s.env, "drive", w, "--command", "/stat", "--json")
			expect(t, r, 4, "a partial command on a CLI that ignores Backspace")
			requireContains(t, r.out, `"reason":"not_exact"`, "could not confirm the input box is empty", "--resume")
			if held() != 1 || !shows() || len(submitted(t, s.env)) != 0 {
				t.Fatalf("%d held record(s), line shows %t, submitted %v", held(), shows(), submitted(t, s.env))
			}
			// The line is drive's own for a prompt, a command and a rename of a
			// session Sunstack started (which types /rename into the pane).
			for _, args := range [][]string{{"drive", w, "hello", "--json"}, {"drive", w, "--command", "/status", "--json"}} {
				r = sh(t, p, s.env, args...)
				if r.code != 4 || !strings.Contains(r.out, `"reason":"held_prompt"`) {
					t.Fatalf("%v: exit %d, %s %s", args, r.code, r.out, r.stderr)
				}
			}
			s.tmux(t, "set-option", "-p", "-t", w, "@sunstack_launch", "free")
			s.tmux(t, "set-option", "-p", "-t", w, "@sunstack_tool", tool)
			r = sh(t, p, s.env, "name", w, "kite")
			expect(t, r, 0, "rename over drive's held line")
			requireContains(t, r.out+r.stderr, "its CLI title is unchanged", "a line drive typed and did not enter", "--resume")
			if strings.Contains(r.out+r.stderr, "draft") {
				t.Fatalf("drive's own line was called a draft: %s %s", r.out, r.stderr)
			}
			// The same command again does not remove a line an earlier call typed.
			expect(t, sh(t, p, s.env, "drive", w, "--command", "/stat"), 4, "the same partial command again")
			if held() != 1 || !shows() || len(submitted(t, s.env)) != 0 {
				t.Fatalf("after a retry: %d held record(s), line shows %t, submitted %v", held(), shows(), submitted(t, s.env))
			}
			// --resume while Backspace is still ignored: refused again, record kept.
			r = sh(t, p, s.env, "drive", w, "--resume", "--json")
			expect(t, r, 4, "--resume while Backspace is ignored")
			requireContains(t, r.out, `"reason":"not_exact"`, "could not confirm")
			must(t, os.Remove(stuck))
			r = sh(t, p, s.env, "drive", w, "--resume", "--json")
			expect(t, r, 4, "--resume takes the line out")
			requireContains(t, r.out, `"reason":"not_exact"`, "nothing was left in the input box")
			if held() != 0 || shows() || len(submitted(t, s.env)) != 0 {
				t.Fatalf("after --resume: %d held record(s), line shows %t, submitted %v", held(), shows(), submitted(t, s.env))
			}
			r = sh(t, p, s.env, "drive", w, "hello")
			expect(t, r, 0, "a prompt after the removal")
			if got := submitted(t, s.env); len(got) != 1 || got[0] != "hello" {
				t.Fatalf("the prompt arrived as %v", got)
			}
		})
	}
}
