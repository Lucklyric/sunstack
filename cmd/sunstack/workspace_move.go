package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

type paneMove struct {
	Restore       *moveLayout `json:"restore_layout,omitempty"`
	Source        string      `json:"source"`
	Destination   string      `json:"destination,omitempty"`
	NewSession    string      `json:"new_session,omitempty"`
	ClosesWindow  bool        `json:"closes_window,omitempty"`
	ClosesSession bool        `json:"closes_session,omitempty"`
}

// tmux applies a layout by slot, even when it includes pane IDs. Keep the
// original order on the moving pane, whose lifetime is local to this server.
type moveLayout struct {
	Window string   `json:"window"`
	Panes  []string `json:"panes"`
	Layout string   `json:"layout"`
}

func windowPanes(w *core.Workspace, window string) []string {
	var ids []string
	for _, x := range w.Panes {
		if x.Window == window {
			ids = append(ids, x.Pane)
		}
	}
	return ids
}

func returningLayout(x core.WorkspacePane, window string, ids []string) *moveLayout {
	var saved moveLayout
	if json.Unmarshal([]byte(x.LastMove), &saved) != nil || saved.Window != window ||
		saved.Layout == "" || strings.ContainsAny(saved.Layout, ";\r\n") || len(saved.Panes) != len(ids)+1 {
		return nil
	}
	for _, id := range append(ids, x.Pane) {
		if !slices.Contains(saved.Panes, id) {
			return nil
		}
	}
	return &saved
}

func projectFolder(w *core.Workspace, target string) (string, error) {
	// A bare name refers to known projects first, even if the caller
	// happens to have a child directory with that name. Use ./name locally.
	if target != "." && target != ".." && !filepath.IsAbs(target) && !strings.ContainsAny(target, "/"+string(filepath.Separator)) {
		roots := map[string]bool{}
		for _, p := range w.Panes {
			if p.Project != "" && filepath.Base(p.Project) == target {
				roots[p.Project] = true
			}
		}
		for _, p := range core.IndexedProjects() {
			tf, _ := p.Team()
			if tf.Name == target || filepath.Base(p.Root) == target {
				roots[p.Root] = true
			}
		}
		if len(roots) > 1 {
			return "", workError("ambiguous", "several folders match, give the exact path")
		}
		for root := range roots {
			return root, nil
		}
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		dir, err := filepath.Abs(target)
		if err != nil {
			return "", err
		}
		if team, err := core.FindProject(dir); err == nil {
			return team.Root, nil
		}
		return filepath.EvalSymlinks(dir)
	}
	return "", workError("no_project", "give an existing project folder")
}

