package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A team's home is one tmux session on the user's default tmux server,
// with one window per agent (§20.1), so a session is found in the same
// place whoever started it.

// DefaultSocket is the default tmux server's socket. SUNSTACK_TMUX_SOCKET
// names another one (tests); spawn then never starts a server there.
func DefaultSocket() (path string, override bool) {
	if s := os.Getenv("SUNSTACK_TMUX_SOCKET"); s != "" {
		return s, true
	}
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	return filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default"), false
}

// HomeName is a team's home: ss-<name>-<first 4 of its ID>, or of a hash of
// its root for a team without a TEAM file.
func HomeName(name, id, root string) string {
	if id == "" || id == root {
		sum := sha256.Sum256([]byte(root))
		id = hex.EncodeToString(sum[:])
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	n := strings.Trim(b.String(), "-")
	if n == "" {
		n = "team"
	}
	return "ss-" + n + "-" + id[:4]
}

type homePane struct {
	pane, socket, server string
	at                   string // home:window, for the user
}

// homeOf is the team's home name and its owner mark (the team ID, or the
// root for a team without a TEAM file).
func (p *Project) homeOf() (name, owner string) {
	tf, ok := p.Team()
	owner = tf.ID
	if !ok || owner == "" {
		owner = p.Root
	}
	tname := tf.Name
	if tname == "" {
		tname = filepath.Base(p.Root)
	}
	return HomeName(tname, owner, p.Root), owner
}

// HomeScope is the mark the team's home and its free sessions carry.
func (p *Project) HomeScope() string {
	_, owner := p.homeOf()
	return owner
}

// home opens a pane for agent id in the team's home.
func (p *Project) home(id string) (*homePane, error) {
	name, owner := p.homeOf()
	return openHome(name, owner, p.Root, id)
}

// The smallest pane a session is split into beside its caller.
const minPaneCols, minPaneRows = 80, 20

// A project's local checkout identifies it even when two windows share a name.
func placementRoot(dir string) string {
	if dir == "" || folderGone(dir) {
		return ""
	}
	if p, err := FindProject(dir); err == nil {
		return p.Root
	}
	dir = realPath(dir)
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}

type splitCandidate struct {
	id, window, name, root string
	index, number, w, h    int
	zoomed                 bool
}

func (p splitCandidate) direction() string {
	switch {
	case p.zoomed:
	case p.w >= 2*minPaneCols+1 && p.h >= minPaneRows:
		return "-h"
	case p.w >= minPaneCols && p.h >= 2*minPaneRows+1:
		return "-v"
	}
	return ""
}

func chooseSplit(panes []splitCandidate, caller, window, root, slug string) *splitCandidate {
	match := map[string]bool{}
	different := root != ""
	for _, p := range panes {
		if root != "" && root == p.root {
			match[p.window] = true
		}
		if p.window == window && (p.root == "" || p.root == root) {
			different = false
		}
	}
	// Prefer the caller, then a sibling. Only a clearly different project
	// promotes a matching window ahead of both.
	rank := func(p splitCandidate) int {
		if p.id == caller {
			return 2
		}
		if p.window == window {
			return 3
		}
		if !match[p.window] {
			return 6
		}
		n := 4
		if different {
			n = 0
		}
		if p.root != root {
			n++
		}
		return n
	}
	better := func(p, q splitCandidate) bool {
		if rank(p) != rank(q) {
			return rank(p) < rank(q)
		}
		if p.w*p.h != q.w*q.h {
			return p.w*p.h > q.w*q.h
		}
		if (p.name == slug) != (q.name == slug) {
			return p.name == slug
		}
		if p.index != q.index {
			return p.index < q.index
		}
		return p.number < q.number
	}
	var best *splitCandidate
	for i, p := range panes {
		if p.direction() != "" && rank(p) < 6 && (best == nil || better(p, *best)) {
			best = &panes[i]
		}
	}
	return best
}

func sessionPanes(socket, session string) ([]splitCandidate, error) {
	out, err := quickTmux(socket, "list-panes", "-s", "-t", session, "-F", "#{pane_id}\t#{window_id}\t#{window_index}\t#{pane_index}\t#{pane_width}\t#{pane_height}\t#{window_zoomed_flag}\t#{pane_dead}\t#{window_name}\t#{pane_current_path}")
	if err != nil {
		return nil, fail(ExitFail, "tmux", "cannot list panes in %s: %v", session, err)
	}
	var panes []splitCandidate
	roots := map[string]string{}
	for _, row := range paneRows(out) {
		f := strings.Split(row, "\t")
		if len(f) != 10 {
			return nil, fail(ExitFail, "tmux", "cannot read pane layout in %s", session)
		}
		if f[7] != "0" {
			continue
		}
		if _, ok := roots[f[9]]; !ok {
			roots[f[9]] = placementRoot(f[9])
		}
		panes = append(panes, splitCandidate{id: f[0], window: f[1], index: atoiOr(f[2], 0), number: atoiOr(f[3], 0), w: atoiOr(f[4], 0), h: atoiOr(f[5], 0), zoomed: f[6] != "0", name: f[8], root: roots[f[9]]})
	}
	return panes, nil
}

// openNear never switches clients or rearranges the rest of the window.
func openNear(socket, caller, place, cwd, name string) (string, string, error) {
	if caller == "" {
		if pane, sock := PaneOfSession(os.Getenv("CODEX_THREAD_ID")); pane != "" && sameSocket(socket, sock) {
			caller = pane
		}
	}
	if caller == "" {
		return "", "", fail(ExitFail, "no_pane", "cannot identify the caller's tmux pane")
	}
	info, err := quickTmux(socket, "display-message", "-p", "-t", caller, "#{session_id} #{window_id} #{pane_id}")
	f := strings.Fields(string(info))
	if err != nil || len(f) != 3 || f[2] != caller {
		return "", "", fail(ExitFail, "no_pane", "cannot identify the caller's tmux window")
	}
	session, window := f[0], f[1]
	common := []string{"-d", "-P", "-F", "#{pane_id}", "-c", cwd, "-e", "PATH=" + os.Getenv("PATH")}
	if place == "here" {
		for attempt := 0; attempt < 2; attempt++ {
			panes, err := sessionPanes(socket, session)
			if err != nil {
				return "", "", err
			}
			p := chooseSplit(panes, caller, window, placementRoot(cwd), name)
			if p == nil {
				break
			}
			out, err := quickTmux(socket, "display-message", "-p", "-t", p.id, "#{session_id} #{window_id} #{pane_width} #{pane_height} #{window_zoomed_flag}")
			if err != nil || strings.TrimSpace(string(out)) != fmt.Sprintf("%s %s %d %d 0", session, p.window, p.w, p.h) {
				if attempt == 1 {
					return "", "", fail(ExitFail, "tmux", "layout changed while placing session")
				}
				continue
			}
			out, err = quickTmux(socket, append([]string{"split-window", p.direction(), "-t", p.id}, common...)...)
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok && e.ExitCode() > 0 && len(out) == 0 && attempt == 0 {
					continue
				}
				return "", "", fail(ExitFail, "tmux", "split outcome uncertain: %v", err)
			}
			if pane := strings.TrimSpace(string(out)); strings.HasPrefix(pane, "%") {
				where := "here"
				if p.window != window {
					where = "existing"
				} else if p.id != caller {
					where = "sibling"
				}
				return pane, where, nil
			}
			return "", "", fail(ExitFail, "tmux", "split returned no pane")
		}
	}
	args := append([]string{"new-window", "-a", "-t", session + ":" + window}, common...)
	if name != "" {
		args = append(args, "-n", name)
	}
	out, err := quickTmux(socket, args...)
	if pane := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(pane, "%") {
		return pane, "window", nil
	}
	return "", "", fail(ExitFail, "tmux", "could not create window after %s", window)
}

