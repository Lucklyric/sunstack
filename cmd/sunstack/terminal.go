package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/term"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// backWithin is how long a lost terminal is tried again.
const backWithin = 60 * time.Second

// attachRemote is sunstack attach <host>:<session>: that host's tmux in this
// terminal, at the session's pane. The way is a stream through the hub, and
// SSH only where no stream can open.
func attachRemote(host, target, via string, here bool, stderr io.Writer) error {
	what := "sunstack attach <host>:<session>"
	if err := core.TerminalOnly(what); err != nil {
		return err
	}
	if via != "" && via != "stream" && via != "ssh" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--via takes stream or ssh"}
	}
	if err := knownHost(host); err != nil {
		return err
	}
	if !targetRe.MatchString(target) {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "name a session's ID, name or label, <team>/<agent>, or a pane (%12)"}
	}
	name := host + ":" + target
	if os.Getenv("TMUX") != "" && !here {
		// One tmux inside another: in a window of its own.
		args := []string{"new-window", "-n", name, "-e", "SUNSTACK_ATTACH_WINDOW=1"}
		run := []string{"attach", name, "--here"}
		if via != "" {
			run = append(run, "--via", via)
		}
		if out, err := exec.Command("tmux", core.TmuxArgs(tmuxSocket(), append(args, selfCmd(run...))...)...).CombinedOutput(); err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "tmux", Msg: "tmux could not open a window: " + strings.TrimSpace(string(out))}
		}
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return &core.Error{Code: core.ExitUsage, Reason: "no_terminal", Msg: what + " needs a terminal"}
	}
	err := attachBy(host, target, name, via, stderr)
	if err != nil && os.Getenv("SUNSTACK_ATTACH_WINDOW") != "" {
		// The window closes with this command: leave time to read why.
		fmt.Fprintf(stderr, "sunstack: %v\nPress Enter to close this window.\n", err)
		_, _ = os.Stdin.Read(make([]byte, 1))
	}
	return err
}

// targetRe is what may go to the other host, also as a word of a command
// line over SSH.
var targetRe = regexp.MustCompile(`^(%[0-9]+|[A-Za-z0-9][A-Za-z0-9._@/-]{0,160})$`)

func attachBy(host, target, name, via string, stderr io.Writer) error {
	way, err := hub.WayTo(host)
	switch {
	case err != nil:
		return err
	case via == "ssh":
		if err := way.Allowed(host); err != nil {
			return err
		}
		return attachSSH(host, target, name, "chosen with --via ssh", stderr)
	case way.SSH != "" && via == "stream":
		return &core.Error{Code: core.ExitFail, Reason: way.Reason, Msg: "no stream to " + host + ": " + way.SSH}
	case way.SSH != "":
		return attachSSH(host, target, name, way.SSH, stderr)
	}
	r, err := openTerminal(host, target, "")
	if err != nil {
		if way, ok := hub.SSHOnly(host, err); ok && via == "" {
			return attachSSH(host, target, name, way.SSH, stderr)
		}
		return err
	}
	return runTerminal(r, host, name, stderr)
}

func openTerminal(host, target, server string) (*hub.Remote, error) {
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		cols, rows = 80, 24
	}
	return hub.OpenStream(host, hub.StreamAsk{Mode: hub.ModeTerminal, Target: target, Term: os.Getenv("TERM"), Cols: cols, Rows: rows, Server: server}, core.NewOpInfo("user"))
}

