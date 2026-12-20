package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

func sessionList(t *testing.T, dir string, env []string, args ...string) core.SessionList {
	t.Helper()
	r := sh(t, dir, env, append([]string{"sessions", "--json"}, args...)...)
	expect(t, r, 0, "sessions "+strings.Join(args, " "))
	var l core.SessionList
	must(t, json.Unmarshal([]byte(r.out), &l))
	return l
}

// The session list comes from the CLIs' own records: a session is a row
// whether it runs or not, with or without a tmux pane or a team. Subagent
// threads are no rows. Filters narrow it, and the older views read the same
// list.
func TestSessionsList(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	// Nothing of the machine's real homes is read.
	if l := sessionList(t, p, s.env); l.Total != 0 || len(l.Sessions) != 0 {
		t.Fatalf("an empty home lists %+v", l)
	}
	home := envValue(s.env, "HOME")
	work := filepath.Join(t.TempDir(), "billing")
	must(t, os.MkdirAll(work, 0o755))
	work, err := filepath.EvalSymlinks(work)
	must(t, err)
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	aged := func(path string, age time.Duration) {
		at := time.Now().Add(-age)
		must(t, os.Chtimes(path, at, at))
	}
	const running, old = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2"
	const held, ran, child, legacy = "00000000-0000-4000-8000-0000000000b1", "00000000-0000-4000-8000-0000000000b2", "00000000-0000-4000-8000-0000000000b3", "00000000-0000-4000-8000-0000000000b4"
	// Claude Code: one session in a turn, one that ended ten days ago and has a name.
	claude := func(sid, cwd string, lines ...string) string {
		path := filepath.Join(home, ".claude", "projects", "billing", sid+".jsonl")
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		body := strings.Join(lines, "") + line(map[string]any{"type": "user", "cwd": cwd, "entrypoint": "cli", "message": map[string]any{"role": "user", "content": "export the orders"}})
		must(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	claude(running, p)
	aged(claude(old, work, line(map[string]any{"type": "custom-title", "customTitle": "kite", "sessionId": old})), 10*24*time.Hour)
	claudeList(t, s.env, map[string]any{"pid": os.Getpid(), "sessionId": running, "cwd": p, "kind": "interactive", "status": "busy"})
	// Codex: a thread the shared writer holds open, an exec thread that
	// ended, a subagent thread, and one in the older form.
	codexHome := filepath.Join(home, ".codex")
	rollout := func(sid string, meta map[string]any) string {
		path := filepath.Join(codexHome, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+sid+".jsonl")
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(line(meta)), 0o600))
		return path
	}
	heldPath := rollout(held, map[string]any{"type": "session_meta", "payload": map[string]any{"id": held, "cwd": work, "source": "cli", "originator": "codex-tui"}})
	aged(rollout(ran, map[string]any{"type": "session_meta", "payload": map[string]any{"id": ran, "cwd": work, "source": "exec", "originator": "codex_exec"}}), time.Hour)
	rollout(child, map[string]any{"type": "session_meta", "payload": map[string]any{"id": child, "parent_thread_id": held, "cwd": work, "source": map[string]any{"subagent": map[string]any{"other": "review"}}, "originator": "codex-tui"}})
	aged(rollout(legacy, map[string]any{"id": legacy, "timestamp": "2026-01-02T03:04:05Z", "instructions": "x"}), 2*time.Hour)
	open, err := os.Open(heldPath)
	must(t, err)
	t.Cleanup(func() { open.Close() })
	// The shared writer still holds that thread. Two Codex windows work in
	// its folder and neither has a proven thread: the thread may be either's.
	writer := strconv.Itoa(os.Getpid())
	const start = " Mon Dec 7 11:01:01 2026 codex\n"
	quiet := append([]string{}, s.env...)
	windows := ""
	for i := 0; i < 2; i++ {
		// A real process in that folder stands in for a Codex window.
		w := exec.Command("sleep", "120")
		w.Dir = work
		must(t, w.Start())
		t.Cleanup(func() { w.Process.Kill(); w.Wait() })
		windows += fmt.Sprintf("%d ttys90%d%s", w.Process.Pid, i, start)
	}
	s.env = append(s.env, "SUNSTACK_CODEX_SCAN=on", "CODEX_HOME="+codexHome,
		"SUNSTACK_TEST_CODEX_WINDOWS="+writer+" ?"+start+windows, "SUNSTACK_TEST_SHARED_DIR="+work,
		"SUNSTACK_TEST_WRITER="+writer, "SUNSTACK_TEST_SHARED_FILES=f3\nn"+heldPath+"\n")
	loose := sessionList(t, p, s.env, "--state", "unknown")
	if len(loose.Sessions) != 1 || loose.Sessions[0].ID != held || loose.Sessions[0].Reason != "ambiguous_thread" {
		t.Fatalf("a held thread beside unpaired windows: %+v", loose.Sessions)
	}
	if org := sh(t, p, s.env, "org", "--json"); strings.Contains(org.out, held) {
		t.Errorf("org lists a thread that may run:\n%s", org.out)
	}
	// With no Codex window left, the file the writer still holds proves
	// nothing: the session does not run.
	s.env = append(quiet, "SUNSTACK_CODEX_SCAN=on", "CODEX_HOME="+codexHome,
		"SUNSTACK_TEST_CODEX_WINDOWS="+writer+" ?"+start, "SUNSTACK_TEST_SHARED_DIR="+work,
		"SUNSTACK_TEST_WRITER="+writer, "SUNSTACK_TEST_SHARED_FILES=f3\nn"+heldPath+"\n")

	all := sessionList(t, p, s.env)
	got := map[string]string{}
	for _, r := range all.Sessions {
		got[r.ID] = fmt.Sprintf("%s %s %s %s", r.Tool, r.State, r.Folder, r.Name)
		if r.Host == "" || r.LastActive == "" {
			t.Errorf("row without host or last activity: %+v", r)
		}
	}
	want := map[string]string{
		running: "claude active " + p + " ",
		old:     "claude not_running " + work + " kite",
		held:    "codex not_running " + work + " ",
		ran:     "codex not_running " + work + " ",
		legacy:  "codex not_running  ",
	}
	if all.Total != 5 || all.Matched != 5 || all.Cut != 0 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("total %d matched %d cut %d\n got %v\nwant %v", all.Total, all.Matched, all.Cut, got, want)
	}
	if all.Sessions[0].ID != running && all.Sessions[0].ID != held {
		t.Errorf("not newest first: %+v", all.Sessions[0])
	}
	// The row is minimal: nothing but these fields.
	raw := sh(t, p, s.env, "sessions", "--json", "--limit", "1").out
	for _, heavy := range []string{"last_prompt", "pane", "team", "agent", "export the orders", "transcript"} {
		if strings.Contains(raw, heavy) {
			t.Errorf("the row carries %q:\n%s", heavy, raw)
		}
	}
	ids := func(args ...string) string {
		var out []string
		for _, r := range sessionList(t, p, s.env, args...).Sessions {
			out = append(out, r.ID[len(r.ID)-2:])
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct{ want, args string }{
		{"b1 b2 b4 a2", "--state not_running"},
		{"a1", "--state active,idle"},
		{"a1 a2", "--tool claude"},
		{"b2", "--origin exec"},
		{"b1 b2 a2", "--folder " + work},
		{"a1", "--team " + filepath.Base(p)},
		{"b1 b2 b4 a2", "--no-team"},
		{"a2", "--no-team --tool claude --days 30 --state not_running"},
	} {
		if got := ids(strings.Fields(c.args)...); len(strings.Fields(got)) != len(strings.Fields(c.want)) || !sameSet(got, c.want) {
			t.Errorf("sessions %s: %q, want %q", c.args, got, c.want)
		}
	}
	if got := ids("--days", "7"); strings.Contains(got, "a2") || len(strings.Fields(got)) != 4 {
		t.Errorf("--days 7: %q", got)
	}
	if got := ids("--since", time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")); strings.Contains(got, "a2") || len(strings.Fields(got)) != 4 {
		t.Errorf("--since yesterday: %q", got)
	}
	// The limit cuts the oldest rows and says so.
	cut := sessionList(t, p, s.env, "--limit", "2")
	if len(cut.Sessions) != 2 || cut.Cut != 3 || cut.Matched != 5 || cut.Total != 5 {
		t.Errorf("--limit 2: %d rows, cut %d, matched %d", len(cut.Sessions), cut.Cut, cut.Matched)
	}
	text := sh(t, p, s.env, "sessions", "--limit", "2")
	expect(t, text, 0, "sessions as text")
	requireContains(t, text.out, "2 of 5 sessions", "3 more match and were cut by --limit")
	text = sh(t, p, s.env, "sessions")
	requireContains(t, text.out, work+"\n", "(no folder in the record)\n", "not_running", "kite")
	// Refusals carry a reason code.
	r := sh(t, p, s.env, "sessions", "--json", "--host", "elsewhere")
	if r.code == 0 || !strings.Contains(r.out, `"reason":"no_host"`) {
		t.Errorf("another host: exit %d, %s", r.code, r.out)
	}
	expect(t, sh(t, p, s.env, "sessions", "--state", "sleeping"), 2, "an unknown state")
	expect(t, sh(t, p, s.env, "sessions", "--team", "x", "--no-team"), 2, "--team with --no-team")

	// The older views read the same list: the ended threads are closed there.
	org := sh(t, p, s.env, "org", "--json")
	expect(t, org, 0, "org --json")
	var o struct {
		Closed []struct {
			SessionID string `json:"session_id"`
			Status    string `json:"status"`
		} `json:"closed"`
	}
	must(t, json.Unmarshal([]byte(org.out), &o))
	closed := map[string]string{}
	for _, c := range o.Closed {
		closed[c.SessionID] = c.Status
	}
	if len(closed) != 3 || closed[ran] != "closed" || closed[legacy] != "closed" || closed[held] != "closed" {
		t.Errorf("org closed: %v", closed)
	}
}

func sameSet(a, b string) bool {
	seen := map[string]int{}
	for _, x := range strings.Fields(a) {
		seen[x]++
	}
	for _, x := range strings.Fields(b) {
		seen[x]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