func planMoves(w *core.Workspace, p *workPlan, a *args) (*workPlan, error) {
	windows, sessions := map[string]int{}, map[string]int{}
	for _, x := range w.Panes {
		windows[x.Window]++
		sessions[x.Session]++
	}
	add := func(x core.WorkspacePane, to, newSession string) {
		windows[x.Window]--
		sessions[x.Session]--
		m := paneMove{Source: x.Pane, Destination: to, NewSession: newSession, ClosesWindow: windows[x.Window] == 0}
		dest := "a new window"
		if to != "" {
			dest = "the window of " + to
		}
		if newSession != "" {
			dest = "new session " + newSession
		}
		if to != "" {
			if dst, err := w.Target(to); err == nil {
				sessions[dst.Session]++
				if !a.has("new-window") {
					ids := windowPanes(w, dst.Window)
					for _, prev := range p.Moves {
						ids = append(ids, prev.Source)
					}
					m.Restore = returningLayout(x, dst.Window, ids)
				}
			}
		} else if newSession == "" {
			sessions[x.Session]++
		}
		m.ClosesSession = sessions[x.Session] == 0
		step := "move " + x.Pane + " to " + dest
		switch {
		case m.Restore != nil:
			step += " and restore the saved layout"
		case p.Action == "gather" && to != "":
			step += " and tile the window"
		default:
			step += " with the default tmux layout"
		}
		if m.ClosesWindow {
			step += " (empties " + x.Window + ")"
			p.UserOnly = true
		}
		if m.ClosesSession {
			step += " (empties session " + x.Session + ")"
			p.UserOnly = true
		}
		p.Moves = append(p.Moves, m)
		p.Steps = append(p.Steps, step)
	}
	if p.Action == "move" {
		if a.has("to") == a.has("new-window") {
			return nil, workError("usage", "choose --to <window> or --new-window")
		}
		x, err := w.Target(p.Target)
		if err != nil {
			return nil, err
		}
		if err := w.CheckWindow(x.Window); err != nil {
			return nil, err
		}
		p.Panes = append(p.Panes, x)
		if a.has("new-window") {
			if windows[x.Window] == 1 {
				return nil, workError("already_alone", "session already has its own window")
			}
			add(x, "", "")
		} else {
			members, others, err := w.WindowMembers(a.flags["to"])
			if err != nil {
				return nil, err
			}
			p.OtherPanes = others
			dest := members[0]
			if dest.Window == x.Window {
				return nil, workError("same_window", "already in that window")
			}
			for _, v := range members {
				if v.Pane == a.flags["to"] {
					dest = v
				}
			}
			p.Panes = append(p.Panes, members...)
			add(x, dest.Pane, "")
		}
	} else {
		p.Value = a.flags["into"]
		if a.has("new-window") && p.Value != "window" {
			return nil, workError("usage", "--new-window requires --into window")
		}
		if p.Value != "window" && p.Value != "session" {
			return nil, workError("usage", "--into must be window or session")
		}
		root, err := projectFolder(w, p.Target)
		if err != nil {
			return nil, err
		}
		p.Target = root
		counts := map[string]int{}
		for _, x := range w.Panes {
			if x.Project == root && x.ID != "" {
				if err := w.CheckWindow(x.Window); err != nil {
					return nil, err
				}
				p.Panes = append(p.Panes, x)
				counts[x.Window]++
			}
		}
		if len(p.Panes) == 0 {
			return nil, workError("no_session", "no live sessions for this folder on this server")
		}
		first := p.Panes[0]
		if p.Value == "session" {
			if sessions[first.Session] != len(p.Panes) || p.Panes[len(p.Panes)-1].Session != first.Session {
				name := core.HomeName(filepath.Base(root), "", root)
				if sessions[name] > 0 {
					return nil, workError("session_exists", "destination "+name+" already exists")
				}
				for _, x := range p.Panes {
					add(x, "", name)
				}
			}
		} else {
			create := a.has("new-window")
			if !create && len(counts) == 1 {
				_, others, err := w.WindowMembers(first.Window)
				if err != nil {
					return nil, err
				}
				p.OtherPanes = others
				p.Steps = []string{"already gathered"}
				if len(others) > 0 {
					p.Steps = append(p.Steps, "window also holds non-agent panes "+strings.Join(others, ", "))
				}
				return p, nil
			}
			if create {
				// Prefer a source we can split without emptying a window.
				for _, x := range p.Panes {
					if windows[x.Window] > 1 {
						first = x
						break
					}
				}
				if windows[first.Window] == 1 {
					return nil, workError("already_alone", "every worker already has a separate window, omit --new-window to reuse one")
				}
				add(first, "", "")
			} else {
				for _, x := range p.Panes {
					if counts[x.Window] == windows[x.Window] {
						first = x
						break
					}
				}
				if counts[first.Window] != windows[first.Window] {
					// A shell may share the destination. Never tile another project's workers.
					for _, x := range p.Panes {
						members, others, err := w.WindowMembers(x.Window)
						if err != nil {
							return nil, err
						}
						if len(members) == counts[x.Window] {
							first, p.OtherPanes = x, others
							break
						}
					}
					if len(p.OtherPanes) == 0 {
						return nil, workError("mixed_window", "no destination without other projects, use --into window --new-window")
					}
				}
			}
			for _, x := range p.Panes {
				if x.Pane != first.Pane && (create || x.Window != first.Window) {
					add(x, first.Pane, "")
				}
			}
		}
	}
	if len(p.Moves) == 0 {
		p.Steps = []string{"already gathered"}
	}
	if len(p.OtherPanes) > 0 {
		p.UserOnly = true
		slices.Sort(p.OtherPanes)
		p.Steps[0] += " (may resize non-agent panes " + strings.Join(p.OtherPanes, ", ") + ")"
	}
	p.UserOnly = p.UserOnly || otherTeam(p.Panes)
	return p, nil
}

