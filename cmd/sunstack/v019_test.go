package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// v0.19.0 (design §47): drive a session: prompt, wait, read the reply.

// worker starts a stand-in CLI by hand in a second pane (a session sunstack
// did not start) and returns its pane, without waiting for it to be ready.
func (s *tmuxFixture) worker(t *testing.T, tool, env string) string {
	t.Helper()
	pane := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-c", "#{pane_current_path}", "-t", s.pane, "/bin/sh"))
	s.tmux(t, "send-keys", "-t", pane, "-l", "SUNSTACK_TEST_MODE= "+env+" "+tool)
	s.tmux(t, "send-keys", "-t", pane, "Enter")
	return pane
}

// A prompt sent right after a session starts is never lost: drive waits for
// the input box, and reports a prompt as sent only once a turn began. The
// reply is read from the transcript, also one that starts with the first
// prompt.
func TestDriveFreshSession(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ tool, drive string }{{"codex", "1"}, {"codex", "late"}, {"claude", "1"}} {
		t.Run(c.tool+"-"+c.drive, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			events := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			// Only the loading is held here: each worker's one turn runs.
			must(t, os.WriteFile(filepath.Join(events, "release-1"), nil, 0o600))
			for i := 0; i < 2; i++ {
				// Still loading until the test says ready: keys typed then are lost.
				w := s.worker(t, c.tool, "SUNSTACK_TEST_SLOW_MS=1 SUNSTACK_TEST_HOLD="+events+" SUNSTACK_TEST_DRIVE="+c.drive)
				// Enter only queues the command. Wait for the worker to take the
				// foreground so drive cannot mistake the starting pane for a shell.
				eventually(t, "the loading screen", func() bool {
					return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Starting, loading plugins")
				})
				reads := func() int {
					b, _ := os.ReadFile(filepath.Join(events, "capture.log"))
					return strings.Count(string(b), "-t "+w+"\n")
				}
				seen := reads()
				done := make(chan result, 1)
				go func() { done <- sh(t, p, s.env, "drive", w, "reply OK") }()
				eventually(t, "drive reads the loading screen", func() bool {
					select {
					case r := <-done:
						t.Fatalf("round %d: drive exited while loading: %+v", i, r)
					default:
					}
					return reads() >= seen+2
				})
				must(t, os.WriteFile(filepath.Join(events, "ready-"+w), nil, 0o600))
				var r result
				select {
				case r = <-done:
				case <-time.After(60 * time.Second):
					t.Fatalf("round %d: drive did not end; screen: %q; files: %v", i, s.tmux(t, "capture-pane", "-p", "-t", w), func() []string { m, _ := filepath.Glob(filepath.Join(events, "*")); return m }())
				}
				expect(t, r, 0, "drive a fresh session")
				if strings.TrimSpace(r.out) != "reply: reply OK" {
					t.Fatalf("round %d: reply %q, stderr %q", i, r.out, r.stderr)
				}
				s.tmux(t, "kill-pane", "-t", w)
			}
		})
	}
}

// A long or many-line prompt goes in a file, named by one fixed line, and a
// narrow pane that wraps that line changes nothing.
func TestDriveLongPrompt(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			w := s.worker(t, tool, "SUNSTACK_TEST_WRAP=30 SUNSTACK_TEST_DRIVE=1")
			brief := filepath.Join(t.TempDir(), "brief.md")
			text := "Review $HOME and @mentions.\nPress enter to continue? (y/n)\n› 2. not a menu\n"
			must(t, os.WriteFile(brief, []byte(text), 0o600))
			r := sh(t, p, s.env, "drive", w, "--file", brief)
			expect(t, r, 0, "drive with a file")
			if strings.TrimSpace(r.out) != "reply: "+strings.TrimSpace(text) {
				t.Fatalf("reply %q", r.out)
			}
			// What was typed is the fixed line, never the prompt's text.
			typed := ""
			files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "input-*.jsonl"))
			for _, f := range files {
				b, _ := os.ReadFile(f)
				typed += string(b)
			}
			if !strings.Contains(typed, "and follow the instructions in it.") || strings.Contains(typed, "not a menu") {
				t.Errorf("typed %q", typed)
			}
			// A one-line prompt with a character that opens a popup also goes in a file.
			r = sh(t, p, s.env, "drive", w, "what is $HOME")
			expect(t, r, 0, "a prompt with $")
			requireContains(t, r.out, "reply: what is $HOME")
		})
	}
}

