package main

import (
	"encoding/json"
	"os"
	"os/exec"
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

	before, none, noneJSON := strings.SplitN(user("org"), "\n", 2)[0], user("org", "--attention"), user("org", "--attention", "--json")
	if !strings.HasSuffix(before, ": nothing") || strings.Contains(none, "grant") || strings.Contains(noneJSON, "grant") {
		t.Errorf("with no grants: %s\n%s\n%s", before, none, noneJSON)
	}
	// The first grant of this log is slow: its ps takes more than a second, so
	// the record's time and the time its line is written differ. While the lock
	// for that line is prepared, ps notes the records that can be seen.
	ps, err := exec.LookPath("ps")
	must(t, err)
	slow, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
	must(t, os.WriteFile(filepath.Join(slow, "ps"), []byte("#!/bin/sh\nif ls -d '"+filepath.Join(home, "log")+"'/.grants.lock.new.* >/dev/null 2>&1; then ls '"+home+"' '"+filepath.Join(home, "grants")+"' >'"+seen+"' 2>/dev/null; else sleep 1.1; fi\nexec '"+ps+"' \"$@\"\n"), 0o755))
	r := sh(t, dir, append(append([]string{}, env...), "PATH="+slow+string(os.PathListSeparator)+os.Getenv("PATH")), "grant", kite, "--task", "review billing", "--to", "team:billing", "--kinds", "send,drive", "--json")
	expect(t, r, 0, "give a grant")
	var given struct{ ID string }
	must(t, json.Unmarshal([]byte(r.out), &given))
	if at := string(read(seen)); !strings.Contains(at, "log") || strings.Contains(at, given.ID) {
		t.Errorf("the record can be seen before the log has its line: %q", at)
	}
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

	// The overview lists it, apart from what waits on the user.
	type item struct {
		Tier, Text, Do string
		Grant          *struct{ ID, Session, Task, Via, Until, Log string }
	}
	overview := func(id string) (row *item, needs int) {
		t.Helper()
		var items []item
		must(t, json.Unmarshal([]byte(user("org", "--attention", "--json")), &items))
		for _, it := range items {
			switch {
			case it.Grant != nil && it.Grant.ID == id && it.Tier == "grant":
				row = &it
			case strings.Contains(it.Text, id):
				needs++
			}
		}
		return row, needs
	}
	needsYou := func() string { return strings.SplitN(user("org"), "\n", 2)[0] }
	const listing = "Live grants on this host: "
	want("given", given.ID, "logged", "")
	if row, needs := overview(given.ID); row == nil || needs != 0 || row.Do != "sunstack grant end "+given.ID || row.Grant.Session != kite || row.Grant.Task != "review billing" || row.Grant.Via != "terminal" || row.Grant.Log != "logged" {
		t.Errorf("a logged grant in the overview: %+v, %d item(s) for the user", row, needs)
	}
	requireContains(t, user("org", "--attention"), listing+"1 ", given.ID+"  session "+kite+`  "review billing"  drive,send: team:billing  given in terminal, since `, "0 use(s)\n   end it: sunstack grant end "+given.ID+"\n")
	if got := needsYou(); got != before {
		t.Errorf("a logged grant changed the count: %q, was %q", got, before)
	}
	forge("gforged", nil)
	if row, needs := overview("gforged"); row == nil || needs != 1 || row.Grant.Log != "not_in_log" {
		t.Errorf("a forged grant in the overview: %+v, %d item(s) for the user", row, needs)
	}
	requireContains(t, user("org", "--attention"), listing+"2 ", "0 use(s), not in the log\n   end it: sunstack grant end gforged\n")
	if got := needsYou(); !strings.Contains(got, "1 thing(s)") {
		t.Errorf("a forged grant is not counted: %q", got)
	}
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
	if row, needs := overview("gforged"); row == nil || needs != 0 || needsYou() != before {
		t.Errorf("an unreadable log implies a forgery: %+v, %d item(s) for the user", row, needs)
	}
	must(t, os.Remove(log))
	want("missing", given.ID, "log_unreadable", ", the log cannot be read")
	write(log, lines)
	// An ended grant is not looked up.
	user("grant", "end", "gforged")
	if out := user("grant", "--all"); !strings.Contains(out, "gforged") || strings.Contains(out, "not in the log") {
		t.Errorf("after the end: %s", out)
	}
	if row, _ := overview("gforged"); row != nil || strings.Contains(user("org", "--attention"), "gforged") {
		t.Error("an ended grant is still in the overview")
	}
	user("grant", "end", given.ID)
	if a, b := user("org", "--attention"), user("org", "--attention", "--json"); a != none || b != noneJSON {
		t.Errorf("with every grant ended, the overview is not what it was:\n%s\n%s", a, b)
	}
}
