package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --turns counts exchanges: a prompt and the replies after it.
func TestChatTurnsCountsExchanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var lines []string
	add := func(role, text string) {
		e := map[string]any{"type": role, "message": map[string]any{"role": role, "content": []any{map[string]any{"type": "text", "text": text}}}}
		if role == "user" {
			e["message"] = map[string]any{"role": role, "content": text}
		}
		b, _ := json.Marshal(e)
		lines = append(lines, string(b))
	}
	// A reply whose prompt is not in the transcript's part read, two
	// prompts in a row, and a last prompt with no reply yet.
	add("assistant", "r0")
	add("user", "p1")
	add("assistant", "r1a")
	add("assistant", "r1b")
	add("user", "p2")
	add("user", "p3")
	add("assistant", "r3")
	add("user", "p4")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	said := func(n int) string {
		var out []string
		for _, turn := range ChatTurns(path, "claude", n) {
			out = append(out, turn.Text)
		}
		return strings.Join(out, " ")
	}
	for n, want := range map[int]string{
		1:  "p4",
		2:  "p3 r3 p4",
		3:  "p2 p3 r3 p4",
		4:  "p1 r1a r1b p2 p3 r3 p4",
		10: "r0 p1 r1a r1b p2 p3 r3 p4",
	} {
		if got := said(n); got != want {
			t.Errorf("--turns %d: %q, want %q", n, got, want)
		}
	}
}
