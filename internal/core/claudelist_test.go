//go:build !windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Claude Code is started for its session list only when a file behind the list
// changed: a process's own, its end, or a background job's state.
func TestClaudeListFollowsItsFiles(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	starts := filepath.Join(bin, "starts")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho x >> '"+starts+"'\necho '[]'\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	write := func(rel, text string) {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755))
		must(os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o644))
	}
	asked := func(want int, when string) {
		t.Helper()
		for range 2 {
			if b, err := claudeAgents(dir); err != nil || strings.TrimSpace(string(b)) != "[]" {
				t.Fatalf("%s: %q, %v", when, b, err)
			}
		}
		b, _ := os.ReadFile(starts)
		if n := strings.Count(string(b), "x"); n != want {
			t.Errorf("%s: claude started %d times, want %d", when, n, want)
		}
	}
	own := fmt.Sprintf("sessions/%d.json", os.Getpid())
	write(own, `{"status":"idle"}`)
	asked(1, "at first")
	write(own, `{"status":"busy"}`)
	asked(2, "a session's state changed")
	write("jobs/a1/state.json", `{}`)
	asked(3, "a background job came")
	write("jobs/a1/state.json", `{"state":"done"}`)
	asked(4, "a background job's state changed")
	must(os.Remove(filepath.Join(dir, own)))
	asked(5, "a session's file went")

	claudeLists.Lock()
	l := claudeLists.of[dir]
	l.at = time.Now().Add(-2 * claudeListFor)
	claudeLists.of[dir] = l
	claudeLists.Unlock()
	asked(6, "a minute later")
}
