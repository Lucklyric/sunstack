package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The live grants say whether the log has the line that gave them: a record
// written by hand has none. When the log cannot tell, that is said instead.
func TestGrantInLog(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	dir := t.TempDir()
	const kite = "00000000-0000-4000-8000-0000000000e1"
	claudeList(t, env, map[string]any{"pid": os.Getpid(), "sessionId": kite, "cwd": dir, "kind": "interactive", "status": "idle"})
	user := func(args ...string) string {
		t.Helper()
		r := sh(t, dir, env, args...)
		expect(t, r, 0, strings.Join(args, " "))
		return r.out
	}
	home := envValue(env, "SUNSTACK_HOME")
	log, old := filepath.Join(home, "log", "grants.jsonl"), filepath.Join(home, "log", "grants.1.jsonl")
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		must(t, err)
		return b
	}
	write := func(path string, b []byte) { t.Helper(); must(t, os.WriteFile(path, b, 0o600)) }

	var given struct{ ID string }
	must(t, json.Unmarshal([]byte(user("grant", kite, "--task", "review billing", "--to", "team:billing", "--kinds", "send,drive", "--json")), &given))
	record := filepath.Join(home, "grants", given.ID+".json")
	// forge writes a copy of the record with some fields changed.
	forge := func(id string, change map[string]any) {
		t.Helper()
		var rec map[string]any
		must(t, json.Unmarshal(read(record), &rec))
		rec["id"] = id
		for k, v := range change {
			rec[k] = v
		}
		b, _ := json.Marshal(rec)
		write(filepath.Join(home, "grants", id+".json"), b)
	}
	// marks is the log's word on each live grant, in --json.
	marks := func() map[string]string {
		t.Helper()
		var got struct{ Grants []struct{ ID, Log string } }
		must(t, json.Unmarshal([]byte(user("grant", "--json")), &got))
		out := map[string]string{}
		for _, g := range got.Grants {
			out[g.ID] = g.Log
		}
		return out
	}
	want := func(what, id, code, text string) {
		t.Helper()
		if got := marks()[id]; got != code {
			t.Errorf("%s: %s is %q, want %q", what, id, got, code)
		}
		for _, line := range strings.Split(user("grant"), "\n") {
			if strings.HasPrefix(line, id) && !strings.HasSuffix(line, "use(s)"+text) {
				t.Errorf("%s: %s", what, line)
			}
		}
	}

	want("given", given.ID, "logged", "")
	forge("gforged", nil)
	want("written by hand", "gforged", "not_in_log", ", not in the log")
	want("beside a forged one", given.ID, "logged", "")
	// A logged grant whose scope was changed by hand is not the one given.
	whole := read(record)
	forge(given.ID, map[string]any{"targets": []string{"all-hosts"}})
	want("widened by hand", given.ID, "not_in_log", ", not in the log")
	write(record, whole)
	// The line that gave it moved to the older file, and then went away.
	lines := read(log)
	write(old, lines)
	later, _ := json.Marshal(map[string]string{"at": time.Now().Add(time.Minute).UTC().Format(time.RFC3339), "event": "refused"})
	write(log, append(later, '\n'))
	want("rotated", given.ID, "logged", "")
	want("rotated", "gforged", "not_in_log", ", not in the log")
	must(t, os.Remove(old))
	want("rotated past it", given.ID, "log_starts_later", ", the log does not go back to its start")
	want("rotated past it", "gforged", "log_starts_later", ", the log does not go back to its start")
	// A damaged line may be the one that gave it; so may a log that is gone.
	write(log, append([]byte("{\"at\":\n"), lines...))
	want("damaged", "gforged", "log_unreadable", ", the log cannot be read")
	must(t, os.Remove(log))
	must(t, os.Mkdir(log, 0o700))
	want("unreadable", given.ID, "log_unreadable", ", the log cannot be read")
	must(t, os.Remove(log))
	want("missing", given.ID, "log_unreadable", ", the log cannot be read")
	write(log, lines)
	// An ended grant is not looked up.
	user("grant", "end", "gforged")
	if out := user("grant", "--all"); !strings.Contains(out, "gforged") || strings.Contains(out, "not in the log") {
		t.Errorf("after the end: %s", out)
	}
}
