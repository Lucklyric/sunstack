package main

// §37 review: only the exact trust menu is ever answered, and the watch
// never waits on a CLI that is gone.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrustWatchUnsafeScreens(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"unsafelabel", "unsafeinput", "unsafechange", "unsafewrap", "unsafenofooter", "unsafefooter", "unsafetitle", "unsafeafter", "unsafeafterclaude", "unsafefolderwarns"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", "on"), 0, "prompts")
			s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_MODE", mode)
			tool := "codex"
			if mode == "unsafetitle" || mode == "unsafeafterclaude" || mode == "unsafefolderwarns" {
				tool = "claude"
				expect(t, sh(t, p, s.env, "prompts", "--claude-folders", "on"), 0, "prompts")
			}
			// The watch reads the pane every 300 ms until its 15 s end. Once it has
			// read the screen three times, the stand-in shows its input box and the
			// watch ends there: a screen that does not change gets the same answer
			// on every read.
			events := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			done := make(chan result, 1)
			go func() { done <- sh(t, p, s.env, "spawn", "reviewer", "--tool", tool, "--place", "here") }()
			var r result
			deadline := time.After(20 * time.Second)
		watch:
			for {
				select {
				case r = <-done:
					break watch
				case <-deadline:
					t.Fatal("spawn did not end within 20 s")
				case <-time.After(50 * time.Millisecond):
				}
				pane, _ := os.ReadFile(filepath.Join(events, "unsafe-pane"))
				reads, _ := os.ReadFile(filepath.Join(events, "capture.log"))
				if len(pane) > 0 && strings.Count(string(reads), "-t "+string(pane)+"\n") >= 3 {
					must(t, os.WriteFile(filepath.Join(events, "unsafe-release"), nil, 0o600))
				}
			}
			expect(t, r, 0, "spawn")
			files, _ := filepath.Glob(filepath.Join(events, "input-*.jsonl"))
			for _, f := range files {
				if b, _ := os.ReadFile(f); len(strings.TrimSpace(string(b))) > 0 {
					t.Errorf("Enter was pressed on a screen that is not the exact trust menu: %s", b)
				}
			}
			if strings.Contains(r.out, "answered") {
				t.Errorf("reported an answer: %s", r.out)
			}
		})
	}
}

func TestTrustWatchExitedCLI(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", "on"), 0, "prompts")
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_MODE", "exit")
	start := time.Now()
	expect(t, sh(t, p, s.env, "spawn", "reviewer", "--tool", "codex", "--place", "here"), 0, "spawn")
	if d := time.Since(start); d > 9*time.Second {
		t.Errorf("spawn of a CLI that exited took %s", d)
	}
}

// §37 review: a draft with dialog-like words does not stall spawn.
func TestTrustWatchDraftText(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_MODE", "drafttext")
	start := time.Now()
	expect(t, sh(t, p, s.env, "spawn", "reviewer", "--tool", "codex", "--place", "here"), 0, "spawn")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("spawn took %s with no trust screen", d)
	}
}
