//go:build !windows

package main

// The data the dashboard reads from sunstack org --json and the commands it
// runs: launcher, recently closed sessions, background views, reopen --pane,
// tasks --json and peek --chat.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// standInSID is the session ID the stand-in CLI gives itself.
func standInSID(pid int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", pid) }

// withTTYs tells the stand-in ps the terminal of each stand-in CLI started
// so far, read with the real ps.
func withTTYs(t *testing.T, env []string) []string {
	t.Helper()
	m := map[string]string{}
	for _, e := range launches(t, env) {
		out, _ := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_PS"), "-o", "tty=", "-p", strconv.Itoa(e.PID)).Output()
		m[strconv.Itoa(e.PID)] = strings.TrimSpace(string(out))
	}
	b, _ := json.Marshal(m)
	return append(append([]string{}, env...), "SUNSTACK_TEST_PROCESS_TTYS="+string(b))
}

// A session sunstack started names its launcher; one started by hand does
// not, and neither does a hand-started CLI in a pane that still carries an
// older session's mark.
func TestOrgLauncher(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	env := s.env
	// Panes started by spawn get the server's environment: the stand-in then
	// lists itself in claude agents and writes a transcript.
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_DRIVE", "1")
	bin := t.TempDir()
	wrap := filepath.Join(bin, "wrap")
	must(t, os.WriteFile(wrap, []byte("#!/bin/sh\nshift; shift\nexec claude \"$@\"\n"), 0o755))
	expect(t, sh(t, p, env, "launch", "set", "acct2", "--tool", "claude", "--cmd", wrap+" 2 --"), 0, "set acct2")
	expect(t, sh(t, p, env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "asked", "--launcher", "acct2"), 0, "spawn with --launcher")
	expect(t, sh(t, p, env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "plain"), 0, "spawn with the built-in launcher")
	eventually(t, "both launches", func() bool { return len(launches(t, env)) == 2 })
	byHand := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "the hand-started launch", func() bool { return len(launches(t, env)) == 3 })
	// An older session's mark on the hand-started pane: another process.
	s.tmux(t, "set-option", "-p", "-t", byHand, "@sunstack_launcher", "acct2 1")

	env = withTTYs(t, env)
	s.tmux(t, "rename-window", "-t", s.pane, "active reviews")
	o := readOrg(t, p, env)
	got := map[string]string{} // name, or the pane for the unnamed one: its launcher
	for _, e := range launches(t, env) {
		one := orgSession(o, standInSID(e.PID))
		if one == nil {
			t.Fatalf("session of pid %d not in org --json", e.PID)
		}
		wantProject := one.TeamName
		if wantProject == "" {
			wantProject = filepath.Base(one.Cwd)
		}
		if one.Project != wantProject || one.WindowName != "active reviews" || o.Schema != 1 {
			t.Errorf("local session metadata: project=%q team=%q window=%q schema=%d", one.Project, one.TeamName, one.WindowName, o.Schema)
		}
		key := one.Name
		if one.Pane == byHand {
			key = "by hand"
		}
		got[key] = one.Launcher
	}
	if got["asked"] != "acct2" || got["plain"] != "claude" || got["by hand"] != "" || len(got) != 3 {
		t.Errorf("launchers: %v\n%s\n%s", got, sh(t, p, env, "org", "--json").out, s.tmux(t, "list-panes", "-a", "-F", "#{pane_tty} #{pane_id} #{@sunstack_launcher} #{pane_current_command}"))
	}
}

