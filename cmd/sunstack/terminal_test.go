package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// viewerPane is the user's terminal: a pane of a tmux server of its own.
type viewerPane struct {
	*tmuxFixture
	t    *testing.T
	env  string
	runs int
}

// newViewer is a terminal on h, with a script that runs sunstack as h's user.
func newViewer(t *testing.T, h *orgHost, extra ...string) *viewerPane {
	t.Helper()
	v := &viewerPane{privateTmux(t, h.home, isolatedEnv(t)), t, filepath.Join(t.TempDir(), "s"), 0}
	script := "#!/bin/sh\nunset TMUX TMUX_PANE\nexport"
	for _, e := range append(append([]string{}, h.env...), extra...) {
		k, val, _ := strings.Cut(e, "=")
		script += " " + k + "=" + core.ShellQuote(val)
	}
	must(t, os.WriteFile(v.env, []byte(script+"\nexec "+bin+" \"$@\"\n"), 0o755))
	return v
}

// run types a sunstack command, with a mark that tells its output from that
// of the runs before.
func (v *viewerPane) run(args string) {
	v.runs++
	v.keys(v.env+" "+args+" "+v.mark(), "Enter")
}
func (v *viewerPane) mark() string { return fmt.Sprintf("# run %d.", v.runs) }

// output is what the last run shows: all since its mark, or the screen of
// the terminal it has opened.
func (v *viewerPane) output() string {
	if v.tmux(v.t, "display-message", "-p", "-t", v.pane, "#{alternate_on}") == "1" {
		return v.tmux(v.t, "capture-pane", "-p", "-J", "-t", v.pane)
	}
	_, out, _ := strings.Cut(v.screen(), v.mark())
	return out
}
func (v *viewerPane) keys(k ...string) {
	v.t.Helper()
	v.tmux(v.t, append([]string{"send-keys", "-t", v.pane}, k...)...)
}
func (v *viewerPane) shows(what string) {
	v.t.Helper()
	v.until("shows "+what, func() bool { return strings.Contains(v.output(), what) })
}