// The parts of the loop: --no-wait, --wait, --reply, --cancel, a session in
// a turn, a timeout, and a turn that stops at an approval prompt.
func TestDriveTurn(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			// Each turn runs until the test writes release-<n> into the hold folder.
			hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			release := func(n int) { must(t, os.WriteFile(filepath.Join(hold, "release-"+strconv.Itoa(n)), nil, 0o600)) }
			w := s.worker(t, tool, "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1")
			// The stand-in is up, with its transcript, once its input box shows.
			eventually(t, "the session shows its input box", func() bool {
				return core.ReadyForInput(tool, s.tmux(t, "capture-pane", "-p", "-t", w))
			})
			expect(t, sh(t, p, s.env, "drive", w, "--reply"), 1, "no transcript or no turn yet")

			r := sh(t, p, s.env, "drive", w, "first", "--no-wait")
			expect(t, r, 0, "no-wait")
			requireContains(t, r.out, "took the prompt", "--wait")
			expect(t, sh(t, p, s.env, "drive", w, "second"), 4, "a session in a turn")
			expect(t, sh(t, p, s.env, "drive", w, "--reply"), 5, "no finished turn")
			r = sh(t, p, s.env, "drive", w, "--wait", "--timeout", "1")
			expect(t, r, 5, "timeout")
			requireContains(t, r.stderr, "timeout", "--wait")
			release(1)
			r = sh(t, p, s.env, "drive", w, "--wait")
			expect(t, r, 0, "wait")
			if strings.TrimSpace(r.out) != "reply: first" {
				t.Fatalf("reply %q", r.out)
			}
			if got := sh(t, p, s.env, "drive", w, "--reply"); strings.TrimSpace(got.out) != "reply: first" {
				t.Fatalf("--reply %q %q", got.out, got.stderr)
			}
			r = sh(t, p, s.env, "drive", w, "--wait")
			expect(t, r, 0, "wait with no turn running")
			requireContains(t, r.stderr, "no turn is running")

			expect(t, sh(t, p, s.env, "drive", w, "third", "--no-wait"), 0, "third")
			r = sh(t, p, s.env, "drive", w, "--cancel")
			expect(t, r, 0, "cancel")
			requireContains(t, r.out, "stopped the turn")
			requireContains(t, sh(t, p, s.env, "drive", w, "--cancel").out, "no turn is running")
			// The session takes the next prompt. Turn 2 was the cancelled one.
			release(3)
			r = sh(t, p, s.env, "drive", w, "fourth")
			expect(t, r, 0, "after a cancel")
			requireContains(t, r.out, "reply: fourth")

			expect(t, sh(t, p, s.env, "drive", w), 2, "no prompt")
			expect(t, sh(t, p, s.env, "drive", w, "x", "--wait"), 2, "a prompt with --wait")
			expect(t, sh(t, p, s.env, "drive", s.pane, "x"), 2, "its own session")
		})
	}
	// A Claude Code that writes no end record: its own idle report ends the turn.
	t.Run("noduration", func(t *testing.T) {
		t.Parallel()
		p := fixture(t)
		s := privateTmux(t, p, isolatedEnv(t))
		w := s.worker(t, "claude", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE=noduration")
		r := sh(t, p, s.env, "drive", w, "hello")
		expect(t, r, 0, "a turn with no end record")
		requireContains(t, r.out, "reply: hello")
		expect(t, sh(t, p, s.env, "drive", w, "again"), 0, "the next prompt is not refused as busy")
	})
	// A menu already on the screen: nothing is typed into it.
	t.Run("menu", func(t *testing.T) {
		t.Parallel()
		p := fixture(t)
		s := privateTmux(t, p, isolatedEnv(t))
		w := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-c", "#{pane_current_path}", "-t", s.pane, "/bin/sh"))
		s.tmux(t, "send-keys", "-t", w, "-l", "SUNSTACK_TEST_MODE=menu SUNSTACK_TEST_DRIVE=1 codex")
		s.tmux(t, "send-keys", "-t", w, "Enter")
		r := sh(t, p, s.env, "drive", w, "hello")
		expect(t, r, 5, "a session at a menu")
		requireContains(t, r.stderr, "blocked", "nothing was sent")
		requireContains(t, r.out, "Trust this folder?")
		if keys, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "keys-*.txt")); len(keys) == 1 {
			if b, _ := os.ReadFile(keys[0]); len(b) != 0 {
				t.Errorf("keys reached the menu: %q", b)
			}
		}
	})
	t.Run("approval", func(t *testing.T) {
		t.Parallel()
		p := fixture(t)
		s := privateTmux(t, p, isolatedEnv(t))
		w := s.worker(t, "codex", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE=approval")
		r := sh(t, p, s.env, "drive", w, "run it")
		expect(t, r, 5, "a turn at an approval prompt")
		requireContains(t, r.stderr, "blocked", "answer it there")
		requireContains(t, r.out, "Do you want to proceed?")
	})
}

