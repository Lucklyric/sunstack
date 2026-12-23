package core

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The two caches of the read commands. A record's facts are read again only
// when its file changed. The connector's look serves a read and nothing
// else, and only while it is recent, newer than Sunstack's last action on a
// pane, of this version and from a connector that still runs.
func TestReadCaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", filepath.Join(home, "agents.json"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("SUNSTACK_CODEX_SCAN", "off")
	old := IssueVersion
	IssueVersion = "9.9.9"
	defer func() { IssueVersion = old }()
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	const one, two = "00000000-0000-4000-8000-0000000002a1", "00000000-0000-4000-8000-0000000002a2"
	record := func(sid string) string { return filepath.Join(home, ".claude", "projects", "demo", sid+".jsonl") }
	write := func(sid string, prompts ...string) {
		body := ""
		for _, p := range prompts {
			body += line(map[string]any{"type": "user", "cwd": home, "message": map[string]any{"role": "user", "content": p}})
		}
		must := os.MkdirAll(filepath.Dir(record(sid)), 0o755)
		if must != nil || os.WriteFile(record(sid), []byte(body), 0o600) != nil {
			t.Fatal("cannot write a record")
		}
	}
	write(one, "count the orders")
	write(two, "export the orders")
	agents := func(rows ...map[string]any) {
		b, _ := json.Marshal(rows)
		if err := os.WriteFile(filepath.Join(home, "agents.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agents()
	list := func(cached bool) map[string]*Session {
		t.Helper()
		l, err := ListSessions(SessionFilter{Detail: true, Cached: cached})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*Session{"": {LastActive: l.LiveAsOf}}
		for _, s := range l.Sessions {
			out[s.ID] = s
		}
		return out
	}
	reads := func(f func()) int64 {
		before := recordReads.Load()
		f()
		return recordReads.Load() - before
	}
	reload := func() { records.loaded = false } // as a new process: from the file

	// Record facts: read once, then only what changed.
	if n := reads(func() { list(false) }); n != 4 {
		t.Fatalf("the first list read %d facts, want the head and the last lines of two records", n)
	}
	if st, err := os.Stat(cacheFile("records.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the record facts file: %v %v", st, err)
	}
	reload()
	if n := reads(func() { list(false) }); n != 0 {
		t.Errorf("unchanged records were read again: %d reads", n)
	}
	write(one, "count the orders", "and the refunds")
	reload()
	var rows map[string]*Session
	if n := reads(func() { rows = list(false) }); n != 2 || rows[one].LastPrompt != "and the refunds" || rows[two].LastPrompt != "export the orders" {
		t.Errorf("a changed record: %d reads, %+v", n, rows[one])
	}
	// The prompt count, which reads the whole record, is kept the same way.
	for i, want := range []int64{2, 0} { // the model and the count, then nothing
		if n := reads(func() {
			if d, err := SessionFacts(one, true); err != nil || *d.Prompts != 2 {
				t.Errorf("prompts: %+v %v", d, err)
			}
		}); n != want {
			t.Errorf("session facts, call %d: %d reads, want %d", i+1, n, want)
		}
	}
	// A broken file and another version are ignored and written again.
	for _, breakIt := range []func(){
		func() { os.WriteFile(cacheFile("records.json"), []byte("{broken"), 0o600) },
		func() { IssueVersion = "9.9.10" },
	} {
		breakIt()
		reload()
		if n := reads(func() { rows = list(false) }); n != 4 || rows[one].LastPrompt != "and the refunds" {
			t.Errorf("a cache that cannot be used: %d reads, %+v", n, rows[one])
		}
	}

	// The live look. Session one runs; the look below says nothing runs.
	agents(map[string]any{"pid": os.Getpid(), "sessionId": one, "cwd": home, "kind": "interactive", "status": "busy"})
	if rows = list(true); rows[one].State != "active" || rows[""].LastActive != "" {
		t.Fatalf("with no look kept, a read looks itself: %+v", rows[one])
	}
	plant := func(began time.Time) { saveLiveLook(began, nil, nil, nil) }
	plant(time.Now())
	if st, err := os.Stat(cacheFile("live.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the look's file: %v %v", st, err)
	}
	if rows = list(true); rows[one].State != "not_running" || rows[""].LastActive == "" {
		t.Errorf("a read uses the kept look and says so: %+v, as of %q", rows[one], rows[""].LastActive)
	}
	if d, err := SessionRead(one, false, false); err != nil || d.State != "not_running" || d.LiveAsOf == "" {
		t.Errorf("a read of one session uses it too: %+v %v", d, err)
	}
	// --fresh, and everything that acts, look themselves: a kept look that
	// says a running session does not run opens no way to resume it.
	if rows = list(false); rows[one].State != "active" || rows[one].Reach != "next_prompt" || rows[""].LastActive != "" {
		t.Errorf("--fresh: %+v", rows[one])
	}
	if d, err := SessionFacts(one, false); err != nil || d.State != "active" || d.Reach == "resume" || d.LiveAsOf != "" {
		t.Errorf("the facts an action decides by: %+v %v", d, err)
	}
	if all, _ := ScanSessions(); len(all) != 1 || all[0].SessionID != one {
		t.Errorf("the scan of an action: %+v", all)
	}
	// A look is not used when it is old, from the future, of another
	// version, from a connector that is gone, or older than Sunstack's last
	// action on a pane.
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Skip("no true command")
	}
	rewrite := func(change func(*liveLook)) {
		var l liveLook
		data, _ := os.ReadFile(cacheFile("live.json"))
		if json.Unmarshal(data, &l) != nil {
			t.Fatal("the look's file cannot be read")
		}
		change(&l)
		writeCache("live.json", l)
	}
	for name, spoil := range map[string]func(){
		"old":            func() { plant(time.Now().Add(-LiveMaxAge - time.Second)) },
		"future":         func() { plant(time.Now().Add(time.Minute)) },
		"version":        func() { rewrite(func(l *liveLook) { l.Sunstack = "0.0.1" }) },
		"format":         func() { rewrite(func(l *liveLook) { l.V = cacheVersion + 1 }) },
		"writer gone":    func() { rewrite(func(l *liveLook) { l.PID, l.Started = gone.Process.Pid, "" }) },
		"broken":         func() { os.WriteFile(cacheFile("live.json"), []byte("{broken"), 0o600) },
		"after a change": func() { time.Sleep(5 * time.Millisecond); TmuxArgs("", "send-keys") },
	} {
		plant(time.Now())
		if rows = list(true); rows[one].State != "not_running" {
			t.Fatalf("%s: the look was not used before it was spoiled", name)
		}
		spoil()
		if rows = list(true); rows[one].State != "active" || rows[""].LastActive != "" {
			t.Errorf("%s: the look was used: %+v, as of %q", name, rows[one], rows[""].LastActive)
		}
		os.Remove(cacheFile("live-after"))
	}

	// A reader that follows the changes gets every look: this session was
	// there, though Sunstack typed somewhere since. The state now is another
	// question.
	saveLiveLook(time.Now(), []*HostSession{{Tool: "claude", SessionID: one, Status: "busy", Cwd: home}}, nil, nil)
	time.Sleep(5 * time.Millisecond)
	TmuxArgs("", "send-keys")
	if _, _, ok := LookHere(nil, time.Time{}, false, false); ok {
		t.Error("a look from before a change was given as the state now")
	}
	if l, _, ok := LookHere(nil, time.Time{}, false, true); !ok || len(l.Sessions) != 1 || l.Sessions[0].State != "active" {
		t.Errorf("a change was lost with the look that showed it: %v %+v", ok, l.Sessions)
	}
	os.Remove(cacheFile("live-after"))

	// What a look holds comes back whole: the panes and proofs, the record
	// paths, the unlisted windows and the facts about held Codex threads.
	in := []*HostSession{{Tool: "codex", SessionID: two, PID: 7, Status: "idle", Reach: "nudge", Pane: "%3", Where: "demo:1.2", PaneProof: "screen", Cwd: home,
		socket: "/run/demo.sock", window: "@4", starter: &SessionLink{SessionID: one, Name: "kite"}, Dup: []string{"%3", "%5"}, Transcript: record(two), ConfigDir: "/x", SameAgent: 2}}
	issues := []ScanIssue{{Pane: "%9", PID: 8, Reason: "ambiguous_thread", Folder: home, Compare: "several_match", VisiblePrompts: 2, Candidates: []ThreadCandidate{{ID: two, Record: record(two), Matched: 1}}}}
	facts := codexFacts{open: map[string]bool{record(two): true}, loose: map[string]bool{home: true}}
	publishCodexFacts(facts)
	saveLiveLook(time.Now(), in, []string{"a note"}, issues)
	publishCodexFacts(codexFacts{})
	out, notes, gotIssues, _, ok := cachedLook()
	if !ok || !reflect.DeepEqual(out, in) || !reflect.DeepEqual(notes, []string{"a note"}) || !reflect.DeepEqual(gotIssues, issues) || !reflect.DeepEqual(codexFactsNow(), facts) {
		t.Errorf("the look came back changed: ok %v\n%s\n%s", ok, fmt.Sprintf("%+v", out[0]), fmt.Sprintf("%+v", in[0]))
	}
}
