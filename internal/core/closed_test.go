package core

import (
	"encoding/json"
	"fmt"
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

// The counts another host gets name the 30 folders with the newest sessions
// that do not run, relative to the home, and one total for the rest. A
// folder past those is unknown to the reader, never 0.
func TestFolderCountsBound(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "demo")
	var rows []*Session
	for i := 0; i < 34; i++ { // newest first
		folder := filepath.Join(home, "work", fmt.Sprintf("p%02d", i))
		if i == 1 {
			folder = filepath.Join(string(filepath.Separator), "srv", "billing")
		}
		rows = append(rows, &Session{Folder: folder, State: "not_running", LastActive: fmt.Sprintf("2026-01-%02dT00:00:00Z", 40-i)})
	}
	rows = append(rows, &Session{Folder: rows[0].Folder, State: "not_running"}, &Session{Folder: rows[33].Folder, State: "not_running"},
		&Session{Folder: home, State: "idle"})
	named, rest := folderCounts(rows, home)
	if len(named) != 30 || named[0].Folder != filepath.Join("work", "p00") || named[0].NotRunning != 2 || named[1].Folder != rows[1].Folder ||
		rest == nil || rest.Folders != 4 || rest.NotRunning != 5 || rest.LastActive != rows[30].LastActive {
		t.Fatalf("named %d %+v, rest %+v", len(named), named[:2], rest)
	}
	o := &Org{SessionCounts: named, SessionCountsRest: rest, SessionCountsHome: home}
	count := func(folder string) (int, string) {
		_, total, n, why := SnapshotRows(o, "kite", SessionFilter{Folder: folder}, "no_answer", "")
		if total != 36 {
			t.Errorf("total %d for %q", total, folder)
		}
		if n == nil {
			return -1, why
		}
		return *n, why
	}
	for folder, want := range map[string]int{"": 36, rows[0].Folder: 2, rows[1].Folder: 1, rows[33].Folder: -1} {
		n, why := count(folder)
		if n != want || (n < 0) != (why == "folder_not_named") {
			t.Errorf("folder %q: %d (%s), want %d", folder, n, why, want)
		}
	}
	if _, _, n, why := SnapshotRows(&Org{}, "kite", SessionFilter{}, "no_answer", ""); n != nil || why != "no_counts" {
		t.Errorf("a snapshot with no counts: %v %s", n, why)
	}
	// A folder with what is below it: the rest may hold folders below it, so
	// the count is unknown; with every folder named it is their sum. A match
	// reads names too, which the counts do not carry.
	work := filepath.Join(home, "work")
	if _, _, n, why := SnapshotRows(o, "kite", SessionFilter{Folder: work, Below: true}, "no_answer", ""); n != nil || why != "folder_not_named" {
		t.Errorf("below, with a rest: %v %s", n, why)
	}
	o.SessionCountsRest = nil
	if _, _, n, _ := SnapshotRows(o, "kite", SessionFilter{Folder: work, Below: true}, "no_answer", ""); n == nil || *n != 30 {
		t.Errorf("below, every folder named: %v", n)
	}
	o.Free = []*FreeGroup{{Sessions: []*HostSession{{SessionID: "a", Tool: "claude", Status: "idle", Cwd: filepath.Join(work, "p00", "api"), Label: "kite"}, {SessionID: "b", Tool: "claude", Status: "idle", Cwd: work + "2"}}}}
	rows, _, n, why := SnapshotRows(o, "kite", SessionFilter{Folder: work, Below: true, Match: "KITE"}, "no_answer", "")
	if len(rows) != 1 || rows[0].ID != "a" || rows[0].Matched != "name" || n != nil || why != "match_not_counted" {
		t.Errorf("below and match on a snapshot: %+v %v %s", rows, n, why)
	}
	// A host before --group sends rows: this host counts them, merges equal
	// keys and leaves the old groups out, counted.
	groups, older, cut := ShapeGroups(append(GroupSessions(rows, []string{"tool"}), GroupSessions([]*Session{{Tool: "claude", State: "active", LastActive: "2026-01-01T00:00:00Z"}, {Tool: "codex", State: "idle", LastActive: "2020-01-01T00:00:00Z"}}, []string{"tool"})...), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), 0)
	if len(groups) != 1 || older != 1 || cut != 0 || groups[0].Sessions != 2 || groups[0].States["active"] != 1 || *groups[0].Tool != "claude" {
		t.Errorf("merged groups: %+v, older %d", groups, older)
	}
}