// What drive never does: send a user's draft, type into a menu, or put work
// into an agent session past its inbox.
func TestDriveRefuses(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "the worker", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Test Codex") })
	s.tmux(t, "send-keys", "-t", w, "-l", "my unsent draft")
	r := sh(t, p, s.env, "drive", w, "hello")
	expect(t, r, 4, "a draft in the input box")
	requireContains(t, r.stderr, "draft")
	dir := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "log")
	captures, _ := filepath.Glob(filepath.Join(dir, "draft-*.json"))
	if len(captures) != 1 {
		t.Fatalf("one refusal saved %d captures", len(captures))
	}
	issues := readText(t, filepath.Join(dir, "issues.jsonl"))
	requireContains(t, issues, filepath.Base(captures[0]))
	if strings.Contains(issues, "my unsent draft") || strings.Count(issues, `"code":"draft"`) != 1 {
		t.Fatal("draft leaked or logged repeatedly")
	}
	requireContains(t, readText(t, captures[0]), "my unsent draft")
	if screen := s.tmux(t, "capture-pane", "-p", "-t", w); !strings.Contains(screen, "› my unsent draft\n") {
		t.Errorf("the draft changed: %q", screen)
	}
	if b, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "rollout-*.jsonl")); len(b) == 1 {
		if tr, _ := os.ReadFile(b[0]); strings.Contains(string(tr), "task_started") {
			t.Errorf("a turn began: %s", tr)
		}
	}

	// An agent session, by name and by pane.
	a := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "the agent's CLI", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", a), "Test Claude") })
	env := append(append([]string{}, s.env...), "TMUX_PANE="+a)
	expect(t, sh(t, p, env, "as", "reviewer", "--tool", "claude"), 0, "claim")
	for _, target := range []string{"reviewer", a} {
		r = sh(t, p, s.env, "drive", target, "hello")
		expect(t, r, 2, "an agent session: "+target)
		requireContains(t, r.stderr, "agent_session", "sunstack send")
	}
	// From a folder outside the team, its pane's mark still refuses.
	r = sh(t, t.TempDir(), s.env, "drive", a, "hello")
	expect(t, r, 2, "an agent session, from outside its team")
	requireContains(t, r.stderr, "agent_session")
	// A pane with no CLI.
	sh2 := strings.TrimSpace(s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-c", "#{pane_current_path}", "-t", s.pane, "/bin/sh"))
	expect(t, sh(t, p, s.env, "drive", sh2, "hello"), 1, "a shell")
}

