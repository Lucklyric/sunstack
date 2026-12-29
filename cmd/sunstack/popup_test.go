//go:build !windows

package main

import (
	"strings"
	"testing"
	"time"
)

// A pane of another host in the popup: the user types into that one pane, and
// Ctrl-] goes back to the list. That host keeps its windows, and nothing is
// opened in the user's own tmux. It is for the user, with control there.
func TestPopupPane(t *testing.T) {
	t.Parallel()
	far := attachable(t)
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_TMUX_SOCKET="+far.socket)
	laptop.join(t, hub, addr)
	laptop.connector(t)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hub.run(t, "org", "--by", "host").out, "== laptop (live")
	})
	far.tmux(t, "resize-window", "-t", far.pane, "-x", "150", "-y", "50")
	far.tmux(t, "split-window", "-d", "-h", "-l", "40", "-t", far.pane, "sh", "-c", "echo the-neighbor; cat")
	far.tmux(t, "set-option", "-wu", "-t", far.pane, "window-size")
	windows := func() string {
		return far.tmux(t, "list-windows", "-a", "-F", "#{window_width}x#{window_height} #{window_layout} #{window_index}")
	}
	before := windows()
	open := "tmux popup-pane " + far.pane + " --host laptop"

	v := newViewer(t, hub)
	v.run(open)
	v.shows("on laptop, in a terminal: sunstack org trust hub-host --control")
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	r := sh(t, hub.home, append(append([]string{}, hub.env...), "CLAUDECODE=1"), strings.Fields(open)...)
	if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Fatalf("an agent's session: %+v", r)
	}

	panes := v.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")
	v.run(open)
	eventually(t, "it is open", func() bool { return windows() != before })
	v.keys("echo se''cret-one", "Enter")
	eventually(t, "the line runs there", func() bool { return strings.Contains(far.tmux(t, "capture-pane", "-p", "-t", far.pane), "secret-one") })
	v.until("shows it", func() bool {
		s := v.tmux(t, "capture-pane", "-p", "-t", v.pane)
		return strings.Contains(s, "secret-one") && !strings.Contains(s, "the-neighbor")
	})
	if now := v.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"); now != panes {
		t.Errorf("the user's own tmux has other panes now: %s", now)
	}
	v.keys("C-]")
	eventually(t, "the windows there are as before", func() bool { return windows() == before && far.tmux(t, "list-clients") == "" })
	v.run("version")
	v.shows("sunstack ") // the keys are the shell's again
	logs := readText(t, hub.file("log/ops.jsonl")) + readText(t, laptop.file("log/ops.jsonl"))
	if strings.Contains(logs, "secret") || !strings.Contains(logs, `"op":"terminal"`) {
		t.Errorf("the log: %s", logs)
	}
}

func TestPopupKeys(t *testing.T) {
	t.Parallel()
	late := make(chan string, 4)
	k := &popupKeys{prefix: [][]byte{{2}, []byte("\x1b[98;5u")}}
	take := func(in, send string, back, closes bool) {
		t.Helper()
		if s, b, c := k.take([]byte(in), func(p []byte) { late <- string(p) }); string(s) != send || b != back || c != closes {
			t.Errorf("%q: %q %v %v", in, s, b, c)
		}
	}
	take("yes\r", "yes\r", false, false)
	take("ab\x1d", "ab", true, false)
	take("\x1b[93;5u", "", true, false)
	take("\x1b[200~a\x1db\x02F\x1b[201~", "\x1b[200~a\x1db\x02F\x1b[201~", false, false) // a paste is text
	take("\x1b[I", "", false, false)
	take("x\x02F", "x", false, true)
	take("\x02", "", false, false)
	take("F", "", false, true)
	take("\x02", "", false, false)
	take("c", "\x02c", false, false)
	take("\x1b[98;5u", "", false, false)
	select {
	case got := <-late:
		if got != "\x1b[98;5u" {
			t.Errorf("the prefix alone: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the prefix alone never comes")
	}
	take("F", "F", false, false)
}

// The tmux of the pane answers its program. What the program asks may not
// reach the popup's tmux, whose answer would be typed.
func TestPopupQueries(t *testing.T) {
	t.Parallel()
	in := "a\x1b[c\x1b[>c\x1b[6n\x1b[?996n\x1b[?u\x1b]11;?\x07\x1b]10;?\x1b\\\x1b]7718;80;24\x07\x1b[>0q\x1bP$qm\x1b\\\x1b[?2026$pb\x1b[31mred\x1b[0m\x1b[2J\x1b[?1049h\x1b]8;;http://a.example\x07link\x1b]8;;\x07é"
	want := "ab\x1b[31mred\x1b[0m\x1b[2J\x1b[?1049h\x1b]8;;http://a.example\x07link\x1b]8;;\x07é"
	for n := 1; n <= len(in); n++ {
		var q noQueries
		out := ""
		for i := 0; i < len(in); i += n {
			out += string(q.cut([]byte(in[i:min(len(in), i+n)])))
		}
		if out != want {
			t.Fatalf("in pieces of %d: %q", n, out)
		}
	}
}
