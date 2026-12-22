package main

// v0.19.17: next suggests a name for a session Sunstack has none for.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

func TestNextSuggestsName(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	sid := "00000000-0000-4000-8000-000000001917"
	cenv := append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	next := func(dir string) string {
		r := sh(t, dir, cenv, "next", "--all")
		expect(t, r, 0, "next")
		return r.out
	}
	outside := t.TempDir()

	// A CLI title that is a free label is suggested as the name, in a team
	// and outside one.
	claudeTitle176(t, s.env, sid, titleLine176(sid, "sunstack-pm"))
	for _, dir := range []string{p, outside} {
		requireContains(t, next(dir), `This session: this session has no Sunstack name (titled "sunstack-pm")`, "do: sunstack name sunstack-pm")
	}

	// A title that cannot be a label leaves the label to the skill.
	claudeTitle176(t, s.env, sid, titleLine176(sid, "Fix the Login"))
	requireContains(t, next(outside), `titled "Fix the Login"`, "do: sunstack name <label>")

	// No title at all: the same, without the title.
	claudeTitle176(t, s.env, sid, `{"type":"user","message":{"role":"user","content":"hello"}}`)
	out := next(outside)
	requireContains(t, out, "This session: this session has no Sunstack name; its title in the CLI is then set with /rename "+core.FolderSlug(outside)+"/<label>\n", "do: sunstack name <label>")

	// A label another pane holds is never suggested.
	claudeTitle176(t, s.env, sid, titleLine176(sid, "web"))
	other := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", s.pane, "/bin/sh"))
	s.tmux(t, "set-option", "-p", "-t", other, "@sunstack_label", "web")
	requireContains(t, next(outside), "do: sunstack name <label>")

	// The suggested name works, and then the title check takes over.
	claudeTitle176(t, s.env, sid, titleLine176(sid, "review"))
	expect(t, sh(t, outside, cenv, "name", "review"), 0, "name")
	out = next(outside)
	if strings.Contains(out, "sunstack name") {
		t.Errorf("a named session is still asked to take a name:\n%s", out)
	}
	requireContains(t, out, `titled "review"`, "/rename ")

	// next --json carries the item.
	claudeTitle176(t, s.env, sid, titleLine176(sid, "sunstack-pm"))
	s.tmux(t, "set-option", "-p", "-u", "-t", s.pane, "@sunstack_label")
	s.tmux(t, "set-option", "-p", "-u", "-t", s.pane, "@sunstack_title")
	r := sh(t, outside, cenv, "next", "--json")
	expect(t, r, 0, "next --json")
	var items []struct{ Owner, Text, Do string }
	must(t, json.Unmarshal([]byte(r.out), &items))
	if len(items) == 0 || items[len(items)-1].Do != "sunstack name sunstack-pm" {
		t.Errorf("json: %s", r.out)
	}

	// A pane marked for an agent of another team gets no name line.
	s.tmux(t, "set-option", "-p", "-t", s.pane, "@sunstack", "builder.alice")
	if out := next(outside); strings.Contains(out, "sunstack name") {
		t.Errorf("an agent's pane is asked to take a name:\n%s", out)
	}
}

// A plain terminal (no Claude Code or Codex) gets no name line.
func TestNextNoNameLineInTerminal(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	r := sh(t, t.TempDir(), s.env, "next")
	expect(t, r, 0, "next")
	if strings.Contains(r.out, "This session:") {
		t.Errorf("a terminal got a name line:\n%s", r.out)
	}
}

var msgIDRe = regexp.MustCompile(`\d{8}T\d{6}Z-[A-Za-z0-9._-]+`)

