//go:build !windows

package main

import (
	"encoding/json"
	"io"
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

// Where no pane can be seen, next still gives the whole /rename line but
// for the label, in Claude Code and Codex alike, whatever the title is. A
// title that is already <project>/<label> is only named.
func TestNextNameWithoutPane(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "kite")
	must(t, os.MkdirAll(dir, 0o755))
	const sid = "019a0000-0000-7000-8000-0000000019a1"
	for _, c := range []struct {
		name, tool, where string
		env               []string
	}{
		{"claude outside tmux", "claude", "no tmux pane of it was found", nil},
		{"codex outside tmux", "codex", "no tmux pane of it was found", nil},
		{"codex sandbox", "codex", "the Codex sandbox hides its tmux pane, so whether sunstack has a name for it was not checked", []string{"CODEX_SANDBOX=seatbelt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := append(append(isolatedEnv(t), "TMUX_TMPDIR="+t.TempDir()), c.env...)
			title := func(name string) {
				if c.tool == "claude" {
					claudeTitle176(t, env, sid, titleLine176(sid, name))
					return
				}
				index := filepath.Join(envValue(env, "HOME"), ".codex", "session_index.jsonl")
				must(t, os.MkdirAll(filepath.Dir(index), 0o755))
				b, _ := json.Marshal(map[string]string{"id": sid, "thread_name": name})
				must(t, os.WriteFile(index, append(b, '\n'), 0o600))
			}
			if c.tool == "claude" {
				env = append(env, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
			} else {
				env = append(env, "CODEX_THREAD_ID="+sid)
			}
			for _, w := range [][2]string{
				{"Fix the login timeout", "do: /rename kite/<label>\n"},
				{"login-timeout", "do: /rename kite/login-timeout\n"},
				{"kite/login-timeout", ""},
			} {
				title(w[0])
				r := sh(t, dir, env, "next")
				expect(t, r, 0, "next")
				requireContains(t, r.out, "titled \""+w[0]+"\"", c.where, w[1])
				if w[1] == "" && strings.Contains(r.out, "do:") {
					t.Errorf("a session with a Sunstack title is asked to take one: %s", r.out)
				}
			}
			r := sh(t, dir, env, "name", "login-timeout", "--retitle")
			expect(t, r, 1, "name with no pane")
			requireContains(t, r.stderr, "by typing /rename kite/login-timeout")
		})
	}
}

// A plain request for a session name brings the naming rules and the line
// to fill in; a prompt about something else does not.
func TestNameNudge(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "kite")
	must(t, os.MkdirAll(dir, 0o755))
	hook := func(env []string, dir, prompt string) string {
		b, _ := json.Marshal(map[string]string{"session_id": "019a0000-0000-7000-8000-0000000019a2", "cwd": dir, "hook_event_name": "UserPromptSubmit", "prompt": prompt})
		c := exec.Command(bin, "hook")
		c.Dir, c.Env, c.Stdin = dir, append(cleanEnv(), env...), strings.NewReader(string(b))
		out, err := c.CombinedOutput()
		must(t, err)
		return string(out)
	}
	env := isolatedEnv(t)
	for _, p := range []string{"suggest a name for this session. It fixes the login timeout of the kite shop.", "Give me a session name", "what should this session be called?", "rename this conversation please"} {
		requireContains(t, hook(env, dir, p), "Suggest a name", "/rename kite/", "Keep the current name")
	}
	for _, p := range []string{"name the new column session_count", "fix the session timeout", "add a title to the page"} {
		if out := hook(env, dir, p); strings.Contains(out, "Suggest a name") {
			t.Errorf("%q brought the naming rules: %s", p, out)
		}
	}
	// An agent session keeps its agent in the title.
	team := fixture(t)
	aenv := append(append([]string{}, env...), "CODEX_THREAD_ID=019a0000-0000-7000-8000-0000000019a2")
	expect(t, sh(t, team, aenv, "as", "reviewer", "--task", "web", "--tool", "codex"), 0, "claim")
	requireContains(t, hook(aenv, team, "suggest a name for this session"), "/rename "+core.FolderSlug(team)+"/reviewer:")
}

