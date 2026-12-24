package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Whoever changes tmux, Sunstack follows at once: the connector's hooks wake
// it, this host and another one of the org see panes and sessions change,
// and what was typed or closed past Sunstack is counted in the log, with no
// text. The looks at all processes are far apart here, so only the hooks can
// be what shows a change in time.
func TestTmuxSync(t *testing.T) {
	t.Parallel()
	far := attachable(t)
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_TMUX_SOCKET="+far.socket, "SUNSTACK_HUB_SNAP_MS=9000")
	const kite = "00000000-0000-4000-8000-0000000000f1"
	// The user's own hooks on the same events still run.
	far.tmux(t, "set-hook", "-g", "after-send-keys", "set-option -ga @mine x")
	far.tmux(t, "set-hook", "-gw", "window-layout-changed", "set-option -ga @mine l")
	pane := far.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", far.pane, "exec sleep 600")
	pid, _ := strconv.Atoi(far.tmux(t, "display-message", "-p", "-t", pane, "#{pane_pid}"))
	tty := strings.TrimPrefix(far.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/")
	laptop.env = append(laptop.env, fmt.Sprintf(`SUNSTACK_TEST_PROCESS_TTYS={"%d":%q}`, pid, tty))
	state := func(s string) {
		dir := filepath.Join(laptop.home, ".claude", "sessions")
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, fmt.Sprint(pid)+".json"), []byte(`{"sessionId":"`+kite+`","entrypoint":"cli","status":"`+s+`"}`), 0o600))
	}
	state("idle")
	claudeList(t, laptop.env, map[string]any{"pid": pid, "sessionId": kite, "cwd": laptop.home, "kind": "interactive", "status": "idle"})
	laptop.join(t, hub, addr)
	stop, _ := laptop.connector(t)
	soon(t, "the session at the hub", func() bool { return strings.Contains(hub.run(t, "org", "--by", "host").out, "laptop (live") })
	soon(t, "the hooks", func() bool { return strings.Contains(far.tmux(t, "show-hooks", "-g"), "after-send-keys[1043]") })
	soon(t, "the laptop's look", func() bool { return strings.Contains(laptop.run(t, "sessions", "--json").out, kite) })

	soon(t, "its panes at the hub", func() bool {
		snaps, _ := filepath.Glob(hub.file("hub/*/snap*/[^.]*")) // not the hub's temporary files
		return slices.ContainsFunc(snaps, func(f string) bool { return strings.Contains(readText(t, f), `"panes"`) })
	})
	here, _ := laptop.watchEvents(t)
	there, _ := hub.watchEvents(t)
	// both returns the first line of each host that fits, and how long it took.
	both := func(what string, fits func(e map[string]any) bool) map[string]any {
		t.Helper()
		began := time.Now()
		var got map[string]any
		for i, next := range []func(string) map[string]any{here, there} {
			for {
				if got = next(what); fits(got) {
					break
				}
			}
			t.Logf("%s: %d ms %s", what, time.Since(began).Milliseconds(), []string{"here", "on the other host"}[i])
			if d := time.Since(began); d > 5*time.Second {
				t.Errorf("%s took %v", what, d)
			}
		}
		return got
	}
	event := func(name, field, value string) func(map[string]any) bool {
		return func(e map[string]any) bool { return e["event"] == name && e[field] == value && e["host"] == "laptop" }
	}

	extra := far.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", far.pane, "exec sleep 600")
	both("a split", event("pane_opened", "pane", extra))
	far.tmux(t, "break-pane", "-d", "-s", extra)
	both("a move", event("pane_moved", "pane", extra))
	far.tmux(t, "kill-pane", "-t", extra)
	both("a close", event("pane_closed", "pane", extra))

	// Typed past Sunstack: the turn it starts shows at once.
	for i := 0; i < 5; i++ {
		far.tmux(t, "send-keys", "-t", pane, "secret-text")
	}
	time.Sleep(500 * time.Millisecond) // a CLI starts its turn a moment later
	state("busy")
	far.tmux(t, "copy-mode", "-t", pane)
	far.tmux(t, "send-keys", "-X", "-t", pane, "cancel")
	if e := both("a turn", event("turn_started", "session", kite)); e["from"] != "idle" {
		t.Errorf("the turn: %v", e)
	}
	// tmux forgets the hooks when its config is read again, and the
	// connector may be away: nothing is lost for good.
	log := func() string { b, _ := os.ReadFile(laptop.file("log/ops.jsonl")); return string(b) }
	soon(t, "the inputs in the log", func() bool { return strings.Contains(log(), `"count":5`) })
	stop()
	far.tmux(t, "send-keys", "-t", pane, "secret-text")
	laptop.connector(t)
	soon(t, "the input that came meanwhile", func() bool { return strings.Contains(log(), "not_followed") })
	soon(t, "the look after the restart", func() bool { return strings.Contains(laptop.run(t, "sessions", "--json").out, kite) })
	far.tmux(t, "kill-pane", "-t", pane)
	claudeList(t, laptop.env)
	both("the session's end", event("gone", "session", kite))
	soon(t, "the close in the log", func() bool { return strings.Contains(log(), `"op":"close"`) })
	if strings.Contains(log(), "secret") {
		t.Error("the log holds what was typed")
	}
	if r := laptop.run(t, "review"); !strings.Contains(r.out, "0 finding(s)") || !strings.Contains(r.out, "direct_tmux (information)  by not_told  input laptop:"+kite+"  5 input(s)") || !strings.Contains(r.out, "close laptop:"+kite) {
		t.Errorf("the review: %s", r.out)
	}
	n := 0
	for _, l := range strings.Split(log(), "\n") {
		var x map[string]any
		if json.Unmarshal([]byte(l), &x) == nil && x["event"] == "direct_tmux" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d lines of direct tmux commands, want 3:\n%s", n, log())
	}
	if mine := far.tmux(t, "show-options", "-gv", "@mine"); strings.Count(mine, "x") < 7 || !strings.Contains(mine, "l") {
		t.Errorf("the user's own hooks ran: %q", mine)
	}
}
