package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	// With no Codex window left, the writer still holds the thread: it may
	// run outside tmux or in the app, so it is not called not running.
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
		held:    "codex unknown " + work + " ",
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
	if len(parent.Subagents) != 1 || parent.Subagents[0].ID != child || parent.Origin != "cli" || parent.State != "unknown" || parent.Reason != "held_no_window" || parent.PaneReason != "no_pane" {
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
		{"b2 b4 a2", "--state not_running"},
		{"b1", "--state unknown"},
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
	// A filter that leaves one tool looks at that tool's processes only,
	// and still proves each row's state.
	for _, r := range sessionList(t, p, s.env, "--tool", "claude").Sessions {
		if r.State == "unknown" {
			t.Errorf("--tool claude left a state unproven: %+v", r)
		}
	}
	// An archived Codex thread is counted, and a row only on request.
	const stored = "00000000-0000-4000-8000-0000000000b9"
	must(t, os.MkdirAll(filepath.Join(codexHome, "archived_sessions"), 0o755))
	must(t, os.WriteFile(filepath.Join(codexHome, "archived_sessions", "rollout-2026-01-02T03-04-05-"+stored+".jsonl.zst"), []byte("compressed"), 0o600))
	if l := sessionList(t, p, s.env); l.Total != 5 || l.Archived != 1 || strings.Contains(fmt.Sprint(l.Sessions), stored) {
		t.Errorf("an archived thread by default: total %d, archived %d", l.Total, l.Archived)
	}
	requireContains(t, sh(t, p, s.env, "sessions").out, "1 archived not shown (--archived)")
	shown := sessionList(t, p, s.env, "--archived", "--tool", "codex")
	found := false
	for _, r := range shown.Sessions {
		found = found || r.ID == stored && r.Archived && r.State == "not_running" && r.Folder == ""
	}
	if !found || shown.Archived != 0 {
		t.Errorf("--archived: %+v", shown.Sessions)
	}
	if r := sh(t, p, s.env, "session", stored, "--chat", "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"archived"`) {
		t.Errorf("chat of an archived thread: exit %d %s", r.code, r.out)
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
	if len(closed) != 2 || closed[ran] != "closed" || closed[legacy] != "closed" {
		t.Errorf("org closed: %v", closed)
	}
	// Once no process holds the thread, it does not run.
	open.Close()
	released := append(append([]string{}, quiet...), "SUNSTACK_CODEX_SCAN=on", "CODEX_HOME="+codexHome,
		"SUNSTACK_TEST_CODEX_WINDOWS="+writer+" ?"+start, "SUNSTACK_TEST_SHARED_DIR="+work, "SUNSTACK_TEST_WRITER="+writer)
	if l := sessionList(t, p, released, "--state", "not_running", "--tool", "codex"); len(l.Sessions) != 3 {
		t.Errorf("a thread no process holds: %+v", l.Sessions)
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
		d.Pane != "" || d.PaneReason != "not_running" || d.Model != "model-demo" || d.Prompts != nil ||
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
	// More than one fits: refused, with the sessions that fit as rows.
	r = sh(t, p, s.env, "session", sid[:30], "--json")
	var refused struct {
		Reason     string
		Candidates []core.Session
	}
	must(t, json.Unmarshal([]byte(r.out), &refused))
	if r.code == 0 || refused.Reason != "ambiguous" || len(refused.Candidates) != 2 || refused.Candidates[0].Folder != p || refused.Candidates[0].State != "not_running" || refused.Candidates[0].LastActive == "" {
		t.Errorf("a prefix of two sessions: exit %d %s", r.code, r.out)
	}
	if r := sh(t, p, s.env, "session", sid[:30]); r.code == 0 || !strings.Contains(r.out, sid) || !strings.Contains(r.out, other) || !strings.Contains(r.stderr, "ambiguous") {
		t.Errorf("a prefix of two sessions, as text: exit %d %s %s", r.code, r.out, r.stderr)
	}
	// The prompt count reads the whole record: only on request.
	var counted core.SessionDetail
	must(t, json.Unmarshal([]byte(sh(t, p, s.env, "session", sid, "--prompts", "--json").out), &counted))
	if counted.Prompts == nil || *counted.Prompts != 3 {
		t.Errorf("--prompts: %+v", counted.Prompts)
	}
	if r := sh(t, p, s.env, "session", "nobody", "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"not_found"`) {
		t.Errorf("an unknown session: exit %d %s", r.code, r.out)
	}
	text := sh(t, p, s.env, "session", sid, "--prompts")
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
	if d.Pane != w || d.Where == "" || d.PaneReason != "" || d.Resume != "" {
		t.Fatalf("running session: %+v", d)
	}
}

// The same commands answer for another host of the org, through the hub,
// under that host's peek grant. A host that does not answer gives the rows
// of its last snapshot, with a reason code and the snapshot's time. The
// snapshot carries a count per folder for the sessions that do not run.
func states(l core.SessionList) (out []string) {
	for _, s := range l.Sessions {
		out = append(out, s.State)
	}
	return out
}

func TestRemoteSessions(t *testing.T) {
	t.Parallel()
	hubHost, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	const running, ended, mine = "00000000-0000-4000-8000-0000000000e1", "00000000-0000-4000-8000-0000000000e2", "00000000-0000-4000-8000-0000000000e3"
	work := filepath.Join(hubHost.home, "billing")
	must(t, os.MkdirAll(work, 0o755))
	write := func(h *orgHost, sid, cwd string, prompts ...string) {
		path := filepath.Join(h.home, ".claude", "projects", "billing", sid+".jsonl")
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		body := ""
		for _, p := range prompts {
			body += line(map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"role": "user", "content": p}})
			body += line(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "done: " + p}}}})
		}
		body += line(map[string]any{"type": "ai-title", "aiTitle": "Orders: " + prompts[0]})
		must(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write(hubHost, running, work, "count the orders")
	write(hubHost, ended, work, "export the orders", "run sunstack check --token abc123def456")
	write(laptop, mine, laptop.home, "a local prompt")
	entry, _ := json.Marshal([]map[string]any{{"pid": os.Getpid(), "sessionId": running, "cwd": work, "kind": "interactive", "status": "busy"}})
	must(t, os.WriteFile(envValue(hubHost.env, "SUNSTACK_CLAUDE_AGENTS"), entry, 0o600))
	list := func(h *orgHost, args ...string) core.SessionList {
		t.Helper()
		r := h.run(t, append([]string{"sessions", "--json"}, args...)...)
		expect(t, r, 0, "sessions "+strings.Join(args, " "))
		if strings.Contains(strings.ToLower(r.out), "orders") {
			t.Errorf("a list holds text of a prompt: %s", r.out)
		}
		var l core.SessionList
		must(t, json.Unmarshal([]byte(r.out), &l))
		return l
	}
	// Joining is the permission: with nothing set on the hub-host, it answers
	// the laptop with the same rows its own list gives.
	var remote core.SessionList
	soon(t, "the hub-host answers the laptop", func() bool {
		remote = list(laptop, "--host", "hub-host")
		// It answers from its connector's look, which may be from just
		// before the session was there.
		return len(remote.Hosts) == 1 && remote.Hosts[0].Source == "answer" && strings.Contains(fmt.Sprint(states(remote)), "active")
	})
	own := list(hubHost)
	if len(remote.Sessions) != 2 || remote.Total != own.Total {
		t.Fatalf("the hub-host's answer: %+v", remote)
	}
	for i, s := range remote.Sessions {
		o := own.Sessions[i]
		if s.ID != o.ID || s.State != o.State || s.Folder != o.Folder || s.Tool != o.Tool || s.LastActive != o.LastActive || s.Host != "hub-host" || s.SourceReason != "" {
			t.Errorf("row %d differs from the host's own: %+v, own %+v", i, s, o)
		}
	}
	// The filters apply on the other host, and all merges every host.
	if l := list(laptop, "--host", "hub-host", "--state", "not_running"); len(l.Sessions) != 1 || l.Sessions[0].ID != ended {
		t.Errorf("a filter on another host: %+v", l.Sessions)
	}
	all := list(laptop, "--host", "all", "--limit", "2")
	if all.Total != 3 || all.Matched != 3 || len(all.Sessions) != 2 || all.Cut != 1 {
		t.Errorf("every host: total %d matched %d rows %d cut %d", all.Total, all.Matched, len(all.Sessions), all.Cut)
	}
	if l := list(laptop); len(l.Sessions) != 1 || l.Sessions[0].ID != mine {
		t.Errorf("the laptop's own list: %+v", l.Sessions)
	}
	// --detail: each row carries what a caller judges by, so a question about
	// state needs no message and no call per session. Tokens stay masked.
	r0 := laptop.run(t, "sessions", "--host", "all", "--detail", "--json")
	expect(t, r0, 0, "sessions --detail")
	var detailed core.SessionList
	must(t, json.Unmarshal([]byte(r0.out), &detailed))
	seen := 0
	for _, s := range detailed.Sessions {
		switch s.ID {
		case ended:
			seen++
			if s.Reach != "resume" || !strings.Contains(s.ReachFix, "sunstack send "+ended) || s.Origin != "cli" || s.Title != "Orders: export the orders" || s.LastPrompt != "run sunstack check --token ****" || s.LastReply != "done: run sunstack check --token ****" {
				t.Errorf("a detailed row of another host: %+v", s)
			}
		case mine:
			seen++
			if s.Reach != "resume" || s.Host != "laptop" || s.LastPrompt != "a local prompt" || s.LastReply != "done: a local prompt" {
				t.Errorf("a detailed row of this host: %+v", s)
			}
		}
	}
	if seen != 2 || len(detailed.Hosts) != 1 || len(detailed.Hosts[0].Missing) != 0 || strings.Contains(r0.out, "abc123def456") {
		t.Errorf("sessions --detail: %d rows checked, hosts %+v", seen, detailed.Hosts)
	}
	// The session that runs there with no tmux pane waits for its next prompt.
	if l := list(laptop, "--host", "hub-host", "--reach", "--state", "active"); len(l.Sessions) != 1 || l.Sessions[0].Reach != "next_prompt" || l.Sessions[0].ReachReason != "no_pane" || l.Sessions[0].Title != "" {
		t.Errorf("reach of a session outside tmux on another host: %+v", l.Sessions)
	}
	requireContains(t, laptop.run(t, "session", "hub-host:"+ended).out, "reach        resume: sunstack send "+ended)
	requireContains(t, laptop.run(t, "sessions", "--host", "hub-host", "--detail").out, "reach resume, origin cli, title Orders: export the orders", "› run sunstack check --token ****", "• done: run sunstack check")
	// One session's facts, chat and range, by <host>:<id>, with the token masked.
	var d core.SessionDetail
	r := laptop.run(t, "session", "hub-host:"+ended, "--prompts", "--json")
	expect(t, r, 0, "facts on another host")
	must(t, json.Unmarshal([]byte(r.out), &d))
	if d.ID != ended || d.Host != "hub-host" || d.State != "not_running" || d.Prompts == nil || *d.Prompts != 2 || d.PaneReason != "not_running" || d.Resume == "" {
		t.Fatalf("facts on another host: %+v", d)
	}
	r = laptop.run(t, "session", "hub-host:"+ended, "--chat", "--turns", "1", "--json")
	expect(t, r, 0, "chat on another host")
	requireContains(t, r.out, "--token ****", "done: run sunstack check")
	if strings.Contains(r.out, "abc123def456") {
		t.Errorf("the token crossed hosts: %s", r.out)
	}
	r = laptop.run(t, "session", "hub-host:"+ended, "--transcript", "--from", "1", "--to", "2")
	expect(t, r, 0, "a range on another host")
	requireContains(t, r.out, "entries 1 to 2 of 4", "› export the orders")

	// What each side can do, in one place: every read and a message both
	// ways, and spawn and update only once the other host's user allows them.
	type abilities struct {
		Can    []string
		Cannot []struct{ Kind, Reason, Fix string }
	}
	view := func(h *orgHost, other string) (out abilities, here abilities, text string) {
		t.Helper()
		expect(t, h.run(t, "org", "--refresh"), 0, "refresh")
		r := h.run(t, "org", "--json")
		expect(t, r, 0, "org --json")
		var v struct {
			Hosts []struct {
				Host, State string
				Understands []string
				abilities
				Here abilities
			}
		}
		must(t, json.Unmarshal([]byte(r.out), &v))
		for _, x := range v.Hosts {
			if x.Host == other {
				out, here = x.abilities, x.Here
				if x.State != "live" || len(x.Understands) != 10 {
					t.Errorf("%s as %s sees it: state %s, understands %v", other, h.name, x.State, x.Understands)
				}
			}
		}
		return out, here, h.run(t, "org", "--by", "host").out
	}
	// A host says once that joining now is the permission to read.
	// It goes to the user, not to a pipe or an agent session.
	tty := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "SUNSTACK_TEST_TTY=1")}
	if piped, first, again := laptop.run(t, "org").out, tty.run(t, "org").out, tty.run(t, "org").out; strings.Contains(piped, "shown once") ||
		!strings.Contains(first, "note (shown once): every host of this org may now peek") || !strings.Contains(first, "No host is trusted for spawn and update here yet") || strings.Contains(again, "shown once") {
		t.Errorf("the one-time note: piped %q, first %q, again %q", piped, first, again)
	}
	reads := []string{"sessions", "session", "chat", "peek", "send"}
	out, here, text := view(laptop, "hub-host")
	if !slices.Equal(out.Can, reads) || !slices.Equal(here.Can, reads) || len(out.Cannot) != 5 || out.Cannot[0].Kind != "spawn" || out.Cannot[1].Kind != "close" || out.Cannot[1].Reason != "untrusted" || out.Cannot[0].Reason != "untrusted" ||
		out.Cannot[0].Fix != "on hub-host, in a terminal: sunstack org trust laptop" || here.Cannot[1].Fix != "on laptop, in a terminal: sunstack org trust hub-host" {
		t.Errorf("the laptop's view of the hub-host: can %+v, here %+v", out, here)
	}
	// The summary names the hosts the rows are from.
	requireContains(t, laptop.run(t, "sessions", "--host", "hub-host").out, "2 of 2 sessions on hub-host\n")
	requireContains(t, laptop.run(t, "sessions", "--host", "all").out, "3 of 3 sessions on laptop, hub-host\n")
	requireContains(t, text, "you can here -> hub-host: sessions, session, chat, peek, send", "no spawn (untrusted): on hub-host, in a terminal: sunstack org trust laptop",
		"hub-host can -> here: sessions, session, chat, peek, send")

	// An agent session asks another host as the user does, read only. The
	// view tells it so, and a pane peek there stays with the user.
	const asker = "00000000-0000-4000-8000-0000000000e9"
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker)}
	if l := list(agent, "--host", "hub-host"); len(l.Hosts) != 1 || l.Hosts[0].Source != "answer" || len(l.Sessions) != 2 {
		t.Errorf("an agent's list of another host: %+v", l.Hosts)
	}
	r = agent.run(t, "session", "hub-host:"+ended, "--chat", "--turns", "1")
	expect(t, r, 0, "an agent reads a chat on another host")
	requireContains(t, r.out, "done: run sunstack check")
	if r := agent.run(t, "peek", "hub-host:"+running); r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Errorf("an agent's pane peek on another host: exit %d %s", r.code, r.stderr)
	}
	out, _, _ = view(agent, "hub-host")
	if !slices.Equal(out.Can, []string{"sessions", "session", "chat", "send"}) || len(out.Cannot) != 6 || out.Cannot[2].Kind != "close" || out.Cannot[2].Reason != "untrusted" || out.Cannot[0].Kind != "peek" || out.Cannot[0].Reason != "user_only" ||
		!strings.Contains(out.Cannot[0].Fix, "the user runs it in a terminal on laptop") {
		t.Errorf("an agent's view of the hub-host: %+v", out)
	}

	// Taken back from the laptop: the calls are refused with the reason and
	// who changes it, where and how; the view says the same; and the list
	// falls back to the snapshot, its running session as a row and the other
	// as a count.
	expect(t, hubHost.run(t, "org", "deny", "laptop", "peek"), 0, "deny peek")
	r = laptop.run(t, "session", "hub-host:"+ended, "--chat", "--json")
	if r.code == 0 || !strings.Contains(r.out, `"reason":"restricted"`) || !strings.Contains(r.out, "on hub-host, in a terminal: sunstack org allow laptop peek") {
		t.Errorf("chat after the deny: exit %d %s", r.code, r.out)
	}
	var snap core.SessionList
	soon(t, "the laptop holds the hub-host's snapshot", func() bool {
		snap = list(laptop, "--host", "hub-host")
		return len(snap.Hosts) == 1 && snap.Hosts[0].Source == "snapshot" && len(snap.Sessions) == 1
	})
	row, src := snap.Sessions[0], snap.Hosts[0]
	if row.ID != running || row.Host != "hub-host" || row.State != "active" || row.Folder != work || row.SourceReason != "restricted" || row.AsOf == "" ||
		src.Reason != "restricted" || src.AsOf == "" || src.NotRunning == nil || *src.NotRunning != 1 || snap.Total != 2 {
		t.Fatalf("rows from the snapshot: %+v, source %+v, total %d", row, src, snap.Total)
	}
	requireContains(t, laptop.run(t, "sessions", "--host", "hub-host").out, "on hub-host", "did not answer (restricted)", "1 more do not run there")
	soon(t, "the laptop's view shows the restriction", func() bool {
		out, _, _ = view(laptop, "hub-host")
		return slices.Equal(out.Can, []string{"send"})
	})
	if len(out.Cannot) != 9 || out.Cannot[0].Kind != "sessions" || out.Cannot[0].Reason != "restricted" || out.Cannot[0].Fix != "on hub-host, in a terminal: sunstack org allow laptop peek" {
		t.Errorf("the view after the deny: %+v", out)
	}
	_, here, _ = view(hubHost, "laptop")
	if !slices.Equal(here.Can, []string{"send"}) || here.Cannot[0].Fix != "on hub-host, in a terminal: sunstack org allow laptop peek" {
		t.Errorf("the hub-host's own view of what the laptop can do there: %+v", here)
	}
	expect(t, hubHost.run(t, "org", "allow", "laptop", "peek"), 0, "allow peek again")
	expect(t, laptop.run(t, "session", "hub-host:"+ended), 0, "facts after the allow")

	// The answering host recorded each call: who asked, what kind, which
	// session and the outcome, and no text.
	raw, err := os.ReadFile(hubHost.file("log/reads.jsonl"))
	must(t, err)
	log := string(raw)
	requireContains(t, log,
		`"from":"laptop","kind":"sessions","result":"ok"`,
		`"from":"laptop","by":"claude session `+asker+`","kind":"chat","session":"`+ended+`","result":"ok"`,
		`"from":"laptop","by":"claude session `+asker+`","kind":"sessions","result":"ok"`,
		`"kind":"transcript","session":"`+ended+`","result":"ok"`)
	if strings.Contains(log, "orders") || strings.Contains(log, "abc123") {
		t.Errorf("the read log holds text: %s", log)
	}
	requireContains(t, hubHost.run(t, "org", "allow").out, "Every host of the org may peek here", "laptop: peek, key", "reads.jsonl")
	// A message sent from a folder with no team is still followed with
	// sunstack tasks: what this host sent to other hosts, and its state.
	// The last read's request is closed a moment after its answer is printed.
	soon(t, "the reads above are closed", func() bool {
		r = laptop.run(t, "tasks")
		return strings.Contains(r.out, "nothing sent to another host in the last 7 days is open")
	})
	expect(t, r, 0, "tasks with no team and nothing sent")
	requireContains(t, r.out, "no team in this folder", "nothing sent to another host in the last 7 days is open")
	r = laptop.run(t, "send", "hub-host:"+running, "where does the export stand?", "--type", "question")
	expect(t, r, 0, "a question to a session on another host")
	requireContains(t, r.out, "delivery: ", "sunstack tasks shows when the other host has it")
	soon(t, "tasks shows the sent question with its state", func() bool {
		out := laptop.run(t, "tasks").out
		return strings.Contains(out, "Sent to other hosts") && strings.Contains(out, "question -> hub-host:"+running) && !strings.Contains(out, "queued")
	})
	if r := laptop.run(t, "tasks", "--json"); r.code != 0 || !strings.Contains(r.out, `"sent": [`) || !strings.Contains(r.out, running) {
		t.Errorf("tasks --json with no team: exit %d %s", r.code, r.out)
	}
	// The other host's own refusal keeps its reason code.
	if r := laptop.run(t, "session", "hub-host:nobody-there", "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"not_found"`) {
		t.Errorf("an unknown session on another host: exit %d %s", r.code, r.out)
	}
	if r := laptop.run(t, "sessions", "--json", "--host", "nowhere"); r.code == 0 || !strings.Contains(r.out, `"reason":"no_host"`) {
		t.Errorf("an unknown host: exit %d %s", r.code, r.out)
	}
}
