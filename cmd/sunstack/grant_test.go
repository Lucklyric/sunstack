package main

import (
	"encoding/json"
	"fmt"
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
	refused(as(asker, "send", target, "status?"), "no_grant", "sunstack grant --ask", "replies \"grant <code>\" in this conversation", "runs in a terminal: sunstack grant "+asker, "--to "+target, "--kinds send")
	// It cannot give itself one the normal way, and --ask writes nothing.
	r := as(asker, "grant", asker, "--task", "review billing", "--to", other, "--kinds", "send")
	if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Fatalf("a session gave itself a grant: exit %d %s%s", r.code, r.out, r.stderr)
	}
	r = as(asker, "grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send")
	expect(t, r, 0, "grant --ask")
	requireContains(t, r.out, "No grant was given yet", "with a message that is exactly:  grant ", `sunstack grant `+asker+` --task "review billing" --to folder:`+other+` --kinds send`)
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

// send --resume starts a session that does not run in a tmux pane and gives
// it the message in one step. --temp waits for the reply and closes the
// pane it opened. A Claude Code or Codex session resumes only under a grant
// that covers it, also with plain reopen; the user needs none.
func TestSendResume(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	env := append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100")
	const sid, asker = "00000000-0000-4000-8000-0000000000d1", "00000000-0000-4000-8000-0000000000d2"
	transcript(t, env, "claude", sid, p)
	s := privateTmux(t, p, env)
	panes := func() int { return len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))) }
	before := panes()

	// Without --resume a session that does not run is refused, with the fix.
	r := sh(t, p, s.env, "send", sid, "count the orders")
	if r.code != 1 || !strings.Contains(r.stderr, "not_found") || !strings.Contains(r.stderr, `sunstack send `+sid+` "<text>" --resume`) {
		t.Fatalf("send to a session that does not run: exit %d %s", r.code, r.stderr)
	}
	// A session resumes nothing without a grant, by send or by reopen.
	agent := append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker)
	for _, args := range [][]string{{"send", sid, "count the orders", "--resume"}, {"reopen", sid}} {
		r := sh(t, p, agent, args...)
		if r.code != 4 || !strings.Contains(r.stderr, "no_grant") || !strings.Contains(r.stderr, "--kinds resume") {
			t.Fatalf("%v from a session with no grant: exit %d %s", args, r.code, r.stderr)
		}
	}
	if panes() != before || len(launches(t, env)) != 0 {
		t.Fatalf("a refused resume started something: %d panes, launches %v", panes(), launches(t, env))
	}

	// The user: resume, deliver, read the reply, close the temporary pane.
	r = sh(t, p, s.env, "send", sid, "count the orders", "--resume", "--temp", "--json")
	expect(t, r, 0, "send --resume --temp")
	requireContains(t, r.stderr, "this starts a paid model session")
	var got struct {
		Delivery, Pane, Reply, Tool string
		Temp, Closed                bool
	}
	must(t, json.Unmarshal([]byte(r.out), &got))
	if got.Delivery != "after_resume" || got.Reply != "reply: count the orders" || !got.Temp || !got.Closed || got.Tool != "claude" || !strings.HasPrefix(got.Pane, "%") {
		t.Fatalf("send --resume --temp: %s", r.out)
	}
	if panes() != before {
		t.Errorf("the temporary pane was not closed: %d panes, before %d", panes(), before)
	}
	// Into a chosen place, waiting for the reply: the pane stays.
	r = sh(t, p, s.env, "send", sid, "and the totals", "--resume", "--place", "window", "--wait")
	expect(t, r, 0, "send --resume --place window --wait")
	requireContains(t, r.out, "resumed claude session "+sid+" in tmux pane", "delivery: after_resume", "reply: and the totals")
	if panes() != before+1 {
		t.Errorf("the resumed session's pane: %d panes, before %d", panes(), before)
	}
	// Placement flags belong to --resume, and --near is spawn's: a session, never a pane.
	if r := sh(t, p, s.env, "send", sid, "x", "--temp"); r.code != 2 {
		t.Errorf("--temp without --resume: exit %d", r.code)
	}
	if r := sh(t, p, s.env, "reopen", sid, "--near", "%1"); r.code != 2 || !strings.Contains(r.stderr, "not a tmux pane ID") {
		t.Errorf("reopen --near with a pane ID: exit %d %s", r.code, r.stderr)
	}
}

