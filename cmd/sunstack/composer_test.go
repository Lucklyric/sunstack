package main

import (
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
