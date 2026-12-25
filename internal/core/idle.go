package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// IdleAfter is how long a session may sit at its prompt, with nothing
// unfinished, before sunstack next offers to close it.
const IdleAfter = 24 * time.Hour

// ReleasedAfter is how long a session that released its agent must sit at
// its prompt before clean offers to close its pane.
const ReleasedAfter = 10 * time.Minute

// Idle session kinds: sunstack clean closes each kind its own way.
const (
	IdleAgent  = "agent"  // an agent session at its prompt over IdleAfter
	IdleFree   = "free"   // a free session (§20.2) at its prompt over IdleAfter
	IdleExited = "exited" // a pane sunstack opened whose Claude or Codex has exited
	// IdleReleased: a pane sunstack spawned for an agent whose session
	// released it (after a shutdown or a finished task) and sits at its prompt.
	IdleReleased = "released"
	IdleStale    = "stale" // a claim whose tmux pane is confirmed closed
)

// IdleSession is a session or pane that can be closed: sunstack clean's list.
type IdleSession struct {
	Kind  string
	Label string        // <id>_<task> or the free label, what kill takes; empty for an exited pane with no claim
	Name  string        // what the user reads
	Pane  string        // tmux pane
	For   time.Duration // since its last activity; 0 for an exited pane
	free  bool          // a free session's pane
	agent string        // an exited pane with no claim: the agent its mark names
	// session: a released pane, the session ID that released the agent
	session string
	// Running: a command of it still runs in the background, which a close
	// would end. clean leaves it and says so.
	Running bool
}

// Key identifies an entry across two runs of clean: what kind it is and
// where, never its name or age, which change between the runs.
func (s IdleSession) Key() string {
	return s.Kind + "|" + s.Pane + "|" + s.Label + "|" + s.agent + "|" + s.session
}

// paneRows splits a tmux list-panes output into rows, keeping empty
// trailing fields (TrimSpace would drop the last row's trailing tabs).
func paneRows(out []byte) []string {
	s := strings.TrimRight(string(out), "\r\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// IdleSessions lists what sunstack clean closes for the team: its agent
// sessions and free sessions that run in a tmux pane, are at their prompt,
// have done nothing for IdleAfter and hold no taken message or staged save,
// then the panes sunstack opened for it whose CLI has exited. The calling
// session's own pane is never listed. sessions is ScanSessions'.
func (p *Project) IdleSessions(sessions []*HostSession, now time.Time) []IdleSession {
	out := p.idleAgents(sessions, now)
	out = append(out, p.idleFree(sessions, now)...)
	out = append(out, p.exitedPanes()...)
	out = append(out, p.releasedPanes(sessions, now)...)
	return append(out, p.staleClaims()...)
}

// releasedPanes lists the panes sunstack spawned for the team's agents that
// hold no claim, whose CLI still runs and has sat at its prompt for
// ReleasedAfter with no taken message in its session inbox: the session
// released its agent, so its work is saved and done.
func (p *Project) releasedPanes(sessions []*HostSession, now time.Time) []IdleSession {
	claimed := map[string]bool{}
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			claimed[c.TmuxPane] = true
		}
	}
	sock, _ := DefaultSocket()
	cmd := exec.Command("tmux", TmuxArgs(sock, "list-panes", "-a", "-F", "#{pane_id}\t#{@sunstack}\t#{@sunstack_released}\t#{pane_title}")...)
	cmd.Env = withoutTMUX(os.Environ())
	list, _ := cmd.Output()
	dup := DuplicateSessions(sessions)
	var out []IdleSession
	for _, l := range paneRows(list) {
		f := strings.SplitN(l, "\t", 4)
		// The released mark names the session that released the agent
		// (Release sets it): a CLI started there later is not that session.
		if len(f) != 4 || !strings.HasPrefix(f[1], p.Root+"|") || f[2] == "" || claimed[f[0]] || selfPane() == f[0] || paneExited(sock, f[0]) {
			continue
		}
		pane, id, released := f[0], strings.TrimPrefix(f[1], p.Root+"|"), f[2]
		// Claude Code starts its title with a status mark (✳, or a spinner
		// while busy): the name starts at the first letter or digit.
		title := strings.TrimLeftFunc(f[3], func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		for _, s := range sessions {
			if s.Pane != pane || s.SessionID != released || !onDefaultServer(s.socket) || s.Status != "idle" || dup[s.SessionID] != nil {
				continue
			}
			if len(listNames(hostTakenDir(s.SessionID), ".md")) > 0 {
				continue
			}
			if d, ok := quietFor(now, ReleasedAfter, s.Activity.LastActive); ok {
				name := id + " (released, " + s.Tool + " at its prompt)"
				if title != "" {
					name = title + " (released " + id + ", " + s.Tool + " at its prompt)"
				}
				out = append(out, IdleSession{Kind: IdleReleased, Name: name, Pane: pane, For: d, agent: id, session: released, Running: s.BackgroundCommand})
			}
		}
	}
	return out
}

// staleClaims lists the team's claims whose tmux pane is confirmed closed:
// no session can use them, and clean drops them as release --stale does.
func (p *Project) staleClaims() []IdleSession {
	var out []IdleSession
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if c.TmuxPane != "" && paneGone(c) && !recoverable(c) {
				out = append(out, IdleSession{Kind: IdleStale, Label: c.Label(id), Name: c.Label(id) + " (pane " + c.TmuxPane + " closed)", Pane: c.TmuxPane})
			}
		}
	}
	return out
}