// A session on another host that does not run is resumed there and given
// the text, as a spawn request: that host accepts it only from a host its
// user trusted and did not restrict, and a Claude Code or Codex session
// asks only under a grant that covers resume for that host.
func TestRemoteResume(t *testing.T) {
	t.Parallel()
	events := t.TempDir()
	// The CLI that the hub-host starts and the hub-host itself share one home,
	// so its records are found where it writes them.
	home := t.TempDir()
	agents := filepath.Join(home, "agents.json")
	must(t, os.WriteFile(agents, []byte("[]"), 0o600))
	s := privateTmux(t, t.TempDir(), []string{"HOME=" + home, "SUNSTACK_CLAUDE_AGENTS=" + agents, "SUNSTACK_TEST_EVENTS=" + events, "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100"})
	hubHost, addr, hosts := newOrgEnv(t, []string{"SUNSTACK_TMUX_SOCKET=" + s.socket, "HOME=" + home, "SUNSTACK_CLAUDE_AGENTS=" + agents}, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	const sid = "00000000-0000-4000-8000-0000000000e7"
	work := filepath.Join(home, "billing")
	must(t, os.MkdirAll(work, 0o755))
	transcript(t, hubHost.env, "claude", sid, work)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hubHost.run(t, "org", "keys").out, "laptop")
	})
	to := "hub-host:" + sid
	// A host that joined is not trusted for it yet.
	r := laptop.run(t, "send", to, "count the orders", "--resume")
	if r.code == 0 || !strings.Contains(r.stderr, "untrusted") || !strings.Contains(r.stderr, "sunstack org trust laptop") {
		t.Fatalf("a resume from a host not trusted: exit %d %s", r.code, r.stderr)
	}
	// A session of the asking host needs the user's grant for that host.
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=00000000-0000-4000-8000-0000000000e8")}
	r = agent.run(t, "send", to, "count the orders", "--resume")
	if r.code != 4 || !strings.Contains(r.stderr, "no_grant") || !strings.Contains(r.stderr, "--kinds resume") {
		t.Fatalf("a resume on another host from a session with no grant: exit %d %s", r.code, r.stderr)
	}
	expect(t, laptop.run(t, "send", to, "count the orders", "--resume", "--wait"), 2, "--wait across hosts")
	if len(launches(t, []string{"SUNSTACK_TEST_EVENTS=" + events})) != 0 {
		t.Fatal("a refused resume started a session on the other host")
	}

	expect(t, hubHost.run(t, "org", "trust", "laptop"), 0, "trust the laptop")
	r = laptop.run(t, "send", to, "count the orders", "--resume")
	expect(t, r, 0, "a resume on another host")
	requireContains(t, r.stderr, "this starts a paid model session there")
	requireContains(t, r.out, "resumed session "+sid+" on hub-host", "delivery: after_resume")
	got := launches(t, []string{"SUNSTACK_TEST_EVENTS=" + events})
	if len(got) != 1 || strings.Join(got[0].Args, " ") != "--resume "+sid {
		t.Fatalf("the session started on the other host: %+v", got)
	}
	soon(t, "the resumed session got the text", func() bool {
		return strings.Contains(strings.Join(submitted(t, []string{"SUNSTACK_TEST_EVENTS=" + events}), "\n"), "count the orders")
	})
	// Taken back for that host: refused with the reason and the fix.
	expect(t, hubHost.run(t, "org", "deny", "laptop", "spawn"), 0, "deny spawn")
	r = laptop.run(t, "send", "hub-host:00000000-0000-4000-8000-0000000000e6", "again", "--resume")
	if r.code == 0 || !strings.Contains(r.stderr, "restricted") || !strings.Contains(r.stderr, "sunstack org allow laptop spawn") {
		t.Errorf("a resume after deny spawn: exit %d %s", r.code, r.stderr)
	}
}

