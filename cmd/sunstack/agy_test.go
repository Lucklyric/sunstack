//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// agy's sessions are read and nothing else: its records with their folder,
// title, prompts, replies, tokens and subagents, and a window with the
// conversation it shows and what it does. What cannot be told is unknown, and
// every action says that it is not supported.
func TestAgyIsReadOnly(t *testing.T) {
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
	requireContains(t, r.out, "demo-pro-2", "not_supported", "limit", "a shared agy server", `kite "two"`, "/work/billing", "subagent")
	if strings.Contains(r.out, "reopen") {
		t.Errorf("a resume is offered: %s", r.out)
	}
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

	for _, args := range [][]string{
		{"drive", pane, "count the orders"}, {"drive", pane, "--cancel"}, {"send", pane, "hello"}, {"wait", pane},
		{"send", sid, "hello"}, {"send", sid, "hello", "--resume"}, {"reopen", sid}, {"spawn", "--free", "--tool", "agy", "--dir", dir},
	} {
		if r := sh(t, dir, s.env, args...); r.code == 0 || !strings.Contains(r.stderr, "not_supported") {
			t.Errorf("%v: exit %d %s%s", args, r.code, r.out, r.stderr)
		}
	}
	if b, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_TEST_EVENTS"), "agy-typed")); err == nil {
		t.Errorf("typed into agy: %q", b)
	}
}