func (p *Project) idleAgents(sessions []*HostSession, now time.Time) []IdleSession {
	host := ThisHost().Name
	byLabel := map[string]*HostSession{}
	for _, list := range classify(sessions, []*Project{p})[p.Root] {
		for _, s := range list {
			byLabel[s.Label] = s
		}
	}
	dup := DuplicateSessions(sessions)
	var out []IdleSession
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			name := c.Label(id)
			s := byLabel[name+"@"+host]
			if s == nil || s.Status != "idle" || c.TmuxPane == "" || !sameServer(c) || selfPane() == c.TmuxPane || dup[s.SessionID] != nil {
				continue
			}
			if len(listNames(p.local("inbox", id, ".taken", c.Token), ".md")) > 0 {
				continue
			}
			if staged, _ := os.ReadDir(p.sessionTmp(id, c.Token)); len(staged) > 0 {
				continue
			}
			if d, ok := idleFor(now, c.Claimed, c.LastContact, c.DoingAt, s.Activity.LastActive); ok {
				out = append(out, IdleSession{Kind: IdleAgent, Label: name, Name: name, Pane: c.TmuxPane, For: d, session: c.Session, Running: s.BackgroundCommand})
			}
		}
	}
	return out
}

// idleFree lists the team's free sessions at their prompt over IdleAfter,
// with no taken message in their host inbox.
func (p *Project) idleFree(sessions []*HostSession, now time.Time) []IdleSession {
	// A free session that took an agent is closed, if at all, as that
	// agent's session (idleAgents), whose checks cover its unfinished work.
	claimed := map[string]bool{}
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if c.TmuxPane != "" && onDefaultServer(c.TmuxSocket) && sameServer(c) {
				claimed[c.TmuxPane] = true
			}
		}
	}
	return idleFreeIn(p.HomeScope(), claimed, sessions, now)
}

// idleFreeIn lists the idle free sessions whose panes carry scope, leaving
// out the panes in claimed.
func idleFreeIn(scope string, claimed map[string]bool, sessions []*HostSession, now time.Time) []IdleSession {
	ps, _ := freePanes()
	dup := DuplicateSessions(sessions)
	var out []IdleSession
	for _, fp := range ps {
		if fp.scope != scope || selfPane() == fp.pane || claimed[fp.pane] {
			continue
		}
		for _, s := range sessions {
			if s.Pane != fp.pane || !onDefaultServer(s.socket) || s.Status != "idle" || s.SessionID == "" || dup[s.SessionID] != nil {
				continue
			}
			if len(listNames(hostTakenDir(s.SessionID), ".md")) > 0 {
				continue
			}
			if d, ok := idleFor(now, s.Activity.LastActive); ok {
				out = append(out, IdleSession{Kind: IdleFree, Label: fp.label, Name: fp.label + " (free)", Pane: fp.pane, For: d, free: true, session: s.SessionID, Running: s.BackgroundCommand})
			}
		}
	}
	return out
}

// GroupScope is the scope a free session started in dir outside any team
// carries: the folder's git remote, else the folder itself (§20.1).
func GroupScope(dir string) string {
	g := gitRemote(dir)
	if g == "" {
		g = realPath(dir)
	}
	return "group:" + g
}

// FreeIdleSessions is what sunstack clean closes in a folder outside any
// team: the free sessions of its group (scope, from GroupScope) idle at
// their prompt over IdleAfter, and the group's free panes whose CLI exited.
// The calling session's own pane is never listed.
func FreeIdleSessions(scope string, sessions []*HostSession, now time.Time) []IdleSession {
	out := idleFreeIn(scope, nil, sessions, now)
	ps, sock := freePanes()
	for _, fp := range ps {
		if fp.scope == scope && selfPane() != fp.pane && paneExited(sock, fp.pane) {
			out = append(out, IdleSession{Kind: IdleExited, Label: fp.label, Name: fp.label + " (free, " + fp.tool + " exited)", Pane: fp.pane, free: true})
		}
	}
	return out
}

