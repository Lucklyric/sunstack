package core

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A pane that is in the same place as before has not moved, also when that
// is another window: closed, brought back and closed again within a look.
func TestPaneNotMoved(t *testing.T) {
	var tr Tracker
	at := time.Now()
	see := func(window, where string) []PaneChange {
		at = at.Add(time.Second)
		return tr.SeePanes(Look{Host: "kite", At: at, Panes: []SeenPane{{Pane: "%1", Window: window, Where: where}}})
	}
	see("@1", HiddenSession+":1.0")
	if got := see("@2", HiddenSession+":1.0"); len(got) != 0 {
		t.Errorf("it is where it was: %+v", got)
	}
	if got := see("@2", "billing:1.0"); len(got) != 1 || got[0].Event != "pane_moved" || got[0].From != HiddenSession+":1.0" {
		t.Errorf("brought back: %+v", got)
	}
}

// What the follower makes of tmux's word, with no tmux: an input into a
// shell is no session's, also when a session starts there a moment later;
// a look at all processes that began before a session started does not end
// it; and the end of a server closes its panes and says nothing of how.
func TestFollower(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SUNSTACK_TMUX_SOCKET", "/nowhere/tmux")
	me := os.Getpid() // a process that runs
	f := &tmuxFollower{on: true, servers: map[string]*followedServer{}}
	tell := func(in int) bool {
		return f.take("/s", "/s\t\n"+fmt.Sprintf("/dev/ttys900\t%%1\tdemo:0.0\t\tsh\t\t\tsh\t77\t\t%d\t\t\t@1\t/billing\n", in))
	}
	began := time.Now()
	f.whole(began, nil, nil, nil)
	tell(0)
	tell(2) // typed into the shell: it starts the CLI
	kite := &HostSession{Tool: "codex", Kind: "interactive", SessionID: "kite", PID: me, TTY: "ttys900", Status: "busy", Cwd: "/billing"}
	has := func() bool {
		l := keptLook(func(*liveLook, time.Time) bool { return true })
		return l != nil && len(l.Sessions) == 1 && l.Sessions[0].Pane == "%1"
	}
	f.adopt(kite, f.servers["/s"].panes["%1"].paneInfo)
	if !has() {
		t.Fatal("the session that started is not in the look")
	}
	if f.whole(began, nil, nil, nil); !has() {
		t.Error("a look that began before the session started ended it")
	}
	if f.servers["/s"].panes["%1"].count != 0 {
		t.Error("what started the session is counted as typed into it")
	}
	tell(5)
	p := f.servers["/s"].panes["%1"]
	if p.count != 3 {
		t.Errorf("%d direct inputs, want 3", p.count)
	}
	f.logInput(p)
	f.take("/s", "")
	f.judge("/s")
	b, _ := os.ReadFile(OpLogPath())
	if n := strings.Count(string(b), "direct_tmux"); n != 1 || !strings.Contains(string(b), `"session":"kite","op":"input","pane":"%1","count":3`) {
		t.Errorf("the log:\n%s", b)
	}
	if l := keptLook(func(*liveLook, time.Time) bool { return true }); l == nil || len(l.Panes) != 0 {
		t.Errorf("a server that ended still has panes: %+v", l)
	}
	if f.whole(time.Now(), nil, nil, nil); has() {
		t.Error("a look that began after it and has no such session did not end it")
	}
}

// A busy tmux server can refuse a connection. It is not gone, and neither
// are its panes, while it takes the next one.
func TestRefusedOnceIsNotGone(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "s") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	listen := func(path string) *net.UnixListener {
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path})
		if err != nil {
			t.Fatal(err)
		}
		l.SetUnlinkOnClose(false)
		return l
	}
	socket := filepath.Join(dir, "tmux")
	listen(socket).Close() // from now on it refuses
	if tmuxRuns(socket) || tmuxRuns(filepath.Join(dir, "none")) {
		t.Error("a server that is gone runs")
	}
	busy := listen(socket + "2")
	defer busy.Close()
	time.AfterFunc(50*time.Millisecond, func() { _ = os.Rename(socket+"2", socket) })
	if !tmuxRuns(socket) {
		t.Error("a server that refused once is gone")
	}
}
