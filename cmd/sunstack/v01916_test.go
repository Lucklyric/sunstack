package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// v0.19.16: wait through a block. drive stops at a menu or an approval
// prompt and says so at once; drive --resume waits for the user's answer and
// goes on without sending the prompt twice; sunstack wait waits for a session
// that has no prompt from the caller.

func heldFiles(t *testing.T, env []string) []string {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(envValue(env, "SUNSTACK_HOME"), "drive", "held-*.json"))
	return got
}

func TestConcurrentTypedResume(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
	screen := func() string { return s.tmux(t, "capture-pane", "-p", "-t", w) }
	eventually(t, "the composer", func() bool { return strings.Contains(screen(), "Test Codex") })
	s.tmux(t, "send-keys", "-t", w, "-l", "one two")
	eventually(t, "typed prompt", func() bool { return strings.Contains(screen(), "one two") })
	var box string
	for _, line := range strings.Split(screen(), "\n") {
		if strings.Contains(line, "one two") {
			box = line
		}
	}
	key := strings.NewReplacer("/", "_", "%", "").Replace(filepath.Base(s.socket) + "-" + w)
	dir := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive")
	must(t, os.MkdirAll(dir, 0700))
	data, err := json.Marshal(map[string]any{"tool": "codex", "stage": "typed", "line": "one two", "box": box, "pid": launches(t, s.env)[0].PID})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "held-"+key+".json"), data, 0600))
	results := make(chan result, 2)
	for range 2 {
		go func() { results <- sh(t, p, s.env, "drive", w, "--resume") }()
	}
	a, b := <-results, <-results
	if got := submitted(t, s.env); len(got) != 1 || got[0] != "one two" || a.code != 0 && b.code != 0 {
		t.Fatalf("submissions %v, results %+v %+v", got, a, b)
	}
}

// A prompt stopped before it was typed is sent once the user has answered.
func TestDriveResumeHeldPrompt(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_MODE=menu SUNSTACK_TEST_DRIVE=1")
	r := sh(t, p, s.env, "drive", w, "hello")
	expect(t, r, 5, "a session at a menu")
	requireContains(t, r.stderr, "blocked", "nothing was sent", "sunstack attach "+w, "sunstack drive "+w+" --resume")
	if len(heldFiles(t, s.env)) != 1 {
		t.Fatalf("no held prompt recorded")
	}
	// Not answered yet: it says so, and the prompt stays held.
	r = sh(t, p, s.env, "drive", w, "--resume", "--timeout", "2")
	expect(t, r, 5, "still blocked")
	requireContains(t, r.stderr, "still_blocked", "remind the user")
	requireContains(t, r.out, "Trust this folder?")
	r = sh(t, p, s.env, "wait", w, "--timeout", "1")
	expect(t, r, 5, "wait while blocked")
	requireContains(t, r.stderr, "still_blocked")

	s.tmux(t, "send-keys", "-t", w, "-l", "y") // the user answers
	r = sh(t, p, s.env, "wait", w)
	expect(t, r, 0, "wait once answered")
	requireContains(t, r.out, "at its input box")
	r = sh(t, p, s.env, "drive", w, "--resume")
	expect(t, r, 0, "resume")
	if strings.TrimSpace(r.out) != "reply: hello" {
		t.Fatalf("reply %q, stderr %q", r.out, r.stderr)
	}
	if len(heldFiles(t, s.env)) != 0 {
		t.Fatalf("the held prompt was kept after it was sent")
	}
	// Nothing held: --resume reads the last turn, it sends nothing again.
	r = sh(t, p, s.env, "drive", w, "--resume")
	expect(t, r, 0, "resume with nothing held")
	requireContains(t, r.stderr, "no turn is running")
	typed := ""
	files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "input-*.jsonl"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		typed += string(b)
	}
	if strings.Count(typed, `"hello"`) != 1 {
		t.Fatalf("the prompt was not sent exactly once: %q", typed)
	}
	expect(t, sh(t, p, s.env, "drive", w, "x", "--resume"), 2, "a prompt with --resume")

	// A held prompt left for another process (a pane ID reused after a tmux
	// restart) is dropped, never typed.
	key := strings.NewReplacer("/", "_", "%", "").Replace(filepath.Base(envValue(s.env, "SUNSTACK_TMUX_SOCKET")) + "-" + w)
	stale := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "held-"+key+".json")
	must(t, os.WriteFile(stale, []byte(`{"target":"`+w+`","tool":"codex","stage":"held","text":"stale prompt","since":"2026-01-01T00:00:00Z","pid":1}`), 0o600))
	r = sh(t, p, s.env, "drive", w, "--resume")
	expect(t, r, 0, "resume with a stale held prompt")
	if strings.Contains(strings.Join(submitted(t, s.env), "\n"), "stale prompt") {
		t.Fatalf("a stale held prompt was typed")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Fatalf("the stale held prompt was kept")
	}

	// attach takes the pane the blocked message names.
	var outside []string
	for _, e := range s.env {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			outside = append(outside, e)
		}
	}
	r = sh(t, p, outside, "attach", w)
	expect(t, r, 0, "attach a pane ID")
	requireContains(t, r.out, "pane "+w)
}