// openHome opens a pane in folder cwd in the home called name, in window
// win: a split of that window, a new window when there is none, or the next
// overflow window (<win>-2, …) when it is too small to split. It creates the
// home, marked with owner, and refuses one that another owner made.
func openHome(name, owner, cwd, win string) (*homePane, error) {
	sock, override := DefaultSocket()
	tm := func(args ...string) ([]byte, error) {
		cmd := exec.Command("tmux", TmuxArgs(sock, args...)...)
		cmd.Env = withoutTMUX(os.Environ())
		return cmd.Output()
	}
	newPane := func(args ...string) (string, error) {
		out, err := tm(append(args, "-P", "-F", "#{pane_id}", "-c", cwd, "-e", "PATH="+os.Getenv("PATH"))...)
		pane := strings.TrimSpace(string(out))
		if err == nil && pane == "" {
			err = fmt.Errorf("no pane")
		}
		return pane, err
	}
	var pane, at string
	if _, err := tm("has-session", "-t", "="+name); err != nil {
		if override {
			if _, err := tm("list-sessions"); err != nil {
				return nil, fail(ExitFail, "no_tmux", "no tmux server at %s (SUNSTACK_TMUX_SOCKET)", sock)
			}
		}
		if pane, err = newPane("new-session", "-d", "-s", name, "-n", win); err != nil {
			return nil, fail(ExitFail, "tmux", "could not open the tmux session %s: %v", name, err)
		}
		at = win
		tm("set-option", "-t", "="+name+":", "@sunstack_home", owner)
	} else {
		mark, _ := tm("show-options", "-v", "-t", "="+name+":", "@sunstack_home")
		if strings.TrimSpace(string(mark)) != owner {
			return nil, fail(ExitFail, "home_taken", "the tmux session %s was not made by sunstack for this team; rename or close it, or use --place here or window", name)
		}
		out, _ := tm("list-windows", "-t", "="+name, "-F", "#{window_id}\t#{window_name}")
		windows := map[string]string{}
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if wid, wname, ok := strings.Cut(l, "\t"); ok {
				windows[wname] = wid
			}
		}
		for n := 1; pane == ""; n++ {
			at = win
			if n > 1 {
				at = fmt.Sprintf("%s-%d", win, n)
			}
			wid, exists := windows[at]
			if !exists {
				if pane, err = newPane("new-window", "-d", "-t", "="+name+":", "-n", at); err != nil {
					return nil, fail(ExitFail, "tmux", "could not open window %s in %s: %v", at, name, err)
				}
				break
			}
			if pane, _ = newPane("split-window", "-d", "-t", wid); pane != "" {
				tm("select-layout", "-t", wid, "tiled")
			}
		}
	}
	info, err := tm("display-message", "-p", "-t", pane, "#{socket_path}\t#{pid}")
	f := strings.Split(strings.TrimSpace(string(info)), "\t")
	if err != nil || len(f) != 2 {
		return nil, fail(ExitFail, "tmux", "could not read the tmux server of %s: %v", name, err)
	}
	return &homePane{pane: pane, socket: f[0], server: f[1], at: name + ":" + at}, nil
}

