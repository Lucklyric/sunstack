package core

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Only display the launcher alias. Its command, account and claim stay local.
type WorkspaceLaunch struct {
	Operation string `json:"operation"`
	Target    string `json:"target"`
	Dir       string `json:"folder"`
	Tool      string `json:"tool"`
	Launcher  string `json:"launcher"`
	Place     string `json:"place"`
	Reason    string `json:"reason,omitempty"`
	expected  string
}

// RestoreAdvice adds read-only recovery choices to a normal CLI refusal.
type RestoreAdvice struct {
	cause       *Error
	NextCommand string
	Matches     []RestoreMatch
}

type RestoreMatch struct {
	SessionID  string `json:"session_id"`
	Project    string `json:"project"`
	LastActive string `json:"last_active"`
}

func (e *RestoreAdvice) Error() string { return e.cause.Error() }
func (e *RestoreAdvice) Unwrap() error { return e.cause }

func ambiguousRestore(lost []lostSession) error {
	advice := &RestoreAdvice{}
	var msg strings.Builder
	msg.WriteString("several lost sessions match. Choose a session ID:")
	for _, l := range lost {
		team, _ := l.p.Team()
		active := l.c.LastContact
		path, _ := findTranscript(l.c.Session)
		if l.c.Tool == "codex" && path == "" {
			if cfg, err := LoadLaunch(); err == nil {
				for _, home := range cfg.codexHomes() {
					if path = codexRolloutIn(home, l.c.Session, time.Now()); path != "" {
						break
					}
				}
			}
		}
		if stamp := modTime(path); stamp > active {
			active = stamp
		}
		if active == "" {
			active = "unknown"
		}
		advice.Matches = append(advice.Matches, RestoreMatch{SessionID: l.c.Session, Project: team.Name, LastActive: active})
		fmt.Fprintf(&msg, "\n  %s  %s  last active %s", l.c.Session, VisibleControls(team.Name), VisibleControls(active))
	}
	advice.cause = fail(ExitUsage, "ambiguous", "%s", msg.String())
	return advice
}

func (w *Workspace) RestorePlan(ref string) (*WorkspaceLaunch, error) {
	lost, err := lostSessions(w.Socket, w.Server, false)
	if err != nil {
		return nil, err
	}
	var matches []lostSession
	for _, l := range lost {
		if ref == l.c.Session || ref == l.c.Label(l.id) || ref == l.id {
			matches = append(matches, l)
		}
	}
	if len(matches) == 0 {
		return nil, fail(ExitFail, "not_lost", "no lost claim for %s on this server", ref)
	}
	if len(matches) > 1 {
		return nil, ambiguousRestore(matches)
	}
	l := matches[0]
	if !recoverable(l.c) || l.r.Place == nil || l.r.Place.Window == "" || l.r.Place.Session == "" || l.r.Place.Tool != "" && l.r.Place.Tool != l.c.Tool {
		why := "the saved window does not match this claim"
		if l.r.Place == nil || l.r.Place.Window == "" || l.r.Place.Session == "" {
			why = "no window was recorded for this session"
		}
		cmd := "sunstack reopen " + l.c.Session
		if l.r.Place != nil {
			cmd += " --place here"
		}
		return nil, &RestoreAdvice{cause: fail(ExitFail, "no_location", "%s. To resume from the current window, run %s", why, cmd), NextCommand: cmd}
	}
	if l.r.Launcher == "" {
		return nil, fail(ExitFail, "unknown_launcher", "no recorded launcher for %s", ref)
	}
	if l.c.Tool == "claude" && !claudeScanned() || l.c.Tool == "codex" && !codexScanned() {
		return nil, fail(ExitFail, "scan_failed", "session scan disabled")
	}
	if err := canOpen(l.p); err != nil {
		return nil, err
	}
	return &WorkspaceLaunch{Operation: "restore", Target: l.c.Session, Dir: l.p.Root, Tool: l.c.Tool, Launcher: l.r.Launcher, Place: l.r.Place.target(), expected: l.c.Token}, nil
}

func canOpen(p *Project) error {
	if _, why, halted := p.Halted(); halted {
		return fail(ExitFail, "halted", "team is halted: %s", why)
	}
	return p.checkCap()
}