func TestBackgroundJobAge(t *testing.T) {
	p, env := fixture(t), isolatedEnv(t)
	now := time.Now().UTC()
	var entries []map[string]any
	cases := []struct{ job, name, updated, status string }{
		{"aaaaaaaa", "old-job", now.Add(-9 * 24 * time.Hour).Format(time.RFC3339Nano), "stale"},
		{"bbbbbbbb", "fresh-job", now.Add(-time.Hour).Format(time.RFC3339Nano), "blocked"},
		{"cccccccc", "undated-job", "", "blocked"},
	}
	for i, tc := range cases {
		sid := standInSID(i + 1)
		entries = append(entries, map[string]any{"sessionId": sid, "id": tc.job, "cwd": p, "kind": "background", "state": "blocked", "name": tc.name})
		state := map[string]string{"sessionId": sid, "state": "blocked"}
		if tc.updated != "" {
			state["updatedAt"] = tc.updated
		}
		dir := filepath.Join(envValue(env, "HOME"), ".claude", "jobs", tc.job)
		must(t, os.MkdirAll(dir, 0700))
		b, err := json.Marshal(state)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "state.json"), b, 0600))
	}
	claudeList(t, env, entries...)
	o := readOrg(t, p, env)
	for i, tc := range cases {
		s := orgSession(o, standInSID(i+1))
		if s == nil || s.Status != tc.status || s.Activity.LastActive != tc.updated || s.Job != tc.job || s.Reach != "background" {
			t.Errorf("%s: unexpected session %+v", tc.name, s)
		}
	}
	r := sh(t, p, env, "org", "--attention", "--all")
	expect(t, r, 0, "attention")
	requireContains(t, r.out, "fresh-job is blocked for you", "undated-job is blocked for you")
	next := sh(t, p, env, "next", "--all")
	expect(t, next, 0, "next")
	if strings.Contains(r.out, "old-job") || strings.Contains(next.out, "old-job") {
		t.Fatal("stale job requested attention")
	}
}