// CloseFreeIdle closes one entry of FreeIdleSessions' list.
func CloseFreeIdle(s IdleSession) (string, error) {
	if !s.free {
		return "", fail(ExitFail, "changed", "%s is not a free session; left alone", s.Name)
	}
	return closeFree(s)
}

// closeFree closes a free session's pane, if it still runs that session.
func closeFree(s IdleSession) (string, error) {
	sock, _ := DefaultSocket()
	if label, _, ok := FreeByPane(s.Pane); !ok || label != s.Label {
		return "", fail(ExitFail, "not_found", "pane %s no longer runs the free session %s; left alone", s.Pane, s.Label)
	}
	return KillFree(s.Pane, sock, s.Label)
}

// exitedPanes lists the panes sunstack opened for the team (an agent's spawn
// or a free session) whose Claude or Codex has exited: the pane is dead, or
// back at its shell with nothing else running. Panes the user opened, and
// panes running anything but a shell, are never listed.
func (p *Project) exitedPanes() []IdleSession {
	var out []IdleSession
	seen := map[string]bool{}
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if !c.Spawned || c.TmuxPane == "" || c.TmuxSocket == "" || !sameServer(c) || selfPane() == c.TmuxPane {
				continue
			}
			mark, _ := exec.Command("tmux", TmuxArgs(c.TmuxSocket, "show-options", "-p", "-v", "-t", c.TmuxPane, "@sunstack")...).Output()
			if strings.TrimSpace(string(mark)) != p.Root+"|"+id || !paneExited(c.TmuxSocket, c.TmuxPane) {
				continue
			}
			if onDefaultServer(c.TmuxSocket) {
				seen[c.TmuxPane] = true
			}
			name := c.Label(id)
			out = append(out, IdleSession{Kind: IdleExited, Label: name, Name: name + " (" + c.Tool + " exited)", Pane: c.TmuxPane})
		}
	}
	// Agent panes left with no claim (released, or dropped as stale), and
	// free sessions, on the default tmux server.
	sock, _ := DefaultSocket()
	cmd := exec.Command("tmux", TmuxArgs(sock, "list-panes", "-a", "-F", "#{pane_id}\t#{@sunstack}\t#{@sunstack_launch}\t#{@sunstack_scope}\t#{@sunstack_label}\t#{@sunstack_tool}")...)
	cmd.Env = withoutTMUX(os.Environ())
	list, _ := cmd.Output()
	scope := p.HomeScope()
	for _, l := range paneRows(list) {
		f := strings.Split(l, "\t")
		if len(f) != 6 || seen[f[0]] || selfPane() == f[0] {
			continue
		}
		pane, mark, launch, fscope, label, tool := f[0], f[1], f[2], f[3], f[4], f[5]
		switch {
		case strings.HasPrefix(mark, p.Root+"|"):
			if id := strings.TrimPrefix(mark, p.Root+"|"); paneExited(sock, pane) {
				out = append(out, IdleSession{Kind: IdleExited, Name: id + " (pane with no claim, CLI exited)", Pane: pane, agent: id})
			}
		case launch != "" && fscope == scope:
			if paneExited(sock, pane) {
				out = append(out, IdleSession{Kind: IdleExited, Label: label, Name: label + " (free, " + tool + " exited)", Pane: pane, free: true})
			}
		}
	}
	return out
}

// paneExited reports whether a pane is dead or runs only its shell.
func paneExited(socket, pane string) bool {
	cmd := exec.Command("tmux", TmuxArgs(socket, "display-message", "-p", "-t", pane, "#{pane_dead}\t#{pane_current_command}\t#{pane_pid}")...)
	cmd.Env = withoutTMUX(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	f := strings.Split(strings.TrimRight(string(out), "\r\n"), "\t")
	if len(f) != 3 {
		return false
	}
	if f[0] == "1" {
		return true
	}
	if !isShell(f[1]) {
		return false
	}
	// A shell with a background job still runs something.
	return onlyShells(f[2])
}

// isShell reports whether a command name is a login or interactive shell.
func isShell(name string) bool {
	switch strings.TrimPrefix(filepath.Base(name), "-") {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh", "csh", "nu", "pwsh", "powershell":
		return true
	}
	return false
}

// onlyShells reports whether pid is a live shell and every live process
// under it is a shell in the terminal's foreground: tmux may start a pane as
// "sh -c <shell>", so pane_pid can be a wrapper with the real shell below
// it, while a background subshell is not in the foreground. False when it
// cannot tell, so a pane is never closed on a failed check.
func onlyShells(pid string) bool {
	if pid == "" {
		return false
	}
	cmd, done := quick("ps", "-A", "-o", "pid=,ppid=,stat=,comm=")
	defer done()
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	type proc struct{ pid, stat, comm string }
	kids := map[string][]proc{}
	var root *proc
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		p := proc{f[0], f[2], strings.Join(f[3:], " ")}
		kids[f[1]] = append(kids[f[1]], p)
		if p.pid == pid {
			root = &p
		}
	}
	// The pane's own process must still be there and still a shell: it may
	// have exec'd a CLI since tmux was asked.
	if root == nil || strings.HasPrefix(root.stat, "Z") || !isShell(root.comm) {
		return false
	}
	seen := map[string]bool{pid: true}
	for todo := []string{pid}; len(todo) > 0; {
		p := todo[0]
		todo = todo[1:]
		for _, k := range kids[p] {
			if seen[k.pid] || strings.HasPrefix(k.stat, "Z") {
				continue
			}
			if !isShell(k.comm) || !strings.Contains(k.stat, "+") {
				return false
			}
			seen[k.pid] = true
			todo = append(todo, k.pid)
		}
	}
	return true
}