// until waits for a state, and shows the viewer's screen when it never comes.
func (v *viewerPane) until(what string, f func() bool) {
	v.t.Helper()
	for i := 0; i < 300; i++ {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	v.t.Fatalf("timed out: the viewer: %s:\n%s", what, v.screen())
}

// inside waits until the other host's tmux is drawn here: from then on it
// gets every key.
func (v *viewerPane) inside() {
	v.t.Helper()
	v.until("is in the terminal", func() bool {
		return v.tmux(v.t, "display-message", "-p", "-t", v.pane, "#{alternate_on}") == "1" && strings.Contains(v.output(), "[tests]")
	})
}

// leave detaches as a user does, and waits for each step: the prefix has
// arrived at far, and attach says that it left, and how it was connected.
func (v *viewerPane) leave(far *tmuxFixture, target, path string) {
	v.t.Helper()
	v.inside()
	v.keys("C-b")
	v.until("its prefix key arrives", func() bool {
		return strings.Contains(far.tmux(v.t, "list-clients", "-F", "#{client_prefix}"), "1")
	})
	v.keys("d")
	v.until("left "+target+", "+path, func() bool {
		_, last, ok := strings.Cut(v.output(), "sunstack: left "+target+" after ")
		return ok && strings.Contains(last, path)
	})
}

// attachable is a tmux server for viewers. Keys from a script come faster
// than from a hand, and tmux would take them for pasted text.
func attachable(t *testing.T) *tmuxFixture {
	t.Helper()
	far := privateTmux(t, t.TempDir(), isolatedEnv(t))
	far.tmux(t, "set-option", "-g", "assume-paste-time", "0")
	return far
}
func (v *viewerPane) screen() string {
	return v.tmux(v.t, "capture-pane", "-p", "-J", "-S", "-200", "-t", v.pane)
}

// sunstack attach <host>:<pane> is that host's own tmux in this terminal, for
// the user only and only with the permission control. It comes back after
// the connector there restarted, ends when the permission is taken back, and
// leaves the windows as they were. Nothing typed is in a log.
func TestRemoteTerminal(t *testing.T) {
	t.Parallel()
	far := attachable(t)
	hub, addr, hosts := newOrg(t, "laptop") // the user sits at the hub
	laptop := hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_TMUX_SOCKET="+far.socket)
	laptop.join(t, hub, addr)
	stopLaptop, _ := laptop.connector(t)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hub.run(t, "org", "--by", "host").out, "== laptop (live")
	})
	far.tmux(t, "resize-window", "-t", far.pane, "-x", "150", "-y", "50")
	far.tmux(t, "split-window", "-d", "-h", "-l", "40", "-t", far.pane)
	far.tmux(t, "set-option", "-wu", "-t", far.pane, "window-size")
	windows := func() string {
		return far.tmux(t, "list-windows", "-a", "-F", "#{window_width}x#{window_height} #{window_layout} #{window_index}")
	}
	clients := func() int {
		return len(strings.Fields(far.tmux(t, "list-clients", "-F", "#{client_pid}")))
	}
	before := windows()
	target := "laptop:" + far.pane

	v := newViewer(t, hub)
	v.run("attach " + target)
	v.shows("untrusted: laptop does not let hub-host open a terminal there: on laptop, in a terminal: sunstack org trust hub-host --control")
	expect(t, laptop.run(t, "org", "trust", "hub-host"), 0, "trust alone is not enough")
	v.run("attach " + target)
	v.shows("no_control: laptop does not let hub-host open")
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	r := sh(t, hub.home, append(append([]string{}, hub.env...), "CLAUDECODE=1"), "attach", target)
	if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Fatalf("an agent's session: %+v", r)
	}

	// Open and type. What is typed while it opens counts too.
	ahead := func(v *viewerPane, keys, shows string) {
		t.Helper()
		v.run("attach " + target)
		v.until("runs", func() bool {
			return !slices.Contains([]string{"s", "sh", "bash", "dash"}, v.tmux(t, "display-message", "-p", "-t", v.pane, "#{pane_current_command}"))
		})
		v.keys(keys, "Enter")
		v.shows(shows)
	}
	ahead(v, "echo se''cret-one", "secret-one")
	eventually(t, "the typed line runs there", func() bool { return strings.Contains(far.tmux(t, "capture-pane", "-p", "-t", far.pane), "secret-one") })
	v.shows("secret-one")
	if windows() == before {
		t.Fatal("the small viewer did not change the window, so the test proves nothing")
	}
	// A second viewer of the same session.
	w := newViewer(t, hub)
	ahead(w, "echo se''cret-two", "secret-two")
	w.leave(far, target, "path: stream")
	if windows() == before || clients() != 1 {
		t.Fatalf("the first viewer to leave put the sizes back: %d clients", clients())
	}

	// The connector there dies and starts again. Keys typed meanwhile go nowhere.
	stopLaptop()
	v.shows("was lost")
	v.keys("echo lost-keys", "Enter")
	eventually(t, "the client there ended", func() bool { return clients() == 0 })
	stopLaptop, _ = laptop.connector(t)
	v.inside()
	v.keys("echo ba''ck-again", "Enter")
	eventually(t, "it takes keys again", func() bool { return strings.Contains(far.tmux(t, "capture-pane", "-p", "-t", far.pane), "back-again") })
	if strings.Contains(far.tmux(t, "capture-pane", "-p", "-t", far.pane), "lost-keys") {
		t.Error("keys typed while the connection was down were replayed")
	}
	// The user detaches: every window is as it was.
	v.leave(far, target, "path: stream")
	eventually(t, "the sizes are back", func() bool { return windows() == before })
	if o := far.tmux(t, "show-options", "-wqv", "-t", far.pane, "window-size"); o != "" {
		t.Errorf("the window keeps a fixed size: %s", o)
	}

	// Taken back while it is open.
	ahead(v, "echo se''cret-three", "secret-three")
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--no-control"), 0, "no control")
	v.shows("revoked: laptop took the permission back")
	eventually(t, "nothing is left there", func() bool { return clients() == 0 && windows() == before })

	// Both logs have every terminal, with no text, and they agree.
	logs := readText(t, hub.file("log/ops.jsonl")) + readText(t, laptop.file("log/ops.jsonl"))
	for _, text := range []string{"secret", "lost-keys", "echo"} {
		if strings.Contains(logs, text) {
			t.Errorf("a log holds %q", text)
		}
	}
	requireContains(t, logs, `"op":"terminal"`, `"path":"stream"`, `"reason":"reconnect"`, `"typed_bytes":`, `"result":"revoked"`, `"result":"no_control"`, `"result":"lost"`, `"result":"ok"`)
	var a struct {
		Findings []core.Finding
		Compared []struct{ Matched int }
	}
	must(t, json.Unmarshal([]byte(hub.run(t, "review", "--host", "laptop", "--json").out), &a))
	if len(a.Findings) != 0 || len(a.Compared) != 1 || a.Compared[0].Matched < 4 {
		t.Errorf("the review of it: %+v", a)
	}
}