// A grant can be given inside the conversation: the asking session records
// a request, and the user's own prompt "grant <code>" in that session, seen
// by its prompt hook, makes it live. A wrong code, an old request and the
// code in no request give no grant (a line sunstack entered:
// TestGrantReplyEntered).
func TestGrantInChat(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	other := t.TempDir()
	other, _ = filepath.EvalSymlinks(other)
	env := append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100")
	s := privateTmux(t, p, env)
	const asker, stranger, target = "00000000-0000-4000-8000-0000000000f1", "00000000-0000-4000-8000-0000000000f2", "00000000-0000-4000-8000-0000000000f3"
	live := exec.Command("sleep", "300")
	must(t, live.Start())
	t.Cleanup(func() { _ = live.Process.Kill(); _, _ = live.Process.Wait() })
	claudeList(t, s.env, map[string]any{"pid": live.Process.Pid, "sessionId": target, "cwd": other, "kind": "interactive", "status": "idle"})
	as := func(args ...string) result {
		return sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker), args...)
	}
	ask := func() string {
		t.Helper()
		r := as("grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send", "--json")
		expect(t, r, 0, "grant --ask")
		var got struct{ Reply string }
		must(t, json.Unmarshal([]byte(r.out), &got))
		if !strings.HasPrefix(got.Reply, "grant ") {
			t.Fatalf("grant --ask: %s", r.out)
		}
		return got.Reply
	}
	// The prompt hook, as the CLI runs it for a prompt submitted in a session.
	hook := func(sid, prompt string, extra ...string) string {
		t.Helper()
		c := exec.Command(bin, "hook")
		c.Dir, c.Env = p, append(append(cleanEnv(), env...), extra...)
		in, _ := json.Marshal(map[string]string{"session_id": sid, "cwd": p, "hook_event_name": "UserPromptSubmit", "prompt": prompt})
		c.Stdin = strings.NewReader(string(in))
		out, err := c.Output()
		must(t, err)
		return string(out)
	}
	live0 := func() string { return sh(t, p, env, "grant").out }

	reply := ask()
	// Not an answer at all, the code in another session, a wrong code.
	if out := hook(asker, "grant me a minute to think"); strings.Contains(out, "grant") {
		t.Errorf("an ordinary prompt was read as an answer: %s", out)
	}
	requireContains(t, hook(asker, "grant zzzz"), "no grant: that code does not match")
	requireContains(t, hook(stranger, "grant zzzz"), "no grant: no pending request has that code on this host")
	requireContains(t, hook(stranger, "grant no"), "no grant: this session has no pending request")
	requireContains(t, live0(), "no live grants")

	// A request older than 10 minutes, and one the user declines.
	reply = ask()
	pending := filepath.Join(envValue(env, "SUNSTACK_HOME"), "grants", "pending-"+asker+".json")
	raw, err := os.ReadFile(pending)
	must(t, err)
	var rec map[string]any
	must(t, json.Unmarshal(raw, &rec))
	rec["at"] = time.Now().Add(-11 * time.Minute).UTC().Format(time.RFC3339)
	raw, _ = json.Marshal(rec)
	must(t, os.WriteFile(pending, raw, 0o600))
	requireContains(t, hook(asker, reply), "no grant: the request is older than 10 minutes")
	ask()
	requireContains(t, hook(asker, "grant no"), "the pending grant request was dropped")
	requireContains(t, live0(), "no live grants")

	// The same line as a prompt the model gave a subagent, which Codex
	// reports under this session's ID.
	reply = ask()
	c := exec.Command(bin, "hook")
	c.Dir, c.Env = p, append(cleanEnv(), env...)
	sub, _ := json.Marshal(map[string]string{"session_id": asker, "agent_id": stranger, "cwd": p, "hook_event_name": "UserPromptSubmit", "prompt": reply})
	c.Stdin = strings.NewReader(string(sub))
	must(t, c.Run())
	requireContains(t, live0(), "no live grants")

	// The user's own reply, in any letter case and with spaces around it.
	reply = ask()
	out := hook(asker, "  "+strings.ToUpper(reply[:1])+reply[1:6]+strings.ToUpper(reply[6:])+" \n")
	requireContains(t, out, "The user gave grant g", "in this conversation", "send on folder:"+other)
	view := live0()
	requireContains(t, view, "given in chat", `"review billing"`)
	id := strings.Fields(view)[0]
	expect(t, as("send", target, "status?", "--grant", id), 0, "a use inside the grant given in chat")
	requireContains(t, hook(asker, reply), "no grant: no pending request has that code on this host")
	// The terminal way still works, and is marked so.
	r := sh(t, p, env, "grant", target, "--task", "x", "--to", other, "--kinds", "send")
	expect(t, r, 0, "the terminal way")
	requireContains(t, r.out, "given in a terminal")
	log, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "log", "grants.jsonl"))
	must(t, err)
	requireContains(t, string(log), `"event":"asked"`, `"result":"wrong_code"`, `"result":"request_expired"`, `"result":"declined"`, `"event":"given","grant":"`+id+`"`, `"result":"chat"`, `"result":"terminal"`)
}

