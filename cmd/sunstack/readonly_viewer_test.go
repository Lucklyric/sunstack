package main

import (
	"os/exec"
	"strings"
	"testing"
)

// While someone looks at a tmux session read-only, a newer tmux takes no keys
// from anyone. A prompt and a nudge then say so, type nothing and leave nothing
// behind: the message waits, and the same prompt goes through afterwards.
func TestReadOnlyViewer(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=100"))
	s.start(t, "claude", "")
	sid := standInSID(launches(t, s.env)[0].PID)
	claudeList(t, s.env, privateSession(t, s, sid, p))
	// The viewer needs a terminal of its own: the pane of a second server.
	viewer := privateTmux(t, p, isolatedEnv(t))
	viewer.tmux(t, "send-keys", "-t", viewer.pane, "env -u TMUX "+realTmux+" -S "+s.socket+" attach -r", "Enter")
	clients := func() string { return s.tmux(t, "list-clients", "-F", "#{client_readonly}") }
	eventually(t, "the viewer is attached", func() bool { return strings.Contains(clients(), "1") })

	if exec.Command(realTmux, "-S", s.socket, "send-keys", "-t", s.pane, "-l", "").Run() == nil {
		t.Skip("this tmux takes keys while a viewer is read-only (3.3a does, 3.8 does not)")
	}
	s.env = append(s.env, "TMUX_PANE=%99") // the caller is another pane
	r := sh(t, p, s.env, "drive", s.pane, "hello")
	expect(t, r, 4, "a prompt under a read-only viewer")
	requireContains(t, r.stderr, "read_only_viewer", "nothing was typed", "detach it")
	r = sh(t, p, s.env, "send", sid, "a note", "--nudge")
	expect(t, r, 0, "a message under a read-only viewer")
	requireContains(t, r.out, "not nudged", "read-only viewer", "waits")
	if held := heldFiles(t, s.env); len(held) != 0 {
		t.Fatalf("a refused prompt left a record: %v", held)
	}
	s.tmux(t, "detach-client", "-s", "tests")
	eventually(t, "the viewer is gone", func() bool { return clients() == "" })
	r = sh(t, p, s.env, "drive", s.pane, "hello")
	expect(t, r, 0, "the same prompt afterwards")
	requireContains(t, r.out, "reply: hello")
	if got := submitted(t, s.env); len(got) != 1 {
		t.Fatalf("submitted %q", got)
	}
}