// Resolve every subsequent step on the same server. Earlier moves may
// have changed window indices, but never the pane ID or owning process.
func applyMoves(w *core.Workspace, p *workPlan, r *workReport) error {
	expected := map[string]core.WorkspacePane{}
	for _, x := range p.Panes {
		expected[x.Pane] = x
	}
	for i, m := range p.Moves {
		if i > 0 {
			next, err := core.InspectWorkspace(w.Socket)
			if err != nil {
				return err
			}
			if next.Server != w.Server {
				return workError("changed", "server restarted")
			}
			w = next
		}
		src, err := w.Target(m.Source)
		if err != nil || src.ID != expected[m.Source].ID || src.PID != expected[m.Source].PID || src.Window != expected[m.Source].Window {
			return workError("changed", "source changed: "+m.Source)
		}
		if err := w.CheckWindow(src.Window); err != nil {
			return err
		}
		// Moving the final pane would remove a window or tmux session.
		windowCount, sessionCount := 0, 0
		for _, x := range w.Panes {
			if x.Window == src.Window {
				windowCount++
			}
			if x.Session == src.Session {
				sessionCount++
			}
		}
		if (windowCount == 1 && !m.ClosesWindow) || (sessionCount == 1 && !m.ClosesSession && m.NewSession != "") {
			return workError("changed", "source would close unexpectedly")
		}
		var members []core.WorkspacePane
		var args []string
		if m.Destination != "" {
			var others []string
			members, others, err = w.WindowMembers(m.Destination)
			if err != nil {
				return err
			}
			slices.Sort(others)
			if !slices.Equal(others, p.OtherPanes) {
				return workError("changed", "non-agent panes changed, preview again")
			}
			for _, x := range members {
				if old := expected[x.Pane]; old.ID != x.ID || old.PID != x.PID {
					return workError("changed", "destination changed: "+x.Pane)
				}
			}
			if members[0].Session != src.Session && sessionCount == 1 && !m.ClosesSession {
				return workError("changed", "source session would close")
			}
			if saved := m.Restore; saved != nil {
				ids := windowPanes(w, members[0].Window)
				if src.LastMove != expected[src.Pane].LastMove || returningLayout(src, members[0].Window, ids) == nil {
					return workError("changed", "saved layout no longer matches")
				}
				if p.Action == "move" {
					if _, err := w.SplitDirection(m.Destination); err != nil {
						return err
					}
				}
				// Split the full window. The anchor determines insertion order only.
				slot := slices.Index(saved.Panes, src.Pane)
				args = []string{"join-pane", "-d", "-f", "-v", "-s", src.Pane}
				if slot == 0 {
					args = append(args, "-b")
				}
				args = append(args, "-t", ids[max(0, slot-1)], ";", "select-layout", "-t", src.Pane, saved.Layout)
			} else if p.Action == "gather" {
				args = []string{"join-pane", "-d", "-f", "-v", "-s", src.Pane, "-t", m.Destination, ";", "select-layout", "-t", m.Destination, "tiled"}
			} else {
				direction, err := w.SplitDirection(m.Destination)
				if err != nil {
					return err
				}
				args = []string{"join-pane", "-d", direction, "-s", src.Pane, "-t", m.Destination}
			}
		} else {
			dest := src.Session
			if m.NewSession != "" {
				dest = m.NewSession
				if i == 0 {
					// The bootstrap command exits on its own. Queue the transfer in
					// the same tmux call before the new session can become empty.
					args = []string{"new-session", "-d", "-s", dest, "-x", "160", "-y", "48", "exit 0", ";"}
				}
			}
			args = append(args, "break-pane", "-d", "-s", src.Pane, "-t", "="+dest+":", "-n", src.Suggestion)
		}
		if err := w.Verify(append(members, src)); err != nil {
			return err
		}
		record, _ := json.Marshal(moveLayout{src.Window, windowPanes(w, src.Window), src.Layout})
		args = append(args, ";", "set-option", "-p", "-t", src.Pane, "@sunstack_move", string(record))
		if err := w.Run(args...); err != nil {
			return err
		}
		r.Done = append(r.Done, p.Steps[i])
		w.Remember([]core.WorkspacePane{src})
	}
	return nil
}