// send --wait to an agent session in the middle of a turn: it waits for the
// turn. If that turn took the message, its reply is printed; if not, the
// check command is typed after it and that turn's reply printed.
func TestSendWaitBusyRecipient(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"pending", "taken", "another session", "acked"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			s.tmux(t, "send-keys", "-t", s.pane, "-l", "SUNSTACK_TEST_MODE=idle SUNSTACK_TEST_TURN_MS=4000 SUNSTACK_TEST_DRIVE=1 codex")
			s.tmux(t, "send-keys", "-t", s.pane, "Enter")
			eventually(t, "stand-in input box", func() bool {
				return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", s.pane), "Test ")
			})
			r := sh(t, p, s.env, "as", "reviewer", "--tool", "codex")
			expect(t, r, 0, "the agent session takes reviewer")
			tok := field(tokenRe, r.out)
			var env []string
			for _, e := range s.env {
				if !strings.HasPrefix(e, "TMUX_PANE=") {
					env = append(env, e)
				}
			}
			// The user starts a long turn in that pane.
			s.tmux(t, "send-keys", "-t", s.pane, "-l", "working")
			s.tmux(t, "send-keys", "-t", s.pane, "Enter")
			eventually(t, "the turn starts", func() bool { return len(submitted(t, s.env)) == 1 })

			done := make(chan result, 1)
			go func() {
				done <- sh(t, p, env, "send", "reviewer", "is the review done?", "--type", "question", "--wait", "--timeout", "60")
			}()
			if state != "pending" {
				if state == "another session" {
					second := sh(t, p, env, "as", "reviewer", "--join", "--task", "second", "--tool", "claude")
					expect(t, second, 0, "join")
					tok = field(tokenRe, second.out)
				}
				var id string
				eventually(t, "the message is in the inbox", func() bool {
					id = msgIDRe.FindString(sh(t, p, s.env, "check", "reviewer", "--token", tok).out)
					return id != ""
				})
				expect(t, sh(t, p, s.env, "take", "reviewer", id, "--token", tok), 0, "take")
				if state == "acked" {
					expect(t, sh(t, p, s.env, "ack", "reviewer", id, "--token", tok), 0, "ack")
				}
			}
			r = <-done
			if state == "another session" || state == "acked" {
				expect(t, r, 5, "unattributed reply")
				requireContains(t, r.stderr, "unconfirmed")
				if strings.Contains(r.out, "reply: working") || len(submitted(t, s.env)) != 1 {
					t.Fatalf("unrelated reply or duplicate check: %s", r.out)
				}
				return
			}
			expect(t, r, 0, "send --wait")
			got := submitted(t, s.env)
			if state == "taken" {
				requireContains(t, r.stderr, "the turn that was running took the message")
				requireContains(t, r.out, "reply: working")
				if len(got) != 1 {
					t.Fatalf("typed after the turn took the message: %q", got)
				}
				return
			}
			requireContains(t, r.out, "reply: $sunstack:check a new question message is waiting")
			if len(got) != 2 || !strings.Contains(got[1], "sunstack:check") {
				t.Fatalf("typed %q", got)
			}
		})
	}
}

// Inside Codex's sandbox the tmux socket is blocked, so the pane cannot be
// found: next says so, and sunstack name names the cause.
func TestNameInCodexSandbox(t *testing.T) {
	p := fixture(t)
	env := append(isolatedEnv(t), "CODEX_THREAD_ID=019a0000-0000-7000-8000-000000001917", "CODEX_SANDBOX=seatbelt", "TMUX_TMPDIR="+t.TempDir())
	dir := t.TempDir()
	r := sh(t, dir, env, "next")
	expect(t, r, 0, "next")
	requireContains(t, r.out, "could not be read", "the Codex sandbox hides its tmux pane", "was not checked", "do: /rename "+core.FolderSlug(dir)+"/<label>")
	r = sh(t, p, env, "name", "review")
	expect(t, r, 1, "name in the sandbox")
	requireContains(t, r.stderr, "sandbox", "outside the sandbox", "by typing /rename "+core.FolderSlug(p)+"/review")
}

// An agent session whose pane cannot be found (a Codex command runs away
// from its pane's terminal) still changes its task label, found by its
// session ID.
func TestNameAgentSessionWithoutPane(t *testing.T) {
	p := fixture(t)
	env := append(isolatedEnv(t), "CODEX_THREAD_ID=019a0000-0000-7000-8000-000000001918", "TMUX_TMPDIR="+t.TempDir())
	expect(t, sh(t, p, env, "as", "reviewer", "--task", "web", "--tool", "codex"), 0, "claim")
	r := sh(t, p, env, "name", "fix-auth")
	expect(t, r, 0, "name")
	requireContains(t, r.out, "reviewer_fix-auth")
	// In the sandbox too: the claim needs no tmux.
	r = sh(t, p, append(env, "CODEX_SANDBOX=seatbelt"), "name", "fix-login")
	expect(t, r, 0, "name in the sandbox")
	requireContains(t, r.out, "reviewer_fix-login")
}

