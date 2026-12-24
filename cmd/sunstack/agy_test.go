//go:build !windows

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

// agy's sessions are read: its records with their folder, title, prompts,
// replies, tokens and subagents, and a window with the conversation it shows
// and what it does. What cannot be told is unknown.
func TestAgySessions(t *testing.T) {
	t.Parallel()
	const sid = "00000000-0000-4000-8000-0000000000b1"
	env := append(isolatedEnv(t), "SUNSTACK_AGY_SCAN=on")
	home, dir := envValue(env, "HOME"), t.TempDir()
	windows := filepath.Join(home, "windows")
	must(t, os.WriteFile(windows, []byte("1 ?? Sat Oct 24 14:58:22 2026 /usr/bin/agy\n"), 0o600)) // no terminal: a server
	env = append(env, "SUNSTACK_TEST_CODEX_WINDOWS=@"+windows, "SUNSTACK_TEST_SHARED_DIR="+dir)
	logs := filepath.Join(home, ".gemini", "antigravity-cli", "brain", sid, ".system_generated", "logs")
	must(t, os.MkdirAll(logs, 0o755))
	record, err := os.ReadFile("../../internal/core/testdata/records/brain/" + sid + "/.system_generated/logs/transcript.jsonl")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(logs, "transcript.jsonl"), record, 0o600))
	// Its title, its folder, and a subagent, which is no session of its own.
	const sub = "00000000-0000-4000-8000-0000000000b2"
	data := filepath.Join(home, ".gemini", "antigravity-cli")
	for name, text := range map[string]string{
		"annotations/" + sid + ".pbtxt": `title:"kite \"two\""  marked_as_unread:false`,
		"history.jsonl":                 `{"display":"count the orders","workspace":"/work/billing","conversationId":"` + sid + `"}` + "\n",
		"brain/" + sub + "/.system_generated/logs/transcript.jsonl": `{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-12-01T10:02:00Z","content":"A note.\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T10:02:00Z sender=` + sid + ` priority=HIGH content=count"}` + "\n",
		"presence/" + sid + ".lock":                                 "",
	} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(data, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(data, name), []byte(text), 0o600))
	}
	held := filepath.Join(home, "held")
	must(t, os.WriteFile(held, nil, 0o600))
	screen := filepath.Join(home, "screen")
	show := func(name string) {
		t.Helper()
		b, err := os.ReadFile("../../internal/core/testdata/screens/agy-" + name + ".txt")
		must(t, err)
		must(t, os.WriteFile(screen, b, 0o600))
	}
	show("trust")
	env = append(env, "SUNSTACK_TEST_WRITER="+fmt.Sprint(os.Getpid()), "SUNSTACK_TEST_SHARED_FILES=@"+held, "SUNSTACK_TEST_AGY_SCREEN=@"+screen)
	s := privateTmux(t, dir, env)

	type row struct{ ID, Tool, State, Reason, Reach, Folder string }
	sessions := func() row {
		t.Helper()
		var got struct{ Sessions []row }
		r := sh(t, dir, s.env, "sessions", "--tool", "agy", "--json", "--detail")
		must(t, json.Unmarshal([]byte(r.out), &got))
		if len(got.Sessions) != 1 || got.Sessions[0].ID != sid || got.Sessions[0].Reach != "none" {
			t.Fatalf("the sessions of agy: %s%s", r.out, r.stderr)
		}
		return got.Sessions[0]
	}
	if got := sessions(); got.State != "not_running" {
		t.Errorf("with no agy window: %+v", got)
	}
	r := sh(t, dir, s.env, "session", sid)
	requireContains(t, r.out, "demo-pro-2", "sunstack reopen "+sid, "not_supported", "limit", "a shared agy server", `kite "two"`, "/work/billing", "subagent")
	r = sh(t, dir, s.env, "session", sid, "--chat")
	requireContains(t, r.out, "count the orders", "There are 12 orders.")
	if strings.Contains(r.out, "ADDITIONAL_METADATA") || strings.Contains(r.out, "a note of agy itself") {
		t.Errorf("more than the user typed: %s", r.out)
	}
	r = sh(t, dir, s.env, "usage", "--since", "2026-11-01", "--json")
	requireContains(t, r.out, `"agy"`, `"input_tokens":360`, `"cache_read_input_tokens":130`)

	// A window that waits at the trust check.
	pane := s.worker(t, "agy", "")
	eventually(t, "the trust check", func() bool {
		return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", pane), "enter Confirm")
	})
	tty := strings.TrimPrefix(strings.TrimSpace(s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}")), "/dev/")
	must(t, os.WriteFile(windows, fmt.Appendf(nil, "%d %s Sat Oct 24 14:58:22 2026 /usr/bin/agy\n", os.Getpid(), tty), 0o600))
	if got := sessions(); got.State != "unknown" || got.Reason != "session_not_told" {
		t.Errorf("while an agy window runs: %+v", got)
	}
	r = sh(t, dir, s.env, "tmux", "tree", "--json")
	requireContains(t, r.out, `"tool": "agy"`, `"status": "waiting"`, `"pane": "`+pane+`"`)

	// It opens the conversation: its process holds the lock of it.
	lock := filepath.Join(data, "presence", sid+".lock")
	f, err := os.Open(lock) // /proc tells on Linux
	must(t, err)
	defer f.Close()
	must(t, os.WriteFile(held, []byte("f3\nn"+lock+"\n"), 0o600))
	for _, step := range [][2]string{{"idle", "idle"}, {"busy", "active"}, {"command", "pending"}, {"subagent", "active"}, {"stopped", "idle"}, {"commands", "unknown"}} {
		show(step[0])
		eventually(t, "the state "+step[1]+" of "+step[0], func() bool { got := sessions(); return got.State == step[1] })
	}

	// It gets no message, and works as no agent.
	for _, args := range [][]string{{"send", pane, "hello"}, {"send", sid, "hello"}, {"spawn", "--free", "--tool", "agy", "--read-only", "--dir", dir}} {
		if r := sh(t, dir, s.env, args...); r.code == 0 || !strings.Contains(r.stderr, "not_supported") {
			t.Errorf("%v: exit %d %s%s", args, r.code, r.out, r.stderr)
		}
	}
	// Nothing is typed behind the list of commands, or at a question.
	for _, screen := range []string{"commands", "command"} {
		show(screen)
		time.Sleep(300 * time.Millisecond)
		if r := sh(t, dir, s.env, "drive", pane, "count the orders"); r.code == 0 {
			t.Errorf("a prompt at %s: %s%s", screen, r.out, r.stderr)
		}
	}
	if b, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_TEST_EVENTS"), "agy-typed")); err == nil && len(b) > 0 {
		t.Errorf("typed into agy: %q", b)
	}
}