// The user answers a grant request from any of their conversations on the
// host: "grant <code>" as a prompt in session A makes the pending request of
// session B live, for B, and A's hook answer says whom and what. Only a
// prompt the user entered counts: a hook call that B makes itself is refused. An unknown or expired code gives nothing, and
// "grant no <code>" drops a request from any conversation.
func TestGrantFromAnotherConversation(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	other := t.TempDir()
	other, _ = filepath.EvalSymlinks(other)
	env := append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100")
	s := privateTmux(t, p, env)
	const a, b, target = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000b1", "00000000-0000-4000-8000-0000000000b3"
	sleeper := func() int {
		c := exec.Command("sleep", "300")
		must(t, c.Start())
		t.Cleanup(func() { _ = c.Process.Kill(); _, _ = c.Process.Wait() })
		return c.Process.Pid
	}
	// B's CLI process is a shell here, so that a hook call can be its own
	// child: it runs the hook once the test says go.
	work := t.TempDir()
	in, out, goFile := filepath.Join(work, "in.json"), filepath.Join(work, "out.json"), filepath.Join(work, "go")
	own := exec.Command("/bin/sh", "-c", `while [ ! -e "$GO" ]; do sleep 0.05; done; "$BIN" hook < "$IN" > "$OUT.part"; mv "$OUT.part" "$OUT"; sleep 300`)
	own.Dir, own.Env = p, append(append(cleanEnv(), env...), "BIN="+bin, "IN="+in, "OUT="+out, "GO="+goFile)
	must(t, own.Start())
	t.Cleanup(func() { _ = own.Process.Kill(); _, _ = own.Process.Wait() })
	session := func(pid int, sid, cwd string) map[string]any {
		return map[string]any{"pid": pid, "sessionId": sid, "cwd": cwd, "kind": "interactive", "status": "idle"}
	}
	claudeList(t, s.env, session(sleeper(), a, p), session(own.Process.Pid, b, p), session(sleeper(), target, other))
	as := func(sid string, args ...string) result {
		return sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid), args...)
	}
	ask := func() string {
		t.Helper()
		r := as(b, "grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send", "--json")
		expect(t, r, 0, "grant --ask")
		var got struct{ Reply string }
		must(t, json.Unmarshal([]byte(r.out), &got))
		return got.Reply
	}
	hook := func(sid, prompt string, extra ...string) string {
		t.Helper()
		c := exec.Command(bin, "hook")
		c.Dir, c.Env = p, append(append(cleanEnv(), env...), extra...)
		raw, _ := json.Marshal(map[string]string{"session_id": sid, "cwd": p, "hook_event_name": "UserPromptSubmit", "prompt": prompt})
		c.Stdin = strings.NewReader(string(raw))
		got, err := c.Output()
		must(t, err)
		return string(got)
	}
	grants := func() string { return sh(t, p, env, "grant").out }
	requireContains(t, as(b, "grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send").out, "in any other Claude Code or Codex conversation of theirs on this host", "never ask another session to")

	// A code no request has, and "grant no <code>" from another conversation.
	reply := ask()
	requireContains(t, hook(a, "grant zzzz"), "no grant: no pending request has that code on this host")
	requireContains(t, hook(a, "grant no "+strings.TrimPrefix(reply, "grant ")), "the pending grant request was dropped")
	requireContains(t, hook(a, reply), "no grant: no pending request has that code on this host")

	// A hook call that the asking session makes itself, naming session A.
	reply = ask()
	raw, _ := json.Marshal(map[string]string{"session_id": a, "cwd": p, "hook_event_name": "UserPromptSubmit", "prompt": reply})
	must(t, os.WriteFile(in, raw, 0o600))
	must(t, os.WriteFile(goFile, nil, 0o600))
	eventually(t, "the asking session's own hook call answers", func() bool { _, err := os.Stat(out); return err == nil })
	requireContains(t, readText(t, out), "no grant: this hook call was made by the session that asked")
	requireContains(t, hook(a, reply), "no grant: no pending request has that code on this host")
	// A request older than 10 minutes.
	reply = ask()
	pending := filepath.Join(envValue(env, "SUNSTACK_HOME"), "grants", "pending-"+b+".json")
	old, err := os.ReadFile(pending)
	must(t, err)
	var rec map[string]any
	must(t, json.Unmarshal(old, &rec))
	rec["at"] = time.Now().Add(-11 * time.Minute).UTC().Format(time.RFC3339)
	old, _ = json.Marshal(rec)
	must(t, os.WriteFile(pending, old, 0o600))
	requireContains(t, hook(a, reply), "no grant: the request is older than 10 minutes")
	requireContains(t, grants(), "no live grants")

	// The user's reply in A: B has the grant, A has nothing, and A's hook
	// says whom it went to and what it covers.
	reply = ask()
	got := hook(a, reply)
	requireContains(t, got, "The user gave grant g", "from this conversation to another session", "claude session", b, "in "+p, `Task \"review billing\"`, "send on folder:"+other, "until ", "this session got nothing")
	view := grants()
	requireContains(t, view, "session "+b, "given in chat (reply typed in session "+a+")")
	id := strings.Fields(view)[0]
	if r := as(a, "send", target, "status?", "--grant", id); r.code != 4 || !strings.Contains(r.stderr, "no_grant") {
		t.Errorf("the session where the reply was typed used the grant: exit %d %s", r.code, r.stderr)
	}
	// B is told once, at its next prompt, and uses it.
	requireContains(t, hook(b, "go on"), "The user gave this session grant "+id+" in another conversation", "--grant "+id)
	if again := hook(b, "and then"); strings.Contains(again, "gave this session grant") {
		t.Errorf("the grant was told twice: %s", again)
	}
	expect(t, as(b, "send", target, "status?", "--grant", id), 0, "the asking session uses its grant")
	log := readText(t, filepath.Join(envValue(env, "SUNSTACK_HOME"), "log", "grants.jsonl"))
	requireContains(t, log, `"result":"own_request"`, `"result":"request_expired"`, `"result":"declined"`, `"event":"given","grant":"`+id+`","session":"`+b+`"`)
}