// Triage 2026-12-01: an agent session renamed its task, then got a task for
// its agent; check must list it (reported as "No messages").
func TestCheckAfterRename(t *testing.T) {
	p, env := team086(t)
	sid := "00000000-0000-4000-8000-000000001920"
	cenv := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	r := sh(t, p, cenv, "as", "builder.bob", "--task", "closeout")
	expect(t, r, 0, "claim")
	tok := field(tokenRe, r.out)
	expect(t, sh(t, p, cenv, "name", "phase-b-prep"), 0, "rename the task")
	dir := t.TempDir()
	brief := writeFile(t, dir, "b.md", fullBrief)
	r = sh(t, p, env, "send", "builder.bob", "--type", "task", "--file", brief)
	expect(t, r, 0, "send")
	id := field(msgRe, r.out)
	r = sh(t, p, cenv, "check", "builder.bob", "--token", tok)
	expect(t, r, 0, "check")
	requireContains(t, r.out, id)
}

// Triage 2026-11-16: a shutdown for one session, left after that session
// ended, reached every new session of the agent.
func TestShutdownStaysWithItsSession(t *testing.T) {
	p, env := team086(t)
	ta := field(tokenRe, sh(t, p, env, "as", "builder.bob", "--task", "recvm").out)
	expect(t, sh(t, p, env, "send", "builder.bob_recvm", "after you", "--type", "fyi"), 0, "fyi for that session")
	expect(t, sh(t, p, env, "dismiss", "builder.bob_recvm"), 0, "dismiss")
	requireContains(t, sh(t, p, env, "check", "builder.bob", "--token", ta).out, "type: shutdown", "after you")
	expect(t, sh(t, p, env, "release", "builder.bob", "--token", ta), 0, "the session ends")
	tb := field(tokenRe, sh(t, p, env, "as", "builder.bob", "--task", "next").out)
	r := sh(t, p, env, "check", "builder.bob", "--token", tb)
	if strings.Contains(r.out, "type: shutdown") {
		t.Errorf("a new session got the ended session's shutdown:\n%s", r.out)
	}
	// Other messages left for the ended session still pass on.
	requireContains(t, r.out, "after you")
}

// reopen resumes a session with the launcher spawn would pick, or the one
// asked for, so a session on another account comes back on it.
func TestReopenUsesLauncher(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	sid := "00000000-0000-4000-8000-000000001921"
	transcript(t, env, "claude", sid, p)
	s := privateTmux(t, p, env)
	expect(t, sh(t, p, s.env, "launch", "set", "acct2", "--tool", "claude", "--args", "--model opus"), 0, "set")
	expect(t, sh(t, p, s.env, "launch", "default", "claude", "acct2"), 0, "default")
	r := sh(t, p, s.env, "reopen", sid, "--place", "here")
	expect(t, r, 0, "reopen")
	requireContains(t, r.out, "launcher acct2 (host default)")
	eventually(t, "the CLI starts", func() bool { return len(launches(t, env)) == 1 })
	got := strings.Join(launches(t, env)[0].Args, " ")
	if !strings.Contains(got, "--model opus") || !strings.Contains(got, "--resume "+sid) {
		t.Errorf("resumed with %q", got)
	}
	expect(t, sh(t, p, s.env, "reopen", sid, "--launcher", "nope"), 2, "an unknown launcher")
}

// launch set keeps a quoted word with spaces whole (a PATH with an app
// folder in it), and two writers at once both land.
func TestLaunchSetQuotedWords(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	expect(t, sh(t, p, env, "launch", "set", "acct2", "--tool", "claude", "--env", `PATH="/opt/My App/bin:/usr/bin" FOO=1`, "--args", `--settings '{"a": 1}'`), 0, "set")
	var c core.LaunchConfig
	b, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "launch.json"))
	must(t, err)
	must(t, json.Unmarshal(b, &c))
	l := c.Launchers["acct2"]
	if l.Env["PATH"] != "/opt/My App/bin:/usr/bin" || l.Env["FOO"] != "1" || len(l.Args) != 2 || l.Args[1] != `{"a": 1}` {
		t.Errorf("launcher %+v", l)
	}
	expect(t, sh(t, p, env, "launch", "set", "x", "--tool", "claude", "--args", `"open`), 2, "an unclosed quote")

	done := make(chan result, 8)
	for i := 0; i < 8; i++ {
		go func(i int) { done <- sh(t, p, env, "launch", "set", fmt.Sprintf("l%d", i), "--tool", "codex") }(i)
	}
	for i := 0; i < 8; i++ {
		expect(t, <-done, 0, "parallel set")
	}
	r := sh(t, p, env, "launch", "list")
	for i := 0; i < 8; i++ {
		requireContains(t, r.out, fmt.Sprintf("l%d (codex)", i))
	}
}

