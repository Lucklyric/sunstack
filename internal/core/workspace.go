package core

import (
	"fmt"
	"strings"
)

// WorkspacePane identifies both the tmux location and the CLI occupying it.
// Even on one host, pane numbers are only meaningful on one server.
type WorkspacePane struct {
	Pane       string `json:"pane"`
	Window     string `json:"window_id"`
	WindowName string `json:"window_name"`
	Where      string `json:"where"`
	Session    string `json:"tmux_session"`
	Auto       bool   `json:"automatic_rename"`
	ID         string `json:"session_id"`
	PID        int    `json:"pid"`
	Tool       string `json:"tool"`
	Project    string `json:"project_root"`
	Team       string `json:"team_root,omitempty"`
	Name       string `json:"name,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	scanIssue  string
}

type Workspace struct {
	Socket string          `json:"socket"`
	Server string          `json:"server_pid"`
	Panes  []WorkspacePane `json:"panes"`
}

// InspectWorkspace keeps unrecognized panes as blockers. A saved location,
// label, or tmux mark alone never proves a live session.
func InspectWorkspace(socket string) (*Workspace, error) {
	pid, ok := serverPID(socket)
	if !ok {
		return nil, fail(ExitFail, "no_tmux", "cannot identify the tmux server")
	}
	blocked := map[string]string{}
	ss, notes := scanWithFailures(claudeConfigDirs(false), blocked)
	if len(notes) > 0 {
		return nil, fail(ExitFail, "scan_failed", "%s", strings.Join(notes, ", "))
	}
	classify(ss, discoverTeams(ss, false))
	byPane := map[string]*HostSession{}
	for _, s := range ss {
		if s.Reach != "nudge" || s.Pane == "" || !sameSocket(socket, s.socket) {
			continue
		}
		if _, exists := byPane[s.Pane]; exists {
			byPane[s.Pane] = nil
		} else {
			byPane[s.Pane] = s
		}
	}
	out, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pid}\t#{session_name}\t#{window_id}\t#{window_index}\t#{pane_id}\t#{pane_index}\t#{automatic-rename}\t#{window_name}\t#{pane_tty}\t#{@sunstack_label}")
	if err != nil {
		return nil, fail(ExitFail, "tmux", "cannot read the tmux layout")
	}
	w := &Workspace{Socket: socket, Server: pid}
	seen := map[string]bool{}
	for _, row := range paneRows(out) {
		f := strings.Split(row, "\t")
		if len(f) != 10 || f[0] != pid || seen[f[4]] {
			return nil, fail(ExitFail, "changed", "server changed or window is linked in several sessions")
		}
		seen[f[4]] = true
		p := WorkspacePane{Pane: f[4], Window: f[2], WindowName: f[7], Session: f[1], Where: f[1] + ":" + f[3] + "." + f[5], Auto: f[6] == "1"}
		if reason := blocked[strings.TrimPrefix(f[8], "/dev/")]; reason != "" {
			p.scanIssue, p.Name = reason, f[9]
		} else if s := byPane[p.Pane]; s != nil && IsSessionID(s.SessionID) && s.Where == p.Where && s.PID > 0 {
			p.ID, p.PID, p.Tool, p.Name = s.SessionID, s.PID, s.Tool, s.Name
			if s.Label != "" {
				p.Name = strings.SplitN(s.Label, "@", 2)[0]
			}
			p.Team, p.Project = s.TeamRoot, s.TeamRoot
			if p.Project == "" {
				p.Project = realPath(s.Cwd)
			}
			p.Suggestion = SessionSlug(s)
		}
		w.Panes = append(w.Panes, p)
	}
	return w, nil
}

func (p WorkspacePane) scanError() error {
	return fail(ExitFail, "scan_failed", "pane %s in window %s: could not identify Codex process %s", p.Pane, p.Window, p.scanIssue)
}

// CheckWindow also guards siblings resized by a split or a departing pane.
// Ordinary shells retain the action's existing mixed-window policy.
func (w *Workspace) CheckWindow(window string) error {
	for _, p := range w.Panes {
		if p.Window == window && p.scanIssue != "" {
			return p.scanError()
		}
	}
	return nil
}

func (w *Workspace) Target(name string) (WorkspacePane, error) {
	var found WorkspacePane
	for _, p := range w.Panes {
		if name == "" || (name != p.Pane && name != p.ID && name != p.Name) {
			continue
		}
		if p.scanIssue != "" {
			return WorkspacePane{}, p.scanError()
		}
		if p.ID == "" {
			continue
		}
		if found.Pane != "" {
			return WorkspacePane{}, fail(ExitUsage, "ambiguous", "several sessions match %q, use a unique ID", name)
		}
		found = p
	}
	if found.ID == "" {
		return found, fail(ExitFail, "no_session", "no verified CLI session %q on this tmux server", name)
	}
	return found, nil
}

// WindowMembers separates verified workers from every other pane so each
// operation can apply its own policy without treating a shell as a worker.
func (w *Workspace) WindowMembers(target string) ([]WorkspacePane, []string, error) {
	var id string
	for _, p := range w.Panes {
		place, _, _ := strings.Cut(p.Where, ".")
		if target == "" || (target != p.Window && target != p.Pane && target != place && target != p.WindowName && target != p.Session+":"+p.WindowName) {
			continue
		}
		if id != "" && id != p.Window {
			return nil, nil, fail(ExitUsage, "ambiguous", "several windows match %q, use session:index", target)
		}
		id = p.Window
	}
	if id == "" {
		return nil, nil, fail(ExitFail, "no_window", "window %q not found", target)
	}
	var members []WorkspacePane
	var unknown []string
	for _, p := range w.Panes {
		if p.Window != id {
			continue
		}
		if p.scanIssue != "" {
			return nil, nil, p.scanError()
		}
		if p.ID == "" {
			unknown = append(unknown, p.Pane)
		} else {
			members = append(members, p)
		}
	}
	if len(members) == 0 {
		return nil, nil, fail(ExitFail, "no_session", "%s has no verified agent session (panes %s)", target, strings.Join(unknown, ", "))
	}
	return members, unknown, nil
}

// Window requires an agent-only destination for moves and joins.
func (w *Workspace) Window(target string) ([]WorkspacePane, error) {
	members, unknown, err := w.WindowMembers(target)
	if err != nil {
		return nil, err
	}
	if len(unknown) > 0 {
		return nil, fail(ExitFail, "mixed_window", "%s contains unverified or non-agent panes %s", target, strings.Join(unknown, ", "))
	}
	return members, nil
}

func (w *Workspace) Verify(panes []WorkspacePane) error {
	for _, p := range panes {
		if pid, _, ok := paneToolProc(w.Socket, p.Pane, p.Tool); !ok || pid != p.PID || p.ID == "" {
			return fail(ExitFail, "changed", "pane %s no longer holds session %s", p.Pane, p.ID)
		}
	}
	return nil
}

func (w *Workspace) Run(args ...string) error {
	if _, err := quickTmux(w.Socket, args...); err != nil {
		return fail(ExitFail, "tmux", "%s failed: %v", args[0], err)
	}
	return nil
}

func (w *Workspace) Remember(panes []WorkspacePane) {
	for _, p := range panes {
		if pid, _, ok := paneToolProc(w.Socket, p.Pane, p.Tool); ok && pid == p.PID {
			RecordPromptPlace(p.ID, "", p.Pane, w.Socket, p.Tool, "")
		}
	}
}

func (p WorkspacePane) String() string {
	return fmt.Sprintf("%s %s (%s, %s)", p.Where, p.Pane, p.Name, p.ID)
}

// SplitDirection applies the minimum usable pane sizes from openNear.
func (w *Workspace) SplitDirection(pane string) (string, error) {
	target, err := w.Target(pane)
	if err != nil {
		return "", err
	}
	panes, err := sessionPanes(w.Socket, "="+target.Session)
	if err != nil {
		return "", err
	}
	for _, x := range panes {
		if x.id == pane && x.direction() != "" {
			return x.direction(), nil
		}
	}
	return "", fail(ExitFail, "no_room", "no room to split %s without shrinking a worker below its minimum size", pane)
}