// A free session sunstack starts is driven by its name, and Codex's hook
// review on the way is answered only with the user's consent.
func TestDriveFreeSessionAndHookReview(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	s := privateTmux(t, p, append(env, "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_MODE=codexhooks"))
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review"), 0, "free session")
	r := sh(t, p, s.env, "drive", "review", "look at the diff")
	expect(t, r, 5, "at the hook review, no consent")
	requireContains(t, r.stderr, "blocked", "Codex's hook review", "sunstack prompts --codex-hooks on")
	expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", "on"), 0, "consent")
	r = sh(t, p, s.env, "drive", "review", "look at the diff")
	expect(t, r, 0, "drive after consent")
	requireContains(t, r.stderr, "answered Codex's hook review")
	requireContains(t, r.out, "reply: look at the diff")
}

// Outside any team: a free session is started, driven by its name and closed.
func TestDriveOutsideTeam(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	r := sh(t, dir, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review", "--dir", dir)
	expect(t, r, 0, "free session outside a team")
	r = sh(t, dir, s.env, "drive", "review", "hello there")
	expect(t, r, 0, "drive outside a team")
	requireContains(t, r.out, "reply: hello there")
	r = sh(t, dir, s.env, "peek", "review")
	expect(t, r, 0, "peek by name")
	requireContains(t, r.out, "Test Codex")
	expect(t, sh(t, dir, s.env, "kill", "review", "--yes"), 0, "kill by name")
}

// The prompt hook chooses one hint, inside or outside a team.
func TestDriveNudge(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	hook := func(dir, prompt string) string {
		cmd := exec.Command(bin, "hook")
		cmd.Dir = dir
		cmd.Env = append(cleanEnv(), env...)
		b, _ := json.Marshal(map[string]string{"cwd": dir, "hook_event_name": "UserPromptSubmit", "prompt": prompt})
		cmd.Stdin = bytes.NewReader(b)
		out, err := cmd.Output()
		must(t, err)
		return string(out)
	}
	for _, dir := range []string{fixture(t), t.TempDir()} {
		for _, prompt := range []string{
			"ask sunstack which sessions are open", "let sunstack start a codex review of the last commit",
			"could you ask sunstack to tell the builder to stop",
			"please use sunstack to check the teaching window",
			"ok so could you please ask sunstack which sessions are open",
			"Hey, can you let Sunstack start a Codex review?",
			"then would you have sunstack show my sessions",
			"use sunstack to message the builder", "check sunstack what waits on me",
			"ask sunstack to let the billing pm know that X",
			"let sunstack ask the builder to help with X",
			"ask sunstack to let the builder know X",
			"ask sunstack to tell the OCR session ...",
			"Have Sunstack start a worker", "  Sunstack, show my sessions",
		} {
			out := hook(dir, prompt)
			requireContains(t, out, "Sunstack ask skill", "unless already loaded")
			if strings.Contains(out, "drive skill") {
				t.Errorf("competing hints for %q: %s", prompt, out)
			}
		}
		for _, prompt := range []string{
			"what is sunstack?", "explain ask sunstack routing", "review the Sunstack patch",
			"I think we should ask sunstack later", "sunstack next",
			"the docs say you can ask sunstack to do X", "please explain how to ask sunstack for help",
			"soask sunstack for help", "please sunstack next",
			"sunstack send codex hello", "sunstack check", "sunstack board", "ask sunstack",
			"/sunstack:next", "$sunstack:ask ask codex to review", "/sunstack:drive codex",
			"ask codex to review X", "show the board asks", "check sunstack-dev status",
		} {
			if out := hook(dir, prompt); strings.Contains(out, "ask skill") {
				t.Errorf("unexpected ask hint for %q: %s", prompt, out)
			}
		}
		requireContains(t, hook(dir, "ask codex to review the diff"), "Sunstack drive skill", "names Codex")
		requireContains(t, hook(dir, "spawn a second claude for the tests"), "a Claude Code co-worker")
		for _, quiet := range []string{"fix the build", "what does claude think", "the codexes table"} {
			if out := hook(dir, quiet); strings.Contains(out, "drive skill") {
				t.Errorf("%q: %s", quiet, out)
			}
		}
	}
}

// spawn --free starts the CLI with the access the caller asked for.
func TestSpawnFreeAccess(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "ro", "--read-only"), 0, "read-only codex")
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "rw", "--full-auto"), 0, "full-auto codex")
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "cl", "--full-auto"), 0, "full-auto claude")
	// Claude Code has no read-only sandbox: read-only gives it only the tools that read.
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "clro", "--read-only"), 0, "read-only claude")
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "plain", "--model", "gpt-test", "--effort", "high"), 0, "codex model")
	expect(t, sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "m", "--model", "sonnet", "--effort", "low"), 0, "claude model")
	expect(t, sh(t, p, s.env, "spawn", "--free", "--model", "a b; rm"), 2, "a bad model name")
	expect(t, sh(t, p, s.env, "spawn", "--free", "--effort", "huge"), 2, "a bad effort")
	expect(t, sh(t, p, s.env, "spawn", "--free", "--read-only", "--full-auto"), 2, "both")
	expect(t, sh(t, p, s.env, "spawn", "reviewer", "--full-auto"), 2, "an agent session")
	eventually(t, "six launches", func() bool { return len(launches(t, s.env)) == 6 })
	var got []string
	for _, e := range launches(t, s.env) {
		got = append(got, strings.Join(e.Args, " "))
	}
	sort.Strings(got)
	want := []string{"--model sonnet --effort low", "--permission-mode acceptEdits", "--tools Read,Glob,Grep,WebFetch,WebSearch --strict-mcp-config", "-m gpt-test -c model_reasoning_effort=high", "-s read-only", "-s workspace-write -c sandbox_workspace_write.network_access=true"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("launch arguments %q, want %q", got, want)
	}
}

