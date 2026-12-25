package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Alerts are off until the user turns them on. Then the connector tells the
// user once when a session begins to wait, on any host, by its Sunstack name
// or folder and with no text of it; not for the pane the user looks at. The
// count and the jump key read what the connector saw.
func TestAlerts(t *testing.T) {
	t.Parallel()
	bins, home := t.TempDir(), t.TempDir()
	log := filepath.Join(bins, "log")
	for _, n := range []string{"osascript", "notify-send"} {
		must(t, os.WriteFile(filepath.Join(bins, n), []byte("#!/bin/sh\nfor a; do last=$a; done\necho \"$last\" >> "+log+"\n"), 0o755))
	}
	told := func() string { b, _ := os.ReadFile(log); return string(b) }
	agents := filepath.Join(home, "agents.json")
	work := filepath.Join(home, "billing")
	must(t, os.MkdirAll(work, 0o755))
	shared := []string{"HOME=" + home, "SUNSTACK_CLAUDE_AGENTS=" + agents, "SUNSTACK_TEST_EVENTS=" + t.TempDir()}
	s := privateTmux(t, work, append([]string{}, shared...))
	s.start(t, "claude", "")
	here := privateSession(t, s, "00000000-0000-4000-8000-0000000000f1", work)
	here["name"] = "Secret plan" // Claude Code's own title
	state := func(st string) { here["status"] = st; claudeList(t, shared, here) }
	state("waiting")

	hub, _, _ := newOrgEnv(t, append([]string{"SUNSTACK_TMUX_SOCKET=" + s.socket, "PATH=" + bins + ":" + os.Getenv("PATH"),
		"SUNSTACK_TEST_PROCESS_TTYS=" + envValue(s.env, "SUNSTACK_TEST_PROCESS_TTYS")}, shared...))
	addr := hub.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.join(t, hub, addr)
	laptop.connector(t)
	far := map[string]any{"pid": os.Getpid(), "sessionId": "00000000-0000-4000-8000-0000000000f2", "cwd": "/work/kite", "kind": "interactive", "status": "idle"}
	claudeList(t, laptop.env, far)

	requireContains(t, hub.run(t, "alerts").out, "alerts are off")
	for _, mark := range []string{"CLAUDECODE=1", "CODEX_THREAD_ID=x", "ANTIGRAVITY_AGENT=1"} { // one per CLI
		r := sh(t, hub.home, append(append([]string{}, hub.env...), mark), "alerts", "on")
		if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
			t.Fatalf("an agent turned alerts on (%s): %+v", mark, r)
		}
	}
	r := hub.run(t, "alerts", "on")
	expect(t, r, 0, "alerts on")
	requireContains(t, r.out, "set -ga status-right", "alerts count", "bind-key N", "alerts next")
	if _, err := os.Stat(filepath.Join(home, ".tmux.conf")); err == nil {
		t.Error("alerts on wrote a tmux config")
	}
	count := func(want string) {
		t.Helper()
		soon(t, "count "+want, func() bool { return strings.TrimSpace(hub.run(t, "alerts", "count").out) == want })
	}
	// It waited before anyone looked: counted, and no change to tell.
	count("■ 1")
	state("idle")
	count("")
	state("waiting")
	count("■ 1")
	soon(t, "the notification", func() bool { return told() == "billing on hub-host\n" })
	soon(t, "the laptop's session is seen", func() bool {
		return strings.Contains(hub.run(t, "sessions", "--host", "laptop", "--json").out, "/work/kite")
	})
	far["status"] = "waiting"
	claudeList(t, laptop.env, far)
	count("■ 2")
	soon(t, "the other host's notification", func() bool { return told() == "billing on hub-host\nkite on laptop\n" })

	// The jump key moves the client that pressed it.
	s.tmux(t, "set-option", "-g", "focus-events", "on")
	s.tmux(t, "new-window", "-t", "tests")
	viewer := privateTmux(t, work, isolatedEnv(t))
	viewer.tmux(t, "send-keys", "-t", viewer.pane, "env -u TMUX "+realTmux+" -S "+s.socket+" attach", "Enter")
	client := ""
	eventually(t, "the user's client", func() bool { client = s.tmux(t, "list-clients", "-F", "#{client_name}"); return client != "" })
	shown := func() string { return s.tmux(t, "list-clients", "-F", "#{pane_id}") }
	if shown() == s.pane {
		t.Fatal("the client starts at the waiting session")
	}
	key := append(append([]string{}, hub.env...), "TMUX="+envValue(s.env, "TMUX"))
	expect(t, sh(t, hub.home, key, "alerts", "next", "--client", client), 0, "the jump key")
	if shown() != s.pane {
		t.Errorf("the jump key went to %s, not %s", shown(), s.pane)
	}
	// The user looks at that pane now: counted, not told.
	state("idle")
	count("■ 1")
	time.Sleep(1100 * time.Millisecond) // the list has the times to the second
	state("waiting")
	count("■ 2")
	var v struct {
		Waiting []struct{ Name, Host string }
	}
	must(t, json.Unmarshal([]byte(hub.run(t, "alerts", "--json").out), &v))
	if len(v.Waiting) != 2 || v.Waiting[0].Name != "kite" {
		t.Errorf("not the longest wait first: %+v", v)
	}
	if got := told(); got != "billing on hub-host\nkite on laptop\n" {
		t.Errorf("notifications:\n%s", got)
	}
	// A terminal of the web app is nobody who looks, and no client to switch.
	page, _ := openTerm(t, hub.webOn(t), "host=hub-host&pane="+url.QueryEscape(s.pane), "own")
	soon(t, "the terminal", func() bool { return page.says("opened") != "" })
	other := s.tmux(t, "new-window", "-d", "-t", "tests", "-P", "-F", "#{pane_id}")
	expect(t, sh(t, hub.home, append(key, "TMUX_PANE="+s.pane), "attach", other), 0, "attach")
	if got := s.tmux(t, "display-message", "-p", "-c", client, "#{pane_id}"); got != other {
		t.Errorf("attach took the user to %s, not %s", got, other)
	}
	away := s.tmux(t, "new-session", "-d", "-P", "-F", "#{pane_id}")
	expect(t, sh(t, hub.home, append(key, "TMUX_PANE="+s.pane), "attach", away), 0, "attach in another session")
	if got := s.tmux(t, "list-clients", "-f", "#{!=:#{client_control_mode},1}", "-F", "#{pane_id}"); got != away {
		t.Errorf("attach took the user to %s, not %s", got, away)
	}
	s.tmux(t, "select-window", "-t", s.pane)
	state("idle")
	count("■ 1")
	time.Sleep(1100 * time.Millisecond)
	state("waiting")
	soon(t, "told, as nobody looks", func() bool { return told() == "billing on hub-host\nkite on laptop\nbilling on hub-host\n" })
	// Taken to another session it hears nothing more of its pane, and ends.
	s.tmux(t, "switch-client", "-c", s.tmux(t, "list-clients", "-f", "#{client_control_mode}", "-F", "#{client_name}"), "-t", away)
	page.ended("lost")
	// With no connector the count is unknown, never the old one.
	hub.stop()
	b := readText(t, hub.file("cache/waiting.json"))
	var l map[string]any
	must(t, json.Unmarshal([]byte(b), &l))
	l["at"] = time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	nb, _ := json.Marshal(l)
	must(t, os.WriteFile(hub.file("cache/waiting.json"), nb, 0o600))
	count("■ ?")
	expect(t, hub.run(t, "alerts", "off"), 0, "alerts off")
	count("")
}