// A background session names its job, and the panes where claude attach of
// it runs in the foreground, first in tmux order; commands that only contain
// the words, stopped or background clients, short IDs and an ID two sessions
// share show nothing.
func TestOrgAttachedViews(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	var panes, ttys []string
	for i := 0; i < 5; i++ {
		pane := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", s.pane, "/bin/sh"))
		s.tmux(t, "select-layout", "tiled")
		panes = append(panes, pane)
		ttys = append(ttys, strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/"))
	}
	const audit, other, twinA, twinB = "aaaaaaaa-1111-4000-8000-000000000001", "bbbbbbbb-2222-4000-8000-000000000002", "cccccccc-3333-4000-8000-000000000003", "cccccccc-4444-4000-8000-000000000004"
	claudeList(t, s.env,
		map[string]any{"sessionId": audit, "id": "aaaaaaaa", "cwd": p, "kind": "background", "state": "idle", "name": "audit"},
		map[string]any{"sessionId": other, "id": "bbbbbbbb", "cwd": p, "kind": "background", "state": "idle", "name": "other"},
		map[string]any{"sessionId": twinA, "id": "cccccccc", "cwd": p, "kind": "background", "state": "idle", "name": "twin-a"},
		map[string]any{"sessionId": twinB, "id": "cccccccc", "cwd": p, "kind": "background", "state": "idle", "name": "twin-b"},
	)
	ps := filepath.Join(t.TempDir(), "ps-ax")
	must(t, os.WriteFile(ps, []byte(strings.Join([]string{
		ttys[3] + " 100 100 100 S+ /usr/local/bin/claude attach aaaaaaaa",        // a view, later in tmux order
		ttys[1] + " 200 200 200 S+ python3 /opt/stand-in/claude attach aaaaaaaa", // a view through an interpreter
		ttys[0] + " 300 300 300 S+ vim notes-claude attach aaaaaaaa.md",
		ttys[0] + " 301 301 301 S+ grep claude attach aaaaaaaa",
		ttys[2] + " 400 400 500 T /usr/local/bin/claude attach bbbbbbbb", // stopped, not in front
		ttys[2] + " 500 500 500 Ss+ -sh",
		ttys[4] + " 600 600 600 S+ claude attach bbbb",     // too short
		ttys[4] + " 601 601 601 S+ claude attach cccccccc", // two sessions share it
		"ttys999 700 700 700 S+ claude attach bbbbbbbb",    // not a tmux pane
		"?? 800 800 0 Ss claude bg-spare",
		"",
	}, "\n")), 0o644))
	env := append(append([]string{}, s.env...), "SUNSTACK_TEST_PS_AX="+ps)
	o := readOrg(t, p, env)
	view := func(sid string) string {
		one := orgSession(o, sid)
		if one == nil {
			t.Fatalf("no session %s", sid)
		}
		var v []string
		for _, a := range one.Attached {
			v = append(v, a.Pane+"@"+a.Where)
		}
		return one.Job + " " + one.Pane + " [" + strings.Join(v, " ") + "]"
	}
	where := func(pane string) string {
		return s.tmux(t, "display-message", "-p", "-t", pane, "#{session_name}:#{window_index}.#{pane_index}")
	}
	first, second := panes[1], panes[3]
	if order := " " + strings.Join(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")), " ") + " "; strings.Index(order, " "+second+" ") < strings.Index(order, " "+first+" ") {
		first, second = second, first
	}
	if got, want := view(audit), "aaaaaaaa  ["+first+"@"+where(first)+" "+second+"@"+where(second)+"]"; got != want {
		t.Errorf("audit: %q, want %q", got, want)
	}
	for _, sid := range []string{other, twinA, twinB} {
		if got := view(sid); strings.Contains(got, "%") {
			t.Errorf("%s has a view: %q", sid, got)
		}
	}
	// No background session: no ps call for views at all.
	claudeList(t, s.env)
	must(t, os.Remove(ps))
	expect(t, sh(t, p, env, "org", "--json"), 0, "org without background sessions")
}

// reopen --pane resumes a closed session in an existing pane at its shell,
// in the session's folder, and moves its claim there; a pane that is gone,
// dead or runs anything but its shell is refused and nothing changes.
func TestReopenInPane(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	sid := "00000000-0000-4000-8000-000000000020"
	cwd := filepath.Join(p, "session folder")
	must(t, os.MkdirAll(cwd, 0o755))
	transcript(t, env, "claude", sid, cwd)
	s := privateTmux(t, p, env)
	asEnv := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	claim := sh(t, p, asEnv, "as", "reviewer", "--tool", "claude")
	expect(t, claim, 0, "claim outside tmux")
	tok := field(tokenRe, claim.out)
	shell := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-c", p, "/bin/sh"))
	s.tmux(t, "set-option", "-p", "-t", shell, "@sunstack_released", "an-earlier-session")
	busy := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "cat"))
	s.tmux(t, "set-option", "-g", "remain-on-exit", "on")
	dead := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "true"))
	eventually(t, "the dead pane", func() bool { return s.tmux(t, "display-message", "-p", "-t", dead, "#{pane_dead}") == "1" })
	panes := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--pane", "%999"}, 1, "there is no pane %999 on this host's tmux"},
		// Not "(it runs cat)": where sh does not exec its last command, tmux names the sh that runs cat.
		{[]string{"--pane", busy}, 1, "is not at its shell with nothing else running"},
		{[]string{"--pane", dead}, 1, "is dead"},
		{[]string{"--pane", shell, "--place", "here"}, 2, "use --pane or --place, not both"},
		{[]string{"--pane", "orchard"}, 2, "--pane takes a tmux pane ID"},
	} {
		r := sh(t, p, s.env, append([]string{"reopen", sid}, c.args...)...)
		expect(t, r, c.code, strings.Join(c.args, " "))
		if !strings.Contains(r.stderr, c.want) {
			t.Errorf("%v: %q", c.args, r.stderr)
		}
	}
	if got := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"); got != panes || len(launches(t, env)) != 0 {
		t.Fatalf("a refused reopen changed something: panes %q, launches %v", got, launches(t, env))
	}

	s.tmux(t, "send-keys", "-t", shell, "-l", "echo unfinished")
	text := func() string { return s.tmux(t, "capture-pane", "-p", "-t", shell) }
	eventually(t, "draft at the shell", func() bool { return strings.Contains(text(), "echo unfinished") })
	before, noKeys := text(), s.noKeys(t)
	refused := sh(t, p, s.env, "reopen", sid, "--pane", shell)
	expect(t, refused, 1, "protect shell draft")
	requireContains(t, refused.stderr, "pane_busy")
	noKeys()
	if before != text() {
		t.Fatal("the shell draft changed")
	}
	s.tmux(t, "send-keys", "-t", shell, "C-u")
	eventually(t, "empty shell", func() bool { return !strings.Contains(text(), "echo unfinished") })
	r := sh(t, p, s.env, "reopen", sid, "--pane", shell)
	expect(t, r, 0, "reopen --pane")
	requireContains(t, r.out, "reopened claude session "+sid+" in tmux pane "+shell)
	eventually(t, "the resumed CLI", func() bool { return len(launches(t, env)) == 1 })
	e := launches(t, env)[0]
	if strings.Join(e.Args, " ") != "--resume "+sid {
		t.Errorf("resume args %v", e.Args)
	}
	got, _ := filepath.EvalSymlinks(e.Cwd)
	want, _ := filepath.EvalSymlinks(cwd)
	if got != want {
		t.Errorf("resumed in %q, want the session's folder %q", e.Cwd, cwd)
	}
	if s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}") != panes {
		t.Errorf("reopen --pane opened or closed a pane")
	}
	if v := s.tmux(t, "show-options", "-p", "-q", "-v", "-t", shell, "@sunstack_released"); v != "" {
		t.Errorf("the released mark stayed: %q", v)
	}
	b, err := os.ReadFile(filepath.Join(p, "sunstack", "_local", "live", "reviewer", tok+".json"))
	must(t, err)
	var c core.Live
	must(t, json.Unmarshal(b, &c))
	if c.TmuxPane != shell || c.TmuxSocket != s.socket {
		t.Errorf("the claim did not move to the pane: %+v", c)
	}
	eventually(t, "the launcher mark", func() bool {
		return s.tmux(t, "show-options", "-p", "-v", "-t", shell, "@sunstack_launcher") == "claude "+strconv.Itoa(e.PID)
	})
	// Now the pane runs the session: a second reopen is refused.
	expect(t, sh(t, p, s.env, "reopen", sid, "--pane", shell), 1, "reopen into a busy pane")
}