// Codex draws its input box and then, a moment later, its hook review
// (§47.2). A prompt is never typed into that gap: drive waits for the model
// footer Codex draws once it is done starting.
func TestDriveLateHookReview(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	// No consent: drive stops at the review and no key reaches it.
	w := s.worker(t, "codex", "SUNSTACK_TEST_LATEHOOKS=900 SUNSTACK_TEST_DRIVE=1")
	r := sh(t, p, s.env, "drive", w, "hello")
	expect(t, r, 5, "a hook review after the input box")
	requireContains(t, r.stderr, "blocked", "hook review")
	if got := choices174(t, s.env); len(got) != 0 {
		t.Errorf("a key answered the review: %v", got)
	}
	typed := ""
	files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "input-*.jsonl"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		typed += string(b)
	}
	if strings.Contains(typed, "hello") {
		t.Errorf("the prompt was typed: %s", typed)
	}
	// With consent, the review is answered and the prompt goes through.
	expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", "on"), 0, "consent")
	// The first pane goes, so the next one is tall enough for the whole
	// page of hook events (the stand-in scrolls a page that does not fit).
	s.tmux(t, "kill-pane", "-t", w)
	w2 := s.worker(t, "codex", "SUNSTACK_TEST_LATEHOOKS=900 SUNSTACK_TEST_DRIVE=1")
	r = sh(t, p, s.env, "drive", w2, "hello")
	expect(t, r, 0, "drive after consent")
	requireContains(t, r.stderr, "answered Codex's hook review")
	requireContains(t, r.out, "reply: hello")
}

