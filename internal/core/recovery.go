package core

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Lost sessions still own their claim and taken messages. An explicit
// release --stale remains available when the user wants to discard one.
func recoverable(c *Live) bool {
	if !IsSessionID(c.Session) || c.TmuxServer == "" {
		return false
	}
	r := readRan(c.Session)
	return r.Place != nil && r.Pane == c.TmuxPane && sameSocket(c.TmuxSocket, r.Place.Socket) && r.Place.Server == c.TmuxServer
}

// Record only a positively identified live pane. Never replace the last
// place after a restart with an unrelated pane that reused its number.
func RememberPanes(socket string, seed bool) error {
	server, ok := serverPID(socket)
	if !ok {
		return fail(ExitFail, "tmux", "cannot read the tmux server")
	}
	if seed {
		ss, notes, issues := scanWithIssues(nil, nil)
		if !ambiguousOnly(notes, issues) {
			return fail(ExitFail, "scan_failed", "%s", strings.Join(notes, "; "))
		}
		dup := DuplicateSessions(ss)
		for _, s := range ss {
			if s.Kind == "background" || s.Pane == "" || !IsSessionID(s.SessionID) || !sameSocket(s.socket, socket) || dup[s.SessionID] != nil {
				continue
			}
			if pid, _, ok := paneToolProc(socket, s.Pane, s.Tool); ok && pid == s.PID {
				RecordPromptPlace(s.SessionID, s.Name, s.Pane, socket, s.Tool, s.Launcher)
			}
		}
		return nil
	}
	b, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id}")
	if err != nil || len(b) == 0 {
		return fail(ExitFail, "tmux", "cannot refresh recovery locations")
	}
	live := map[string]bool{}
	for _, id := range strings.Fields(string(b)) {
		live[id] = true
	}
	for _, p := range IndexedProjects() {
		for _, id := range p.Agents() {
			cs, _ := p.Claims(id)
			for _, c := range cs {
				if c.TmuxServer != server || !sameSocket(c.TmuxSocket, socket) || !IsSessionID(c.Session) {
					continue
				}
				r := readRan(c.Session)
				if r.Place == nil || !r.Place.sameServer(socket, server) || r.Pane != c.TmuxPane {
					continue
				}
				if !live[c.TmuxPane] {
					r.Place.Missing = true
					RecordRan(c.Session, r)
					continue
				}
				if pid, _, ok := paneToolProc(socket, c.TmuxPane, c.Tool); ok && pid == c.CLIPID {
					RecordPromptPlace(c.Session, r.Name, c.TmuxPane, socket, c.Tool, r.Launcher)
				}
			}
		}
	}
	return nil
}

type lostSession struct {
	p  *Project
	id string
	c  *Live
	r  Ran
}

func lostSessions(socket, server string, auto bool) ([]lostSession, error) {
	var lost []lostSession
	for _, p := range IndexedProjects() {
		for _, id := range p.Agents() {
			cs, err := p.Claims(id)
			if err != nil {
				return nil, err
			}
			for _, c := range cs {
				if c.TmuxPane == "" || !sameSocket(c.TmuxSocket, socket) || !IsSessionID(c.Session) {
					continue
				}
				r := readRan(c.Session)
				if auto && (c.TmuxServer == "" || c.TmuxServer == server || r.Place != nil && r.Place.Missing) {
					continue
				}
				if !paneGone(c) {
					continue
				}
				if r.Launcher == "" {
					r.Launcher = c.Launcher
				}
				lost = append(lost, lostSession{p, id, c, r})
			}
		}
	}
	sort.SliceStable(lost, func(i, j int) bool {
		a, b := lost[i].r.Place, lost[j].r.Place
		if a == nil || b == nil {
			return b == nil && a != nil
		}
		if a.Session != b.Session {
			return a.Session < b.Session
		}
		if a.Index != b.Index {
			return a.Index < b.Index
		}
		return a.Slot < b.Slot
	})
	return lost, nil
}

