package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func screen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "screens", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The screens in testdata are real captures of Claude Code 2.1 and Codex 0.155
// panes (paths scrubbed).
func TestReadyForInput(t *testing.T) {
	claudeTrust := `─────────────────────────────
 Accessing workspace:
 /tmp/project
 Quick safety check: Is this a project you created or one you trust?
 Security guide
 ❯ No, exit
   Yes, I trust this folder
 Enter to confirm · Esc to cancel`
	codexHooksCursorMoved := `  Hooks need review
  1 hook is new or changed.
  Hooks can run outside the sandbox after you trust them.
  1. Review hooks
› 2. Trust all and continue
  3. Continue without trusting (hooks won't run)`
	claudeNormalMode := `──────────────────
❯
──────────────────
  -- NORMAL --`
	claudeListAbove := `  Next steps:
  1. Fix the test
  2. Rerun it
──────────────────
❯ Try "fix typecheck errors"
──────────────────
  -- INSERT --`
	// A reply that tells the user to answer another pane's trust screen.
	claudeQuotesDialog := `⏺ The message didn't send: Codex is stopped at its folder trust screen.
  Next, answer the "Trust this folder?" prompt in the verifier pane, then press enter to continue.
next:
  1: Trusted it, send the brief
  0: dismiss
──────────────────
❯ I trusted the folder, send the brief
──────────────────
  -- INSERT -- ⏵⏵ auto mode on`
	codexQuotesDialog := `• Answer the "Trust this folder?" screen, then press enter to continue.
  1. Trust and continue is the choice to make.

› Ask Codex to do anything
  GPT-6.2 high · ~/proj
  ← for agents · ? for shortcuts`
	claudeWrapped := `⏺ Trust this folder? Then press enter to continue.
──────────────────
❯ a long prompt that wraps onto
  a second line
──────────────────
  -- INSERT --`
	for _, c := range []struct {
		name, tool, screen string
		want               bool
	}{
		{"claude idle (real)", "claude", screen(t, "claude-idle"), true},
		{"claude draft (real)", "claude", screen(t, "claude-draft"), true},
		{"codex idle (real)", "codex", screen(t, "codex-idle"), true},
		{"codex draft (real)", "codex", screen(t, "codex-draft"), true},
		{"codex trust menu (real)", "codex", screen(t, "codex-trust"), false},
		{"claude trust menu (real text)", "claude", claudeTrust, false},
		{"codex menu with the cursor moved, no footer", "codex", codexHooksCursorMoved, false},
		{"claude vim normal mode", "claude", claudeNormalMode, false},
		{"numbered list in output is not a menu", "claude", claudeListAbove, true},
		{"dialog words in the reply above the box", "claude", claudeQuotesDialog, true},
		{"dialog words in a codex reply above the input", "codex", codexQuotesDialog, true},
		{"wrapped claude input under quoted dialog words", "claude", claudeWrapped, true},
		{"claude screen for codex", "codex", screen(t, "claude-idle"), false},
		{"empty", "claude", "", false},
	} {
		if got := ReadyForInput(c.tool, c.screen); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// After typing, the input line must hold exactly the nudge; a draft in front
// of it means the user was typing.
func TestInputLineAfterTyping(t *testing.T) {
	nudge := "/sunstack:check a new fyi message is waiting"
	for _, c := range []struct {
		name, tool, screen, want string
	}{
		{"claude, empty before", "claude", screen(t, "claude-nudge-typed"), nudge},
		{"claude, draft before", "claude", screen(t, "claude-draft-plus-nudge"), "my draft" + nudge},
		{"codex, empty before", "codex", screen(t, "codex-nudge-typed"), "$" + nudge[1:]},
		{"codex, draft before", "codex", screen(t, "codex-draft-plus-nudge"), "my draft$" + nudge[1:]},
	} {
		got, ok := inputLine(c.tool, screenTail(c.screen, 15))
		if !ok || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.name, got, ok, c.want)
		}
	}
	if p := NudgePrompt("claude", &Message{Type: "fyi", From: "researcher.kr2"}); p != nudge {
		t.Errorf("nudge text: %q", p)
	}
}

// After typing, the check before Enter reads the input area only, as the
// check before typing does.
func TestBoxReadyIgnoresQuotedDialog(t *testing.T) {
	claude := "⏺ Trust this folder? Then press enter to continue.\n──────────────────\n❯ hello\n──────────────────\n  -- INSERT --"
	codex := "• press enter to continue, it said\n\n› hello\n  GPT-6.2 high · ~/proj"
	if !boxReady("claude", claude) || !boxReady("codex", codex) {
		t.Fatalf("quoted dialog words above the input blocked the Enter check")
	}
	if boxReady("codex", "  Trust this folder?\n› 1. Trust and continue\n  2. Quit") {
		t.Fatalf("a real Codex menu passed")
	}
}

// A Codex pane at an approval prompt waits for the user even mid-turn; a
// reply that only quotes such a prompt above the input box does not.
func TestPaneWaits(t *testing.T) {
	approval := "Working (esc to interrupt)\nRun the command?\nDo you want to proceed?\n› 1. Yes\n  2. No\n"
	if !paneWaits("codex", approval) {
		t.Fatal("approval prompt not seen")
	}
	quoted := "• It asked: Do you want to proceed?\n  1. Yes\n\n› \n\n  test-model high · ~/x\n"
	if paneWaits("codex", quoted) {
		t.Fatal("quoted prompt above the input box counted as waiting")
	}
	// Claude mid-turn: a reply quoting a menu above the input box is not a
	// block (follow, v0.19.17); a permission prompt in place of the box is.
	rule := strings.Repeat("─", 40)
	busy := "⏺ The menu offered:\n  1. Yes\n  2. No\n  Do you want to proceed?\n\n✻ Working… (esc to interrupt)\n" + rule + "\n❯ \n" + rule + "\n  ? for shortcuts\n"
	if paneWaits("claude", busy) {
		t.Fatal("a quoted menu above Claude's input box counted as waiting")
	}
	perm := "⏺ Bash(rm -rf build)\n" + rule + "\n Bash command\n   rm -rf build\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n"
	if !paneWaits("claude", perm) {
		t.Fatal("Claude's permission prompt not seen")
	}
}

// Codex 0.177 animates single dots over the splash, including the prompt
// and the row between it and the footer. Only the placeholder is dim.
func TestCodexSplashDraft(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nprintf '%s' \"$SCREEN\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	const hint = "\x1b[2mAsk Codex to do anything\x1b[0m"
	for _, tc := range []struct {
		box   string
		empty bool
	}{
		{hint + "   ⠂     ⠈\n  ⠠⢀    ⠄      ⡀", true},
		{hint + "   ⠄", true},
		{hint + "\n  ⠠    ⠈", true},
		{"my draft    ⠂\n  ⠠  ⠈", false},
		{hint + "  ⠄\n  my draft", false},
		{"Ask Codex to do anything   ⠂", false},
		{"⠂", false},
	} {
		t.Setenv("SCREEN", "⠁    ⠄   ⢀\n› "+tc.box+"\n  GPT high · project\n  ? for shortcuts")
		if empty, known := boxEmpty("", "%1", "codex"); !known || empty != tc.empty {
			t.Errorf("box %q: empty=%v known=%v, want empty=%v", tc.box, empty, known, tc.empty)
		}
	}
}
