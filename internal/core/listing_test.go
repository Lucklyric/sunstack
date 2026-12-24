package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A record is found the moment it is there, where it is now, also when its
// folder was listed before: a new session, one that moved to another folder,
// one in a new folder. A folder that did not change is not read again.
func TestRecordsFoundAtOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, "sunstack"))
	projects := filepath.Join(home, ".claude", "projects")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	// settle makes a folder one that has not changed for long.
	settle := func(dirs ...string) {
		for _, d := range dirs {
			must(os.Chtimes(d, old, old))
			dirNames(d)
		}
	}
	kite, billing := filepath.Join(projects, "-work-kite"), filepath.Join(projects, "-work-billing")
	must(os.MkdirAll(kite, 0o755))
	must(os.MkdirAll(billing, 0o755))
	const a, b, c = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2", "00000000-0000-4000-8000-0000000000a3"
	put := func(dir, sid string) string {
		p := filepath.Join(dir, sid+".jsonl")
		must(os.WriteFile(p, []byte(`{"type":"user","cwd":"/work"}`+"\n"), 0o600))
		return p
	}
	check := func(what, sid, want string) {
		t.Helper()
		if got := claudeTranscriptIn("", sid); got != want {
			t.Errorf("%s: transcript %q, want %q", what, got, want)
		}
		rows, _ := claudeRecords(nil, false)
		path := ""
		for _, r := range rows {
			if r.ID == sid {
				path = r.path
			}
		}
		if path != want {
			t.Errorf("%s: record %q, want %q", what, path, want)
		}
	}
	settle(projects, kite, billing)
	check("nothing yet", a, "")
	first := put(kite, a)
	check("a new session", a, first)
	settle(projects, kite, billing)
	moved := filepath.Join(billing, a+".jsonl")
	must(os.Rename(first, moved))
	check("a session that moved", a, moved)
	settle(projects, kite, billing)
	fresh := filepath.Join(projects, "-work-demo")
	must(os.Mkdir(fresh, 0o755))
	check("a new folder", b, "")
	check("its first session", b, put(fresh, b))
	settle(projects, kite, billing, fresh)
	must(os.Remove(moved))
	check("a session whose record is gone", a, "")

	// Two changes within one tick of the clock leave the same time.
	tick := time.Now()
	must(os.Chtimes(kite, tick, tick))
	dirNames(kite)
	last := put(kite, c)
	must(os.Chtimes(kite, tick, tick))
	check("a change that the time does not show", c, last)

	// A folder put back from a copy can have an older time than before.
	const d = "00000000-0000-4000-8000-0000000000a4"
	settle(kite)
	back := put(kite, d)
	must(os.Chtimes(kite, old.Add(-time.Hour), old.Add(-time.Hour)))
	check("an older time", d, back)

	sessions := filepath.Join(home, "codex", "sessions")
	day := filepath.Join(sessions, "2026", "12", "01")
	must(os.MkdirAll(day, 0o755))
	settle(sessions, filepath.Dir(filepath.Dir(day)), filepath.Dir(day), day)
	rollout := func(day, sid string) string {
		must(os.MkdirAll(day, 0o755))
		p := filepath.Join(day, "rollout-2026-12-01T10-00-00-"+sid+".jsonl")
		must(os.WriteFile(p, []byte("{}\n"), 0o600))
		return p
	}
	if got := codexRecordIn(filepath.Join(home, "codex"), a); got != "" {
		t.Errorf("no thread yet: %q", got)
	}
	one, two := rollout(day, a), rollout(filepath.Join(sessions, "2026", "12", "02"), b)
	if x, y := codexRecordIn(filepath.Join(home, "codex"), a), codexRecordIn(filepath.Join(home, "codex"), b); x != one || y != two {
		t.Errorf("new threads: %q and %q", x, y)
	}

	settle(fresh)
	must(os.Chmod(fresh, 0o300)) // it cannot be read, and need not be
	defer os.Chmod(fresh, 0o755)
	if got := dirNames(fresh); len(got) != 1 {
		t.Errorf("a folder that did not change was read again: %v", got)
	}
}