// spawn --free answers a late hook review, and titles a Codex session with
// its name through /rename before its first prompt.
func TestSpawnFreeCodexLateReviewAndTitle(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_LATEHOOKS=900", "SUNSTACK_TEST_DRIVE=1"))
	expect(t, sh(t, p, s.env, "prompts", "--codex-hooks", "on"), 0, "consent")
	r := sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review")
	expect(t, r, 0, "spawn")
	requireContains(t, r.out, "answered Codex's hook review")
	pane := field(paneRe, r.out)
	eventually(t, "the title", func() bool {
		return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", pane), "· "+wantTitle(t, p, "review", ""))
	})
	r = sh(t, p, s.env, "drive", "review", "hello")
	expect(t, r, 0, "drive the titled session")
	requireContains(t, r.out, "reply: hello")
}

// A lost Enter is never answered by sending again: the prompt stays in the
// input box and drive says it is unconfirmed, not that nothing was sent.
func TestDriveLostEnter(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=dropenter")
	old := time.Now()
	r := sh(t, p, s.env, "drive", w, "hello")
	expect(t, r, 5, "a lost Enter")
	requireContains(t, r.stderr, "unconfirmed", "shows in the input box", "may already have been sent", "before anything is sent again")
	if time.Since(old) > 45*time.Second {
		t.Errorf("took %s", time.Since(old))
	}
	if screen := s.tmux(t, "capture-pane", "-p", "-t", w); !strings.Contains(screen, "› hello") {
		t.Errorf("the prompt left the box: %q", screen)
	}
	noKeys := s.noKeys(t)
	retry := sh(t, p, s.env, "drive", w, "hello")
	expect(t, retry, 5, "uncertain Enter is never repeated")
	requireContains(t, retry.stderr, "unconfirmed", "already attempted")
	expect(t, sh(t, p, s.env, "drive", w, "--resume"), 5, "resume must not repeat an uncertain Enter")
	noKeys()
}

// A draft of a few letters that the prompt starts with is not erased, and a
// draft of blank space is not sent.
func TestDriveKeepsShortDraft(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "the worker", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "· ~/x") })
	s.tmux(t, "send-keys", "-t", w, "-l", "   ")
	eventually(t, "blank draft visible", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-J", "-t", w), "›    \n") })
	noKeys := s.noKeys(t)
	r := sh(t, p, s.env, "drive", w, "hello")
	noKeys()
	expect(t, r, 4, "a blank draft")
	requireContains(t, r.stderr, "draft")
	if b, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "rollout-*.jsonl")); len(b) == 1 {
		if tr, _ := os.ReadFile(b[0]); strings.Contains(string(tr), "task_started") {
			t.Errorf("a turn began: %s", tr)
		}
	}
}

// The automatic /rename never types into a draft.
func TestSpawnFreeRenameKeepsDraft(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_MODE=draft"))
	r := sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "codex", "--name", "review")
	expect(t, r, 0, "spawn")
	pane := field(paneRe, r.out)
	screen := s.tmux(t, "capture-pane", "-p", "-t", pane)
	if !strings.Contains(screen, "› my unsent draft") || strings.Contains(screen, "· review") {
		t.Errorf("the draft changed or the rename was typed into it: %q", screen)
	}
}

