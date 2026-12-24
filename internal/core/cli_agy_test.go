package core

import (
	"os"
	"path/filepath"
	"testing"
)

// What agy's screens, as captured from version 1.6.3, say of the session.
func TestAgyScreenState(t *testing.T) {
	want := map[string]string{
		"idle": "idle", "stopped": "idle", "draft-wrapped": "idle", "draft-narrow": "idle",
		"busy": "busy", "busy-draft": "busy", "subagent": "busy",
		"trust": "waiting", "trust-narrow": "waiting", "trust-short": "waiting",
		"command": "waiting", "command-narrow": "waiting", "new-file": "waiting", "edit": "waiting", "question": "waiting",
		"commands": "unknown",
	}
	files, _ := filepath.Glob("testdata/screens/agy-*.txt")
	if len(files) != len(want) {
		t.Errorf("%d screens, %d expected", len(files), len(want))
	}
	for name, state := range want {
		b, err := os.ReadFile("testdata/screens/agy-" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		if got := agyScreenState(string(b)); got != state {
			t.Errorf("%s is %s, want %s", name, got, state)
		}
	}
}
