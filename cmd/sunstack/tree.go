package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Only the local CLI session scan can put a pane in the tree. Closed history
// and unmatched claims can carry old pane IDs, even after tmux reuses them.
type treeRow struct {
	Cwd            string            `json:"cwd,omitempty"`
	Remote         string            `json:"remote,omitempty"`
	StartedBy      *core.SessionLink `json:"started_by,omitempty"`
	LastDrivenBy   *core.SessionLink `json:"last_driven_by,omitempty"`
	LastMessagedBy *core.SessionLink `json:"last_messaged_by,omitempty"`
	Tool           string            `json:"tool"`
	Kind           string            `json:"kind,omitempty"`
	Launcher       string            `json:"launcher,omitempty"`
	SessionID      string            `json:"session_id,omitempty"`
	Name           string            `json:"name"`
	Agent          string            `json:"agent,omitempty"`
	Team           string            `json:"team,omitempty"`
	Project        string            `json:"project"`
	Status         string            `json:"status"`
	LastActive     string            `json:"last_active"`
	Doing          string            `json:"doing"`
	Pane           string            `json:"pane,omitempty"`
	PaneProof      string            `json:"pane_proof,omitempty"` // screen or stated (Codex): how the pane was tied to its thread
	Where          string            `json:"where,omitempty"`
	WindowName     string            `json:"window_name,omitempty"`
	Server         string            `json:"server,omitempty"`
	Resume         string            `json:"resume,omitempty"`
}

type treeWindow struct {
	Index int       `json:"index"`
	Name  string    `json:"name"`
	Panes []treeRow `json:"panes"`
}

type treeSession struct {
	Name    string       `json:"name"`
	Server  string       `json:"server"`
	Windows []treeWindow `json:"windows"`
}

type treeProject struct {
	Name     string    `json:"name"`
	Root     string    `json:"root,omitempty"`
	Remote   string    `json:"remote,omitempty"`
	Sessions []treeRow `json:"sessions"`
}

type sessionTree struct {
	Sessions []treeSession `json:"sessions,omitempty"`
	Projects []treeProject `json:"projects,omitempty"`
	NoPane   []treeRow     `json:"no_pane"`
	Notes    []string      `json:"notes,omitempty"`
	// Codex windows left out, each with its pane and a reason code.
	Unlisted []core.ScanIssue `json:"unlisted,omitempty"`
}

func tmuxTree(rest []string, out io.Writer) error {
	a, err := parse(rest, "by", "json")
	if err != nil {
		return err
	}
	if err := a.atMost(0, "tmux tree"); err != nil {
		return err
	}
	if a.has("by") && a.flags["by"] != "project" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "tmux tree --by takes project"}
	}
	socket := tmuxSocket()
	if socket == "" {
		socket, _ = core.DefaultSocket()
	}
	rows, notes, issues := core.TreeSessions(socket)
	tree := makeTree(rows, a.has("by"))
	tree.Notes, tree.Unlisted = notes, issues
	if a.has("json") {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(tree)
	}
	fmt.Fprint(out, core.VisibleControls(tree.text()))
	return nil
}