// A connector that dies takes the terminal with it. When it starts again and
// the viewer does not come back, it puts the window sizes back. Inside tmux
// the terminal opens in a window of its own.
func TestRemoteTerminalCrash(t *testing.T) {
	t.Parallel()
	hub, laptop, far, stop := terminalHosts(t)
	before := far.tmux(t, "list-windows", "-a", "-F", "#{window_width}x#{window_height} #{window_layout}")
	attached := func() string { return far.tmux(t, "list-clients", "-F", "#{client_pid}") }
	v := newViewer(t, hub)
	for _, e := range hub.env { // what the user's own tmux has
		k, val, _ := strings.Cut(e, "=")
		v.tmux(t, "set-environment", "-g", k, val)
	}
	inside := append(append([]string{}, hub.env...), "TMUX="+envValue(v.tmuxFixture.env, "TMUX"), "TMUX_PANE="+v.pane)
	expect(t, sh(t, hub.home, inside, "attach", "laptop:"+far.pane), 0, "from inside tmux")
	eventually(t, "the terminal in its own window", func() bool { return attached() != "" })
	if got := v.tmux(t, "list-windows", "-F", "#{window_name}"); !strings.Contains(got, "laptop:"+far.pane) {
		t.Errorf("windows: %s", got)
	}
	stop()
	eventually(t, "its client ended", func() bool { return attached() == "" })
	v.tmux(t, "kill-window", "-t", "tests:1")
	laptop.connector(t)
	eventually(t, "the sizes are back", func() bool {
		return far.tmux(t, "list-windows", "-a", "-F", "#{window_width}x#{window_height} #{window_layout}") == before
	})
}

