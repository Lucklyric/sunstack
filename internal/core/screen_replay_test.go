package core

import (
	"path/filepath"
	"testing"
)

// Captures in testdata/screens are scrubbed. Widths label the wide and narrow replay cases.
// The narrow review has no CLI version banner, so its version is unknown.
func TestScreenReplay(t *testing.T) {
	dir := t.TempDir()
	fitCommand(t, dir, "tmux", `printf '%s' "$SCREEN"`)
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		name, tool, file string
		waiting          bool
	}{
		{"claude-2.1.282-wide-preserve", "claude", "claude-draft-plus-nudge", false},
		{"codex-0.155.1-wide-preserve", "codex", "codex-draft-plus-nudge", false},
		{"codex-unknown-narrow-block", "codex", "codex-hooks-narrow", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := screen(t, tc.file)
			t.Setenv("SCREEN", raw)
			t.Setenv("SUNSTACK_HOME", filepath.Join(t.TempDir(), "home"))
			if ReadyForInput(tc.tool, raw) == tc.waiting || paneWaits(tc.tool, raw) != tc.waiting {
				t.Fatal("readiness and blocked-screen checks disagree")
			}
			if !tc.waiting {
				if err := checkBox("", "%1", tc.tool); err == nil || err.Reason != "draft" {
					t.Fatalf("failed to protect existing text: %v", err)
				}
			}
		})
	}
}
