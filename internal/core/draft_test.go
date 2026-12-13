package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGhostBox(t *testing.T) {
	dir := t.TempDir()
	fitCommand(t, dir, "tmux", `if [ -n "$ONCE" ] && [ ! -e "$ONCE" ]; then
 : > "$ONCE"; printf '───\n❯ painting\n───\n'
else printf '%s\n' "$SCREEN"; fi
printf 'sunstack-cursor %s\n' "$CURSOR"`)
	t.Setenv("PATH", dir)
	for _, tc := range []struct {
		name, box, cursor string
		empty             bool
	}{
		{"dim", "\x1b[2mCheck the rest\x1b[0m", "2 1", true},
		{"wrapped", "\x1b[2mCheck the rest\nand report back\x1b[0m", "2 1", true},
		{"gray", "\x1b[38;5;244mTry this\x1b[0m", "2 1", true},
		{"gray wrapped", "\x1b[90mTry\nthis\x1b[0m", "2 1", true},
		{"gray draft", "\x1b[38;5;244mTry this\x1b[0m", "10 1", false},
		{"typed at start", "Try this", "2 1", false},
		{"draft", "Try this", "10 1", false},
		{"mixed", "\x1b[90mTry\x1b[0m this", "2 1", false},
		{"true gray", "\x1b[38;2;132;132;132mTry this\x1b[0m", "2 1", true},
		{"gray background", "\x1b[48;5;244mTry this\x1b[0m", "2 1", false},
		{"red", "\x1b[31mTry this\x1b[0m", "2 1", false},
		{"blank draft", "   ", "5 1", false},
		{"empty", "", "2 1", true},
		{"repaint", "\x1b[2mCheck the rest\x1b[0m", "2 1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "repaint" {
				t.Setenv("ONCE", filepath.Join(dir, "once"))
			}
			t.Setenv("CURSOR", tc.cursor)
			t.Setenv("SCREEN", "───\n\x1b[39m❯ "+tc.box+"\n\x1b[38;5;244m───")
			if empty, known := boxEmpty("", "%1", "claude"); !known || empty != tc.empty {
				t.Errorf("empty %t known %t", empty, known)
			}
		})
	}
	t.Setenv("SCREEN", "topic\n» \x1b[2mTry a different solution\x1b[0m   ⠂\n  ⠐\n model · project")
	t.Setenv("CURSOR", "2 1")
	if empty, known := boxEmpty("", "%1", "codex"); !empty || !known {
		t.Error("alternate Codex hint with dots")
	}
}

func TestPrivateDraftCapture(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("SUNSTACK_HOME", dir)
	fitCommand(t, dir, "tmux", `case "$*" in *-e*) ;; *) DRAFT=words;; esac
printf 'earlier conversation\n───\n❯ \033[39m%s\n───\nlater\n' "$DRAFT"
 case "$*" in *cursor_x*) printf 'sunstack-cursor 7 2\n';; esac`)
	for i := 0; i < 7; i++ {
		t.Setenv("DRAFT", "words"+strings.Repeat("x", i*500))
		err := typeInto("", "%1", "claude", "check")
		if err == nil || strings.Contains(err.Error(), "words") || !strings.Contains(IssueText(err.Error(), nil), "draft-") {
			t.Fatalf("refusal: %v", err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "log", "draft-*.json"))
	if len(files) != 5 {
		t.Fatalf("kept %d files", len(files))
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		fi, statErr := os.Stat(path)
		var capture struct {
			Rows string
			X, Y int
		}
		if err != nil || statErr != nil || fi.Mode().Perm() != 0600 || len(b) > 16<<10 || json.Unmarshal(b, &capture) != nil || capture.X != 7 || capture.Y != 2 || !strings.Contains(capture.Rows, "\x1b[39mwords") || strings.Contains(capture.Rows, "earlier") || strings.Contains(capture.Rows, "later") {
			t.Error("missing or unsafe capture")
		}
	}
}