func (w *Workspace) OpenPlan(dir, agent, resume, tool, launcher string) (*WorkspaceLaunch, error) {
	p, _ := FindProject(dir)
	if p != nil {
		if err := canOpen(p); err != nil {
			return nil, err
		}
	}
	if resume == "" && agent == "" && tool == "" && launcher == "" {
		lost, err := lostSessions(w.Socket, w.Server, false)
		if err != nil {
			return nil, err
		}
		var matches []lostSession
		for _, x := range lost {
			if SamePath(x.p.Root, dir) {
				matches = append(matches, x)
			}
		}
		if len(matches) > 1 {
			return nil, ambiguousRestore(matches)
		}
		if len(matches) == 1 {
			return w.RestorePlan(matches[0].c.Session)
		}
	}
	if resume != "" {
		if !IsSessionID(resume) {
			return nil, fail(ExitUsage, "usage", "--resume takes a session ID")
		}
		rows, notes, issues := TreeSessions(w.Socket)
		if !ambiguousOnly(notes, issues) {
			return nil, fail(ExitFail, "scan_failed", "%s", strings.Join(notes, ", "))
		}
		for _, s := range rows {
			if s.SessionID != resume || s.Status != "closed" {
				continue
			}
			root := s.TeamRoot
			if root == "" {
				root = s.Cwd
			}
			if !SamePath(root, dir) {
				continue
			}
			if s.Reach == "lost" {
				return w.RestorePlan(resume)
			}
			launch, err := ResolveLauncher(s.Tool, LaunchAsks{Ask: s.Launcher, Project: ProjectLauncher(dir)})
			if err != nil {
				return nil, err
			}
			return &WorkspaceLaunch{Operation: "reopen", Target: resume, Dir: dir, Tool: s.Tool, Launcher: launch.Name, Place: "remembered window or normal placement"}, nil
		}
		return nil, fail(ExitFail, "not_closed", "session is not closed in that folder")
	}
	asks := LaunchAsks{Ask: launcher, Project: ProjectLauncher(dir)}
	l := &WorkspaceLaunch{Dir: dir, Operation: "spawn", Target: "free", Place: "current or matching window, then new window"}
	if agent != "" {
		if p == nil || !p.HasAgent(agent) {
			return nil, fail(ExitUsage, "no_agent", "give an exact agent ID in this team")
		}
		if err := p.checkIdentityFiles(agent); err != nil {
			return nil, err
		}
		if tool == "" {
			tool, _ = frontmatterValue(p.RolePath(agent), "tool")
		}
		asks.Agent, _ = frontmatterValue(p.RolePath(agent), "launcher")
		asks.Allowed, asks.Who = AgentLaunchers(p, agent), agent
		l.Operation, l.Target = "spawn-agent", agent
	} else if !onDefaultServer(w.Socket) {
		return nil, fail(ExitFail, "wrong_server", "free launches require the default server")
	}
	if tool == "" {
		preferred := launcher
		if preferred == "" {
			preferred = asks.Agent
		}
		if preferred == "" {
			preferred = asks.Project
		}
		cfg, err := LoadLaunch()
		if err != nil {
			return nil, err
		}
		tool = cfg.Launchers[preferred].Tool
		if tool == "" && (preferred == "codex" || preferred == "claude") {
			tool = preferred
		}
	}
	if tool == "" {
		tool = "claude"
	}
	if tool != "claude" && tool != "codex" {
		return nil, fail(ExitUsage, "unknown_tool", "no spawn adapter for %s", tool)
	}
	choice, err := ResolveLauncher(tool, asks)
	if err != nil {
		return nil, err
	}
	if _, err := exec.LookPath(choice.Launcher.Program()); err != nil {
		return nil, fail(ExitFail, "no_cli", "launcher %s is unavailable", choice.Name)
	}
	l.Tool, l.Launcher = tool, choice.Name
	target := placement(w.Socket, w.Server, selfPane(), "here")
	if target.reason != "" {
		l.Reason = target.reason
		l.Place = "caller unknown, use the project home"
		if target.session != "" {
			l.Place = "caller pane unknown, open a new window in session " + target.session
		}
		return l, nil
	}
	return l, w.checkSplit(dir, p, target.Pane)
}

// A new launch can split the caller's window or a matching project window.
// Check the same destination openNear would choose, including on revalidation.
func (w *Workspace) checkSplit(dir string, project *Project, caller string) error {
	var current WorkspacePane
	hasIssue := false
	for _, p := range w.Panes {
		if p.Pane == caller {
			current = p
		}
		hasIssue = hasIssue || p.scanIssue != ""
	}
	if !hasIssue || current.Pane == "" {
		return nil
	}
	panes, err := sessionPanes(w.Socket, "="+current.Session)
	if err != nil {
		return err
	}
	var slug string
	if project != nil {
		slug = project.Slug()
	} else {
		group := gitRemote(dir)
		if group == "" {
			group = dir
		}
		slug = Slug(freeName(dir, group))
	}
	if dest := chooseSplit(panes, caller, current.Window, placementRoot(dir), slug); dest != nil {
		return w.CheckWindow(dest.window)
	}
	return nil
}

func (l *WorkspaceLaunch) Start(w *Workspace, caller string, starter *SessionLink) (LaunchLocation, error) {
	switch l.Operation {
	case "restore", "reopen":
		r, err := Reopen(ReopenOptions{SessionID: l.Target, Socket: w.Socket, Server: w.Server, Caller: caller, Launcher: l.Launcher, expected: l.expected, workspace: l.Dir})
		if err != nil {
			return LaunchLocation{}, err
		}
		return r.LaunchLocation, nil
	case "spawn-agent":
		p, err := FindProject(l.Dir)
		if err != nil {
			return LaunchLocation{}, err
		}
		r, err := p.Spawn(SpawnOptions{Arg: l.Target, Tool: l.Tool, Launcher: l.Launcher, Caller: caller, Socket: w.Socket, Server: w.Server, Starter: starter})
		if err != nil {
			return LaunchLocation{}, err
		}
		if !r.Running {
			return LaunchLocation{}, fail(ExitFail, "not_running", "check pane %s before retrying", r.Pane)
		}
		return r.LaunchLocation, nil
	default:
		r, err := SpawnFree(FreeOptions{Dir: filepath.Clean(l.Dir), Tool: l.Tool, Launcher: l.Launcher, Caller: caller, Socket: w.Socket, Server: w.Server, Starter: starter})
		if err != nil {
			return LaunchLocation{}, err
		}
		if !r.Running {
			return LaunchLocation{}, fail(ExitFail, "not_running", "check pane %s before retrying", r.Pane)
		}
		return r.LaunchLocation, nil
	}
}