// AttachPlace is where a session's pane is, for sunstack attach.
type AttachPlace struct {
	Socket, Pane, Session string // tmux server, pane, and the tmux session holding it
	Label                 string
}

// FindAttach resolves a session for attach: an agent session's name in
// project p (<id> or <id>_<task>, refused when several match), or any
// session's ID or label from the scan.
func FindAttach(p *Project, t string) (*AttachPlace, error) {
	at := &AttachPlace{Label: t}
	scope := ""
	if p != nil {
		scope = p.HomeScope()
	}
	// A free session by its label (§20.2): it holds no claim, and before its
	// first prompt it has no session ID either.
	pane, sock, label, ferr := FindFree(t, scope)
	switch {
	case ferr == nil:
		at.Socket, at.Pane, at.Label = sock, pane, label
	case strings.Contains(ferr.Error(), "free sessions are called"):
		return nil, ferr
	case strings.HasPrefix(t, "%"):
		// A tmux pane ID (as drive and peek take it), on the default server.
		at.Socket, _ = DefaultSocket()
		at.Pane = t
	case p != nil && !IsSessionID(t) && !strings.HasPrefix(t, "%"):
		id, c, err := p.target(t)
		if err != nil {
			// A session sunstack did not start, named with sunstack name (§46.1).
			if named := panesByLabel(t); len(named) == 1 {
				at.Socket, at.Pane = named[0].socket, named[0].id
				break
			}
			return nil, err
		}
		if c.TmuxPane == "" || c.TmuxSocket == "" || paneGone(c) {
			return nil, fail(ExitFail, "no_pane", "%s is not in a tmux pane sunstack knows", c.Label(id))
		}
		at.Socket, at.Pane, at.Label = c.TmuxSocket, c.TmuxPane, c.Label(id)
	default:
		sessions, _ := ScanSessions()
		var found []*HostSession
		for _, s := range sessions {
			if s.SessionID == t || (s.Label != "" && strings.SplitN(s.Label, "@", 2)[0] == t) || (s.Name != "" && s.Name == t) {
				found = append(found, s)
			}
		}
		switch {
		case len(found) == 0:
			return nil, fail(ExitFail, "not_found", "no session %s on this host", t)
		case len(found) > 1:
			return nil, fail(ExitFail, "ambiguous", "%d sessions are called %s; use a session ID (sunstack team --sessions)", len(found), t)
		case found[0].Pane == "":
			return nil, fail(ExitFail, "no_pane", "session %s runs outside tmux (%s); sunstack reopen moves it into tmux", t, placeOf(found[0]))
		}
		at.Socket, at.Pane = found[0].Socket(), found[0].Pane
	}
	out, err := exec.Command("tmux", "-u", "-S", at.Socket, "display-message", "-p", "-t", at.Pane, "#{session_name}").Output()
	if err != nil {
		return nil, fail(ExitFail, "no_pane", "could not reach pane %s: %v", at.Pane, err)
	}
	at.Session = strings.TrimSpace(string(out))
	return at, nil
}
