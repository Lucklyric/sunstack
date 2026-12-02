package main

// v0.19.17: next suggests a name for a session Sunstack has none for.

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func TestNextSuggestsName(t *testing.T) {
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
	requireContains(t, out, "This session: this session has no Sunstack name\n", "do: sunstack name <label>")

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
	for _, took := range []bool{false, true} {
		t.Run(map[bool]string{false: "not taken", true: "taken"}[took], func(t *testing.T) {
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
			if took {
				// The running turn handles the message itself.
				var id string
				eventually(t, "the message is in the inbox", func() bool {
					id = msgIDRe.FindString(sh(t, p, s.env, "check", "reviewer", "--token", tok).out)
					return id != ""
				})
				expect(t, sh(t, p, s.env, "take", "reviewer", id, "--token", tok), 0, "take")
			}
			r = <-done
			expect(t, r, 0, "send --wait")
			got := submitted(t, s.env)
			if took {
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
	r := sh(t, t.TempDir(), env, "next")
	expect(t, r, 0, "next")
	requireContains(t, r.out, "the Codex sandbox hides this session's tmux pane", "outside the sandbox")
	r = sh(t, p, env, "name", "review")
	expect(t, r, 1, "name in the sandbox")
	requireContains(t, r.stderr, "sandbox", "outside the sandbox")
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
