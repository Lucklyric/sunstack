package core

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Window names. A tmux window holds several sessions and tasks, so it is
// named for its context (the project), not one task. A window tmux still
// names after its running program (automatic-rename: zsh, node, a Claude
// version) says nothing about its work. Sunstack names the windows it opens
// and flags the others that hold a session; it never renames a window it
// did not open.

// SessionSlug is the context name for a session's window: its team's slug,
// else its folder's.
func SessionSlug(s *HostSession) string {
	switch {
	case s.TeamName != "":
		return Slug(s.TeamName)
	case s.TeamRoot != "":
		return Slug(filepath.Base(s.TeamRoot))
	}
	return Slug(filepath.Base(s.Cwd))
}

// folderGone says whether a pane's folder was deleted or moved to a trash.
func folderGone(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(dir); err != nil {
		return true
	}
	d := filepath.ToSlash(dir)
	return strings.Contains(d, "/.Trash/") || strings.Contains(d, "/.local/share/Trash/")
}

type paneWindow struct {
	target, name, dir string
	auto              bool
}

// paneWindows reads the window of every pane on one tmux server.
func paneWindows(socket string) map[string]paneWindow {
	out := map[string]paneWindow{}
	b, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id}\t#{session_name}:#{window_index}\t#{window_name}\t#{automatic-rename}\t#{pane_current_path}")
	if err != nil {
		return out
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if f := strings.SplitN(l, "\t", 5); len(f) == 5 {
			out[f[0]] = paneWindow{target: f[1], name: f[2], auto: f[3] == "1", dir: f[4]}
		}
	}
	return out
}

// WindowIssues flags the tmux windows that hold one of these sessions and
// are still named after their program, or run a session whose folder is
// gone. keep, if set, picks the sessions to look at.
func WindowIssues(sessions []*HostSession, keep func(*HostSession) bool) []Issue {
	type win struct {
		target, name, slug string
		auto, task         bool
		who                []string
		gone               []string
	}
	wins := map[string]*win{}
	servers := map[string]map[string]paneWindow{}
	for _, s := range sessions {
		if s.Pane == "" || (keep != nil && !keep(s)) {
			continue
		}
		panes, ok := servers[s.socket]
		if !ok {
			panes = paneWindows(s.socket)
			servers[s.socket] = panes
		}
		pw, ok := panes[s.Pane]
		if !ok {
			continue
		}
		key := s.socket + "\x00" + pw.target
		w := wins[key]
		if w == nil {
			w = &win{target: pw.target, name: pw.name, auto: pw.auto, slug: SessionSlug(s)}
			wins[key] = w
		}
		who := s.Tool
		for _, n := range []string{s.Name, s.Agent, s.Label} {
			if n != "" {
				who = n
			}
		}
		w.who = append(w.who, strings.SplitN(who, "@", 2)[0])
		// Named for one task: how spawn named a window before v0.19.21.
		if s.Label != "" && strings.Contains(s.Label, "_") && pw.name == s.Label {
			w.task = true
		}
		if folderGone(pw.dir) || folderGone(s.Cwd) {
			w.gone = append(w.gone, who)
		}
	}
	var out []Issue
	for _, w := range wins {
		sort.Strings(w.who)
		if len(w.gone) > 0 {
			sort.Strings(w.gone)
			out = append(out, Issue{"drift", "user", fmt.Sprintf("tmux window %s (%s): the folder of %s was deleted or moved", w.target, w.name, strings.Join(w.gone, ", ")),
				"finish or close that session (sunstack kill <name>), or put its folder back"})
		}
		if w.task && !w.auto {
			out = append(out, Issue{"drift", "user", fmt.Sprintf("tmux window %s is named for one task (%s); it holds %s", w.target, w.name, strings.Join(w.who, ", ")),
				fmt.Sprintf("tmux rename-window -t '%s' %s (a name for its context, not one task)", w.target, w.slug)})
		}
		if w.auto {
			out = append(out, Issue{"drift", "user", fmt.Sprintf("tmux window %s is named after its program (%s); it holds %s", w.target, w.name, strings.Join(w.who, ", ")),
				fmt.Sprintf("tmux rename-window -t '%s' %s (a name for its context, not one task)", w.target, w.slug)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	return out
}

// windowNote is said when a session was split into a window tmux still
// names after its program.
func windowNote(socket, pane, slug string) string {
	b, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{window_id}\t#{window_name}\t#{automatic-rename}")
	if err != nil {
		return ""
	}
	f := strings.Split(strings.TrimSpace(string(b)), "\t")
	if len(f) != 3 || f[2] != "1" {
		return ""
	}
	return fmt.Sprintf("this tmux window is named after its program (%s); to name it for its work: tmux rename-window -t %s %s", f[1], f[0], slug)
}