// idleFor is how long ago the latest of the times was, if over IdleAfter.
func idleFor(now time.Time, times ...string) (time.Duration, bool) {
	return quietFor(now, IdleAfter, times...)
}

// quietFor is how long ago the latest of the times was, if over min.
func quietFor(now time.Time, min time.Duration, times ...string) (time.Duration, bool) {
	last := ""
	for _, at := range times {
		if at > last {
			last = at
		}
	}
	t, err := time.Parse("2006-01-02T15:04:05Z", last)
	if err != nil || now.Sub(t) < min {
		return 0, false
	}
	return now.Sub(t), true
}

// CloseIdle closes one entry of IdleSessions' list.
func (p *Project) CloseIdle(s IdleSession) (string, error) {
	sock, _ := DefaultSocket()
	switch {
	case s.Kind == IdleStale:
		dropped, err := p.ReleaseStale(s.Label)
		if err != nil {
			return "", err
		}
		if len(dropped) == 0 {
			return "", fail(ExitFail, "not_found", "%s no longer has a closed pane; left alone", s.Label)
		}
		return "released " + s.Label + " (its pane is closed)", nil
	case s.free:
		return closeFree(s)
	case s.Label != "":
		return p.KillExpected(s.Label, s.session)
	}
	// An agent pane with no claim, exited or released: re-check, then close it.
	mark, _ := exec.Command("tmux", TmuxArgs(sock, "show-options", "-p", "-v", "-t", s.Pane, "@sunstack")...).Output()
	if strings.TrimSpace(string(mark)) != p.Root+"|"+s.agent || paneExited(sock, s.Pane) != (s.Kind == IdleExited) {
		return "", fail(ExitFail, "changed", "pane %s is no longer a %s %s pane; left alone", s.Pane, s.Kind, s.agent)
	}
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if c.TmuxPane == s.Pane {
				return "", fail(ExitFail, "changed", "pane %s holds a claim on %s again; left alone", s.Pane, id)
			}
		}
	}
	if err := exec.Command("tmux", TmuxArgs(sock, "kill-pane", "-t", s.Pane)...).Run(); err != nil {
		return "", fail(ExitFail, "tmux", "could not close pane %s: %v", s.Pane, err)
	}
	p.LogEvent("kill", s.agent, "pane="+s.Pane+" "+s.Kind)
	return "closed " + s.Name + " (pane " + s.Pane + ")", nil
}

// LeaveRunning splits a list into what clean closes and what it leaves
// because a command still runs in the background.
func LeaveRunning(all []IdleSession) (idle, running []IdleSession) {
	for _, s := range all {
		if s.Running {
			running = append(running, s)
		} else {
			idle = append(idle, s)
		}
	}
	return idle, running
}

// IdleIssue is next's one line for the idle sessions and exited panes, if any.
func IdleIssue(all []IdleSession) (Issue, bool) {
	idle, _ := LeaveRunning(all)
	if len(idle) == 0 {
		return Issue{}, false
	}
	var parts []string
	for _, k := range []struct{ kind, what string }{
		{IdleAgent, "agent session(s) idle over 24h"},
		{IdleFree, "free session(s) idle over 24h"},
		{IdleExited, "pane(s) whose CLI exited"},
		{IdleReleased, "session(s) that released their agent"},
		{IdleStale, "claim(s) whose pane is closed"},
	} {
		var names []string
		for _, s := range idle {
			if s.Kind != k.kind {
				continue
			}
			if s.For >= IdleAfter {
				names = append(names, fmt.Sprintf("%s (%dd)", s.Name, int(s.For.Hours())/24))
			} else {
				names = append(names, s.Name)
			}
		}
		if len(names) > 0 {
			parts = append(parts, fmt.Sprintf("%d %s: %s", len(names), k.what, strings.Join(names, ", ")))
		}
	}
	return Issue{"user", "user", strings.Join(parts, "; "),
		"sunstack clean closes them after one confirmation (clean skill)"}, true
}