func makeTree(all []*core.HostSession, byProject bool) sessionTree {
	tree := sessionTree{NoPane: []treeRow{}}
	// A lost claim may also have a recent transcript. Keep the claim's
	// identity and reach, with the activity from its history.
	closed := map[string]*core.HostSession{}
	lost := map[string]bool{}
	live := map[string]*core.HostSession{}
	records := make(map[*core.HostSession]core.Ran, len(all))
	for _, s := range all {
		records[s] = s.SessionRecord()
		if byProject && s.SessionID != "" && s.Reach == "nudge" && s.Pane != "" {
			if _, seen := live[s.SessionID]; seen {
				live[s.SessionID] = nil // duplicate ID, no unique starter
			} else {
				live[s.SessionID] = s
			}
		}
		if s.Reach == "lost" {
			lost[s.SessionID] = true
		} else if s.Status == "closed" && s.SessionID != "" {
			closed[s.SessionID] = s
		}
	}
	groups := map[string]*treeProject{}
	servers := map[string]*treeSession{}
	for _, s := range all {
		if s.Status == "not seen" {
			continue
		}
		activity := s.Activity
		if s.Reach == "lost" {
			if h := closed[s.SessionID]; h != nil {
				activity = h.Activity
			}
		} else if s.Status == "closed" && lost[s.SessionID] {
			continue
		}
		record := records[s]
		r := treeRow{
			Cwd: s.Cwd, Remote: s.Group, StartedBy: record.StartedBy, LastDrivenBy: record.LastDrivenBy, LastMessagedBy: record.LastMessagedBy,
			Tool: s.Tool, Kind: s.Kind, Launcher: s.Launcher, SessionID: s.SessionID,
			Name:  cmp.Or(s.Label, s.Name, record.Name, activity.Title, s.SessionID, "(unnamed)"),
			Agent: s.Agent, Team: s.TeamName, Project: s.Project, Status: s.Status,
			LastActive: activity.LastActive, Doing: cmp.Or(s.Doing, activity.LastPrompt),
		}
		if s.Reach != "nudge" || s.Pane == "" {
			switch {
			case s.Kind == "background" && s.Job != "":
				r.Resume = "claude attach " + core.ShellQuote(s.Job)
				if s.ConfigDir != "" {
					r.Resume = "CLAUDE_CONFIG_DIR=" + core.ShellQuote(s.ConfigDir) + " " + r.Resume
				}
			case s.Status == "closed" && core.IsSessionID(s.SessionID):
				r.Resume = "sunstack reopen " + s.SessionID
				if core.ValidLauncherName(s.Launcher) {
					r.Resume += " --launcher " + s.Launcher
				}
			}
			if s.Reach == "lost" {
				r.Status = "lost"
			}
			tree.NoPane = append(tree.NoPane, r)
			continue
		}
		r.Pane, r.Where, r.WindowName, r.Server = s.Pane, s.Where, s.WindowName, s.Socket()
		r.PaneProof = s.PaneProof
		if byProject {
			owner := projectOwner(s, live, records)
			root := cmp.Or(owner.TeamRoot, owner.Cwd)
			g := groups[root]
			if g == nil {
				g = &treeProject{Name: owner.Project, Root: root, Remote: owner.Group}
				groups[root] = g
			}
			g.Sessions = append(g.Sessions, r)
			continue
		}
		name, place, _ := strings.Cut(s.Where, ":")
		win, _, _ := strings.Cut(place, ".")
		index, _ := strconv.Atoi(win)
		key := r.Server + "\x00" + name
		g := servers[key]
		if g == nil {
			g = &treeSession{Name: name, Server: r.Server}
			servers[key] = g
		}
		i := sort.Search(len(g.Windows), func(i int) bool { return g.Windows[i].Index >= index })
		if i == len(g.Windows) || g.Windows[i].Index != index {
			g.Windows = slices.Insert(g.Windows, i, treeWindow{Index: index, Name: s.WindowName})
		}
		g.Windows[i].Panes = append(g.Windows[i].Panes, r)
	}
	for _, g := range servers {
		for _, w := range g.Windows {
			slices.SortFunc(w.Panes, func(a, b treeRow) int { return cmp.Compare(paneIndex(a.Where), paneIndex(b.Where)) })
		}
		tree.Sessions = append(tree.Sessions, *g)
	}
	sort.Slice(tree.Sessions, func(i, j int) bool {
		a, b := tree.Sessions[i], tree.Sessions[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Server < b.Server
	})
	for _, g := range groups {
		tree.Projects = append(tree.Projects, *g)
	}
	sort.Slice(tree.Projects, func(i, j int) bool {
		a, b := tree.Projects[i], tree.Projects[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Root < b.Root
	})
	return tree
}

// A teamless child may follow its starter up the folder tree. Keep the
// child's own project on its row, as in org and the window view.
func projectOwner(s *core.HostSession, live map[string]*core.HostSession, records map[*core.HostSession]core.Ran) *core.HostSession {
	for range len(live) {
		starter := records[s].StartedBy
		if starter == nil {
			break
		}
		parent := live[starter.SessionID]
		if parent == nil || s.TeamRoot != "" || parent.TeamRoot != "" || s.Cwd == "" || parent.Cwd == "" {
			break
		}
		rel, err := filepath.Rel(parent.Cwd, s.Cwd)
		if err != nil || !filepath.IsLocal(rel) {
			break
		}
		s = parent
	}
	return s
}

func paneIndex(where string) int {
	_, index, _ := strings.Cut(where, ".")
	n, _ := strconv.Atoi(index)
	return n
}

// Nest only unambiguous, live parent-child pairs within a project.
// A driver or sender may change, so neither implies ownership.
func (g treeProject) printSessions(line func(string, treeRow)) {
	count := map[string]int{}
	for _, r := range g.Sessions {
		count[r.SessionID]++
	}
	children := map[string][]int{}
	for i, r := range g.Sessions {
		parent := ""
		if p := r.StartedBy; p != nil && count[p.SessionID] == 1 {
			parent = p.SessionID
		}
		children[parent] = append(children[parent], i)
	}
	printed := map[int]bool{}
	var show func(int, string)
	show = func(i int, indent string) {
		if printed[i] {
			return
		}
		printed[i] = true
		r := g.Sessions[i]
		line(indent+r.Server+" "+r.Where+" "+r.WindowName+"  ", r)
		if r.SessionID != "" {
			for _, j := range children[r.SessionID] {
				show(j, indent+"  ")
			}
		}
	}
	for _, i := range children[""] {
		show(i, "  ")
	}
	// Even a cycle in saved records must never hide a session.
	for i := range g.Sessions {
		show(i, "  ")
	}
}

func (tree sessionTree) text() string {
	var b strings.Builder
	line := func(indent string, r treeRow) {
		if r.Pane != "" {
			indent += r.Pane + "  "
		}
		if r.PaneProof == "stated" {
			indent += "(pane stated, not verified) "
		}
		if r.Kind == "background" {
			indent += "background "
		}
		fmt.Fprintf(&b, "%s%s %s  %s  %s", indent, r.Tool, r.Name, r.Project, r.Status)
		if r.LastActive != "" {
			fmt.Fprintf(&b, "  last active %s", r.LastActive)
		}
		if r.Doing != "" {
			fmt.Fprintf(&b, "  %s", strings.Join(strings.Fields(r.Doing), " "))
		}
		for _, link := range []struct {
			label  string
			caller *core.SessionLink
		}{
			{"started by", r.StartedBy}, {"last driven by", r.LastDrivenBy}, {"last messaged by", r.LastMessagedBy},
		} {
			if c := link.caller; c != nil {
				fmt.Fprintf(&b, "  %s %s (%s ago)", link.label, cmp.Or(c.Name, c.SessionID), core.Ago(c.At))
			}
		}
		if r.Resume != "" {
			fmt.Fprintf(&b, "  → %s", r.Resume)
		}
		b.WriteByte('\n')
	}
	for _, g := range tree.Sessions {
		fmt.Fprintf(&b, "%s (%s)\n", g.Name, g.Server)
		for _, w := range g.Windows {
			fmt.Fprintf(&b, "  %d %s\n", w.Index, w.Name)
			for _, r := range w.Panes {
				line("    ", r)
			}
		}
	}
	for _, g := range tree.Projects {
		fmt.Fprintf(&b, "%s (%s)\n", g.Name, g.Root)
		g.printSessions(line)
	}
	if len(tree.Sessions)+len(tree.Projects) == 0 {
		b.WriteString("No Claude Code or Codex panes.\n")
	}
	if len(tree.NoPane) > 0 {
		b.WriteString("Without a pane\n")
		for _, r := range tree.NoPane {
			line("  ", r)
		}
	}
	if len(tree.Unlisted) > 0 {
		b.WriteString("Unlisted Codex windows (the thread of each is not proven)\n")
		for _, u := range tree.Unlisted {
			fmt.Fprintf(&b, "  %s  process %d  %s", cmp.Or(u.Pane, "no pane"), u.PID, u.Reason)
			if u.Compare != "" {
				fmt.Fprintf(&b, "  %s, %d visible prompt(s)", u.Compare, u.VisiblePrompts)
			}
			b.WriteByte('\n')
			for _, c := range u.Candidates {
				fmt.Fprintf(&b, "    candidate %s  last active %s  %d of %d visible prompt(s) found\n", c.ID, c.LastActive, c.Matched, u.VisiblePrompts)
			}
		}
	}
	for _, note := range tree.Notes {
		fmt.Fprintf(&b, "Note: %s\n", note)
	}
	return b.String()
}
