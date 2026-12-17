package core

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// Only display the launcher alias. Its command, account and claim stay local.
type WorkspaceLaunch struct {
	Operation string `json:"operation"`
	Target    string `json:"target"`
	Dir       string `json:"folder"`
	Tool      string `json:"tool"`
	Launcher  string `json:"launcher"`
	Place     string `json:"place"`
	expected  string
}

func (w *Workspace) RestorePlan(ref string) (*WorkspaceLaunch, error) {
	lost, err := lostSessions(w.Socket, w.Server, false)
	if err != nil {
		return nil, err
	}
	var match *lostSession
	for i, l := range lost {
		if ref != l.c.Session && ref != l.c.Label(l.id) && ref != l.id {
			continue
		}
		if match != nil {
			return nil, fail(ExitUsage, "ambiguous", "several lost sessions match, give a session ID")
		}
		match = &lost[i]
	}
	if match == nil {
		return nil, fail(ExitFail, "not_lost", "no lost claim for %s on this server", ref)
	}
	l := match
	if !recoverable(l.c) || l.r.Place == nil || l.r.Place.Window == "" || l.r.Place.Session == "" || l.r.Place.Tool != "" && l.r.Place.Tool != l.c.Tool {
		return nil, fail(ExitFail, "no_location", "no consistent saved window for %s", ref)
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
		for _, x := range lost {
			if !SamePath(x.p.Root, dir) {
				continue
			}
			if resume != "" {
				return nil, fail(ExitUsage, "ambiguous", "several lost sessions here, use --resume with a session ID")
			}
			resume = x.c.Session
		}
		if resume != "" {
			return w.RestorePlan(resume)
		}
	}
	if resume != "" {
		if !IsSessionID(resume) {
			return nil, fail(ExitUsage, "usage", "--resume takes a session ID")
		}
		rows, notes := TreeSessions(w.Socket)
		if len(notes) > 0 {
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
	return l, nil
}

func (l *WorkspaceLaunch) Start(w *Workspace, caller string, starter *SessionLink) (string, error) {
	switch l.Operation {
	case "restore", "reopen":
		r, err := Reopen(ReopenOptions{SessionID: l.Target, Socket: w.Socket, Server: w.Server, Caller: caller, Launcher: l.Launcher, expected: l.expected, workspace: l.Dir})
		if err != nil {
			return "", err
		}
		return r.Pane, nil
	case "spawn-agent":
		p, err := FindProject(l.Dir)
		if err != nil {
			return "", err
		}
		r, err := p.Spawn(SpawnOptions{Arg: l.Target, Tool: l.Tool, Launcher: l.Launcher, Caller: caller, Socket: w.Socket, Server: w.Server, Starter: starter})
		if err != nil {
			return "", err
		}
		if !r.Running {
			return "", fail(ExitFail, "not_running", "check pane %s before retrying", r.Pane)
		}
		return r.Pane, nil
	default:
		r, err := SpawnFree(FreeOptions{Dir: filepath.Clean(l.Dir), Tool: l.Tool, Launcher: l.Launcher, Caller: caller, Socket: w.Socket, Starter: starter})
		if err != nil {
			return "", err
		}
		if !r.Running {
			return "", fail(ExitFail, "not_running", "check pane %s before retrying", r.Pane)
		}
		return r.Pane, nil
	}
}
