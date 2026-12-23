//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// An agent session in a closed pane stays in every view, which says that it
// is hidden and until when, and an alert for it still comes. For the events a
// close and an undo are moves. A connector that is stopped and started again
// neither loses the pane nor ends it early, and the limit ends it.
func TestHiddenSessionStaysKnown(t *testing.T) {
	t.Parallel()
	far := attachable(t)
	bins := t.TempDir()
	told := filepath.Join(bins, "log")
	for _, n := range []string{"osascript", "notify-send"} {
		must(t, os.WriteFile(filepath.Join(bins, n), []byte("#!/bin/sh\nfor a; do last=$a; done\necho \"$last\" >> "+told+"\n"), 0o755))
	}
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	const kite = "00000000-0000-4000-8000-0000000000f7"
	pane := far.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", far.pane, "exec sleep 600")
	pid, _ := strconv.Atoi(far.tmux(t, "display-message", "-p", "-t", pane, "#{pane_pid}"))
	tty := strings.TrimPrefix(far.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/")
	laptop.env = append(laptop.env, "SUNSTACK_TMUX_SOCKET="+far.socket, "PATH="+bins+":"+os.Getenv("PATH"), fmt.Sprintf(`SUNSTACK_TEST_PROCESS_TTYS={"%d":%q}`, pid, tty))
	state := func(s string) {
		dir := filepath.Join(laptop.home, ".claude", "sessions")
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, fmt.Sprint(pid)+".json"), []byte(`{"sessionId":"`+kite+`","entrypoint":"cli","status":"`+s+`"}`), 0o600))
		claudeList(t, laptop.env, map[string]any{"pid": pid, "sessionId": kite, "cwd": laptop.home, "kind": "interactive", "status": s})
	}
	state("idle")
	laptop.join(t, hub, addr)
	stop, _ := laptop.connector(t)
	soon(t, "the laptop's look", func() bool { return strings.Contains(laptop.run(t, "sessions", "--json").out, kite) })
	expect(t, laptop.run(t, "alerts", "on"), 0, "alerts on")
	soon(t, "the alerts' first look", func() bool { return strings.Contains(laptop.run(t, "alerts", "--json").out, `"current":true`) })
	next, raw := laptop.watchEvents(t)
	event := func(what, name string) map[string]any {
		t.Helper()
		for {
			if e := next(what); e["event"] == name && e["pane"] == pane {
				return e
			} else if s, _ := e["event"].(string); strings.HasPrefix(s, "pane_") {
				t.Errorf("%s: %v came instead", what, e)
			}
		}
	}
	expect(t, laptop.run(t, "tmux", "close", pane, "--for", "1h"), 0, "close")
	if e := event("the close", "pane_moved"); !strings.HasPrefix(e["where"].(string), core.HiddenSession+":") || e["from"] != "tests:0.1" {
		t.Errorf("the close: %v", e)
	}
	for _, args := range [][]string{{"sessions"}, {"session", kite}, {"tmux", "tree", "--sessions"}, {"org", "--by", "host"}} {
		soon(t, strings.Join(args, " "), func() bool {
			out := laptop.run(t, args...).out
			return strings.Contains(out, "closed, hidden until ") && strings.Contains(out, "was tests:0.1")
		})
	}
	requireContains(t, laptop.run(t, "org", "--json").out, `"kind": "closed"`)
	state("waiting")
	soon(t, "the alert", func() bool { return strings.Contains(readFileOr(told), " on laptop") })
	expect(t, laptop.run(t, "tmux", "undo", kite), 0, "undo by the session's ID")
	if e := event("the undo", "pane_moved"); e["where"] != "tests:0.1" {
		t.Errorf("the undo: %v", e)
	}
	if out := laptop.run(t, "sessions").out; strings.Contains(out, "hidden") {
		t.Errorf("still hidden: %s", out)
	}

	began := time.Now()
	expect(t, laptop.run(t, "tmux", "close", pane, "--for", "8s"), 0, "close again")
	event("the second close", "pane_moved")
	stop()
	laptop.connector(t)
	alive := func() bool {
		return strings.Contains(far.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")+"\n", pane+"\n")
	}
	for time.Since(began) < 7*time.Second {
		if !alive() {
			t.Fatalf("ended after %v, with a limit of 8 s", time.Since(began))
		}
		time.Sleep(200 * time.Millisecond)
	}
	claudeList(t, laptop.env)
	event("the limit", "pane_closed")
	if d := time.Since(began); alive() || d > 12*time.Second {
		t.Errorf("ended after %v: %v", d, !alive())
	}
	if strings.Contains(raw(), "pane_opened") {
		t.Errorf("a pane was opened:\n%s", raw())
	}
	time.Sleep(500 * time.Millisecond)
	if log := readText(t, laptop.file("log/ops.jsonl")); strings.Contains(log, "direct_tmux") {
		t.Errorf("the limit is taken for a tmux command of someone else:\n%s", log)
	}
}

// A saved layout has no hidden pane: it would come back as a plain one, out
// of sight and with no limit.
func TestHiddenPaneIsNotSaved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, isolatedEnv(t))
	pane := s.tmux(t, "split-window", "-d", "-t", s.pane, "-P", "-F", "#{pane_id}", "/bin/sh")
	paneCall(t, s, dir, 0, "tmux", "hide", pane)
	// As tmux-resurrect writes it.
	layout := s.tmux(t, "list-panes", "-a", "-F", "pane\t#{session_name}\t#{window_index}\t1\t:*\t#{pane_index}\tt\t:#{pane_current_path}\t1\t#{pane_current_command}\t:") + "\n" +
		s.tmux(t, "list-windows", "-a", "-F", "window\t#{session_name}\t#{window_index}\t:#{window_name}\t1\t:*\t#{window_layout}\t:") + "\nstate\ttests\t\n"
	path := filepath.Join(dir, "layout.txt")
	must(t, os.WriteFile(path, []byte(layout), 0o600))
	if !strings.Contains(layout, "pane\t"+core.HiddenSession) {
		t.Fatalf("not in the layout before: %s", layout)
	}
	expect(t, sh(t, dir, s.env, "tmux", "save", path), 0, "save")
	if saved := readText(t, path); strings.Contains(saved, core.HiddenSession) || !strings.Contains(saved, "pane\ttests") || !strings.Contains(saved, "state\ttests") {
		t.Errorf("saved: %s", saved)
	}
}
