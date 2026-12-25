package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A numbered line that the user typed is a draft, and an option of a menu is
// a menu. When it cannot be told, it is a menu.
func TestNumberedDraft(t *testing.T) {
	// Every captured question and approval still waits, at any height.
	files, _ := filepath.Glob("testdata/asks/*.txt")
	if len(files) < 25 {
		t.Fatalf("only %d captures", len(files))
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		tool, _, _ := strings.Cut(filepath.Base(f), "-")
		if s := string(b); ReadyForInput(tool, s) || boxReady(tool, s) || !paneWaits(tool, s) {
			t.Errorf("%s is no menu", f)
		}
	}
	for tool, typed := range map[string]string{"claude": "claude-draft", "codex": "codex-draft", "agy": "agy-busy-draft"} {
		s := sgrRe.ReplaceAllString(screen(t, typed), "")
		text, ok := inputLine(tool, screenTail(s, 15))
		if !ok || strings.Count(s, text) != 1 {
			t.Fatalf("%s holds %q", typed, text)
		}
		s = strings.Replace(s, text, "1. Release now", 1)
		if !ReadyForInput(tool, s) || !boxReady(tool, s) || paneWaits(tool, s) || !exactLine(tool, s, "1. Release now") {
			t.Errorf("%s: a numbered draft counts as a menu", tool)
		}
	}
	rule := strings.Repeat("─", 40)
	for _, c := range []struct {
		tool, screen string
		draft        bool
	}{
		{"claude", rule + "\n❯ 1. Release now\n" + rule + "\n  -- INSERT --", true},
		{"claude", rule + "\n❯ 1. Release it now and\n  tell Ana\n" + rule + "\n", true},
		{"claude", rule + "\n ❯ 1. Yes\n   2. No\n" + rule + "\n", false},
		{"claude", rule + "\n❯ 1. Yes\n  2. No\n" + rule + "\n", false},
		{"claude", rule + "\nWhich one?\n❯ 1. Yes\n" + rule + "\n", false},
		{"claude", rule + "\n❯ 1. Yes\n", false},
		{"codex", "  1. Release now\n  2. Not now\n\n› 1. Release now\n\n  demo high · ~/kite\n", true},
		{"codex", "» 2. Release it now and\n  tell Ana\n\n  demo high · /work/kite\n  ? for shortcuts\n", true},
		{"codex", "› 1. Yes\n  2. No\n\n  demo high · ~/kite\n", false},
		{"codex", "  1. Yes\n› 2. No\n\n  Press enter to confirm or esc to go back\n", false},
		{"codex", "› 1. Yes\n\n  enter confirm · esc skip\n", false},
		{"codex", "› 1. Yes\n\n  demo high · ~/kite\n  Press enter to confirm\n", false},
		{"codex", "› 1. Yes\n\n  my own status · 40%\n", false},
		{"codex", "› 1. Yes\n", false},
	} {
		if got := ReadyForInput(c.tool, c.screen) && !paneWaits(c.tool, c.screen); got != c.draft {
			t.Errorf("%s, a draft: %v, want %v\n%s", c.tool, got, c.draft, c.screen)
		}
	}
	// The sent prompt above the empty box is no menu for the end of its turn.
	tr := &transcript{turn: turn{asked: "1. Release now and tell Ana"}}
	if s := "❯ 1. Release now\n  and tell Ana\n\nDone.\n"; !hasMenu(s) || hasMenu(tr.withoutPrompt(s)) {
		t.Error("the prompt of the turn counts as a menu")
	}
	if !hasMenu(tr.withoutPrompt("❯ 1. Yes\n  2. No\n")) {
		t.Error("a menu does not count")
	}
}