// terminalHosts is a hub where the user sits and a laptop that lets the
// hub's user open a terminal on its tmux server far.
func terminalHosts(t *testing.T) (hub, laptop *orgHost, far *tmuxFixture, stop func()) {
	t.Helper()
	far = attachable(t)
	hub, addr, hosts := newOrg(t, "laptop")
	laptop = hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_TMUX_SOCKET="+far.socket)
	laptop.join(t, hub, addr)
	stop, _ = laptop.connector(t)
	soon(t, "both hosts pinned", func() bool { return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") })
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	soon(t, "the hub knows", func() bool {
		var o struct {
			Hosts []struct{ Can []string }
		}
		_ = json.Unmarshal([]byte(hub.run(t, "org", "--json").out), &o)
		return len(o.Hosts) == 1 && strings.Contains(strings.Join(o.Hosts[0].Can, " "), "terminal")
	})
	return hub, laptop, far, stop
}

// Where no stream can open, attach takes SSH and says why. It never does so
// after a no, and only this host's log has the line.
func TestRemoteTerminalOverSSH(t *testing.T) {
	t.Parallel()
	hub, laptop, far, stop := terminalHosts(t)
	target := "laptop:" + far.pane
	// The stand-in for ssh runs the command as the laptop's login shell would.
	bins, local := t.TempDir(), filepath.Join(laptop.home, ".local", "bin")
	must(t, os.MkdirAll(local, 0o755))
	must(t, os.Symlink(bin, filepath.Join(local, "sunstack")))
	script := "#!/bin/sh\necho \"$@\" >> " + bins + "/log\nfor last; do :; done\nunset SUNSTACK_HUB_LISTEN\nexport SHELL=/bin/sh"
	for _, e := range laptop.env {
		k, val, _ := strings.Cut(e, "=")
		script += " " + k + "=" + core.ShellQuote(val)
	}
	must(t, os.WriteFile(filepath.Join(bins, "ssh"), []byte(script+"\nexec sh -c \"$last\"\n"), 0o755))
	v := newViewer(t, hub, "PATH="+bins+":"+os.Getenv("PATH"))
	attached := func() bool { return far.tmux(t, "list-clients", "-F", "#{client_pid}") != "" }
	overSSH := func(why string) {
		t.Helper()
		v.run("attach " + target)
		v.leave(far, target, "path: ssh ("+why+")")
		eventually(t, "it ended", func() bool { return !attached() })
	}
	seen, _ := filepath.Glob(hub.file("hub/*/seen/*"))
	aliases := map[string]string{}
	for _, f := range seen {
		aliases[filepath.Base(f)] = "kite"
	}
	b, _ := json.Marshal(map[string]any{"hosts": aliases})
	alias := func() { must(t, os.WriteFile(hub.file("ssh.json"), b, 0o600)) }
	calls := func() int { l, _ := os.ReadFile(filepath.Join(bins, "log")); return strings.Count(string(l), "\n") }
	// The laptop is there and says no: --via ssh is no way around it, at once
	// and once the hub knows. A yes counts at once too.
	alias()
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--no-control"), 0, "no control")
	refused := "no_control: laptop does not let hub-host open a terminal there: on laptop, in a terminal: sunstack org trust hub-host --control"
	v.run("attach " + target + " --via ssh")
	v.shows(refused)
	soon(t, "the hub knows of the no", func() bool {
		return strings.Contains(hub.run(t, "org", "--by", "host").out, "no terminal (no_control)")
	})
	v.run("attach " + target + " --via ssh")
	v.shows(refused)
	if n := calls(); n != 0 {
		t.Errorf("ssh ran %d times after a no", n)
	}
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control again")
	v.run("attach " + target + " --via ssh")
	v.leave(far, target, "path: ssh (chosen with --via ssh)")
	eventually(t, "it ended", func() bool { return !attached() })
	soon(t, "the hub knows of the yes", func() bool {
		return !strings.Contains(hub.run(t, "org", "--by", "host").out, "no terminal (no_control)")
	})
	must(t, os.Remove(hub.file("ssh.json")))
	// The laptop's connector is gone, and the hub has not heard of it for long.
	// The hub is stopped while its file says so: a request it still handles
	// would write that the laptop was there just now.
	stop()
	hub.stop()
	for _, f := range seen {
		must(t, os.WriteFile(f, []byte(time.Now().Add(-2*time.Minute).UTC().Format(time.RFC3339)+" - laptop\n"), 0o600))
	}
	addr, _ := filepath.Glob(hub.file("hub/*/listen.addr"))
	for _, f := range addr {
		must(t, os.Remove(f)) // serve waits for the new one
	}
	hub.serve(t)
	v.run("attach " + target)
	v.shows("no_ssh_alias: no stream to laptop (no connector answers on laptop)")
	v.shows("sunstack ssh setup laptop")
	alias()
	overSSH("no connector answers on laptop")
	v.run("attach " + target + " --via stream")
	v.shows("no_connector: no stream to laptop")
	// A version before streams: its last word names no such permission.
	snaps, _ := filepath.Glob(hub.file("hub/*/snaps/*"))
	if len(snaps) == 0 {
		snaps, _ = filepath.Glob(hub.file("hub/*/snap*/*.json"))
	}
	word := func(from, to string) {
		t.Helper()
		done := false
		for _, f := range snaps {
			if s := readText(t, f); strings.Contains(s, from) {
				must(t, os.WriteFile(f, []byte(strings.ReplaceAll(s, from, to)), 0o600))
				done = true
			}
		}
		if !done {
			t.Fatalf("no snapshot holds %s", from)
		}
	}
	word(`"control":`, `"later":`)
	for _, f := range seen {
		must(t, os.WriteFile(f, []byte(time.Now().UTC().Format(time.RFC3339)+" - laptop\n"), 0o600))
	}
	overSSH("old version on laptop")
	word(`"later":`, `"control":`)
	// The hub itself is away.
	hub.stop()
	overSSH("hub unreachable")
	// Its last word was no: SSH is no way around it, asked for or not.
	word(`"control": ""`, `"control": "no_control"`)
	n := calls()
	for _, via := range []string{"", " --via ssh"} {
		v.run("attach " + target + via)
		v.shows("no_control: laptop does not let hub-host open a terminal there")
	}
	if got := calls(); got != n || n != 4 {
		t.Errorf("ssh ran %d times, then %d", n, got)
	}
	logs := readText(t, hub.file("log/ops.jsonl"))
	if strings.Count(logs, `"path":"ssh"`) != 8 {
		t.Errorf("the log of the SSH terminals:\n%s", logs)
	}
	if out := hub.run(t, "review", "--json").out; !strings.Contains(out, `"findings":[]`) {
		t.Errorf("review: %s", out)
	}
}

// peek --follow shows a pane as it changes, here and on another host. It
// attaches nothing there and types nothing, and ends with q or with the
// permission.
func TestPeekFollow(t *testing.T) {
	t.Parallel()
	hub, laptop, far, _ := terminalHosts(t)
	print := func(text string) {
		far.tmux(t, "send-keys", "-t", far.pane, "printf '\\033[31m"+text+"\\033[0m\\n'", "Enter")
	}
	noKeys := far.noKeysNow(t)
	here, there := newViewer(t, laptop), newViewer(t, hub)
	here.run("peek " + far.pane + " --follow")
	there.run("peek laptop:" + far.pane + " --follow")
	here.shows("live, q ends")
	there.shows("live, q ends")
	print("kite-one")
	here.shows("kite-one")
	there.shows("kite-one")
	there.keys("typed-text")
	if got := far.tmux(t, "list-clients", "-F", "#{client_pid}"); got != "" {
		t.Errorf("a live view attached a client: %s", got)
	}
	noKeys("typed-text")
	here.keys("q")
	eventually(t, "q ends it", func() bool { return !strings.Contains(here.screen(), "live, q ends") })
	expect(t, laptop.run(t, "org", "deny", "hub-host", "peek"), 0, "deny peek")
	there.shows("revoked: laptop took the permission back")
	there.run("peek laptop:" + far.pane + " --follow")
	there.shows("restricted: laptop does not let hub-host peek")
	r := sh(t, laptop.home, append(append([]string{}, laptop.env...), "ANTIGRAVITY_AGENT=1"), "peek", far.pane, "--follow")
	if r.code != 2 || !strings.Contains(r.stderr, "user_only") {
		t.Errorf("an agent's live view: %+v", r)
	}
	requireContains(t, readText(t, laptop.file("log/reads.jsonl")), `"kind":"follow"`, `"result":"restricted"`)
}

// noKeysNow returns a check that the pane does not show a text.
func (s *tmuxFixture) noKeysNow(t *testing.T) func(text string) {
	return func(text string) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		if strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", s.pane), text) {
			t.Errorf("the pane got the keys %q", text)
		}
	}
}