// AddLost is only used by local org --json. A lost claim is discoverable
// even after its transcript ages out of the dashboard's recent history.
func (o *Org) AddLost(socket string) {
	server, ok := serverPID(socket)
	if !ok {
		return
	}
	for _, s := range o.Closed {
		if r := readRan(s.SessionID); r.Place != nil {
			s.Reach = "previous"
			s.Where = r.Place.target()
			s.Pane = ""
		}
	}
	lost, err := lostSessions(socket, server, false)
	if err != nil {
		o.Notes = append(o.Notes, err.Error())
		return
	}
	for _, l := range lost {
		for _, team := range o.Teams {
			if team.Root != l.p.Root {
				continue
			}
			for _, agent := range team.Agents {
				for _, s := range agent.Sessions {
					if s.SessionID == l.c.Session && s.Status == "not seen" {
						s.Status = "closed"
						s.Pane = ""
						s.Reach = "lost"
						s.Cwd = l.p.Root
						s.Launcher = l.r.Launcher
						if l.r.Place != nil {
							s.window = l.r.Place.Window
							s.Where = l.r.Place.target()
							s.Cwd = l.r.Place.Dir
						}
					}
				}
			}
		}
	}
}

func RecoverLost(socket string, apply, auto bool, out io.Writer) error {
	if socket == "" {
		socket, _ = DefaultSocket()
	}
	server, ok := serverPID(socket)
	if !ok {
		return fail(ExitFail, "tmux", "start tmux before recovering sessions")
	}
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "recover-"+server))
	if err != nil {
		return err
	}
	defer unlock()
	if auto {
		mark, err := quickTmux(socket, "show-options", "-gqv", "@sunstack_recovered")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(mark)) == server {
			return nil
		}
		if _, err := quickTmux(socket, "set-option", "-g", "@sunstack_recovered", server); err != nil {
			return err
		}
	}
	lost, err := lostSessions(socket, server, auto)
	if err != nil {
		return err
	}
	resumed, pending, open := 0, 0, 0
	var slots map[string]savedPane
	if auto && len(lost) > 0 {
		slots = layoutSlots(socket, out)
	}
	defer func() {
		summary := fmt.Sprintf("%d resumed, %d already open, %d pending", resumed, open, pending)
		if apply {
			fmt.Fprintln(out, summary)
		}
		if auto && len(lost) > 0 {
			quickTmux(socket, "display-message", "Sunstack: "+summary+" (sunstack reopen --lost)")
		}
	}()
	for _, l := range lost {
		c := l.c
		slot, found := slots[c.Session]
		if found && slot.Agent == c.Label(l.id) && slot.Tool == c.Tool && (l.r.Launcher == "" || l.r.Launcher == slot.Launcher) {
			l.r.Launcher = slot.Launcher
		} else {
			found = false
		}
		dest := "team home"
		if l.r.Place != nil {
			dest = l.r.Place.target()
		}
		fmt.Fprintf(out, "%s %s %s at %s", l.p.Root, c.Label(l.id), c.Session, VisibleControls(dest))
		if c.Tool == "codex" && !codexScanned() || c.Tool == "claude" && !claudeScanned() {
			fmt.Fprintln(out, " pending: session scan disabled")
			pending++
			continue
		}
		if l.r.Launcher == "" {
			fmt.Fprintln(out, " pending: unknown launcher")
			pending++
			continue
		}
		if l.r.Place != nil && (!recoverable(c) || l.r.Place.Tool != "" && c.Tool != l.r.Place.Tool) {
			fmt.Fprintln(out, " pending: inconsistent place")
			pending++
			continue
		}
		if _, why, halted := l.p.Halted(); halted {
			fmt.Fprintln(out, " pending: halted", why)
			pending++
			continue
		}
		if err := l.p.checkCap(); err != nil {
			fmt.Fprintln(out, " pending:", err)
			pending++
			continue
		}
		if !apply {
			fmt.Fprintln(out, " ready")
			continue
		}
		opts := ReopenOptions{SessionID: c.Session, Socket: socket, Server: server, Launcher: l.r.Launcher, expected: c.Token}
		if found {
			opts.Pane, opts.restore = slot.pane, &slot
		} else if l.r.Place == nil {
			opts.Place = "team"
		}
		res, err := Reopen(opts)
		if err != nil {
			if ce, ok := err.(*Error); ok {
				if ce.Reason == "running" || ce.Reason == "in_tmux" {
					fmt.Fprintln(out, " already open:", err)
					open++
					continue
				}
				if ce.Reason == "scan_failed" || ce.Reason == "launch_config" || ce.Reason == "tmux" {
					pending = len(lost) - resumed - open
					fmt.Fprintln(out, " stopped:", err)
					return err
				}
			}
			fmt.Fprintln(out, " pending:", err)
			pending++
			continue
		}
		resumed++
		fmt.Fprintln(out, " resumed at", TmuxWhere(socket, res.Pane))
	}
	if apply && pending > 0 {
		return fail(ExitWait, "pending", "some sessions need attention; use sunstack reopen --lost")
	}
	return nil
}
