package hub

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/Lucklyric/sunstack/internal/core"
)

// viewers counts the open terminals by tmux session, so the last one to
// leave puts the window sizes back.
var viewers = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// tmuxClient is a tmux client of this host for a terminal that is somewhere
// else, at the end of a stream. It shows the whole window.
type tmuxClient struct {
	v     *core.ViewPane
	ask   StreamAsk
	cmd   *exec.Cmd
	tty   *os.File
	gone  chan struct{}
	held  bool
	typed atomic.Int64
}

func newTmuxClient(v *core.ViewPane, a StreamAsk) (*tmuxClient, error) {
	cmd, err := v.Attach(a.Term, a.Server != "")
	return &tmuxClient{v: v, ask: a, cmd: cmd, gone: make(chan struct{})}, err
}

func (c *tmuxClient) key() string { return c.v.Server + c.v.Session }

func (c *tmuxClient) start() (err error) {
	viewers.Lock()
	if err = c.v.HoldSizes(); err == nil {
		c.held = true
		viewers.n[c.key()]++
		if c.ask.Fit {
			err = c.v.Fit(c.ask.Cols, c.ask.Rows, false)
		}
	}
	viewers.Unlock()
	if err != nil {
		return err
	}
	if c.tty, err = pty.StartWithSize(c.cmd, &pty.Winsize{Cols: uint16(c.ask.Cols), Rows: uint16(c.ask.Rows)}); err != nil {
		return failErr("tmux", "tmux could not attach: %v", err)
	}
	go func() { _ = c.cmd.Wait(); close(c.gone) }()
	return nil
}

// copy hands the output to show until the client ends or show fails.
func (c *tmuxClient) copy(show func(p []byte) error) StreamEnd {
	buf := make([]byte, frameMax)
	said := ""
	for {
		n, err := c.tty.Read(buf)
		if n > 200 {
			said = "" // a screen, no error message
		} else if n > 0 {
			said = string(core.OnlyColors(buf[:n]))
		}
		if n > 0 && show(buf[:n]) != nil {
			return StreamEnd{Reason: "lost"}
		}
		if err != nil {
			select {
			case <-c.gone:
				if c.cmd.ProcessState.ExitCode() > 0 {
					return StreamEnd{"tmux", "tmux there did not attach: " + strings.TrimSpace(said)}
				}
			case <-time.After(2 * time.Second):
			}
			return StreamEnd{Reason: "detached"}
		}
	}
}

// write is what the user typed.
func (c *tmuxClient) write(p []byte) {
	c.typed.Add(int64(len(p)))
	_, _ = c.tty.Write(p) // a client that ended is noticed by its output
}

func (c *tmuxClient) paste(p []byte) { c.write(p) }

func (c *tmuxClient) sent() int64 { return c.typed.Load() }

func (c *tmuxClient) resize(cols, rows int) {
	if cols < 1 || rows < 1 || cols > 2000 || rows > 2000 {
		return
	}
	if c.ask.Fit {
		viewers.Lock()
		_ = c.v.Fit(cols, rows, false)
		viewers.Unlock()
	}
	_ = pty.Setsize(c.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// close ends the client on every way out, and then puts the sizes back when
// it was the last.
func (c *tmuxClient) close() {
	if c.tty != nil {
		_ = c.cmd.Process.Signal(syscall.SIGHUP)
		select {
		case <-c.gone:
		case <-time.After(2 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.gone
		}
		c.tty.Close()
	}
	if c.held {
		viewers.Lock()
		defer viewers.Unlock()
		if viewers.n[c.key()]--; viewers.n[c.key()] <= 0 {
			delete(viewers.n, c.key())
			c.v.ReleaseSizes()
		}
	}
}

// Terminal is an open terminal as a browser's page holds it: on this host,
// or a stream to another one.
type Terminal interface {
	Type(p []byte) error
	Paste(p []byte) error
	// Resize gives the pane's window this size and fills it with the pane,
	// until the terminal ends or the size is 0.
	Resize(cols, rows int) error
	// Copy hands every piece of output to show until the terminal ends: nil
	// when the user detached or the session ended.
	Copy(show func(p []byte, whole bool)) error
	Leave() // the user detaches: End(nil) follows
	End(err error)
}

type terminalHere struct {
	*paneClient
	line core.OpLine
	from time.Time
	done sync.Once
}

// UserTerminal opens a terminal of one pane for the user, on this host or on
// another one: in the web app, or with no login in the tmux popup.
func UserTerminal(hostName, login string, a StreamAsk) (Terminal, *core.ViewPane, error) {
	op, path := core.NewOpInfo("user"), "popup"
	if login != "" {
		op.By, path = "web:"+login, "web"
	}
	// With no size, a host before this refuses it, instead of bringing the
	// pane to the front there.
	a.Mode, a.Pane, a.Cols, a.Rows = ModeTerminal, true, 0, 0
	if hostName != core.LocalHostName() {
		if way, err := WayTo(hostName); err == nil && way.SSH != "" {
			return nil, nil, failErr(way.Reason, "no terminal on %s here: %s", hostName, way.SSH)
		}
		r, err := OpenStream(hostName, a, op)
		var e *core.Error
		if errors.As(err, &e) && (e.Reason == "user_only" || e.Reason == "usage") {
			err = failErr("old_version", "%s runs a version before typing into one pane: upgrade it (on %s, sunstack update)", hostName, hostName)
		}
		if err != nil {
			return nil, nil, err
		}
		return r, &r.View, nil
	}
	v, err := core.FindView(nil, a.Target)
	if err == nil && a.Server != "" && v.Server != a.Server {
		err = failErr("changed", "tmux was restarted, so the pane is another one now")
	}
	if err != nil {
		return nil, nil, err
	}
	c, err := newPaneClient(v)
	if err != nil {
		return nil, nil, err
	}
	t := &terminalHere{paneClient: c, line: op.Begin("here", core.NewMessageID("user"), hostName, hostName, "terminal", a.Target), from: time.Now()}
	t.line.Path = path
	if a.Server != "" {
		t.line.Reason = "reconnect"
	}
	if err := core.RecordOp(t.line); err != nil {
		return nil, nil, err
	}
	if err := c.start(); err != nil {
		t.End(err)
		return nil, nil, err
	}
	return t, v, nil
}

func (t *terminalHere) Type(p []byte) error { t.write(p); return nil }

func (t *terminalHere) Paste(p []byte) error { t.paste(p); return nil }

func (t *terminalHere) Resize(cols, rows int) error { t.resize(cols, rows); return nil }

func (t *terminalHere) Copy(show func(p []byte, whole bool)) error {
	switch end := t.copy(func(p []byte) error { show(p, true); return nil }); end.Reason {
	case "detached":
		return nil
	default:
		return failErr(end.Reason, "%s", core.VisibleControls(end.Message))
	}
}

func (t *terminalHere) Leave() {}

func (t *terminalHere) End(err error) {
	t.done.Do(func() {
		t.close()
		t.line.Seconds, t.line.Typed = int(time.Since(t.from).Seconds()), t.sent()
		core.EndOp(t.line, err)
	})
}