// screenBack undoes what a tmux client that did not end by itself left on:
// the other screen, mouse and focus reports, paste and key modes, colors and
// a hidden cursor.
const screenBack = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1005l\x1b[?1006l\x1b[?1004l\x1b[?2004l\x1b[>4;0m\x1b[<u\x1b[?1l\x1b>\x1b[?1049l\x1b[?25h\x1b[0m\x1b(B\r"

// runTerminal is the open terminal, with the reconnects, until the user
// detaches.
func runTerminal(r *hub.Remote, host, name string, stderr io.Writer) (err error) {
	fd := int(os.Stdin.Fd())
	began := time.Now()
	fmt.Fprintf(stderr, "sunstack: %s, path: stream\n", name)
	old, err := term.MakeRaw(fd)
	if err != nil {
		r.End(err)
		return &core.Error{Code: core.ExitFail, Reason: "no_terminal", Msg: err.Error()}
	}
	defer func() {
		dropInput(fd)
		_ = term.Restore(fd, old)
		fmt.Fprintf(stderr, "sunstack: left %s after %s, path: stream\n", name, time.Since(began).Round(time.Second))
	}()
	// Keys go to the stream that is open now. With none they are dropped,
	// and only Ctrl-C means something: stop trying.
	var open atomic.Pointer[hub.Remote]
	open.Store(r) // before the first read: keys typed while it opened count
	quit := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				return
			}
			if r := open.Load(); r != nil {
				_ = r.Type(buf[:n]) // a broken stream is noticed by the reader
			} else if bytes.IndexByte(buf[:n], 3) >= 0 {
				select {
				case quit <- struct{}{}:
				default:
				}
			}
		}
	}()
	resized := onResize()
	go func() {
		for range resized {
			if cols, rows, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
				if r := open.Load(); r != nil {
					_ = r.Resize(cols, rows)
				}
			}
		}
	}()
	for {
		view := r.View
		open.Store(r)
		err := r.Copy(func(p []byte, _ bool) { _, _ = os.Stdout.Write(p) })
		open.Store(nil)
		r.End(err)
		if err == nil {
			return nil
		}
		_, _ = os.Stdout.WriteString(screenBack)
		if !errors.Is(err, hub.ErrLost) {
			return err
		}
		fmt.Fprintf(stderr, "sunstack: the connection to %s was lost. What runs there goes on. Trying again for %d s; Ctrl-C stops. Keys typed now are dropped.\r\n", host, int(backWithin.Seconds()))
		if r, err = comeBack(host, view, quit); err != nil {
			return err
		}
	}
}

// comeBack opens the terminal again at the pane it had, until backWithin is
// over, the user stops it or the other host says no.
func comeBack(host string, view core.ViewPane, quit <-chan struct{}) (*hub.Remote, error) {
	type opened struct {
		r   *hub.Remote
		err error
	}
	until := time.Now().Add(backWithin)
	lost := &core.Error{Code: core.ExitFail, Reason: "lost", Msg: "the connection to " + host + " was lost"}
	for {
		got := make(chan opened, 1)
		go func() {
			r, err := openTerminal(host, view.Pane, view.Server)
			got <- opened{r, err}
		}()
		select {
		case <-quit:
			go func() { // it may still open: then it ends at once
				if o := <-got; o.r != nil {
					o.r.End(nil)
				}
			}()
			return nil, lost
		case o := <-got:
			var e *core.Error
			if o.err == nil {
				return o.r, nil
			}
			if errors.As(o.err, &e) && e.Reason != "hub_unreachable" && e.Reason != "no_answer" && e.Reason != "lost" && e.Reason != "old_hub" {
				return nil, o.err
			}
		}
		if time.Now().After(until) {
			lost.Msg += fmt.Sprintf(" and did not come back within %d s", int(backWithin.Seconds()))
			return nil, lost
		}
		select {
		case <-quit:
			return nil, lost
		case <-time.After(time.Second):
		}
	}
}

// attachSSH runs that host's own sunstack attach in an SSH terminal, through
// the alias the user mapped. Its line is in this host's log only.
func attachSSH(host, target, name, why string, stderr io.Writer) error {
	id, _, _ := hub.HostID(host)
	alias := core.LoadSSH().Hosts[id]
	if alias == "" {
		return &core.Error{Code: core.ExitFail, Reason: "no_ssh_alias", Msg: fmt.Sprintf("no stream to %s (%s), and no SSH alias is set for it: sunstack ssh setup %s prints the steps, and sunstack ssh map %s <alias> names one", host, why, host, host)}
	}
	line := core.NewOpInfo("user").Begin("asked", core.NewMessageID("user"), core.LocalHostName(), host, "terminal", target)
	line.Path, line.Reason = "ssh", why
	if err := core.RecordOp(line); err != nil {
		return err
	}
	began := time.Now()
	fmt.Fprintf(stderr, "sunstack: %s, path: ssh (%s)\n", name, why)
	// sh first: the login shell there may read quotes in its own way. That
	// shell sets PATH, so the install folder is added after it did.
	remote := `infocmp "$TERM" >/dev/null 2>&1 || TERM=xterm-256color; export TERM; exec "${SHELL:-/bin/sh}" -lc "PATH=\"\$PATH:\$HOME/.local/bin\" sunstack attach ` + target + `"`
	cmd := exec.Command("ssh", "-t", "--", alias, "sh -c '"+remote+"'")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	line.Seconds = int(time.Since(began).Seconds())
	if err != nil {
		err = &core.Error{Code: core.ExitFail, Reason: "ssh", Msg: "ssh " + alias + " ended: " + err.Error()}
	}
	core.EndOp(line, err)
	fmt.Fprintf(stderr, "sunstack: left %s after %s, path: ssh (%s)\n", name, time.Since(began).Round(time.Second), why)
	return err
}

// followPane is sunstack peek --follow: a pane's screen each time it changes,
// here or on another host. It types nothing there and attaches no client.
func followPane(address, root string, stdout io.Writer) error {
	if err := core.TerminalOnly("sunstack peek --follow"); err != nil {
		return err
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return &core.Error{Code: core.ExitUsage, Reason: "no_terminal", Msg: "sunstack peek --follow needs a terminal; sunstack peek prints the screen once"}
	}
	var r *hub.Remote
	var v *core.ViewPane
	var err error
	if h, addr, ok := hub.SplitAddress(address); ok && h != core.LocalHostName() {
		if err := knownHost(h); err != nil {
			return err
		}
		if !targetRe.MatchString(addr) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "name a session's ID, name or label, <team>/<agent>, or a pane (%12)"}
		}
		if way, err := hub.WayTo(h); err == nil && way.SSH != "" {
			return &core.Error{Code: core.ExitFail, Reason: way.Reason, Msg: "no live view of " + h + ": " + way.SSH + " (sunstack peek " + address + " asks for the screen once)"}
		}
		if r, err = hub.OpenStream(h, hub.StreamAsk{Mode: hub.ModeFollow, Target: addr}, core.NewOpInfo("user")); err != nil {
			return err
		}
		defer r.End(nil)
		v = &r.View
	} else {
		if ok {
			address = addr
		}
		p, _ := core.FindProject(root)
		if v, err = core.FindView(p, address); err != nil {
			return err
		}
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "no_terminal", Msg: err.Error()}
	}
	// The other screen, no wrapping: a wide line is cut at the edge.
	fmt.Fprint(stdout, "\x1b[?1049h\x1b[?25l\x1b[?7l")
	defer func() {
		fmt.Fprint(stdout, "\x1b[?7h\x1b[?25h\x1b[0m\x1b[?1049l")
		_ = term.Restore(fd, old)
	}()
	stop := make(chan struct{})
	go func() {
		b := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(b)
			if err != nil || bytes.ContainsAny(b[:n], "q\x03") {
				close(stop)
				return
			}
		}
	}()
	screens := make(chan []byte, 1)
	put := func(s []byte) { // only the newest matters
		select {
		case <-screens:
		default:
		}
		screens <- append([]byte{}, s...)
	}
	ended := make(chan error, 1)
	go func() {
		if r == nil {
			ended <- v.Follow(stop, func(s []byte) error { put(s); return nil })
			return
		}
		var part []byte
		ended <- r.Copy(func(p []byte, whole bool) {
			if part = append(part, p...); len(part) > 8<<20 {
				part = nil
			}
			if whole {
				put(part)
				part = part[:0]
			}
		})
	}()
	var last []byte
	resized := onResize()
	for {
		select {
		case <-stop:
			return nil
		case err := <-ended:
			return err
		case last = <-screens:
		case <-resized:
		}
		drawScreen(stdout, core.VisibleControls(address)+"  "+core.VisibleControls(v.Where)+"  live, q ends", last)
	}
}

// drawScreen shows the end of a pane's screen under a title line.
func drawScreen(w io.Writer, title string, screen []byte) {
	_, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || rows < 2 {
		rows = 24
	}
	lines := strings.Split(strings.TrimRight(core.VisibleScreen(screen), "\n"), "\n")
	if n := rows - 1; len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[0;7m" + title + "\x1b[K\x1b[0m")
	for _, l := range lines {
		b.WriteString("\r\n\x1b[0m" + l + "\x1b[0m\x1b[K")
	}
	b.WriteString("\x1b[J")
	_, _ = io.WriteString(w, b.String())
}