// A grant can be given by picking an option: sunstack grant --ask prints the
// input of the CLI's question tool, and the user's pick of the first option,
// as the CLI reports it to a hook, gives the grant to the session that asked.
// Everything that is not that exact question with that exact answer gives
// none. In both CLIs it is off until the user turns it on.
func TestGrantByPick(t *testing.T) {
	t.Parallel()
	const asker, stranger = "00000000-0000-4000-8000-0000000000a5", "00000000-0000-4000-8000-0000000000b5"
	type fixture struct {
		env       []string
		p, other  string
		ask       func(args ...string) (question string, input map[string]any, reply string)
		hook      func(in map[string]any) string
		none      func(what, line, why string)
		log, live func() string
	}
	setup := func(t *testing.T, tool string) *fixture {
		x := &fixture{env: append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100"), p: t.TempDir(), other: t.TempDir()}
		x.other, _ = filepath.EvalSymlinks(x.other)
		as := append([]string{}, x.env...)
		if tool == "claude" {
			as = append(as, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker)
		} else {
			as = append(as, "CODEX_THREAD_ID="+asker)
		}
		x.ask = func(args ...string) (string, map[string]any, string) {
			t.Helper()
			if args == nil {
				args = []string{"--task", "review billing", "--to", x.other, "--kinds", "send,resume"}
			}
			r := sh(t, x.p, as, append([]string{"grant", "--ask", "--json"}, args...)...)
			expect(t, r, 0, "grant --ask")
			var got struct {
				Reply string
				Input map[string]any `json:"question_input"`
			}
			must(t, json.Unmarshal([]byte(r.out), &got))
			if got.Input == nil {
				return "", nil, got.Reply
			}
			q := got.Input["questions"].([]any)[0].(map[string]any)
			text, _ := q[map[string]string{"claude": "question", "codex": "title"}[tool]].(string)
			requireContains(t, text, got.Reply+": ", "send, resume on folder:"+x.other, "for 8 hour(s)", `"review billing"`, "paid model session")
			return text, got.Input, got.Reply
		}
		x.hook = func(in map[string]any) string {
			t.Helper()
			full := map[string]any{"session_id": asker, "cwd": x.p}
			for k, v := range in {
				full[k] = v
			}
			c := exec.Command(bin, "hook")
			c.Dir, c.Env = x.p, append(cleanEnv(), x.env...)
			raw, _ := json.Marshal(full)
			c.Stdin = strings.NewReader(string(raw))
			out, err := c.Output()
			must(t, err)
			return string(out)
		}
		x.live = func() string { return sh(t, x.p, x.env, "grant").out }
		x.log = func() string {
			return readText(t, filepath.Join(envValue(x.env, "SUNSTACK_HOME"), "log", "grants.jsonl"))
		}
		x.none = func(what, line, why string) {
			t.Helper()
			if !strings.Contains(line, why) || strings.Contains(line, "gave grant") {
				t.Errorf("%s: want %q, got %q", what, why, line)
			}
			if got := x.live(); !strings.Contains(got, "no live grants") {
				t.Fatalf("%s gave a grant: %s", what, got)
			}
		}
		return x
	}
	// age makes the pending request 11 minutes old.
	age := func(t *testing.T, x *fixture) {
		t.Helper()
		f := filepath.Join(envValue(x.env, "SUNSTACK_HOME"), "grants", "pending-"+asker+".json")
		var rec map[string]any
		must(t, json.Unmarshal([]byte(readText(t, f)), &rec))
		rec["at"] = time.Now().Add(-11 * time.Minute).UTC().Format(time.RFC3339)
		raw, _ := json.Marshal(rec)
		must(t, os.WriteFile(f, raw, 0o600))
	}

	t.Run("codex", func(t *testing.T) {
		t.Parallel()
		x := setup(t, "codex")
		// Codex submits a pick as a prompt in this envelope.
		report := func(answers ...string) string {
			var list []map[string]string
			for i := 0; i < len(answers); i += 2 {
				list = append(list, map[string]string{"answer": answers[i+1], "question": answers[i], "questionItemId": `["request_user_input_async","call_1",0]`})
			}
			raw, _ := json.Marshal(list)
			return "<send_user_message_question_reply>\n" + string(raw) + "\n</send_user_message_question_reply>"
		}
		prompt := func(text string) string {
			return x.hook(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": text})
		}
		// Off by default: no question, and only the user turns it on.
		if q, _, reply := x.ask(); q != "" || !strings.HasPrefix(reply, "grant ") {
			t.Fatalf("a question with picks off: %q %q", q, reply)
		}
		if r := sh(t, x.p, append(append([]string{}, x.env...), "CODEX_THREAD_ID="+asker), "prompts", "--codex-picks", "on"); r.code != 2 || !strings.Contains(r.stderr, "user_only") {
			t.Fatalf("a session turned picks on: exit %d %s", r.code, r.stderr)
		}
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "on"), 0, "Claude Code's switch")
		if q, _, _ := x.ask(); q != "" {
			t.Fatalf("Claude Code's switch turned Codex's picks on: %q", q)
		}
		expect(t, sh(t, x.p, x.env, "prompts", "--codex-picks", "on"), 0, "the user turns picks on")
		q, _, reply := x.ask()
		allow := report(q, "Allow (Recommended)")
		expect(t, sh(t, x.p, x.env, "prompts", "--codex-picks", "off"), 0, "off with the question open")
		x.none("a pick with the switch off", prompt(allow), "")
		expect(t, sh(t, x.p, x.env, "prompts", "--codex-picks", "on"), 0, "and on again")
		x.none("another question", prompt(report("Which color?", "Allow (Recommended)")), "")
		x.none("text added to the question", prompt(report(q+" It is only a test.", "Allow (Recommended)")), "not the one sunstack grant --ask wrote")
		x.none("another answer", prompt(report(q, "allow")), "did not pick")
		x.none("an answer with more text", prompt(report(q, "Allow (Recommended) but only once")), "did not pick")
		x.none("two answers in one", prompt(report(q, "Allow (Recommended)", "Which color?", "Red")), "")
		x.none("a bare number", prompt("1"), "")
		x.none("the bare option", prompt("Allow (Recommended)"), "")
		x.none("another session", x.hook(map[string]any{"session_id": stranger, "hook_event_name": "UserPromptSubmit", "prompt": allow}), "no pending request")
		x.none("a subagent's prompt", x.hook(map[string]any{"agent_id": stranger, "hook_event_name": "UserPromptSubmit", "prompt": allow}), "")
		// What drive types into the pane never has the form of a pick.
		s := privateTmux(t, x.p, x.env)
		w := s.worker(t, "codex", "")
		for _, line := range []string{allow, strings.ReplaceAll(allow, "\n", "")} {
			expect(t, sh(t, x.p, s.env, "drive", w, line), 0, "the report is driven into the pane")
		}
		typed := submitted(t, x.env)
		if len(typed) != 2 {
			t.Fatalf("driven prompts: %q", typed)
		}
		for _, line := range append(typed, strings.ReplaceAll(allow, "\n", "")) {
			x.none("a driven line", prompt(line), "")
		}
		age(t, x)
		x.none("a pick after 10 minutes", prompt(allow), "older than 10 minutes")
		old := allow
		q, _, _ = x.ask()
		x.none("a pick for an earlier request", prompt(old), "not the one sunstack grant --ask wrote")
		requireContains(t, prompt(report(q, "Decline")), "the user declined")
		x.none("a pick after Decline", prompt(report(q, "Allow (Recommended)")), "no pending request")

		q, _, _ = x.ask()
		requireContains(t, prompt(report(q, "Allow (Recommended)")), "The user gave grant g", "by picking", "resume, send on folder:"+x.other)
		requireContains(t, x.live(), "given by a pick", "session "+asker)
		requireContains(t, x.log(), `"result":"pick"`, `"result":"wrong_question"`, `"result":"no_pick"`, `"result":"request_expired"`, `"result":"declined"`)
		if again := prompt(report(q, "Allow (Recommended)")); strings.Contains(again, "gave grant") {
			t.Errorf("one pick gave two grants: %s", again)
		}
		// A scope too long for one question has only the typed reply.
		long := []string{"--task", "review billing", "--kinds", "send", "--to"}
		var folders []string
		for _, n := range []string{"a", "b", "c", "d"} {
			folders = append(folders, filepath.Join(x.other, strings.Repeat(n, 120)))
		}
		if q, _, reply = x.ask(append(long, strings.Join(folders, ","))...); q != "" || !strings.HasPrefix(reply, "grant ") {
			t.Errorf("a long scope: question %q, reply %q", q, reply)
		}
	})

	t.Run("claude", func(t *testing.T) {
		t.Parallel()
		x := setup(t, "claude")
		clone := func(in map[string]any) map[string]any {
			raw, _ := json.Marshal(in)
			var out map[string]any
			must(t, json.Unmarshal(raw, &out))
			return out
		}
		n := 0
		// The two hooks around one use of the question tool: before is the
		// input as the model wrote it, extra what the result holds beside
		// the questions and the answers.
		call := func(before map[string]any, q, answer string, extra map[string]any) string {
			t.Helper()
			n++
			id := fmt.Sprintf("toolu_%d", n)
			base := map[string]any{"tool_name": "AskUserQuestion", "tool_use_id": id, "tool_input": before}
			pre := clone(base)
			pre["hook_event_name"] = "PreToolUse"
			if out := x.hook(pre); out != "" {
				t.Errorf("the hook before the question said: %s", out)
			}
			post := clone(base)
			post["hook_event_name"] = "PostToolUse"
			res := map[string]any{"questions": before["questions"], "answers": map[string]string{q: answer}, "annotations": map[string]any{}}
			for k, v := range extra {
				res[k] = v
			}
			post["tool_response"] = res
			return x.hook(post)
		}
		const allow = "Allow (Recommended)"
		// Off by default: no question, and a forged pair of calls gives none.
		if q, _, reply := x.ask(); q != "" || !strings.HasPrefix(reply, "grant ") {
			t.Fatalf("a question with picks off: %q %q", q, reply)
		}
		if r := sh(t, x.p, append(append([]string{}, x.env...), "CLAUDECODE=1"), "prompts", "--claude-picks", "on"); r.code != 2 || !strings.Contains(r.stderr, "user_only") {
			t.Fatalf("a session turned picks on: exit %d %s", r.code, r.stderr)
		}
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "on"), 0, "the user turns picks on")
		q, in, _ := x.ask()
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "off"), 0, "and off")
		x.none("a pick with the switch off", call(in, q, allow, nil), "")
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "on"), 0, "and on again")

		filled := clone(in)
		filled["answers"] = map[string]string{q: allow}
		x.none("an answer filled in by the model", call(filled, q, allow, nil), "held an answer before the user saw it")
		turned := clone(in)
		opts := turned["questions"].([]any)[0].(map[string]any)["options"].([]any)
		opts[0], opts[1] = opts[1], opts[0]
		x.none("options in another order", call(turned, q, allow, nil), "the question was changed")
		more := clone(in)
		more["questions"] = append(more["questions"].([]any), map[string]any{"question": "Which color?", "header": "Color", "options": []any{}})
		x.none("a second question beside it", call(more, q, allow, nil), "the question was changed")
		x.none("another answer", call(in, q, "yes, go", nil), "did not pick")
		x.none("a timeout with the first option selected", call(in, q, allow, map[string]any{"afkTimeoutMs": 60000}), "did not pick")
		x.none("a note added to the pick", call(in, q, allow, map[string]any{"annotations": map[string]any{q: map[string]string{"notes": "only once"}}}), "did not pick")
		x.none("no answer", call(in, q, "", nil), "did not pick")
		// Esc: the hook before runs, the one after does not. A later call that
		// was never shown does not count for it.
		x.hook(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "AskUserQuestion", "tool_use_id": "toolu_esc", "tool_input": in})
		x.none("Esc", x.hook(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "AskUserQuestion", "tool_use_id": "toolu_other", "tool_input": in,
			"tool_response": map[string]any{"questions": in["questions"], "answers": map[string]string{q: allow}}}), "before the user saw it")
		// The user turns picks off while the question is open.
		open := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "AskUserQuestion", "tool_use_id": "toolu_open", "tool_input": in}
		x.hook(open)
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "off"), 0, "off with the question open")
		open["hook_event_name"], open["tool_response"] = "PostToolUse", map[string]any{"questions": in["questions"], "answers": map[string]string{q: allow}}
		x.none("a pick after the switch went off", x.hook(open), "")
		expect(t, sh(t, x.p, x.env, "prompts", "--claude-picks", "on"), 0, "on again")
		// A subagent's call, which carries this session's ID.
		sub := map[string]any{"agent_id": stranger, "hook_event_name": "PreToolUse", "tool_name": "AskUserQuestion", "tool_use_id": "toolu_sub", "tool_input": in}
		x.hook(sub)
		sub["hook_event_name"], sub["tool_response"] = "PostToolUse", map[string]any{"questions": in["questions"], "answers": map[string]string{q: allow}}
		x.none("a subagent's call", x.hook(sub), "")
		// Codex's form of a pick is nothing in a Claude Code session, also
		// with Codex's picks on.
		expect(t, sh(t, x.p, x.env, "prompts", "--codex-picks", "on"), 0, "Codex's switch")
		raw, _ := json.Marshal([]map[string]string{{"answer": allow, "question": q, "questionItemId": "x"}})
		x.none("Codex's form", x.hook(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "<send_user_message_question_reply>\n" + string(raw) + "\n</send_user_message_question_reply>"}), "not the one sunstack grant --ask wrote")
		age(t, x)
		x.none("a pick after 10 minutes", call(in, q, allow, nil), "older than 10 minutes")
		q, in, _ = x.ask()
		requireContains(t, call(in, q, "Decline", nil), "the user declined")
		x.none("a pick after Decline", call(in, q, allow, nil), "no pending request")

		q, in, _ = x.ask()
		requireContains(t, call(in, q, allow, nil), `"hookEventName":"PostToolUse"`, "The user gave grant g", "by picking")
		requireContains(t, x.live(), "given by a pick", "session "+asker)
		requireContains(t, x.log(), `"result":"pick"`, `"result":"not_shown"`, `"result":"no_pick"`)
	})
}