// tasks --json gives the rows the text prints: the same IDs, senders,
// recipients, states, days, goals and replies.
func TestTasksJSON(t *testing.T) {
	p, env := team086(t)
	ta := field(tokenRe, sh(t, p, env, "as", "builder.alice").out)
	tb := field(tokenRe, sh(t, p, env, "as", "builder.bob").out)
	r := sh(t, p, env, "send", "builder.bob", "CSV or Parquet first?\nThe export needs one.", "--type", "question", "--from", "builder.alice", "--token", ta)
	expect(t, r, 0, "question")
	q := field(msgRe, r.out)
	r = sh(t, p, env, "send", "builder.bob", "Goal: export the orders\nScope: orders\nDone when: a CSV\nVerify: open it\nReport: the path", "--type", "task", "--from", "builder.alice", "--token", ta)
	expect(t, r, 0, "task")
	task := field(msgRe, r.out)
	expect(t, sh(t, p, env, "send", "builder.alice", "Done.\nverified: by hand", "--type", "done", "--reply-to", task, "--from", "builder.bob", "--token", tb), 0, "done")

	var got struct {
		Schema int
		Tasks  []core.TaskRow
		Sent   []json.RawMessage
	}
	for _, all := range []bool{false, true} {
		args := []string{"tasks", "--json"}
		text := []string{"tasks"}
		if all {
			args, text = append(args, "--all"), append(text, "--all")
		}
		r = sh(t, p, env, args...)
		expect(t, r, 0, strings.Join(args, " "))
		must(t, json.Unmarshal([]byte(r.out), &got))
		// The text, made again from the JSON, is what tasks prints.
		var b strings.Builder
		for _, row := range got.Tasks {
			kind := ""
			if row.Type == "question" {
				kind = "question  "
			}
			fmt.Fprintf(&b, "%s  %s%s -> %s  %s  since %s\n", row.ID, kind, row.From, row.To, row.State, row.Since)
			if row.Goal != "" {
				fmt.Fprintf(&b, "    %s\n", row.Goal)
			}
			for _, rep := range row.Replies {
				fmt.Fprintf(&b, "    reply %s: %s\n", rep.ID, rep.Status)
			}
		}
		if want := sh(t, p, env, text...).out; b.String() != want || got.Schema != 1 || got.Sent == nil {
			t.Errorf("tasks %v as JSON:\n%s\ntext:\n%s", all, r.out, want)
		}
	}
	ids := ""
	for _, row := range got.Tasks {
		ids += row.ID + " "
	}
	if !strings.Contains(ids, q) || !strings.Contains(ids, task) {
		t.Errorf("tasks --json --all lacks the question or the task: %s", ids)
	}
	expect(t, sh(t, p, env, "tasks", "--json", "--type", "fyi"), 2, "--type with --json")
}

