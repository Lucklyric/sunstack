package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The recently closed sessions come from the prompt histories: newest
// first, not open, with a transcript on this host, ended within 7 days.
func TestRecentClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", filepath.Join(home, "agents.json"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("SUNSTACK_CODEX_SCAN", "")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	write := func(path string, lines ...string) {
		must(os.MkdirAll(filepath.Dir(path), 0o755))
		must(os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	}
	transcript := func(sid, project, prompt string, age time.Duration) {
		path := filepath.Join(home, ".claude", "projects", notSlug.ReplaceAllString(project, "-"), sid+".jsonl")
		write(path, line(map[string]any{"type": "user", "cwd": project, "message": map[string]any{"role": "user", "content": prompt}}))
		at := now.Add(-age)
		must(os.Chtimes(path, at, at))
	}
	const closed, open, old, gone = "00000000-0000-4000-8000-000000000041", "00000000-0000-4000-8000-000000000042", "00000000-0000-4000-8000-000000000043", "00000000-0000-4000-8000-000000000044"
	transcript(closed, "/work/orchard", "export the orders", time.Hour)
	transcript(open, "/work/orchard", "still here", time.Minute)
	transcript(old, "/work/lantern", "long ago", 9*24*time.Hour)
	ms := func(age time.Duration) int64 { return now.Add(-age).UnixMilli() }
	write(filepath.Join(home, ".claude", "history.jsonl"),
		line(map[string]any{"display": "long ago", "sessionId": old, "project": "/work/lantern", "timestamp": ms(9 * 24 * time.Hour)}),
		line(map[string]any{"display": "export the orders", "sessionId": closed, "project": "/work/orchard", "timestamp": ms(2 * time.Hour)}),
		line(map[string]any{"display": "x", "sessionId": gone, "project": "/work/attic", "timestamp": ms(time.Hour)}),
		line(map[string]any{"display": "export, again", "sessionId": closed, "project": "/work/orchard", "timestamp": ms(time.Hour)}),
		line(map[string]any{"display": "still here", "sessionId": open, "project": "/work/orchard", "timestamp": ms(time.Minute)}),
	)
	// A Codex thread, filed under the day it began.
	const thread = "00000000-0000-4000-8000-000000000045"
	day := now.Add(-30 * time.Minute)
	rollout := filepath.Join(home, "codex", "sessions", day.Format("2006"), day.Format("01"), day.Format("02"), "rollout-x-"+thread+".jsonl")
	write(rollout,
		line(map[string]any{"type": "session_meta", "payload": map[string]any{"id": thread, "cwd": "/work/kite"}}),
		line(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "train the model"}}),
		line(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "agent_message", "message": "Training."}}),
	)
	write(filepath.Join(home, "codex", "history.jsonl"), line(map[string]any{"session_id": thread, "ts": day.Unix(), "text": "train the model"}))

	got := RecentClosed([]*HostSession{{SessionID: open}}, nil)
	var said []string
	for _, s := range got {
		said = append(said, s.Tool+" "+s.SessionID[len(s.SessionID)-2:]+" "+s.Cwd+" "+s.Status+" "+s.Activity.LastPrompt+" "+s.Activity.LastReply)
		if s.EndedAt == "" || s.EndedAt != s.Activity.LastActive {
			t.Errorf("%s ended at %q", s.SessionID, s.EndedAt)
		}
	}
	want := "codex 45 /work/kite closed train the model Training.|claude 41 /work/orchard closed export the orders "
	if strings.Join(said, "|") != want {
		t.Errorf("closed:\n%s\nwant\n%s", strings.Join(said, "|"), want)
	}
	// A tool whose scan was incomplete lists none: its open sessions would
	// look closed. A note about one ambiguous window does not hide the rest.
	if got := RecentClosed([]*HostSession{{SessionID: open}}, []string{"Codex sessions not listed: could not inspect codex process(es) 7 (ambiguous thread)"}); len(got) != 2 {
		t.Errorf("with one ambiguous Codex window: %d", len(got))
	}
	publishCodexFacts(codexFacts{blind: true})
	if got := RecentClosed([]*HostSession{{SessionID: open}}, nil); len(got) != 1 || got[0].Tool != "claude" {
		t.Errorf("with the Codex scan failed: %d", len(got))
	}
	publishCodexFacts(codexFacts{})
	if got := RecentClosed([]*HostSession{{SessionID: open}}, []string{"Claude Code sessions not listed: failed"}); len(got) != 1 || got[0].Tool != "codex" {
		t.Errorf("with the Claude scan failed: %d", len(got))
	}
	t.Setenv("SUNSTACK_CODEX_SCAN", "off")
	if got := RecentClosed([]*HostSession{{SessionID: open}}, nil); len(got) != 1 || got[0].Tool != "claude" {
		t.Errorf("with the Codex scan off: %d", len(got))
	}
	t.Setenv("SUNSTACK_CODEX_SCAN", "")

	// sunstack org --closed-days and --closed-max: further back, fewer rows; 0 is the default.
	t.Cleanup(func() { SetClosedLimits(0, 0) })
	ids := func() string {
		var out []string
		for _, s := range RecentClosed([]*HostSession{{SessionID: open}}, nil) {
			out = append(out, s.SessionID[len(s.SessionID)-2:])
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		days, max int
		want      string
	}{{10, 0, "45 41 43"}, {0, 1, "45"}, {10, 2, "45 41"}, {0, 0, "45 41"}} {
		SetClosedLimits(c.days, c.max)
		if got := ids(); got != c.want {
			t.Errorf("days %d, max %d: %q, want %q", c.days, c.max, got, c.want)
		}
	}
}

// The connector scans from more than one goroutine: the facts of a Codex
// scan are published whole and read under a lock.
func TestCodexFactsConcurrent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("SUNSTACK_CODEX_SCAN", "")
	done := make(chan bool)
	for i := 0; i < 4; i++ {
		go func(i int) {
			for n := 0; n < 200; n++ {
				publishCodexFacts(codexFacts{open: map[string]bool{"/x": n%2 == 0}, loose: map[string]bool{"/y": true}, blind: i%2 == 0})
				joinSessions(nil, nil, nil)
			}
			done <- true
		}(i)
	}
	for i := 0; i < 4; i++ {
		<-done
	}
	publishCodexFacts(codexFacts{})
}
