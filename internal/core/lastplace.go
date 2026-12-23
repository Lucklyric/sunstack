package core

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// lastPlace describes one observed local tmux location. IDs are valid only
// for the lifetime of this server. Names and indices are hints after restart.
type lastPlace struct {
	Socket, Server, Started   string
	Session, Window, WindowID string
	Index, Slot               int
	Dir, Tool, Seen           string
	Missing                   bool `json:",omitempty"`
}

const PlaceFormat = "#{pid}\t#{pane_id}\t#{session_name}\t#{window_name}\t#{window_id}\t#{window_index}\t#{pane_index}\t#{pane_current_path}"

func panePlace(socket, pane, tool string) *lastPlace {
	if socket == "" || pane == "" {
		return nil
	}
	b, err := quickTmux(socket, "display-message", "-p", "-t", pane, PlaceFormat)
	if err != nil {
		return nil
	}
	return ParsePlace(socket, pane, tool, string(b))
}

func ParsePlace(socket, pane, tool, raw string) *lastPlace {
	f := strings.Split(strings.TrimSuffix(raw, "\n"), "\t")
	if socket == "" || len(f) != 8 || f[1] != pane || f[7] == "" {
		return nil
	}
	if f[2] == HiddenSession {
		return nil // the place it had before stays its last one
	}
	return &lastPlace{Socket: realPath(socket), Server: f[0], Started: ProcStart(atoiOr(f[0], 0)), Session: f[2], Window: f[3], WindowID: f[4], Index: atoiOr(f[5], -1), Slot: atoiOr(f[6], -1), Dir: realPath(f[7]), Tool: tool, Seen: now()}
}

func (p *lastPlace) sameServer(socket, pid string) bool {
	return sameSocket(p.Socket, socket) && pid == p.Server && (p.Started == "" || ProcStart(atoiOr(pid, 0)) == p.Started)
}

func (p *lastPlace) target() string {
	return fmt.Sprintf("%s:%d.%d (%s)", p.Session, p.Index, p.Slot, p.Window)
}

// A resume hook is evidence only for the foreground process that invoked it.
// A later CLI in the same pane cannot inherit this mark.
func ResumeHook(socket, pane, sid string) {
	if !IsSessionID(sid) || socket == "" || pane == "" {
		return
	}
	for _, tool := range cliInFront() {
		if pid, _, ok := paneToolProc(socket, pane, tool); ok && LauncherMark(sid+" "+strconv.Itoa(pid)) == sid {
			quickTmux(socket, "set-option", "-p", "-t", pane, "@sunstack_resume", sid+" "+strconv.Itoa(pid))
			return
		}
	}
}

// The session cannot start behind a trust screen that blocks it, so with
// the user's yes that screen is answered here, once, before the wait goes on: prompt gets the line for the user.
func confirmedReopen(o ReopenOptions, tool, pane string, deadline time.Time, prompt *string) (int, error) {
	choice := LoadPrompts()
	answer := slices.ContainsFunc(cliOf(tool).trust, func(ts trustScreen) bool { return ts.blocksResume && ts.choice(choice) == "on" })
	for ; time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		pid, started, ok := paneToolProc(o.Socket, pane, tool)
		if !ok {
			continue
		}
		if answer {
			for _, ts := range trustScreens {
				if _, shows := parseMenu(paneScreen(o.Socket, pane), ts); shows && ts.blocksResume {
					*prompt, answer = AnswerTrust(o.Socket, pane, tool, false, true), false
					deadline = time.Now().Add(8 * time.Second)
				}
			}
		}
		b, _ := quickTmux(o.Socket, "show-options", "-p", "-qv", "-t", pane, "@sunstack_resume")
		if id, s, ok := strings.Cut(strings.TrimSpace(string(b)), " "); ok && s == strconv.Itoa(pid) {
			if id != o.SessionID {
				break
			}
			return pid, nil
		}
		ss, notes, issues := scanWithIssues(nil, nil)
		if ambiguousOnly(notes, issues) && DuplicateSessions(ss)[o.SessionID] == nil {
			for _, s := range ss {
				if s.Tool == tool && s.PID == pid && s.SessionID == o.SessionID && s.Pane == pane && sameSocket(o.Socket, s.socket) {
					return pid, nil
				}
			}
		}
		if f := cliOf(tool).launched; f != nil && f(o, pane, pid, started, ss) {
			// The mark ResumeHook sets where hooks run in the CLI itself, so
			// that later scans agree.
			if _, err := quickTmux(o.Socket, "set-option", "-p", "-t", pane, "@sunstack_resume", o.SessionID+" "+strconv.Itoa(pid)); err == nil {
				return pid, nil
			}
		}
	}
	return 0, fail(ExitFail, "unconfirmed", "resume sent to pane %s but session %s was not confirmed; check the pane before retrying", pane, o.SessionID)
}