// peek --chat reads a session's prompts and reply texts from the end of its
// transcript, open or closed, Claude Code or Codex: the same turns the
// dashboard reads from its sample, nothing the CLI added.
func TestPeekChat(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	home := envValue(env, "HOME")
	sid := "00000000-0000-4000-8000-000000000030"
	sample, err := os.ReadFile(filepath.Join("..", "..", "dashboard", "sample-transcript.jsonl"))
	must(t, err)
	claude := filepath.Join(home, ".claude", "projects", "-work-orchard", sid+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(claude), 0o755))
	must(t, os.WriteFile(claude, sample, 0o600))

	r := sh(t, p, env, "peek", sid, "--chat", "--json")
	expect(t, r, 0, "peek --chat --json")
	var got struct {
		SessionID string `json:"session_id"`
		Tool      string
		Turns     []core.ChatTurn
	}
	must(t, json.Unmarshal([]byte(r.out), &got))
	var said []string
	for _, turn := range got.Turns {
		said = append(said, turn.Role[:1]+": "+strings.SplitN(turn.Text, "\n", 2)[0])
	}
	want := []string{
		"u: FIRST PROMPT: audit the nightly export job and list what fails.",
		"a: I will read the job's last three logs first.",
		"a: The export fails on two days of seven. Both runs stop at the same step:",
		"u: Raise the timeout to 120 s and close the first upload before a retry. See [the ticket](https://example.com/t/7).",
		"a: Done. The timeout is 120 s and a retry waits for the first upload to close. I ran the job twice by hand: both runs finished in about 95 s.",
		"u: Good. Watch tonight's run and tell me when it ends.",
		"a: LAST REPLY: I am watching the run. It started at 02:00 and is at the upload step now.",
	}
	if got.SessionID != sid || got.Tool != "claude" || strings.Join(said, "\n") != strings.Join(want, "\n") {
		t.Errorf("claude turns:\n%s", strings.Join(said, "\n"))
	}
	if strings.Contains(r.out, "must not show") {
		t.Errorf("thinking, tool results or injected text came through:\n%s", r.out)
	}
	// A turn is a prompt and its replies.
	r = sh(t, p, env, "peek", sid, "--chat", "--json", "--turns", "2")
	expect(t, r, 0, "peek --chat --json --turns 2")
	got.Turns = nil
	must(t, json.Unmarshal([]byte(r.out), &got))
	if len(got.Turns) != 4 || !strings.HasPrefix(got.Turns[0].Text, "Raise the timeout") {
		t.Errorf("--turns 2: %+v", got.Turns)
	}
	r = sh(t, p, env, "peek", sid, "--chat", "--turns", "1")
	expect(t, r, 0, "peek --chat --turns 1")
	if r.out != "› Good. Watch tonight's run and tell me when it ends.\n\nLAST REPLY: I am watching the run. It started at 02:00 and is at the upload step now.\n" {
		t.Errorf("text form:\n%q", r.out)
	}

	// A Codex rollout: its user and agent messages, not the context it injects.
	csid := "00000000-0000-4000-8000-000000000031"
	rollout := filepath.Join(home, ".codex", "sessions", "2026", "12", "01", "rollout-x-"+csid+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(rollout), 0o755))
	var lines []string
	for _, e := range []map[string]any{
		{"type": "session_meta", "payload": map[string]any{"id": csid, "cwd": p}},
		{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "<environment_context>cwd</environment_context>"}},
		{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "run as reviewer --token abcdef0123456789abcdef0123456789"}},
		{"type": "response_item", "payload": map[string]any{"type": "reasoning", "summary": []any{}}},
		{"type": "event_msg", "payload": map[string]any{"type": "agent_message", "message": "Reviewing now."}},
	} {
		b, _ := json.Marshal(e)
		lines = append(lines, string(b))
	}
	must(t, os.WriteFile(rollout, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	r = sh(t, p, env, "peek", csid, "--chat")
	expect(t, r, 0, "peek --chat on a Codex rollout")
	if !strings.HasPrefix(r.out, "› run as reviewer --token ") || strings.Contains(r.out, "abcdef0123456789") || !strings.HasSuffix(r.out, "\n\nReviewing now.\n") || strings.Contains(r.out, "environment") {
		t.Errorf("codex turns:\n%q", r.out)
	}

	expect(t, sh(t, p, env, "peek", "00000000-0000-4000-8000-000000000039", "--chat"), 1, "no transcript")
	expect(t, sh(t, p, env, "peek", "studio:"+sid, "--chat"), 2, "another host")
	expect(t, sh(t, p, env, "peek", sid, "--json"), 2, "--json without --chat")
	expect(t, sh(t, p, env, "peek", sid, "--chat", "--turns", "0"), 2, "--turns 0")
}

// org --json lists the recently closed sessions; one whose claim still
// stands names its agent there too, and an open one is in neither.
func TestOrgClosed(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	home := envValue(env, "HOME")
	const free, agent = "00000000-0000-4000-8000-000000000051", "00000000-0000-4000-8000-000000000052"
	var history []string
	for _, sid := range []string{free, agent} {
		transcript(t, env, "claude", sid, p)
		// The fixture's transcripts are under projects/fixture: move each where
		// Claude Code files it, by its folder.
		dir := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(p, "-"))
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.Rename(filepath.Join(home, ".claude", "projects", "fixture", sid+".jsonl"), filepath.Join(dir, sid+".jsonl")))
		b, _ := json.Marshal(map[string]any{"sessionId": sid, "project": p, "timestamp": time.Now().UnixMilli(), "display": "hello"})
		history = append(history, string(b))
	}
	must(t, os.WriteFile(filepath.Join(home, ".claude", "history.jsonl"), []byte(strings.Join(history, "\n")+"\n"), 0o600))
	expect(t, sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+agent), "as", "reviewer", "--tool", "claude"), 0, "claim")

	o := readOrg(t, p, env)
	var closed []string
	for _, s := range o.Closed {
		closed = append(closed, s.SessionID+" "+s.Status+" "+s.Agent+" "+s.Activity.LastPrompt)
		if s.Project == "" || s.Project != s.TeamName {
			t.Errorf("closed project=%q team=%q", s.Project, s.TeamName)
		}
		if s.TeamRoot == "" || s.EndedAt == "" || s.Name != "" {
			t.Errorf("closed %s: team root %q, ended at %q, name %q", s.SessionID, s.TeamRoot, s.EndedAt, s.Name)
		}
	}
	if strings.Join(closed, "|") != free+" closed  hello|"+agent+" closed reviewer hello" && strings.Join(closed, "|") != agent+" closed reviewer hello|"+free+" closed  hello" {
		t.Errorf("closed: %v", closed)
	}
	if s := orgSession(o, agent); s == nil || s.Agent != "reviewer" {
		t.Errorf("the claimed session is not under its agent: %+v", s)
	}

	// --closed-max and --closed-days (the dashboard's settings): fewer rows, bounded values.
	r := sh(t, p, env, "org", "--json", "--closed-max", "1", "--closed-days", "30")
	expect(t, r, 0, "org --json with closed limits")
	var one core.Org
	must(t, json.Unmarshal([]byte(r.out), &one))
	if len(one.Closed) != 1 {
		t.Errorf("--closed-max 1 lists %d closed sessions", len(one.Closed))
	}
	for _, bad := range [][]string{{"--closed-max", "0"}, {"--closed-max", "201"}, {"--closed-days", "91"}, {"--closed-days", "a week"}} {
		r := sh(t, p, env, append([]string{"org", "--json"}, bad...)...)
		expect(t, r, 2, strings.Join(bad, " "))
		requireContains(t, r.stderr, "takes 1 to")
	}
}