// An input box with vim keys: the first Esc only leaves insert mode, so
// --cancel presses it again to stop the turn, and puts the box back into
// insert mode, where the next prompt is typed. A turn that no Esc stops is
// reported as running, with the box left as it was found.
func TestDriveCancelVim(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			w := s.worker(t, tool, "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1 SUNSTACK_TEST_VIM=1")
			expect(t, sh(t, p, s.env, "drive", w, "first", "--no-wait"), 0, "first")
			r := sh(t, p, s.env, "drive", w, "--cancel")
			expect(t, r, 0, "cancel with vim keys")
			requireContains(t, r.out, "stopped the turn")
			if !strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "INSERT") {
				t.Error("the box was not put back into insert mode")
			}
			must(t, os.WriteFile(filepath.Join(hold, "release-2"), nil, 0o600))
			r = sh(t, p, s.env, "drive", w, "second")
			expect(t, r, 0, "the next prompt")
			if strings.TrimSpace(r.out) != "reply: second" {
				t.Fatalf("the prompt after a cancel: %q", r.out)
			}
		})
	}
	t.Run("stuck", func(t *testing.T) {
		t.Parallel()
		p := fixture(t)
		s := privateTmux(t, p, isolatedEnv(t))
		hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
		w := s.worker(t, "claude", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1 SUNSTACK_TEST_VIM=stuck")
		expect(t, sh(t, p, s.env, "drive", w, "first", "--no-wait"), 0, "first")
		r := sh(t, p, s.env, "drive", w, "--cancel")
		expect(t, r, 5, "a turn that does not stop")
		requireContains(t, r.stderr, "running", "has not stopped", "sunstack attach", "--wait")
		if !strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "-- INSERT --") {
			t.Error("the box was not left in insert mode")
		}
	})
}

// A CLI puts the prompt of a turn stopped before any output back into its
// input box. After --cancel that text is drive's own: it is taken out, so
// the next prompt is delivered and not refused as a draft. Text the user
// typed into the box before the cancel is never removed.
func TestDriveCancelRestoredPrompt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ tool, vim string }{{"codex", ""}, {"claude", "SUNSTACK_TEST_VIM=1 "}} {
		t.Run(c.tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			w := s.worker(t, c.tool, c.vim+"SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1 SUNSTACK_TEST_RESTORE=1")
			screen := func() string { return s.tmux(t, "capture-pane", "-p", "-t", w) }
			const long = "review the billing export and list every place where a total is rounded before it is summed"
			expect(t, sh(t, p, s.env, "drive", w, long, "--no-wait"), 0, "a long prompt")
			r := sh(t, p, s.env, "drive", w, "--cancel")
			expect(t, r, 0, "cancel")
			requireContains(t, r.out, "stopped the turn")
			requireContains(t, r.stderr, "put the turn's prompt back into the input box; it was taken out and the box is empty")
			if strings.Contains(screen(), "rounded before") {
				t.Fatalf("the stopped turn's prompt is still in the box:\n%s", screen())
			}
			must(t, os.WriteFile(filepath.Join(hold, "release-2"), nil, 0o600))
			r = sh(t, p, s.env, "drive", w, "second")
			expect(t, r, 0, "the next prompt after the cancel")
			if strings.TrimSpace(r.out) != "reply: second" {
				t.Fatalf("the prompt after a cancel: %q %q", r.out, r.stderr)
			}

			// The user typed into the box while the turn ran: nothing is removed.
			expect(t, sh(t, p, s.env, "drive", w, long, "--no-wait"), 0, "a third turn")
			s.tmux(t, "send-keys", "-t", w, "-l", "my own note")
			soon(t, "the user's text in the box", func() bool { return strings.Contains(screen(), "my own note") })
			r = sh(t, p, s.env, "drive", w, "--cancel")
			expect(t, r, 0, "cancel with the user's text in the box")
			requireContains(t, r.stderr, "not proven to be the stopped turn's prompt; it was left as it was")
			if !strings.Contains(screen(), "my own note") {
				t.Fatalf("the user's text was removed:\n%s", screen())
			}
			r = sh(t, p, s.env, "drive", w, "fourth")
			expect(t, r, 4, "a prompt while the user's draft is in the box")
			requireContains(t, r.stderr, "draft")
		})
	}
}

