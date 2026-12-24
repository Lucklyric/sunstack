package core

import (
	"strconv"
	"strings"
	"time"
)

// A command in a new pane. The pane stays when the command ends, with its
// last lines and its exit code, so both can be read later too.

const (
	runMark    = "@sunstack_run"
	RunLines   = 20 // the last lines an outcome shows when no number is asked for
	runCommand = 16 << 10
)

// runScript runs the command ($1) in the user's shell ($0) and ends with its
// exit code, a moment later: tmux before 3.8 drops output that it has not
// read yet when a pane's program ends.
const runScript = `"$0" -c "$1"; code=$?; sleep 0.2; exit $code`

// planRun starts the command in the pane that args make. The pane begins with
// a program that waits: so tmux knows that it must keep the pane before the
// command, however short, can end.
func (o *paneOp) planRun(at *TmuxPane, args []string, dir string) error {
	r := o.r
	o.kind = "run"
	if strings.TrimSpace(r.Command) == "" || len(r.Command) > runCommand || strings.ContainsRune(r.Command, 0) {
		return fail(ExitUsage, "usage", "give the command after --, at most 16 KB")
	}
	keep := "on"
	switch r.Keep {
	case "failed":
		keep = "failed"
	case "":
	default:
		return fail(ExitUsage, "usage", "keep is failed or nothing")
	}
	o.do = func() error {
		pane, err := o.tmux(append(args, "sleep 60")...)
		if err != nil && !r.New && r.Side == "" && r.Size == "" {
			// No room beside it, and no side was asked for.
			o.r.New = true
			if args, err = o.splitArgs(at, dir); err == nil {
				pane, err = o.tmux(append(args, "sleep 60")...)
			}
			o.res.Message = "there was no room beside pane " + at.Pane + ", so it runs in a window of its own"
		}
		if err != nil {
			return err
		}
		o.res.Pane = pane
		o.made(pane)
		name := orElse(r.Name, "run")
		shell, _ := o.tmux("show-options", "-gv", "default-shell")
		shell = orElse(shell, "/bin/sh")
		_, err = o.tmux("set-option", "-p", "-t", pane, "remain-on-exit", keep, ";", "set-option", "-p", "-t", pane, "remain-on-exit-format", "", ";",
			"set-option", "-p", "-t", pane, runMark, name, ";", "select-pane", "-t", pane, "-T", name, ";",
			"respawn-pane", "-k", "-c", dir, "-t", pane, "--", "/bin/sh", "-c", runScript, shell, r.Command)
		if err != nil {
			_, _ = o.tmux("kill-pane", "-t", pane)
			return fail(ExitFail, "tmux", "the command could not be started") // its text may be in tmux's message
		}
		running := true
		o.res.Running = &running
		if r.Focus {
			return o.focus(pane)
		}
		return nil
	}
	return nil
}

// PaneOutcome reads how the command in a pane stands: whether it runs, its
// exit code, and its last lines.
func PaneOutcome(target string, lines int, c PaneCaller) (*PaneResult, error) {
	if lines < 1 || lines > PaneLines {
		lines = RunLines
	}
	o := &paneOp{c: c, socket: c.Socket, res: &PaneResult{Schema: 1, Op: "result", Host: localHostName(), Result: "done"}}
	if o.socket == "" {
		o.socket, _ = DefaultSocket()
	}
	o.res.Server = o.socket
	if err := o.read(); err != nil {
		return nil, err
	}
	p, err := o.pane(target)
	if err != nil {
		return nil, err
	}
	if c.From != "" && c.Session != "" && !c.made(p) {
		return nil, fail(ExitClaim, "not_yours", "pane %s was not made by this session: another host's panes are read by the user only", p.Pane)
	}
	if p.Ended && p.Exit == nil && p.Signal == "" {
		if _, err := PaneEnds(o.socket, p.Pane, 0); err == nil && o.read() == nil {
			if again, err := o.pane(p.Pane); err == nil {
				p = again
			}
		}
	}
	o.res.Pane = p.Pane
	o.place(p.Pane)
	running := !p.Ended
	o.res.Running, o.res.ExitCode, o.res.Signal = &running, p.Exit, p.Signal
	text, err := paneText(o.socket, p.Pane, lines+1)
	if err != nil {
		return nil, err
	}
	if o.res.Lines = text; len(text) > lines {
		o.res.Lines, o.res.Cut = text[len(text)-lines:], true
	}
	return o.res, nil
}

// PaneEnds waits until the command in a pane has ended, or for a time (0: as
// long as it takes). ended is false when the time was over first. tmux 3.4
// misses now and then that a program ended: its pane is dead then, but with
// no exit code until another program of that server ends. The signal it
// missed, sent again, has it look.
func PaneEnds(socket, pane string, wait time.Duration) (ended bool, err error) {
	var dead time.Time
	for began, step := time.Now(), 50*time.Millisecond; ; time.Sleep(step) {
		out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pane_id} #{pane_dead} #{pid} #{pane_dead_status}#{pane_dead_signal}")
		f := append(strings.Fields(string(out)), "", "", "", "")
		switch id, how := f[0], f[3]; {
		case err != nil && tmuxRuns(socket) && paneThere(socket, pane):
		case err != nil || id != pane:
			return false, fail(ExitFail, "no_pane", "pane %s was closed before its command ended", pane)
		case f[1] == "1" && (how != "" || !dead.IsZero() && time.Since(dead) > 2*time.Second):
			return true, nil
		case f[1] == "1":
			if dead.IsZero() {
				dead = time.Now()
			}
			if server, _ := strconv.Atoi(f[2]); server > 1 {
				childEnded(server)
			}
			continue
		}
		if wait > 0 && time.Since(began) > wait {
			return false, nil
		}
		if time.Since(began) > 5*time.Second {
			step = 250 * time.Millisecond
		}
	}
}

func paneThere(socket, pane string) bool {
	out, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id}")
	return err != nil || strings.Contains(string(out)+"\n", pane+"\n")
}

// paneText is the end of a pane, with what has scrolled off its screen: at
// most n lines, with no blank ones at the end. Tokens are masked.
func paneText(socket, pane string, n int) ([]string, error) {
	out, err := quickTmux(socket, "capture-pane", "-p", "-J", "-S", "-"+strconv.Itoa(n), "-t", pane)
	if err != nil {
		return nil, fail(ExitFail, "no_pane", "could not read tmux pane %s", pane)
	}
	lines := strings.Split(strings.TrimRight(maskTokens(string(out)), " \r\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \r")
	}
	if len(lines) == 1 && lines[0] == "" {
		return []string{}, nil
	}
	return lines[max(0, len(lines)-n):], nil
}
