package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeldTypedWhitespace(t *testing.T) {
	for _, tool := range []string{"claude", "codex"} {
		screen := "› one two\n\n  model · ~/test"
		if tool == "claude" {
			screen = "──────\n❯ one two\n──────"
		}
		h := held{Line: "one two", Box: composerText(tool, screen)}
		if !unchangedBox(tool, screen, &h) || unchangedBox(tool, strings.Replace(screen, "one two", "one  two", 1), &h) {
			t.Errorf("%s: changed whitespace bypassed Enter guard", tool)
		}
	}
}

func TestHeldWriteFailure(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(Home(), "drive"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveHeld("test", "%1", held{Stage: "held", Text: "draft"}); err == nil {
		t.Fatal("ignored hold file failure")
	}
}