type resumeClaim struct {
	team *Project
	id   string
	live *Live
}

// Only the original claim can move. A failure after start must be reported
// separately: retrying a launch could duplicate an already running session.
func transferClaim(o ReopenOptions, res *ReopenResult, pid int) error {
	if res.claim == nil {
		return nil
	}
	p, id, c := res.claim.team, res.claim.id, res.claim.live
	unlock, err := p.lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := p.requireToken(id, c.Token)
	if err != nil {
		return err
	}
	if cur.Session != o.SessionID || cur.TmuxPane != c.TmuxPane || cur.TmuxServer != c.TmuxServer || cur.TmuxSocket != c.TmuxSocket {
		return fail(ExitClaim, "changed", "claim changed during reopen")
	}
	if got, _, ok := paneToolProc(o.Socket, res.Pane, res.Tool); !ok || got != pid {
		return fail(ExitClaim, "changed", "resumed process changed")
	}
	cur.TmuxPane, cur.TmuxSocket, cur.TmuxServer, cur.CLIPID = res.Pane, o.Socket, o.Server, pid
	cur.Launcher = res.Launch.Name
	if err := p.writeLive(id, cur); err != nil {
		return err
	}
	quickTmux(o.Socket, "select-pane", "-t", res.Pane, "-T", cur.Title(p, id))
	p.LogEvent("reopen", cur.Label(id), "pane="+res.Pane)
	return nil
}

// An earlier attempt may have launched the CLI but failed to move its
// claim. A pane mark identifies the attempt, never the resumed process.
func reconcileReopen(o ReopenOptions, res *ReopenResult, sessions []*HostSession) (bool, error) {
	if o.Place == "team" || o.Socket == "" {
		o.Socket, _ = DefaultSocket()
		o.Server = ""
	}
	if _, err := os.Stat(o.Socket); os.IsNotExist(err) {
		return false, nil
	}
	out, err := quickTmux(o.Socket, "list-panes", "-a", "-F", "#{pane_id} #{@sunstack_reopening}")
	if err != nil {
		return false, fail(ExitFail, "tmux", "cannot check a pending resume: %v", err)
	}
	for _, row := range paneRows(out) {
		f := strings.Fields(row)
		if len(f) != 3 || f[1] != o.SessionID {
			continue
		}
		if res.Pane != "" || f[2] != res.Launch.Name || o.Pane != "" && f[0] != o.Pane {
			return true, fail(ExitClaim, "changed", "a different resume is pending for %s; inspect pane %s", o.SessionID, f[0])
		}
		res.Pane = f[0]
	}
	if res.Pane == "" {
		return false, nil
	}
	for _, s := range sessions {
		if s.SessionID == o.SessionID && (s.Pane != res.Pane || !sameSocket(s.socket, o.Socket)) {
			return true, fail(ExitClaim, "ambiguous", "the session is also open elsewhere; check pane %s", res.Pane)
		}
	}
	_, err = finishVerified(o, res, time.Now().Add(8*time.Second))
	return true, err
}

func finishVerified(o ReopenOptions, res *ReopenResult, deadline time.Time) (*ReopenResult, error) {
	var prompt string
	pid, err := confirmedReopen(o, res.Tool, res.Pane, deadline, &prompt)
	if err != nil {
		return nil, err
	}
	markLauncher(o.Socket, res.Pane, res.Launch.Name, pid)
	if server, ok := serverPID(o.Socket); !ok || o.Server != "" && server != o.Server {
		return nil, fail(ExitFail, "tmux", "server changed during resume")
	} else {
		o.Server = server
	}
	if err := transferClaim(o, res, pid); err != nil {
		return nil, fail(ExitFail, "claim_transfer", "session %s is running in %s, but could not move its claim: %v", o.SessionID, res.Pane, err)
	}
	if res.claim != nil {
		quickTmux(o.Socket, "set-option", "-p", "-u", "-t", res.Pane, "@sunstack_reopening")
	}
	RecordRan(o.SessionID, Ran{Pane: res.Pane, Launcher: res.Launch.Name, Place: panePlace(o.Socket, res.Pane, res.Tool)})
	_, notTeam := FindProject(res.Cwd)
	if res.Prompt = prompt; prompt == "" {
		res.Prompt = StartPrompt(o.Socket, res.Pane, res.Tool, notTeam == nil, true)
	}
	res.LaunchLocation = launchLocation(o.Socket, res.Pane, res.Reason)
	return res, nil
}

