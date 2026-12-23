package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A session on another host is closed through that host: sunstack kill
// <host>:<session ID> --yes travels as a spawn request, so only a trusted
// host that is not restricted is answered, and a Claude Code or Codex
// session asks under a grant that covers resume for that host. The other
// host does what kill does there, with kill's checks: the pane of a running
// session is closed at once, also in a turn, and one that does not run, is
// in no pane or works as an agent is refused with what changes that. A
// temporary resume there closes the pane it opened once the reply is in.
// Each close is in that host's log with the asking host and session.
func TestRemoteClose(t *testing.T) {
	t.Parallel()
	events := t.TempDir()
	home := t.TempDir()
	agents := filepath.Join(home, "agents.json")
	must(t, os.WriteFile(agents, []byte("[]"), 0o600))
	work := filepath.Join(home, "billing")
	must(t, os.MkdirAll(work, 0o755))
	shared := []string{"HOME=" + home, "SUNSTACK_CLAUDE_AGENTS=" + agents, "SUNSTACK_TEST_EVENTS=" + events}
	s := privateTmux(t, work, append(append([]string{}, shared...), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100"))
	hubHost, _, _ := newOrgEnv(t, append([]string{"SUNSTACK_TMUX_SOCKET=" + s.socket}, shared...))

	// The other host's sessions, started by hand in its tmux server.
	names := []string{"idle", "second", "busy", "agent"}
	pane := map[string]string{}
	for _, n := range names {
		pane[n] = s.worker(t, "claude", "")
		s.tmux(t, "select-layout", "-t", s.pane, "tiled")
	}
	for _, n := range names {
		eventually(t, "the "+n+" session shows its screen", func() bool {
			return core.ReadyForInput("claude", s.tmux(t, "capture-pane", "-p", "-t", pane[n]))
		})
	}
	ttys := withTTYs(t, s.env)
	var byPID map[string]string
	must(t, json.Unmarshal([]byte(envValue(ttys, "SUNSTACK_TEST_PROCESS_TTYS")), &byPID))
	sid := map[string]string{}
	var list []map[string]any
	for _, n := range names {
		tty := strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane[n], "#{pane_tty}"), "/dev/")
		for pid, at := range byPID {
			if at != tty {
				continue
			}
			n1, _ := strconv.Atoi(pid)
			sid[n] = standInSID(n1)
			status := "idle"
			if n == "busy" {
				status = "busy"
			}
			list = append(list, map[string]any{"pid": n1, "sessionId": sid[n], "cwd": work, "kind": "interactive", "status": status})
			transcript(t, shared, "claude", sid[n], work)
		}
		if sid[n] == "" {
			t.Fatalf("no stand-in process on the terminal of the %s pane", n)
		}
	}
	// One that runs outside tmux, and one that does not run.
	const outside, stopped = "00000000-0000-4000-8000-0000000000c1", "00000000-0000-4000-8000-0000000000c2"
	bare := exec.Command("sleep", "300")
	must(t, bare.Start())
	t.Cleanup(func() { _ = bare.Process.Kill(); _, _ = bare.Process.Wait() })
	list = append(list, map[string]any{"pid": bare.Process.Pid, "sessionId": outside, "cwd": work, "kind": "interactive", "status": "idle"})
	for _, id := range []string{outside, stopped} {
		transcript(t, shared, "claude", id, work)
	}
	claudeList(t, shared, list...)
	// One works as an agent of a team there.
	team := hubHost.team(t, "kite")
	claim := append(append([]string{}, hubHost.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid["agent"], "TMUX="+envValue(s.env, "TMUX"), "TMUX_PANE="+pane["agent"], "SUNSTACK_TEST_PROCESS_TTYS="+envValue(ttys, "SUNSTACK_TEST_PROCESS_TTYS"))
	expect(t, sh(t, team, claim, "as", "builder.alice"), 0, "the agent session takes its identity")

	hubHost.env = append(hubHost.env, "SUNSTACK_TEST_PROCESS_TTYS="+envValue(ttys, "SUNSTACK_TEST_PROCESS_TTYS"))
	addr := hubHost.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hubHost.run(t, "org", "keys").out, "laptop")
	})
	panes := func() int { return len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))) }
	before := panes()
	to := func(n string) string { return "hub-host:" + sid[n] }
	const asker = "00000000-0000-4000-8000-0000000000c8"
	live := exec.Command("sleep", "300")
	must(t, live.Start())
	t.Cleanup(func() { _ = live.Process.Kill(); _, _ = live.Process.Wait() })
	claudeList(t, laptop.env, map[string]any{"pid": live.Process.Pid, "sessionId": asker, "cwd": laptop.home, "kind": "interactive", "status": "idle"})
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker)}

	// Not without the user's yes, a trusted host, or a grant for a session.
	expect(t, laptop.run(t, "kill", to("idle")), 2, "a close on another host without --yes")
	expect(t, laptop.run(t, "kill", to("idle"), "--yes", "--expect", sid["idle"]), 2, "--expect across hosts")
	r := laptop.run(t, "kill", to("idle"), "--yes")
	if r.code == 0 || !strings.Contains(r.stderr, "untrusted") || !strings.Contains(r.stderr, "sunstack org trust laptop") {
		t.Fatalf("a close from a host not trusted: exit %d %s", r.code, r.stderr)
	}
	expect(t, hubHost.run(t, "org", "trust", "laptop"), 0, "trust the laptop")
	r = agent.run(t, "kill", to("idle"), "--yes")
	if r.code != 4 || !strings.Contains(r.stderr, "no_grant") || !strings.Contains(r.stderr, "--kinds resume") {
		t.Fatalf("a close on another host from a session with no grant: exit %d %s", r.code, r.stderr)
	}
	give := func(args ...string) string {
		t.Helper()
		r := laptop.run(t, append([]string{"grant", asker, "--json", "--task", "tidy up"}, args...)...)
		expect(t, r, 0, "give a grant")
		var g struct{ ID string }
		must(t, json.Unmarshal([]byte(r.out), &g))
		return g.ID
	}
	r = agent.run(t, "kill", to("idle"), "--yes", "--grant", give("--to", "host:hub-host", "--kinds", "send"))
	if r.code != 4 || !strings.Contains(r.stderr, "out_of_scope") {
		t.Fatalf("a close under a grant for send: exit %d %s", r.code, r.stderr)
	}

	// What the other host refuses, each with its reason and what changes it.
	for _, c := range []struct{ to, reason, fix string }{
		{to("agent"), "agent_session", "sunstack dismiss builder.alice"},
		{"hub-host:" + outside, "no_pane", "Close it there"},
		{"hub-host:" + stopped, "not_running", "no pane to close"},
		{"hub-host:00000000-0000-4000-8000-0000000000c9", "not_found", ""},
	} {
		r := laptop.run(t, "kill", c.to, "--yes", "--json")
		var got struct{ Result, Reason, Message string }
		_ = json.Unmarshal([]byte(r.out), &got)
		if r.code != 1 || !strings.Contains(r.stderr, c.reason+": ") || got.Result != "refused" || got.Reason != c.reason || !strings.Contains(got.Message, c.fix) {
			t.Errorf("close %s, want %s (%s): exit %d %s%s", c.to, c.reason, c.fix, r.code, r.out, r.stderr)
		}
	}
	if panes() != before {
		t.Fatalf("a refused close closed a pane: %d panes, before %d", panes(), before)
	}

	// A session with no agent: closed, by the user and by a session under
	// its grant, and in a turn too, as kill closes one on its own host.
	r = laptop.run(t, "kill", to("idle"), "--yes", "--json")
	expect(t, r, 0, "close an idle session on another host")
	var closed struct{ Result, Session, Pane, Tool string }
	must(t, json.Unmarshal([]byte(r.out), &closed))
	if closed.Result != "closed" || closed.Session != sid["idle"] || closed.Pane != pane["idle"] || closed.Tool != "claude" {
		t.Fatalf("the close: %s", r.out)
	}
	r = agent.run(t, "kill", to("second"), "--yes", "--grant", give("--to", "host:hub-host", "--kinds", "resume"))
	expect(t, r, 0, "a session closes one under its grant")
	requireContains(t, r.out, "closed session "+sid["second"]+" on hub-host (pane "+pane["second"]+")")
	r = laptop.run(t, "kill", to("busy"), "--yes")
	expect(t, r, 0, "close a session in a turn on another host")
	requireContains(t, r.out, "closed session "+sid["busy"]+" on hub-host (pane "+pane["busy"]+")")
	left := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}") + "\n"
	if panes() != before-3 || strings.Contains(left, pane["idle"]+"\n") || strings.Contains(left, pane["second"]+"\n") || strings.Contains(left, pane["busy"]+"\n") {
		t.Fatalf("after three closes: %d panes, before %d: %s", panes(), before, left)
	}
	log := readText(t, hubHost.file("log/reads.jsonl"))
	requireContains(t, log,
		`"from":"laptop","kind":"close","session":"`+sid["idle"]+`","result":"closed"`,
		`"from":"laptop","by":"claude session `+asker+`","kind":"close","session":"`+sid["second"]+`","result":"closed"`,
		`"kind":"close","session":"`+sid["agent"]+`","result":"agent_session"`)

	// The view names it on both sides.
	soon(t, "the view shows close", func() bool {
		out := laptop.run(t, "org", "--by", "host").out
		_, can, _ := strings.Cut(out, "you can here -> hub-host: ")
		can, _, _ = strings.Cut(can, "\n")
		return strings.Contains(can, "close")
	})

	// A temporary resume: that host closes the pane it opened after the reply.
	r = laptop.run(t, "send", "hub-host:"+stopped, "count the orders", "--resume", "--temp", "--json")
	expect(t, r, 0, "a temporary resume on another host")
	var resumed struct {
		Pane string
		Temp bool
	}
	must(t, json.Unmarshal([]byte(r.out), &resumed))
	if !resumed.Temp || !strings.HasPrefix(resumed.Pane, "%") {
		t.Fatalf("the temporary resume: %s", r.out)
	}
	soon(t, "the resumed session got the text", func() bool {
		return strings.Contains(strings.Join(submitted(t, []string{"SUNSTACK_TEST_EVENTS=" + events}), "\n"), "count the orders")
	})
	soon(t, "the temporary pane is closed", func() bool {
		return panes() == before-3 && !strings.Contains(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")+"\n", resumed.Pane+"\n")
	})
	soon(t, "the temporary close is logged", func() bool {
		return strings.Contains(readText(t, hubHost.file("log/reads.jsonl")), `"kind":"close","session":"`+stopped+`","result":"closed"`)
	})

	// A resume that stops at Codex's hook review is not confirmed: the
	// refusal says what the pane shows and how to close it, and the asker
	// closes that pane under the grant that covered the resume. With --temp
	// that host closes the pane itself.
	const waits, waitsTemp = "00000000-0000-4000-8000-0000000000c3", "00000000-0000-4000-8000-0000000000c4"
	for _, id := range []string{waits, waitsTemp} {
		transcript(t, shared, "codex", id, work)
	}
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_MODE", "codexhooks")
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_HOOKS_WAIT", "1")
	grant := give("--to", "host:hub-host", "--kinds", "resume")
	temp := make(chan result, 1)
	go func() {
		temp <- agent.run(t, "send", "hub-host:"+waitsTemp, "count the orders", "--resume", "--temp", "--grant", grant)
	}()
	r = agent.run(t, "send", "hub-host:"+waits, "count the orders", "--resume", "--grant", grant)
	if r.code == 0 || !strings.Contains(r.stderr, "unconfirmed") || !strings.Contains(r.stderr, "The pane shows Codex's hook review") || !strings.Contains(r.stderr, "The text was not delivered") || !strings.Contains(r.stderr, "sunstack kill hub-host:"+waits+" --yes") {
		t.Fatalf("a resume that stops at the hook review: exit %d %s%s", r.code, r.out, r.stderr)
	}
	r = <-temp
	if r.code == 0 || !strings.Contains(r.stderr, "unconfirmed") || !strings.Contains(r.stderr, "The pane shows Codex's hook review") || !strings.Contains(r.stderr, "The text was not delivered") || !strings.Contains(r.stderr, "The pane was closed (--temp)") {
		t.Fatalf("a temporary resume that stops at the hook review: exit %d %s%s", r.code, r.out, r.stderr)
	}
	if panes() != before-2 {
		t.Fatalf("after two resumes that did not confirm: %d panes, want %d (one left, the temporary one closed)", panes(), before-2)
	}
	r = agent.run(t, "kill", "hub-host:"+waits, "--yes", "--grant", grant)
	expect(t, r, 0, "close the pane of a resume that did not confirm")
	requireContains(t, r.out, "closed session "+waits+" on hub-host")
	if panes() != before-3 {
		t.Fatalf("after closing the unconfirmed pane: %d panes, want %d", panes(), before-3)
	}
	log = readText(t, hubHost.file("log/reads.jsonl"))
	requireContains(t, log,
		`"by":"claude session `+asker+`","kind":"close","session":"`+waits+`","result":"closed"`,
		`"by":"claude session `+asker+`","kind":"close","session":"`+waitsTemp+`","result":"closed"`)
	if got := strings.Join(submitted(t, []string{"SUNSTACK_TEST_EVENTS=" + events}), "\n"); strings.Contains(got, "choice:") {
		t.Fatalf("a key was pressed at the hook review: %s", got)
	}
	s.tmux(t, "set-environment", "-gu", "SUNSTACK_TEST_MODE")
	s.tmux(t, "set-environment", "-gu", "SUNSTACK_TEST_HOOKS_WAIT")

	// Taken back for that host: refused with the reason and the fix.
	expect(t, hubHost.run(t, "org", "deny", "laptop", "spawn"), 0, "deny spawn")
	r = laptop.run(t, "kill", to("agent"), "--yes")
	if r.code == 0 || !strings.Contains(r.stderr, "restricted") || !strings.Contains(r.stderr, "sunstack org allow laptop spawn") {
		t.Errorf("a close after deny spawn: exit %d %s", r.code, r.stderr)
	}

	// tmux told the connector of all this, and of none of it as someone
	// else's: Sunstack marks what it types and closes.
	if got := s.tmux(t, "show-options", "-gqv", "@sunstack_ended"); !strings.Contains(got, "own:%") {
		t.Errorf("no close of Sunstack's is marked: %q", got)
	}
	time.Sleep(3 * time.Second) // a line comes once the pane is quiet
	if log := readText(t, hubHost.file("log/ops.jsonl")); strings.Contains(log, "direct_tmux") {
		t.Errorf("Sunstack's own work is in the log as somebody's tmux command:\n%s", log)
	}
}