// A session of agy is started with a title, driven, stopped, renamed, closed
// and resumed, as the others are.
func TestAgyIsDriven(t *testing.T) {
	t.Parallel()
	env := append(isolatedEnv(t), "SUNSTACK_AGY_SCAN=on", "SUNSTACK_TEST_AGY=plays")
	dir := t.TempDir()
	s := privateTmux(t, dir, env)
	started := func(pane string) string {
		t.Helper()
		tty := strings.TrimPrefix(s.show(t, pane, "#{pane_tty}"), "/dev/")
		args, ps := "", os.Getenv("SUNSTACK_TEST_REAL_PS")
		eventually(t, "agy in "+pane, func() bool {
			for _, l := range launches(t, s.env) {
				if out, _ := exec.Command(ps, "-o", "tty=", "-p", fmt.Sprint(l.PID)).Output(); strings.TrimSpace(string(out)) == tty {
					args = strings.Join(l.Args, " ")
					return true
				}
			}
			return false
		})
		return args
	}
	r := sh(t, dir, s.env, "spawn", "--free", "--tool", "agy", "--name", "kite", "--title", "kite work", "--model", "demo-flash", "--effort", "high", "--full-auto", "--dir", dir)
	expect(t, r, 0, "start")
	pane := field(paneRe, r.out)
	if got := started(pane); got != "--mode accept-edits --model demo-flash --effort high" {
		t.Errorf("started with %s", got)
	}
	r = sh(t, dir, s.env, "drive", "kite", "count the orders")
	expect(t, r, 0, "drive")
	requireContains(t, r.out, "reply: count the orders")
	if strings.Contains(r.out, "let me look") {
		t.Errorf("more than the answer: %s", r.out)
	}
	// A long prompt goes in as a file.
	r = sh(t, dir, s.env, "drive", "kite", "first line\nsecond line")
	expect(t, r, 0, "drive with a file")
	requireContains(t, r.out, "reply: first line", "second line")

	expect(t, sh(t, dir, s.env, "drive", "kite", "slow work", "--no-wait"), 0, "a long turn")
	r = sh(t, dir, s.env, "drive", "kite", "one more")
	expect(t, r, 4, "a prompt in a turn")
	requireContains(t, r.stderr, "busy")
	r = sh(t, dir, s.env, "drive", "kite", "--cancel")
	expect(t, r, 0, "stop")
	requireContains(t, r.out+r.stderr, "stopped the turn")

	var got struct {
		Sessions []struct{ ID, State, Name, Pane string }
	}
	must(t, json.Unmarshal([]byte(sh(t, dir, s.env, "sessions", "--tool", "agy", "--json", "--detail").out), &got))
	if len(got.Sessions) != 1 || got.Sessions[0].State != "idle" {
		t.Fatalf("the session: %+v", got)
	}
	sid := got.Sessions[0].ID
	title := filepath.Join(envValue(env, "HOME"), ".gemini", "antigravity-cli", "annotations", sid+".pbtxt")
	requireContains(t, readText(t, title), "kite work")
	if got.Sessions[0].Pane != pane {
		t.Errorf("in pane %s, want %s", got.Sessions[0].Pane, pane)
	}
	expect(t, sh(t, dir, s.env, "drive", "kite", "/rename billing work", "--command"), 0, "rename")
	requireContains(t, readText(t, title), "billing work")

	expect(t, sh(t, dir, s.env, "kill", "kite", "--yes"), 0, "close")
	r = sh(t, dir, s.env, "reopen", sid)
	expect(t, r, 0, "resume")
	pane = field(paneRe, r.out)
	if got := started(pane); got != "--conversation "+sid {
		t.Errorf("resumed with %s", got)
	}
	r = sh(t, dir, s.env, "drive", pane, "and again")
	expect(t, r, 0, "drive the resumed session")
	requireContains(t, r.out, "reply: and again")
}