// The prompt hook records what a session is while it runs, so its closed
// entry keeps its name, its pane and its launcher: a session spawn --free
// named and started on a launcher, one started by hand with no name, one
// started by hand in a pane a spawned session left (its launcher mark names
// a process that ended), and an agent session, whose claim names it.
func TestOrgClosedRecords(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	home := envValue(env, "HOME")
	s := privateTmux(t, p, env)
	const named, unnamed, stale, agent = "00000000-0000-4000-8000-000000000061", "00000000-0000-4000-8000-000000000062", "00000000-0000-4000-8000-000000000063", "00000000-0000-4000-8000-000000000064"
	dir := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(p, "-"))
	must(t, os.MkdirAll(dir, 0o755))
	var history []string
	panes := map[string]string{}
	for _, sid := range []string{named, unnamed, stale, agent} {
		transcript(t, env, "claude", sid, p)
		must(t, os.Rename(filepath.Join(home, ".claude", "projects", "fixture", sid+".jsonl"), filepath.Join(dir, sid+".jsonl")))
		b, _ := json.Marshal(map[string]any{"sessionId": sid, "project": p, "timestamp": time.Now().UnixMilli(), "display": "hello"})
		history = append(history, string(b))
		panes[sid] = strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", s.pane, "-c", p, "/bin/sh"))
	}
	must(t, os.WriteFile(filepath.Join(home, ".claude", "history.jsonl"), []byte(strings.Join(history, "\n")+"\n"), 0o600))
	// What spawn --free leaves on its pane. The hook runs under the CLI the
	// mark names: here this test's process stands for it.
	s.tmux(t, "set-option", "-p", "-t", panes[named], "@sunstack_label", "pear")
	s.tmux(t, "set-option", "-p", "-t", panes[named], "@sunstack_launcher", fmt.Sprintf("acct2 %d", os.Getpid()))
	s.tmux(t, "set-option", "-p", "-t", panes[stale], "@sunstack_launcher", "acct2 1")
	expect(t, sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+agent), "as", "reviewer", "--tool", "claude"), 0, "claim")
	for _, sid := range []string{named, unnamed, stale, agent} {
		hookEnv := append(append([]string{}, env...), "TMUX="+s.socket+","+s.pid+",0", "TMUX_PANE="+panes[sid], "SUNSTACK_TMUX_SOCKET="+s.socket)
		runHook(t, hookEnv, "UserPromptSubmit", "", sid, p)
	}
	if b, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", named+".json")); err != nil || !strings.Contains(string(b), `"pear"`) {
		t.Fatalf("no record for the named session: %v %s", err, b)
	}
	// The sessions have ended; their panes are back at the shell.
	o := readOrg(t, p, env)
	got := map[string]string{}
	for _, c := range o.Closed {
		got[c.SessionID] = strings.Join([]string{c.Name, c.Agent, c.Label, c.Pane, c.Launcher}, "|")
	}
	want := map[string]string{
		named:   "pear|||" + panes[named] + "|acct2",
		unnamed: "|||" + panes[unnamed] + "|",
		stale:   "|||" + panes[stale] + "|",
	}
	for sid, w := range want {
		if got[sid] != w {
			t.Errorf("closed %s: name|agent|label|pane|launcher %q, want %q", sid[len(sid)-2:], got[sid], w)
		}
	}
	if a := strings.Split(got[agent], "|"); len(a) != 5 || a[0] != "" || a[1] != "reviewer" || !strings.HasPrefix(a[2], "reviewer") || a[3] != panes[agent] || a[4] != "" {
		t.Errorf("closed agent session: name|agent|label|pane|launcher %q", got[agent])
	}
	// The hook only reads the pane: it changes nothing there.
	if mark := strings.TrimSpace(s.tmux(t, "show-options", "-p", "-q", "-v", "-t", panes[stale], "@sunstack_launcher")); mark != "acct2 1" {
		t.Errorf("the stale mark changed: %q", mark)
	}
}
