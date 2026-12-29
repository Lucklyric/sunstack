package core

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Codex 0.172 writes every thread from one shared process: the pane's thread
// is the top-level rollout in its folder that began after its window, else
// the only one there; several possible threads are left unread.
func TestPickSharedRollout(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".codex")
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", "2026", "11", "30")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	other := t.TempDir()
	started := time.Date(2026, 11, 30, 5, 45, 12, 0, time.UTC)
	rollout := func(name, at, dir, source string) string {
		p := filepath.Join(day, "rollout-"+name+".jsonl")
		writeLines(t, p, `{"type":"session_meta","payload":{"id":"`+name+`","timestamp":"`+at+`","cwd":`+strconv.Quote(dir)+`,"source":`+source+`}}`)
		return p
	}
	before := rollout("before", "2026-11-30T05:40:00Z", cwd, `"cli"`)
	elsewhere := rollout("elsewhere", "2026-11-30T06:00:00Z", other, `"cli"`)
	sub := rollout("sub", "2026-11-30T06:10:00Z", cwd, `{"subagent":"review"}`)
	first := rollout("first", "2026-11-30T06:00:00Z", cwd, `"cli"`)
	side := filepath.Join(day, "rollout-side.jsonl")
	writeLines(t, side, `{"type":"session_meta","payload":{"id":"side","timestamp":"2026-11-30T06:15:00Z","cwd":`+strconv.Quote(cwd)+`,"source":"vscode","thread_source":"tui_side_chat","forked_from_id":"before"}}`)
	newer := rollout("newer", "2026-11-30T06:05:00Z", cwd, `"cli"`)
	outside := filepath.Join(t.TempDir(), "rollout-outside.jsonl")
	writeLines(t, outside, `{"type":"session_meta","payload":{"id":"x","timestamp":"2026-11-30T06:20:00Z","cwd":`+strconv.Quote(cwd)+`,"source":"cli"}}`)

	for _, c := range []struct {
		name  string
		files []string
		want  string
	}{
		{"the thread after the window started", []string{before, elsewhere, first, "/dev/null"}, first},
		{"two threads after the window: another client may own one", []string{first, newer}, ""},
		{"a subagent thread is not the session's", []string{sub, first}, first},
		{"a side chat is not the session's", []string{side, first}, first},
		{"nor beside a thread that was resumed", []string{before, side}, before},
		{"another Codex home is not this user's", []string{outside}, ""},
		{"the only thread in the folder, resumed from before the window", []string{before}, before},
		{"the same file listed twice counts once", []string{first, first}, first},
		{"only another folder's thread", []string{elsewhere}, ""},
	} {
		if got := pickSharedRollout(c.files, cwd, started); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// A named worker may have been started by hand. Its location is evidence
// only while the observed process still occupies the recorded pane.
func TestSharedRecordedIdentity(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("SUNSTACK_HOME", home)
	t.Setenv("CODEX_HOME", home)
	start := time.Date(2026, 11, 30, 5, 45, 12, 0, time.UTC)
	w := codexWindow{pid: 11, tty: "tty1", cwd: dir, started: start}
	p := paneInfo{id: "%1", socket: "demo", server: "7", label: "kite"}
	thread := filepath.Join(home, "rollout-demo.jsonl")
	id := "00000000-0000-4000-8000-000000000011"
	writeLines(t, thread, `{"type":"session_meta","payload":{"id":"`+id+`","cwd":`+strconv.Quote(dir)+`,"source":"cli"}}`)
	record := func(pane string, when time.Time) {
		RecordRan(id, Ran{Pane: pane, Name: "kite", Place: &lastPlace{
			Socket: p.socket, Server: p.server, Tool: "codex", Dir: dir, Seen: when.Format(time.RFC3339),
		}})
	}
	check := func(want string) {
		t.Helper()
		pool := codexPool{windows: []codexWindow{w}, shared: []string{thread}}
		pool.matchRecorded(map[string]paneInfo{w.tty: p})
		if got := pool.threadFor(pool.windows[0]); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	record("%2", start.Add(time.Minute))
	check("") // the other pane closed
	record(p.id, start.Add(time.Minute))
	check(thread)
	w.started = start.Add(2 * time.Minute)
	check("") // pane reused
	p.resume = id + " 12"
	check("")
	p.resume = id + " 11"
	check(thread)
}

// Two windows without their own thread in one folder: neither is guessed,
// though the shared process holds a thread there that one window alone gets.
func TestCodexPoolTwoWindowsOneFolder(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".codex")
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", "2026", "11", "30")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	started := time.Date(2026, 11, 30, 5, 45, 12, 0, time.UTC)
	thread := filepath.Join(day, "rollout-only.jsonl")
	writeLines(t, thread, `{"type":"session_meta","payload":{"id":"only","timestamp":"2026-11-30T06:00:00Z","cwd":`+strconv.Quote(cwd)+`,"source":"cli"}}`)
	one := codexWindow{pid: 1, cwd: cwd, started: started}
	alone := &codexPool{windows: []codexWindow{one}, shared: []string{thread}}
	if got := alone.threadFor(one); got != thread {
		t.Fatalf("one window in the folder: got %q, want %q", got, thread)
	}
	other := t.TempDir()
	second := filepath.Join(other, "rollout-second.jsonl")
	writeLines(t, second, `{"type":"session_meta","payload":{"id":"second","timestamp":"2026-11-30T06:00:00Z","cwd":`+strconv.Quote(cwd)+`,"source":"cli"}}`)
	alone.homes = []string{home, other}
	alone.shared = []string{second}
	if got := alone.threadFor(one); got != second {
		t.Fatalf("other configured home: got %q", got)
	}
	alone.shared = append(alone.shared, thread)
	if got, ambiguous := alone.pair(one); !ambiguous || got != "" {
		t.Fatalf("ambiguous across homes: %q, %t", got, ambiguous)
	}
	pool := &codexPool{windows: []codexWindow{one, {pid: 2, cwd: cwd, started: started}}, shared: []string{thread}}
	if got := pool.threadFor(one); got != "" {
		t.Fatalf("two windows in the folder: got %q, want none", got)
	}
}