func TestNudgeKeepsExistingText(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex"} {
		line := core.NudgePrompt(tool, &core.Message{Type: "task"})
		for _, draft := range []string{"message is waiting", line, line[2:], "my own words"} {
			t.Run(tool+"/"+draft, func(t *testing.T) {
				p := fixture(t)
				s := privateTmux(t, p, isolatedEnv(t))
				env := agentPane(t, p, s, tool, "1")
				s.tmux(t, "send-keys", "-t", s.pane, "-l", draft)
				screen := func() string { return s.tmux(t, "capture-pane", "-p", "-t", s.pane) }
				eventually(t, "the draft shows", func() bool { return strings.Contains(screen(), draft) })
				before := screen()
				checkKeys := s.noKeys(t)
				r := sh(t, p, env, "send", "reviewer", "please look", "--type", "question")
				expect(t, r, 0, "message delivered without a nudge")
				requireContains(t, r.out, "not nudged", "draft")
				r = sh(t, p, env, "send", "reviewer", "again", "--type", "question", "--wait")
				expect(t, r, 4, "send --wait refuses a draft")
				requireContains(t, r.stderr, "draft")
				checkKeys()
				if screen() != before || len(submitted(t, s.env)) != 0 {
					t.Fatal("draft changed or submitted")
				}
			})
		}
	}
}

// F1: outside a team, a free session is reached by its name. F4: a session
// that has had no prompt yet gets a clear next step, not not_found.
func TestSendFreeSessionByNameOutsideTeam(t *testing.T) {
	p, s, panes, entries := review172Sessions(t)
	_ = p
	s.tmux(t, "set-option", "-p", "-t", panes[0], "@sunstack_label", "probe")
	outside := t.TempDir()
	r := sh(t, outside, s.env, "send", "probe", "hello", "--type", "fyi", "--no-nudge")
	expect(t, r, 0, "send by name outside a team")
	requireContains(t, r.out, "to session "+entries[0]["sessionId"].(string))
	expect(t, sh(t, outside, s.env, "send", "nobody", "hello", "--type", "fyi"), 1, "an unknown name")
}

func TestSendSessionWithNoPromptYet(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	s.start(t, "codex", "idle")
	eventually(t, "stand-in launches", func() bool { return len(launches(t, s.env)) == 1 })
	r := sh(t, t.TempDir(), s.env, "send", s.pane, "hello", "--type", "fyi")
	expect(t, r, 1, "no session yet")
	requireContains(t, r.stderr, "no_session_yet", "sunstack drive "+s.pane)
}

// Work sent to an agent of another team on this host shows in the
// sender's next when that agent's session waits at an approval prompt,
// with the team in front and a jump by pane.
func TestWaitingLineAcrossTeams(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	env := agentPane(t, p, s, "codex", "approval")
	other := t.TempDir()
	expect(t, sh(t, other, env, "init"), 0, "init the sender's team")
	var team string
	for _, l := range strings.Split(sh(t, other, env, "teams").out, "\n") {
		if f := strings.Fields(l); len(f) > 0 && strings.Contains(l, p) {
			team = f[0]
		}
	}
	if team == "" {
		t.Fatalf("the agent's team is not indexed:\n%s", sh(t, other, env, "teams").out)
	}
	r := sh(t, other, env, "send", team+"/reviewer", "please run the checks", "--type", "question")
	expect(t, r, 0, "send across teams")
	eventually(t, "the agent stops at the approval prompt", func() bool {
		return strings.Contains(sh(t, other, env, "next").out, "waits at a menu or an approval prompt in pane "+s.pane)
	})
	requireContains(t, sh(t, other, env, "next").out, team+"/reviewer", "sunstack attach "+s.pane)
}

// org --attention names the work a waiting agent session holds.
func TestAttentionNamesTheWork(t *testing.T) {
	p, s, panes, entries := review172Sessions(t)
	sid := entries[0]["sessionId"].(string)
	entries[0]["status"] = "waiting"
	claudeList(t, s.env, entries[0])
	expect(t, sh(t, p, review172Identity(s, panes[0], sid), "as", "reviewer"), 0, "claim")
	r := sh(t, p, s.env, "send", "reviewer", "please run the checks", "--type", "question", "--no-nudge")
	expect(t, r, 0, "send")
	requireContains(t, sh(t, p, s.env, "org", "--attention").out, "on question "+field(msgRe, r.out)+" from user")
}