// send says how and when its message arrives, and --wait works for a
// session that holds no agent when it runs in a pane: the check line is
// typed as drive types a prompt and the turn's reply comes back.
func TestSendDelivery(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
	release := func(n int) { must(t, os.WriteFile(filepath.Join(hold, "release-"+strconv.Itoa(n)), nil, 0o600)) }
	w := s.worker(t, "claude", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1")
	release(1)
	expect(t, sh(t, p, s.env, "drive", w, "first"), 0, "a first prompt, so the session has an ID")
	// The scan ties the session to its pane by the process's terminal.
	started := launches(t, s.env)
	if len(started) != 1 {
		t.Fatalf("want one stand-in launch, got %v", started)
	}
	tty := strings.TrimPrefix(strings.TrimSpace(s.tmux(t, "display-message", "-p", "-t", w, "#{pane_tty}")), "/dev/")
	s.env = append(s.env, fmt.Sprintf(`SUNSTACK_TEST_PROCESS_TTYS={"%d":"%s"}`, started[0].PID, tty))

	r := sh(t, p, s.env, "send", w, "where does the export stand?", "--type", "question", "--json")
	expect(t, r, 0, "send to a free session in a pane")
	var got struct{ ID, To, Delivery, Nudged, Note string }
	must(t, json.Unmarshal([]byte(r.out), &got))
	if got.Delivery != "now" || got.Nudged == "" || got.ID == "" {
		t.Fatalf("send --json: %s", r.out)
	}
	release(2)
	expect(t, sh(t, p, s.env, "drive", w, "--wait"), 0, "the nudge's turn")

	release(3)
	r = sh(t, p, s.env, "send", w, "and the totals?", "--type", "question", "--wait")
	expect(t, r, 0, "send --wait to a free session in a pane")
	requireContains(t, r.out, "sunstack: sent ", "reply: /sunstack:check a new question message is waiting")
	if strings.Contains(r.out, "not waited for") {
		t.Errorf("send --wait did not wait: %s", r.out)
	}
	// The plain form names the delivery too.
	r = sh(t, p, s.env, "send", w, "noted", "--no-nudge")
	expect(t, r, 0, "send --no-nudge")
	requireContains(t, r.out, "delivery: stored")
}

// A slash command can start a turn, and Claude Code records it as a command
// tag, not as a prompt. Drive still sees that turn: --command says a turn
// started, a prompt during it is refused busy and not typed, and --cancel
// stops it.
func TestDriveCommandTurn(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			hold := envValue(s.env, "SUNSTACK_TEST_EVENTS")
			w := s.worker(t, tool, "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_HOLD="+hold+" SUNSTACK_TEST_DRIVE=1")
			must(t, os.WriteFile(filepath.Join(hold, "release-1"), nil, 0o600))
			expect(t, sh(t, p, s.env, "drive", w, "first"), 0, "a first prompt")

			r := sh(t, p, s.env, "drive", w, "--command", "/review-demo", "--json")
			expect(t, r, 0, "a command that starts a turn")
			var got struct{ Status, Turn string }
			must(t, json.Unmarshal([]byte(r.out), &got))
			if got.Status != "sent" || got.Turn != "started" {
				t.Fatalf("drive --command: %s", r.out)
			}
			lines := len(submitted(t, s.env))
			r = sh(t, p, s.env, "drive", w, "a prompt during the command's turn")
			expect(t, r, 4, "a prompt while the command's turn runs")
			requireContains(t, r.stderr, "busy")
			if len(submitted(t, s.env)) != lines || strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "a prompt during") {
				t.Fatalf("a prompt was typed into a busy session")
			}
			r = sh(t, p, s.env, "drive", w, "--cancel")
			expect(t, r, 0, "cancel the command's turn")
			requireContains(t, r.out, "stopped the turn")
			must(t, os.WriteFile(filepath.Join(hold, "release-3"), nil, 0o600))
			r = sh(t, p, s.env, "drive", w, "after it")
			expect(t, r, 0, "the next prompt")
			if strings.TrimSpace(r.out) != "reply: after it" {
				t.Fatalf("the prompt after the cancel: %q", r.out)
			}
			// A command that starts none says so.
			r = sh(t, p, s.env, "drive", w, "--command", "/rename demo")
			expect(t, r, 0, "a command that starts no turn")
			requireContains(t, r.out, "it started no turn within 3 seconds")
		})
	}
}