// joined returns sh for a command that leaves a detached step behind. The
// step still confirms its line after the CLI took it, and writes to HOME
// then. It inherits the pipe, which ends when the last process holding it
// does. Call joined before privateTmux: the wait then comes after the server
// is gone, which ends a step that still waits for its turn.
func joined(t *testing.T) func(dir string, env []string, args ...string) result {
	t.Helper()
	r, w, err := os.Pipe()
	must(t, err)
	t.Cleanup(func() {
		w.Close()
		must(t, r.SetReadDeadline(time.Now().Add(30*time.Second)))
		if _, err := r.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("the detached step did not end: %v", err)
		}
		r.Close()
	})
	return func(dir string, env []string, args ...string) result {
		t.Helper()
		return shWith(t, dir, env, []*os.File{w}, args...)
	}
}

// After the user picked a name, sunstack name --retitle types the /rename
// line in the session's own pane: once, after its turn, in both CLIs. Never
// over a draft, and never in a pane that is not proven to be the session's.
func TestRetitleOwnPane(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex"} {
		for _, draft := range []bool{false, true} {
			t.Run(tool+map[bool]string{true: " draft"}[draft], func(t *testing.T) {
				t.Parallel()
				dir, hold := filepath.Join(t.TempDir(), "kite"), t.TempDir()
				must(t, os.MkdirAll(dir, 0o755))
				mode := map[string]string{"claude": "1", "codex": "shared"}[tool]
				retitle := joined(t)
				s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE="+mode, "SUNSTACK_TEST_TURN_MS=100", "SUNSTACK_TEST_HOLD="+hold))
				pane := s.worker(t, tool, "")
				eventually(t, "the input box", func() bool {
					return core.ReadyForInput(tool, s.tmux(t, "capture-pane", "-p", "-t", pane))
				})
				pid := launches(t, s.env)[0].PID
				sid := standInSID(pid)
				env := withTTYs(t, s.env)
				if tool == "codex" {
					d := newSharedDaemon(t, s, dir)
					must(t, d.show([]int{pid}, []string{filepath.Join(d.events, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+sid+".jsonl")}))
					env = append(withTTYs(t, s.env), "CODEX_THREAD_ID="+sid)
				} else {
					env = append(env, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
				}
				env = append(env, "TMUX_PANE="+pane)
				// The session is in the turn that runs the command.
				s.tmux(t, "send-keys", "-t", pane, "-l", "fix the login timeout")
				time.Sleep(200 * time.Millisecond)
				s.tmux(t, "send-keys", "-t", pane, "Enter")
				eventually(t, "the turn", func() bool { return len(submitted(t, s.env)) == 1 })
				r := retitle(dir, env, "name", "login-timeout", "--retitle")
				expect(t, r, 0, "name --retitle")
				requireContains(t, r.out, "/rename kite/login-timeout", "once this turn has ended")
				time.Sleep(1500 * time.Millisecond)
				if got := submitted(t, s.env); len(got) != 1 {
					t.Fatalf("typed during the turn: %q", got)
				}
				if draft {
					s.tmux(t, "send-keys", "-t", pane, "-l", "my draft")
				}
				must(t, os.WriteFile(filepath.Join(hold, "release-1"), nil, 0o600))
				if draft {
					time.Sleep(3 * time.Second)
					screen := s.tmux(t, "capture-pane", "-p", "-t", pane)
					if got := submitted(t, s.env); len(got) != 1 || !strings.Contains(screen, "my draft") || strings.Contains(screen, "/rename") {
						t.Fatalf("the draft was touched: %q\n%s", got, screen)
					}
					// Once the user cleared it, the line is typed.
					s.tmux(t, "send-keys", "-t", pane, "-N", strconv.Itoa(len("my draft")), "BSpace")
				}
				eventually(t, "the line typed after the turn", func() bool { return len(submitted(t, s.env)) == 2 })
				time.Sleep(1500 * time.Millisecond)
				if got := submitted(t, s.env); len(got) != 2 || got[1] != "/rename kite/login-timeout" {
					t.Fatalf("typed %q", got)
				}
			})
		}
	}
	// The step as real Codex runs it: with no tmux variables, not under the
	// CLI, and beside two windows of another folder that nothing tells apart.
	t.Run("codex step on its own", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		dir := filepath.Join(root, "kite")
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.MkdirAll(filepath.Join(root, "billing"), 0o755))
		s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=shared"))
		d := newSharedDaemon(t, s, dir)
		pane := s.worker(t, "codex", "")
		s.worker(t, "cd ../billing && codex", "")
		s.worker(t, "cd ../billing && codex", "")
		eventually(t, "the three windows", func() bool { return len(launches(t, s.env)) == 3 })
		var pids []int
		var held []string
		pid := 0
		for _, l := range launches(t, s.env) {
			pids = append(pids, l.PID)
			held = append(held, filepath.Join(d.events, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+standInSID(l.PID)+".jsonl"))
			if filepath.Base(l.Cwd) == "kite" {
				pid = l.PID
			}
		}
		eventually(t, "the input box", func() bool {
			return core.CLIReady("codex", s.tmux(t, "capture-pane", "-p", "-t", pane))
		})
		eventually(t, "the three transcripts", func() bool {
			return !slices.ContainsFunc(held, func(f string) bool { _, err := os.Stat(f); return err != nil })
		})
		must(t, d.show(pids, held))
		requireContains(t, sh(t, dir, s.env, "tmux", "tree", "--json").out, "ambiguous_thread")
		env := append(withTTYs(t, s.env), "CODEX_THREAD_ID="+standInSID(pid))
		expect(t, sh(t, dir, append(env, "TMUX_PANE="+pane), "name", "login-timeout"), 0, "name")
		var step []string
		for _, e := range env {
			if !strings.HasPrefix(e, "TMUX") {
				step = append(step, e)
			}
		}
		run := func(pid int) {
			t.Helper()
			expect(t, sh(t, dir, step, "name", "--typing", "kite/login-timeout", "--pane", pane, "--socket", s.socket, "--pid", strconv.Itoa(pid)), 0, "the step")
		}
		run(pid + 1)
		if got := submitted(t, s.env); len(got) != 0 {
			t.Fatalf("typed for another process: %q", got)
		}
		run(pid)
		if got := submitted(t, s.env); len(got) != 1 || got[0] != "/rename kite/login-timeout" {
			t.Fatalf("typed %q", got)
		}
	})
	t.Run("pane not proven", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "kite")
		must(t, os.MkdirAll(dir, 0o755))
		s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
		pane, other := s.worker(t, "claude", ""), s.worker(t, "claude", "")
		for _, p := range []string{pane, other} {
			eventually(t, "the input box", func() bool {
				return core.ReadyForInput("claude", s.tmux(t, "capture-pane", "-p", "-t", p))
			})
		}
		env := withTTYs(t, s.env)
		var list []map[string]any
		sid := ""
		tty := strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", other, "#{pane_tty}"), "/dev/")
		var ttys map[string]string
		must(t, json.Unmarshal([]byte(envValue(env, "SUNSTACK_TEST_PROCESS_TTYS")), &ttys))
		for p, at := range ttys {
			n, _ := strconv.Atoi(p)
			list = append(list, map[string]any{"pid": n, "sessionId": standInSID(n), "cwd": dir, "kind": "interactive", "status": "idle"})
			if at == tty {
				sid = standInSID(n)
			}
		}
		claudeList(t, env, list...)
		// The session runs in the other pane.
		env = append(env, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
		r := sh(t, dir, env, "name", "login-timeout", "--retitle")
		expect(t, r, 0, "name --retitle")
		requireContains(t, r.out, "do: /rename kite/login-timeout", "it cannot type that line here")
		time.Sleep(2 * time.Second)
		if got := submitted(t, s.env); len(got) != 0 {
			t.Fatalf("typed into a pane of another session: %q", got)
		}
	})
}