// A turn that stops at an approval prompt is followed to its end once the
// user answers, and the prompt is never sent again.
func TestDriveResumeAfterApproval(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE=approval")
	r := sh(t, p, s.env, "drive", w, "run it")
	expect(t, r, 5, "a turn at an approval prompt")
	requireContains(t, r.stderr, "blocked", "--resume")
	s.tmux(t, "send-keys", "-t", w, "-l", "y")
	r = sh(t, p, s.env, "drive", w, "--resume")
	expect(t, r, 0, "resume after the approval")
	if strings.TrimSpace(r.out) != "reply: run it" {
		t.Fatalf("reply %q, stderr %q", r.out, r.stderr)
	}
	if len(heldFiles(t, s.env)) != 0 {
		t.Fatalf("held state left behind")
	}
}

// agentPane starts a stand-in CLI in the fixture's pane and has it take
// reviewer, as an agent session does. It returns the env a sender in another
// pane uses.
func agentPane(t *testing.T, p string, s *tmuxFixture, tool, drive string) []string {
	t.Helper()
	s.tmux(t, "send-keys", "-t", s.pane, "-l", "SUNSTACK_TEST_MODE=idle SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE="+drive+" "+tool)
	s.tmux(t, "send-keys", "-t", s.pane, "Enter")
	eventually(t, "stand-in input box", func() bool {
		return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", s.pane), "Test ")
	})
	expect(t, sh(t, p, s.env, "as", "reviewer", "--tool", tool), 0, "the agent session takes reviewer")
	var env []string
	for _, e := range s.env {
		if !strings.HasPrefix(e, "TMUX_PANE=") {
			env = append(env, e)
		}
	}
	return env
}

// send --wait hands a message to an agent session as drive hands a prompt:
// the check command is typed, its turn is followed, and its reply printed.
func TestSendWait(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			env := agentPane(t, p, s, tool, "1")
			r := sh(t, p, env, "send", "reviewer", "is the review done?", "--type", "question", "--wait")
			expect(t, r, 0, "send --wait")
			requireContains(t, r.out, "sunstack: sent ", "reply: ", "sunstack:check a new question message is waiting")
			if got := submitted(t, s.env); len(got) != 1 || !strings.Contains(got[0], "sunstack:check") {
				t.Fatalf("typed %q", got)
			}
		})
	}
	// --wait never goes with --no-nudge, and --timeout needs --wait: both are
	// refused with the arguments, before any session or tool is looked up.
	t.Run("options", func(t *testing.T) {
		p := fixture(t)
		env := isolatedEnv(t)
		expect(t, sh(t, p, env, "send", "reviewer", "x", "--wait", "--no-nudge"), 2, "--wait --no-nudge")
		expect(t, sh(t, p, env, "send", "reviewer", "x", "--timeout", "5"), 2, "--timeout without --wait")
	})
	// No live session: the message waits, and the caller hears there is no reply to wait for.
	t.Run("no session", func(t *testing.T) {
		p := fixture(t)
		r := sh(t, p, isolatedEnv(t), "send", "reviewer", "anyone?", "--type", "question", "--wait")
		expect(t, r, 5, "nobody to wait for")
		requireContains(t, r.stderr, "not_reached", "inbox")
	})
}

// An agent session that stops at an approval prompt on work the user sent
// shows in the sender's next and check with the pane and a jump command; once
// answered, drive --resume follows the turn to its reply.
func TestSendWaitBlockedAgent(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	env := agentPane(t, p, s, "codex", "approval")
	r := sh(t, p, env, "send", "reviewer", "please run the checks", "--type", "question", "--wait")
	expect(t, r, 5, "the agent stops at an approval prompt")
	requireContains(t, r.stderr, "blocked", "sunstack attach ", "--resume")
	label := regexp.MustCompile(`sunstack drive (\S+) --resume`).FindStringSubmatch(r.stderr)
	if label == nil {
		t.Fatalf("no resume command in %q", r.stderr)
	}

	r = sh(t, p, env, "next", "--team")
	expect(t, r, 0, "next")
	requireContains(t, r.out, "waits at a menu or an approval prompt in pane "+s.pane, "sunstack attach "+label[1])

	// A plain drive still refuses the agent session.
	expect(t, sh(t, p, env, "drive", label[1], "hello"), 2, "drive into an agent session")

	s.tmux(t, "send-keys", "-t", s.pane, "-l", "y") // the user answers in that pane
	r = sh(t, p, env, "drive", label[1], "--resume")
	expect(t, r, 0, "resume the agent's turn")
	requireContains(t, r.out, "reply: $sunstack:check a new question message is waiting")
	r = sh(t, p, env, "next", "--team")
	if strings.Contains(r.out, "waits at a menu") {
		t.Fatalf("still listed as waiting after the answer: %s", r.out)
	}
	// With nothing held, --resume does not open an agent session to drive.
	expect(t, sh(t, p, env, "drive", label[1], "--resume"), 2, "resume with nothing held")
}
