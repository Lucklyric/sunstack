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

// A grant is the user's yes to one session for one task. The user gives it
// in a terminal; a session cannot give itself one, acts inside it without
// asking again, is refused outside it with the line that would widen it,
// and has none once it ended: by the user, by its time, by /clear, or when
// the session's process is gone. A fork is another session and has none.
func TestGrant(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	own, other, third := t.TempDir(), t.TempDir(), t.TempDir()
	other, _ = filepath.EvalSymlinks(other)
	const asker, fork, target, far = "00000000-0000-4000-8000-0000000000c1", "00000000-0000-4000-8000-0000000000c2", "00000000-0000-4000-8000-0000000000c3", "00000000-0000-4000-8000-0000000000c4"
	// The asking session's CLI process is this test's; the others run as
	// plain processes with no tmux pane.
	live := func() *exec.Cmd {
		c := exec.Command("sleep", "300")
		must(t, c.Start())
		t.Cleanup(func() { _ = c.Process.Kill(); _, _ = c.Process.Wait() })
		return c
	}
	a, b := live(), live()
	entry := func(pid int, sid, cwd string) map[string]any {
		return map[string]any{"pid": pid, "sessionId": sid, "cwd": cwd, "kind": "interactive", "status": "idle"}
	}
	gone := live()
	claudeList(t, env, entry(os.Getpid(), asker, own), entry(a.Process.Pid, target, other), entry(b.Process.Pid, far, third), entry(gone.Process.Pid, fork, own))
	user := func(args ...string) result { return sh(t, own, env, args...) }
	as := func(sid string, args ...string) result {
		return sh(t, own, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid), args...)
	}
	refused := func(r result, reason string, wants ...string) {
		t.Helper()
		if r.code != 4 || !strings.Contains(r.stderr, reason+": ") {
			t.Fatalf("want %s, got exit %d %s%s", reason, r.code, r.out, r.stderr)
		}
		requireContains(t, r.stderr, wants...)
	}
	give := func(sid string, args ...string) string {
		t.Helper()
		r := user(append([]string{"grant", sid, "--json"}, args...)...)
		expect(t, r, 0, "give a grant")
		var g struct{ ID string }
		must(t, json.Unmarshal([]byte(r.out), &g))
		return g.ID
	}

	// The user needs none. A session outside its own folder does.
	expect(t, user("send", target, "from the user"), 0, "the user sends with no grant")
	refused(as(asker, "send", target, "status?"), "no_grant", "the user runs in a terminal: sunstack grant "+asker, "--to "+target, "--kinds send")
	// It cannot give itself one the normal way, and --ask writes nothing.
	r := as(asker, "grant", asker, "--task", "review billing", "--to", other, "--kinds", "send")
	if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Fatalf("a session gave itself a grant: exit %d %s%s", r.code, r.out, r.stderr)
	}
	r = as(asker, "grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send")
	expect(t, r, 0, "grant --ask")
	requireContains(t, r.out, "No grant was given", `sunstack grant `+asker+` --task "review billing" --to folder:`+other+` --kinds send`)
	requireContains(t, user("grant").out, "no live grants")

	id := give(asker, "--task", "review billing", "--to", other, "--kinds", "send")
	// Inside it: no asking again. The grant is named on each use.
	refused(as(asker, "send", target, "status?"), "no_grant", "covers it: name it with --grant "+id)
	expect(t, as(asker, "send", target, "status?", "--grant", id), 0, "a send inside the grant")
	expect(t, as(asker, "send", target, "and the totals?", "--grant", id), 0, "a second send inside the grant")
	// Outside it: another folder, and a session that is not the one it was given to.
	refused(as(asker, "send", far, "status?", "--grant", id), "out_of_scope", "covers folder:"+other, "--to folder:"+other+","+far)
	refused(as(fork, "send", target, "status?", "--grant", id), "no_grant", "given to another session", "sunstack grant "+fork)
	requireContains(t, user("grant").out, id, `"review billing"`, "send: folder:"+other, "2 use(s)")
	log, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "log", "grants.jsonl"))
	must(t, err)
	requireContains(t, string(log), `"event":"given","grant":"`+id+`"`, `"event":"used","grant":"`+id+`","session":"`+asker+`","kind":"send"`, `"result":"out_of_scope"`, `"result":"no_grant"`)
	if strings.Contains(string(log), "status?") {
		t.Errorf("the grant log holds message text: %s", log)
	}

	// It ends: by the user.
	if r := as(fork, "grant", "end", id); r.code == 0 {
		t.Errorf("another session ended the grant: %s", r.out)
	}
	expect(t, user("grant", "end", id), 0, "the user ends it")
	refused(as(asker, "send", target, "status?", "--grant", id), "expired", "the user ended it", "sunstack grant "+asker)
	// By its time.
	id = give(asker, "--task", "review billing", "--to", other, "--kinds", "send", "--for", "1h")
	path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "grants", id+".json")
	raw, err := os.ReadFile(path)
	must(t, err)
	var rec map[string]any
	must(t, json.Unmarshal(raw, &rec))
	rec["until"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	raw, _ = json.Marshal(rec)
	must(t, os.WriteFile(path, raw, 0o600))
	refused(as(asker, "send", target, "status?", "--grant", id), "expired", "its time is over")
	// By /clear in the session's CLI process: the session hook closes it.
	// A compaction keeps it.
	id = give(asker, "--task", "review billing", "--to", other, "--kinds", "send")
	hook := func(source string) {
		t.Helper()
		c := exec.Command(bin, "hook")
		c.Dir, c.Env = own, append(cleanEnv(), env...)
		c.Stdin = strings.NewReader(`{"session_id":"00000000-0000-4000-8000-0000000000c9","cwd":"` + own + `","hook_event_name":"SessionStart","source":"` + source + `"}`)
		must(t, c.Run())
	}
	hook("compact")
	expect(t, as(asker, "send", target, "after a compaction", "--grant", id), 0, "a grant after a compaction")
	hook("clear")
	refused(as(asker, "send", target, "status?", "--grant", id), "expired", "the session was cleared")
	// By the session's process ending.
	id = give(fork, "--task", "review billing", "--to", other, "--kinds", "send")
	expect(t, as(fork, "send", target, "status?", "--grant", id), 0, "a send while the session runs")
	must(t, gone.Process.Kill())
	_, _ = gone.Process.Wait()
	refused(as(fork, "send", target, "status?", "--grant", id), "expired", "the session it was given to ended")
	requireContains(t, user("grant", "--all").out, "(user)", "(time)", "(clear)", "(process)")
	// What no grant covers is refused when one is asked for.
	if r := user("grant", asker, "--task", "x", "--to", other, "--kinds", "update"); r.code != 2 || !strings.Contains(r.stderr, "stay outside any grant") {
		t.Errorf("a grant for update: exit %d %s", r.code, r.stderr)
	}
}
