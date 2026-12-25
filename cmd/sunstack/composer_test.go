package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDriveRuledComposer(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=rules")
	eventually(t, "wrapped footer", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "file instructions") })
	brief := filepath.Join(p, "brief.md")
	must(t, os.WriteFile(brief, []byte("Review billing.\nReport back."), 0600))
	r := sh(t, p, s.env, "drive", w, "--file", brief)
	expect(t, r, 0, "drive through ruled composer")
	requireContains(t, r.out, "reply: Review billing.", "Report back.")
	if len(submitted(t, s.env)) != 1 {
		t.Fatal("expected exactly one prompt")
	}
}

func TestDriveWrappedFile(t *testing.T) {
	for _, tool := range []string{"codex", "claude"} {
		for _, columns := range []string{"60", "80", "100"} {
			t.Run(tool+"-"+columns, func(t *testing.T) {
				t.Parallel()
				p := fixture(t)
				env := isolatedEnv(t)
				home := filepath.Join(envValue(env, "HOME"), strings.Repeat("k", 72))
				s := privateTmux(t, p, append(env, "SUNSTACK_HOME="+home))
				s.tmux(t, "resize-window", "-t", s.pane, "-x", columns, "-y", "48")
				w := s.worker(t, tool, "SUNSTACK_TEST_WRAP=pane SUNSTACK_TEST_DRIVE=rules")
				eventually(t, "narrow composer", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Test ") })
				if width := s.tmux(t, "display-message", "-p", "-t", w, "#{pane_width}"); width != columns {
					t.Fatalf("pane width %s", width)
				}
				path := filepath.Join(p, "review.md")
				must(t, os.WriteFile(path, []byte("Review billing.\nReport back."), 0600))
				r := sh(t, p, s.env, "drive", w, "--file", path)
				expect(t, r, 0, "wrapped prompt file")
				requireContains(t, r.out, "reply: Review billing.", "Report back.")
				if got := submitted(t, s.env); len(got) != 1 || !strings.Contains(got[0], home) {
					t.Fatalf("submissions %q", got)
				}
			})
		}
	}
}

func TestDriveReadbackRecovery(t *testing.T) {
	for _, tc := range []struct{ tool, action string }{
		{"codex", "retry"}, {"codex", "resume"}, {"claude", "resume"}, {"codex", "edited"}, {"claude", "edited"}, {"codex", "nudge"},
	} {
		t.Run(tc.tool+"-"+tc.action, func(t *testing.T) {
			t.Parallel()
			dir := fixture(t)
			s := privateTmux(t, dir, isolatedEnv(t))
			env, w := s.env, s.pane
			args := []string{"drive", "", "review billing"}
			if tc.action == "nudge" {
				env = agentPane(t, dir, s, tc.tool, "obscured")
				args = []string{"send", "reviewer", "review billing", "--type", "question", "--wait"}
			} else {
				mode := "SUNSTACK_TEST_DRIVE=obscured"
				if tc.action == "resume" || tc.action == "edited" {
					s.tmux(t, "resize-window", "-t", s.pane, "-x", "60", "-y", "48")
					mode += " SUNSTACK_TEST_WRAP=pane"
					args[2] = "Review the billing workflow and list every scenario that checks the final transaction."
				}
				w = s.worker(t, tc.tool, mode)
				args[1] = w
				eventually(t, "worker composer", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Test ") })
				if tc.action == "retry" {
					path := filepath.Join(dir, "review.md")
					must(t, os.WriteFile(path, []byte("Review billing.\nReport back."), 0600))
					args = []string{"drive", w, "--file", path}
				}
			}
			r := sh(t, dir, env, args...)
			expect(t, r, 1, "read-back obscured")
			requireContains(t, r.stderr, "not_accepted", "--resume")
			files := heldFiles(t, env)
			if len(files) != 1 || len(submitted(t, env)) != 0 {
				t.Fatalf("missing record or premature submission: %+v", r)
			}
			info, err := os.Stat(files[0])
			must(t, err)
			var rec struct{ Line, Stage string }
			must(t, json.Unmarshal([]byte(readFileOr(files[0])), &rec))
			if rec.Line == "" || rec.Stage != "pending" || info.Mode().Perm() != 0600 {
				t.Fatal("missing private pending line")
			}
			// Refresh only the rendering. The CLI still holds the original input.
			s.tmux(t, "send-keys", "-t", w, "C-l")
			screen := func() string { return s.tmux(t, "capture-pane", "-p", "-J", "-t", w) }
			visible := rec.Line
			if tc.action == "resume" || tc.action == "edited" {
				visible = "\n  checks the final transaction."
			}
			eventually(t, "original line visible", func() bool { return strings.Contains(screen(), visible) })
			switch tc.action {
			case "edited":
				s.tmux(t, "send-keys", "-t", w, "-l", "x")
				eventually(t, "one character added", func() bool { return strings.Contains(screen(), visible+"x") })
				noKeys := s.noKeys(t)
				for _, retry := range [][]string{args, {"drive", w, "--resume"}} {
					r = sh(t, dir, env, retry...)
					expect(t, r, 4, "edited draft")
					requireContains(t, r.stderr, "draft", "differs")
				}
				noKeys()
				if len(submitted(t, env)) != 0 || !strings.Contains(screen(), visible+"x") {
					t.Fatal("edited input changed")
				}
				return
			case "retry":
				noKeys := s.noKeys(t)
				different := sh(t, dir, env, "drive", w, "other work")
				expect(t, different, 4, "different request")
				requireContains(t, different.stderr, "held_prompt")
				noKeys()
				copies, err := filepath.Glob(filepath.Join(envValue(env, "SUNSTACK_HOME"), "drive", "*.md"))
				must(t, err)
				if len(copies) != 1 {
					t.Fatalf("expected one saved brief, got %d", len(copies))
				}
				original := readFileOr(copies[0])
				must(t, os.WriteFile(copies[0], []byte(original+"x"), 0600))
				changed := sh(t, dir, env, "drive", w, "--resume", "--json")
				expect(t, changed, 4, "modified brief")
				var result struct{ Reason, Reply string }
				must(t, json.Unmarshal([]byte(changed.out), &result))
				if result.Reason != "changed" {
					t.Fatal(changed.out)
				}
				noKeys()
				must(t, os.WriteFile(copies[0], []byte(original), 0600))
				r = sh(t, dir, env, append(args, "--json")...)
				must(t, json.Unmarshal([]byte(r.out), &result))
				requireContains(t, result.Reply, "Report back.")
			case "nudge":
				r = sh(t, dir, env, "drive", "reviewer", "--resume")
				requireContains(t, r.out, "sunstack:check")
			default:
				r = sh(t, dir, env, "drive", w, "--resume")
			}
			expect(t, r, 0, "recover the original prompt")
			if got := submitted(t, env); len(got) != 1 || got[0] != rec.Line || len(heldFiles(t, env)) != 0 {
				t.Fatalf("expected one exact submission and no remaining record: %q", got)
			}
		})
	}
}

// A prompt that was held is sent again after a turn whose end Claude Code did
// not record: the session is idle, so it is not refused as in a turn.
func TestHeldPromptAfterUnendedTurn(t *testing.T) {
	t.Parallel()
	for _, again := range [][]string{{"review billing"}, {"--resume"}} {
		t.Run(again[0], func(t *testing.T) {
			t.Parallel()
			dir := fixture(t)
			s := privateTmux(t, dir, isolatedEnv(t))
			w := s.worker(t, "claude", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE=held")
			expect(t, sh(t, dir, s.env, "drive", w, "build it", "--timeout", "15"), 0, "the first turn")
			r := sh(t, dir, s.env, "drive", w, "review billing", "--timeout", "15")
			expect(t, r, 1, "read-back obscured")
			requireContains(t, r.stderr, "not_accepted")
			s.tmux(t, "send-keys", "-t", w, "C-l")
			eventually(t, "the line shows", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "review billing") })
			r = sh(t, dir, s.env, append(append([]string{"drive", w}, again...), "--timeout", "15")...)
			expect(t, r, 0, "sent again")
			requireContains(t, r.out, "reply: review billing")
		})
	}
}