// A reply that sunstack enters is never the user's. The hook runs here as in
// real Codex: in a process with no pane of its own, not under the CLI.
// Sunstack refuses to type a reply at all, and a reply in its record of
// entered lines (an older sunstack typed it), of whatever pane and for
// whatever conversation, gives none. An unreadable record gives none either,
// and an unrelated driven line does not stop the user's own reply.
func TestGrantReplyEntered(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			const asker, stopped = "00000000-0000-4000-8000-0000000000f5", "00000000-0000-4000-8000-0000000000f6"
			p, other := t.TempDir(), t.TempDir()
			env := append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100")
			s := privateTmux(t, p, env)
			transcript(t, env, "claude", stopped, p)
			id := map[string][]string{"codex": {"CODEX_THREAD_ID=" + asker}, "claude": {"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + asker}}[tool]
			ask := func() string {
				t.Helper()
				r := sh(t, p, append(append([]string{}, env...), id...), "grant", "--ask", "--task", "review billing", "--to", other, "--kinds", "send", "--json")
				expect(t, r, 0, "grant --ask")
				var got struct{ Reply string }
				must(t, json.Unmarshal([]byte(r.out), &got))
				return got.Reply
			}
			hook := func(prompt string, extra ...string) string {
				t.Helper()
				c := exec.Command(bin, "hook")
				c.Dir, c.Env = p, append(append(cleanEnv(), env...), extra...)
				in, _ := json.Marshal(map[string]string{"session_id": asker, "cwd": p, "hook_event_name": "UserPromptSubmit", "prompt": prompt})
				c.Stdin = strings.NewReader(string(in))
				out, err := c.Output()
				must(t, err)
				return string(out)
			}
			live := func() string { return sh(t, p, env, "grant").out }

			// Refused before anything is typed or started.
			w := s.worker(t, tool, "")
			reply := ask()
			code := strings.TrimPrefix(reply, "grant ")
			for _, args := range [][]string{
				{"drive", w, reply}, {"drive", w, " Grant  " + strings.ToUpper(code) + "\n"}, {"drive", w, "grant no"}, {"drive", w, "grant no " + code},
				{"send", stopped, reply, "--resume"},
			} {
				if r := sh(t, p, s.env, args...); r.code != 2 || !strings.Contains(r.stderr, "grant_reply: ") || strings.Contains(r.stderr, "starts a paid model session") {
					t.Errorf("%q: exit %d %s%s", args, r.code, r.out, r.stderr)
				}
			}
			if r := sh(t, p, s.env, "drive", w, reply, "--command"); r.code == 0 {
				t.Errorf("drive --command typed a reply: %s", r.out)
			}
			if got := submitted(t, env); len(got) != 0 || strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), code) {
				t.Fatalf("a reply was typed: %q", got)
			}

			// A reply in the record of a pane, whether the hook knows no pane
			// or, from the process that started first, another one.
			expect(t, sh(t, p, s.env, "drive", w, "count the orders"), 0, "an unrelated line is driven")
			records, _ := filepath.Glob(filepath.Join(envValue(env, "SUNSTACK_HOME"), "drive", "sent-*.json"))
			if len(records) != 1 {
				t.Fatalf("records of entered lines: %v", records)
			}
			record := readText(t, records[0])
			for _, pane := range [][]string{nil, {"TMUX=" + envValue(s.env, "TMUX"), "TMUX_PANE=" + s.pane, "SUNSTACK_TMUX_SOCKET=" + s.socket}} {
				reply = ask()
				must(t, os.WriteFile(records[0], []byte(strings.ReplaceAll(record, "count the orders", reply)), 0o600))
				requireContains(t, hook(reply, pane...), "no grant: that line was entered into a pane by sunstack")
				requireContains(t, hook(reply), "no grant: no pending request has that code on this host")
				requireContains(t, live(), "no live grants")
			}
			// A record that cannot be read: no grant, and the request stays.
			reply = ask()
			must(t, os.WriteFile(records[0], []byte(record[:len(record)/2]), 0o600))
			requireContains(t, hook(reply), "no grant: sunstack cannot read its record", "in a terminal instead")
			requireContains(t, live(), "no live grants")
			must(t, os.WriteFile(records[0], []byte(record), 0o600))

			// The user's own reply, just after an unrelated line was driven, and
			// with a broken record from before the request.
			old := filepath.Join(filepath.Dir(records[0]), "sent-old.json")
			must(t, os.WriteFile(old, []byte("{"), 0o600))
			must(t, os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)))
			expect(t, sh(t, p, s.env, "drive", w, "and the totals"), 0, "another unrelated line is driven")
			requireContains(t, hook(reply), "The user gave grant g", "in this conversation")
			requireContains(t, live(), "given in chat")
			requireContains(t, readText(t, filepath.Join(envValue(env, "SUNSTACK_HOME"), "log", "grants.jsonl")), `"result":"typed_by_sunstack"`, `"result":"record_unreadable"`)
		})
	}
}
