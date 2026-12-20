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
	// The older views never call it closed, and name it as a candidate.
	if org := sh(t, p, s.env, "org", "--json"); strings.Contains(org.out, `"session_id": "`+held) || !strings.Contains(org.out, `"id": "`+held) {
		t.Errorf("org on a thread that may run:\n%s", org.out)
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
	// The subagent thread is no row: it shows on its parent, on request.
	var parent core.SessionDetail
	must(t, json.Unmarshal([]byte(sh(t, p, s.env, "session", held, "--json").out), &parent))
	if len(parent.Subagents) != 1 || parent.Subagents[0].ID != child || parent.Origin != "cli" || parent.PaneReason != "not_running" {
		t.Errorf("the parent thread's facts: %+v", parent)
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

// One session on request: its facts, then its recent prompts and replies,
// then a range of its transcript. The pane is one more fact, with a reason
// when there is none, and claim tokens never show.
func TestSessionDetail(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	home := envValue(s.env, "HOME")
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	const sid, other = "00000000-0000-4000-8000-0000000000c1", "00000000-0000-4000-8000-0000000000d2"
	path := filepath.Join(home, ".claude", "projects", "billing", sid+".jsonl")
	must(t, os.MkdirAll(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents"), 0o755))
	body := line(map[string]any{"type": "custom-title", "customTitle": "kite", "sessionId": sid})
	for i := 1; i <= 3; i++ {
		prompt := fmt.Sprintf("prompt %d", i)
		if i == 2 {
			prompt = "run sunstack check --token abc123def456"
		}
		body += line(map[string]any{"type": "user", "cwd": p, "message": map[string]any{"role": "user", "content": prompt}})
		body += line(map[string]any{"type": "user", "cwd": p, "message": map[string]any{"role": "user", "content": "<system-reminder>not the user</system-reminder>"}})
		body += line(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "model": "model-demo", "content": []map[string]any{{"type": "text", "text": fmt.Sprintf("reply %d", i)}}}})
	}
	must(t, os.WriteFile(path, []byte(body), 0o600))
	must(t, os.WriteFile(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "agent-a1.jsonl"), []byte(line(map[string]any{"type": "user"})), 0o600))
	must(t, os.WriteFile(filepath.Join(home, ".claude", "projects", "billing", other+".jsonl"), []byte(line(map[string]any{"type": "user", "cwd": p, "message": map[string]any{"role": "user", "content": "x"}})), 0o600))
	claudeList(t, s.env)

	var d core.SessionDetail
	r := sh(t, p, s.env, "session", sid, "--json")
	expect(t, r, 0, "session facts")
	must(t, json.Unmarshal([]byte(r.out), &d))
	if d.ID != sid || d.State != "not_running" || d.Name != "kite" || d.Origin != "cli" || d.Folder != p ||
		d.Pane != "" || d.PaneReason != "not_running" || d.Model != "model-demo" || d.Prompts != 3 ||
		d.Resume != "sunstack reopen "+sid || d.Record != path || d.Bytes == 0 || d.TeamRoot == "" ||
		len(d.Subagents) != 1 || d.Subagents[0].ID != "agent-a1" || d.Subagents[0].State != "not_running" {
		t.Fatalf("facts: %+v", d)
	}
	// By name and by the start of the ID; refusals carry a reason.
	for _, ref := range []string{"kite", sid[:36-1]} {
		if r := sh(t, p, s.env, "session", ref, "--json"); r.code != 0 || !strings.Contains(r.out, sid) {
			t.Errorf("session %s: exit %d %s", ref, r.code, r.out)
		}
	}
	if r := sh(t, p, s.env, "session", sid[:30], "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"ambiguous"`) {
		t.Errorf("a prefix of two sessions: exit %d %s", r.code, r.out)
	}
	if r := sh(t, p, s.env, "session", "nobody", "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"not_found"`) {
		t.Errorf("an unknown session: exit %d %s", r.code, r.out)
	}
	text := sh(t, p, s.env, "session", sid)
	requireContains(t, text.out, "state        not_running", "pane         none (not_running)", "resume       sunstack reopen "+sid, "3 prompts", "subagents    1")

	// The last prompts and replies, with the token masked.
	var turns core.SessionTurns
	r = sh(t, p, s.env, "session", sid, "--chat", "--turns", "2", "--json")
	expect(t, r, 0, "session --chat")
	must(t, json.Unmarshal([]byte(r.out), &turns))
	if len(turns.Turns) != 4 || turns.Turns[0].Text != "run sunstack check --token ****" || turns.Turns[3].Text != "reply 3" || strings.Contains(r.out, "abc123def456") || strings.Contains(r.out, "system-reminder") {
		t.Fatalf("chat: %s", r.out)
	}
	// A range of the whole record, numbered from 1.
	r = sh(t, p, s.env, "session", sid, "--transcript", "--from", "2", "--to", "4", "--json")
	expect(t, r, 0, "session --transcript")
	turns = core.SessionTurns{}
	must(t, json.Unmarshal([]byte(r.out), &turns))
	if turns.Total != 6 || turns.From != 2 || turns.To != 4 || len(turns.Turns) != 3 || turns.Turns[0].Text != "reply 1" || turns.Turns[1].Text != "run sunstack check --token ****" || strings.Contains(r.out, "abc123def456") {
		t.Fatalf("range: %s", r.out)
	}
	requireContains(t, sh(t, p, s.env, "session", sid, "--transcript").out, "entries 1 to 6 of 6", "› prompt 1", "reply 3")
	expect(t, sh(t, p, s.env, "session", sid, "--chat", "--transcript"), 2, "--chat with --transcript")
	expect(t, sh(t, p, s.env, "session", sid, "--from", "2"), 2, "--from without --transcript")
	expect(t, sh(t, p, s.env, "session"), 2, "no session named")

	// A session that runs in a pane: the pane is a fact of it.
	w := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
	expect(t, sh(t, p, s.env, "drive", w, "hello"), 0, "a turn in the pane")
	live := sessionList(t, p, s.env, "--state", "idle,active")
	if len(live.Sessions) != 1 {
		t.Fatalf("live sessions: %+v", live.Sessions)
	}
	r = sh(t, p, withTTYs(t, s.env), "session", live.Sessions[0].ID, "--json")
	expect(t, r, 0, "facts of a running session")
	d = core.SessionDetail{}
	must(t, json.Unmarshal([]byte(r.out), &d))
	if d.Pane != w || d.Where == "" || d.PaneReason != "" || d.Resume != "" || d.Prompts != 1 {
		t.Fatalf("running session: %+v", d)
	}
}