// Create a fresh pane instead of typing into an arbitrary shell that
// happens to occupy a previous slot.
func previousPane(socket, server string, prev *lastPlace, cwd string) (string, error) {
	if !sameSocket(prev.Socket, socket) || !SamePath(prev.Dir, cwd) || prev.Session == "" || prev.Window == "" || strings.ContainsAny(prev.Session+prev.Window, "\r\n\t") {
		return "", nil
	}
	out, err := quickTmux(socket, "list-sessions", "-F", "#{session_id}\t#{session_name}\t#{@sunstack_home}")
	if err != nil {
		return "", fail(ExitFail, "tmux", "cannot list sessions: %v", err)
	}
	session := ""
	for _, row := range paneRows(out) {
		f := strings.Split(row, "\t")
		if len(f) != 3 || f[1] != prev.Session {
			continue
		}
		if f[2] != "" {
			team, e := FindProject(cwd)
			if e != nil || team.HomeScope() != f[2] {
				return "", fail(ExitFail, "home_taken", "the previous tmux home belongs to another project")
			}
		}
		session = f[0]
	}
	common := []string{"-d", "-P", "-F", "#{pane_id}", "-c", cwd, "-e", "PATH=" + os.Getenv("PATH")}
	create := func(args ...string) (string, error) {
		b, err := quickTmux(socket, append(args, common...)...)
		pane := strings.TrimSpace(string(b))
		if err != nil || !strings.HasPrefix(pane, "%") {
			return "", fail(ExitFail, "tmux", "cannot recreate %s: %v", prev.target(), err)
		}
		return pane, nil
	}
	if session == "" {
		// A detached session otherwise defaults to 80x24, too small to
		// restore even two agents side by side.
		size, _ := quickTmux(socket, "display-message", "-p", "#{window_width} #{window_height}")
		args := []string{"new-session", "-s", prev.Session, "-n", prev.Window}
		if wh := strings.Fields(string(size)); len(wh) == 2 && atoiOr(wh[0], 0) > 0 && atoiOr(wh[1], 0) > 0 {
			args = append(args, "-x", wh[0], "-y", wh[1])
		}
		pane, err := create(args...)
		if err != nil {
			return "", err
		}
		if team, e := FindProject(cwd); e == nil {
			if name, owner := team.homeOf(); name == prev.Session {
				quickTmux(socket, "set-option", "-t", pane, "@sunstack_home", owner)
			}
		}
		if prev.Index >= 0 {
			quickTmux(socket, "move-window", "-s", pane, "-t", "="+prev.Session+":"+strconv.Itoa(prev.Index))
		}
		return pane, nil
	}
	panes, err := sessionPanes(socket, session)
	if err != nil {
		return "", err
	}
	same := prev.sameServer(socket, server)
	root := placementRoot(cwd)
	matches := map[string]bool{}
	index, slot := "", ""
	taken := false
	for _, p := range panes {
		if p.index == prev.Index {
			taken = true
		}
		if (same && p.window == prev.WindowID) || (!same && p.name == prev.Window && p.root == root) {
			matches[p.window] = true
			if p.index == prev.Index {
				index = p.window
			}
		}
	}
	if len(matches) == 1 {
		for id := range matches {
			index = id
		}
	}
	if index != "" {
		for _, p := range panes {
			if p.window == index && p.direction() != "" && (slot == "" || p.number == prev.Slot) {
				slot = p.id
			}
		}
		if slot != "" {
			for _, p := range panes {
				if p.id == slot {
					return create("split-window", p.direction(), "-t", slot)
				}
			}
		}
		if p := chooseSplit(panes, "", index, root, prev.Window); p != nil {
			pane, _, err := openNear(socket, p.id, "here", cwd, prev.Window)
			return pane, err
		}
	}
	target := session + ":"
	if !taken && prev.Index >= 0 {
		target += strconv.Itoa(prev.Index)
	}
	return create("new-window", "-t", target, "-n", prev.Window)
}

func RecordPromptPlace(sid, label, pane, socket, tool, launcher string) {
	RecordRan(sid, Ran{Name: label, Pane: pane, Launcher: launcher, Place: panePlace(socket, pane, tool)})
}
