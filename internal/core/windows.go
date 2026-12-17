package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Window names. A tmux window holds several sessions and tasks, so it is
// named for its context (the project), not one task. A window tmux still
// names after its running program (automatic-rename: zsh, node, a Claude
// version) says nothing about its work. Sunstack names the windows it opens
// and flags the others that hold a session; it never renames a window it
// did not open.

// ProjectName is the team name, falling back to the project's folder.
func (s *HostSession) ProjectName() string {
	switch {
	case s.TeamName != "":
		return s.TeamName
	case s.TeamRoot != "":
		return filepath.Base(s.TeamRoot)
	case s.Cwd != "":
		return filepath.Base(s.Cwd)
	}
	return ""
}

// SessionSlug is the context name for a session's window.
func SessionSlug(s *HostSession) string {
	return Slug(s.ProjectName())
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
	target, name, dir, cmd string
	auto                   bool
}

// paneWindows reads the window of every pane on one tmux server.
func paneWindows(socket string) map[string]paneWindow {
	out := map[string]paneWindow{}
	b, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id}\t#{session_name}:#{window_index}\t#{window_name}\t#{automatic-rename}\t#{pane_current_command}\t#{pane_current_path}")
	if err != nil {
		return out
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if f := strings.SplitN(l, "\t", 6); len(f) == 6 {
			out[f[0]] = paneWindow{target: f[1], name: f[2], auto: f[3] == "1", cmd: f[4], dir: f[5]}
		}
	}
	return out
}

// claudeVersion is the process name Claude Code gives itself: its version.
var claudeVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// claudePane says whether a pane's foreground is Claude Code, from tmux's
// pane_current_command: "claude", "claude.exe" or its version. Codex runs as
// "node", like a dev server, so it is not told apart here.
func claudePane(cmd string) bool {
	switch strings.ToLower(cmd) {
	case "claude", "claude.exe":
		return true
	}
	return claudeVersion.MatchString(cmd)
}

// sameSocket says whether two socket paths name one tmux server (/tmp is a
// link to /private/tmp on macOS).
func sameSocket(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// WindowIssues flags the tmux windows that hold one of these sessions and
// are still named after their program, or run a session whose folder is
// gone. keep, if set, picks the sessions to look at. Without keep (the whole
// host) it also looks at panes whose foreground is Claude Code but that the
// scan did not list, on the servers of the sessions and the default server.
func WindowIssues(sessions []*HostSession, keep func(*HostSession) bool) []Issue {
	type win struct {
		target, name, slug string
		auto, task         bool
		who                []string
		gone               []string
	}
	wins := map[string]*win{}
	servers := map[string]map[string]paneWindow{}
	var order []string
	server := func(socket string) map[string]paneWindow {
		panes, ok := servers[socket]
		if !ok {
			panes = paneWindows(socket)
			servers[socket] = panes
			order = append(order, socket)
		}
		return panes
	}
	listed := map[string]bool{}
	add := func(socket string, pw paneWindow, who, slug string, gone bool) *win {
		key := socket + "\x00" + pw.target
		w := wins[key]
		if w == nil {
			w = &win{target: pw.target, name: pw.name, auto: pw.auto, slug: slug}
			wins[key] = w
		}
		w.who = append(w.who, who)
		if gone {
			w.gone = append(w.gone, who)
		}
		return w
	}
	for _, s := range sessions {
		if s.Pane == "" || (keep != nil && !keep(s)) {
			continue
		}
		pw, ok := server(s.socket)[s.Pane]
		if !ok {
			continue
		}
		listed[s.socket+"\x00"+s.Pane] = true
		who := s.Tool
		for _, n := range []string{s.Name, s.Agent, s.Label} {
			if n != "" {
				who = n
			}
		}
		who = strings.SplitN(who, "@", 2)[0]
		w := add(s.socket, pw, who, SessionSlug(s), folderGone(pw.dir) || folderGone(s.Cwd))
		// Named for one task: how spawn named a window before v0.19.21.
		if s.Label != "" && strings.Contains(s.Label, "_") && pw.name == s.Label {
			w.task = true
		}
	}
	if keep == nil {
		if def, _ := DefaultSocket(); def != "" {
			if _, err := os.Stat(def); err == nil {
				known := false
				for _, sock := range order {
					if sameSocket(sock, def) {
						known = true
						break
					}
				}
				if !known {
					server(def)
				}
			}
		}
		for _, sock := range append([]string(nil), order...) {
			ids := make([]string, 0, len(servers[sock]))
			for id := range servers[sock] {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				pw := servers[sock][id]
				if !claudePane(pw.cmd) || listed[sock+"\x00"+id] {
					continue
				}
				add(sock, pw, "an unlisted claude (pane "+id+")", Slug(filepath.Base(pw.dir)), folderGone(pw.dir))
			}
		}
	}
	var out []Issue
	for _, w := range wins {
		sort.Strings(w.who)
		if len(w.gone) > 0 {
			sort.Strings(w.gone)
			out = append(out, Issue{"drift", "user", fmt.Sprintf("tmux window %s (%s): the folder of %s was deleted or moved", w.target, w.name, strings.Join(w.gone, ", ")),
				"finish or close that session (sunstack kill <name>, or exit it in its pane), or put its folder back"})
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
