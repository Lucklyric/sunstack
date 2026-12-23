package core

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// LaunchLocation reports the resulting pane on its actual server. A
// successful fallback carries a reason without turning a start into an error.
type LaunchLocation struct {
	Pane   string `json:"pane"`
	Where  string `json:"where"`
	Reason string `json:"reason,omitempty"`
	Window string `json:"window,omitempty"`
}

func launchLocation(socket, pane, reason string) LaunchLocation {
	result := LaunchLocation{Pane: pane, Reason: reason}
	out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pane_id}\t#{session_name}:#{window_index}.#{pane_index}\t#{session_name}:#{window_name}")
	f := strings.SplitN(strings.TrimSuffix(string(out), "\n"), "\t", 3)
	if err == nil && len(f) == 3 && f[0] == pane {
		result.Where, result.Window = VisibleControls(f[1]), VisibleControls(f[2])
	}
	return result
}

type launchTarget struct {
	TmuxPlace
	place, reason, session string
	window                 string // the window's name, for place session
}

var tmuxNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

// sessionTarget is --place session:<name>: a new window in the tmux session
// name on the caller's own server, which is made when it does not exist.
// The caller's server must be proven; there is no other place to fall to.
func sessionTarget(socket, server, caller, place, window string) (launchTarget, error) {
	name := strings.TrimPrefix(place, "session:")
	if !tmuxNameRe.MatchString(name) || window != "" && !tmuxNameRe.MatchString(window) {
		return launchTarget{}, fail(ExitUsage, "usage", "--place session:<name> and --window-name take up to 40 letters, digits, - and _, starting with a letter or digit")
	}
	if strings.HasPrefix(name, "ss-") {
		return launchTarget{}, fail(ExitUsage, "reserved", "tmux sessions named ss-... are the homes sunstack makes itself (--place team); choose another name")
	}
	t := placement(socket, server, caller, "here")
	if t.Socket == "" || t.Server == "" {
		return launchTarget{}, fail(ExitFail, "caller_unknown", "--place session:%s opens on the tmux server this command runs in, and that server could not be verified; run it from a pane inside tmux", name)
	}
	return launchTarget{TmuxPlace: TmuxPlace{Socket: t.Socket, Server: t.Server}, place: "session", session: name, window: window}, nil
}

// openSession opens the window of a session place and gives its pane.
func (t launchTarget) openSession(cwd, slug string) (string, string, error) {
	if pid, ok := serverPID(t.Socket); !ok || pid != t.Server {
		return "", "", fail(ExitFail, "changed", "the tmux server changed while placing the session")
	}
	args := []string{"new-window", "-d", "-t", "=" + t.session + ":"}
	if _, err := quickTmux(t.Socket, "has-session", "-t", "="+t.session); err != nil {
		args = []string{"new-session", "-d", "-s", t.session, "-x", "160", "-y", "48"}
	}
	args = append(args, "-P", "-F", "#{pane_id}", "-c", cwd, "-e", "PATH="+os.Getenv("PATH"))
	if t.window != "" {
		slug = t.window
	}
	if slug != "" {
		args = append(args, "-n", slug)
	}
	out, err := quickTmux(t.Socket, args...)
	if pane := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(pane, "%") {
		return pane, "window", nil
	}
	return "", "", fail(ExitFail, "tmux", "could not open a window in the tmux session %s", t.session)
}

// A CLI that runs its commands in a shared process can hand them the
// terminal of a different session. The caller's place is then found from its
// session, even when TMUX_PANE is populated.
func placement(socket, server, caller, place string) launchTarget {
	if place == "team" {
		return launchTarget{place: "team"}
	}
	if place == "" {
		place = "here"
	}
	unknown := launchTarget{place: "team", reason: "caller_unknown"}
	for _, name := range CLINames() {
		c := cliOf(name)
		id, same := c.callerSession()
		if c.callerPlace == nil || id == "" {
			continue
		}
		if !IsSessionID(id) || !same {
			return unknown
		}
		if socket == "" {
			socket, _ = DefaultSocket()
		}
		pid, ok := serverPID(socket)
		if !ok || server != "" && server != pid {
			return unknown
		}
		origin := c.callerPlace(id, socket, pid)
		if origin.Pane == "" {
			if origin.session == "" {
				return unknown
			}
			origin.place, origin.reason = "window", unknown.reason
		} else {
			origin.place = place
		}
		return origin
	}
	if socket == "" || !strings.HasPrefix(caller, "%") {
		return unknown
	}
	out, err := quickTmux(socket, "display-message", "-p", "-t", caller, "#{pid} #{pane_id}")
	f := strings.Fields(string(out))
	if err != nil || len(f) != 2 || f[1] != caller || server != "" && f[0] != server {
		return unknown
	}
	return launchTarget{TmuxPlace: TmuxPlace{caller, socket, f[0]}, place: place}
}

// nearTarget resolves spawn --near: the live pane of the named session, on
// the tmux server the new session may open on. It refuses when the session
// has no live pane, runs on another tmux server, or its pane is too small
// to split. The split itself happens in open, after every other check.
func nearTarget(p *Project, near, callerSocket string, defaultOnly bool) (launchTarget, error) {
	if strings.HasPrefix(near, "%") {
		return launchTarget{}, fail(ExitUsage, "usage", "--near takes a session (its label, name or session ID), not a tmux pane ID")
	}
	at, err := FindAttach(p, near)
	if err != nil {
		return launchTarget{}, err
	}
	if callerSocket != "" && !sameSocket(callerSocket, at.Socket) || defaultOnly && !onDefaultServer(at.Socket) {
		return launchTarget{}, fail(ExitFail, "other_server", "%s runs on another tmux server; --near opens a pane only on this one", near)
	}
	t := launchTarget{TmuxPlace: TmuxPlace{Pane: at.Pane, Socket: at.Socket}, place: "near"}
	c, server, err := nearPane(at.Socket, at.Pane, near)
	if err != nil {
		return launchTarget{}, err
	}
	t.Server = server
	if c.direction() == "" {
		return launchTarget{}, nearRoom(near, c)
	}
	return t, nil
}

func nearPane(socket, pane, near string) (splitCandidate, string, error) {
	out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pid} #{pane_id} #{pane_dead} #{pane_width} #{pane_height} #{window_zoomed_flag} #{session_name}")
	f := strings.Fields(string(out))
	if err == nil && len(f) == 7 && f[6] == HiddenSession {
		return splitCandidate{}, "", fail(ExitFail, "hidden", "the pane of %s is hidden: sunstack tmux undo %s brings it back", near, pane)
	}
	if err != nil || len(f) < 7 || f[1] != pane || f[2] != "0" {
		return splitCandidate{}, "", fail(ExitFail, "no_pane", "%s has no live tmux pane to open beside", near)
	}
	c := splitCandidate{id: pane, zoomed: f[5] != "0"}
	c.w, _ = strconv.Atoi(f[3])
	c.h, _ = strconv.Atoi(f[4])
	return c, f[0], nil
}

func nearRoom(near string, c splitCandidate) *Error {
	if c.zoomed {
		return fail(ExitFail, "no_room", "the window of %s is zoomed; unzoom it, or leave out --near", near)
	}
	return fail(ExitFail, "no_room", "the pane of %s is %dx%d, too small to split (it needs %d columns, or %d rows); leave out --near, or make room there", near, c.w, c.h, 2*minPaneCols+1, 2*minPaneRows+1)
}

// splitNear splits the named session's own pane, never another one.
func (t launchTarget) splitNear(cwd string) (string, string, error) {
	c, server, err := nearPane(t.Socket, t.Pane, t.Pane)
	if err != nil {
		return "", "", err
	}
	if server != t.Server {
		return "", "", fail(ExitFail, "changed", "the tmux server changed while placing the session")
	}
	if c.direction() == "" {
		return "", "", nearRoom(t.Pane, c)
	}
	out, err := quickTmux(t.Socket, "split-window", c.direction(), "-t", t.Pane, "-d", "-P", "-F", "#{pane_id}", "-c", cwd, "-e", "PATH="+os.Getenv("PATH"))
	if pane := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(pane, "%") {
		return pane, "near", nil
	}
	return "", "", fail(ExitFail, "tmux", "could not split pane %s", t.Pane)
}

func (t launchTarget) open(cwd, slug string) (string, string, error) {
	if t.place == "near" {
		return t.splitNear(cwd)
	}
	if t.place == "session" {
		return t.openSession(cwd, slug)
	}
	if t.Pane != "" {
		return openNear(t.Socket, t.Pane, t.place, cwd, slug)
	}
	if t.session == "" {
		return "", "", fail(ExitFail, "no_pane", "no verified tmux destination")
	}
	args := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", t.session + ":", "-c", cwd, "-e", "PATH=" + os.Getenv("PATH")}
	if slug != "" {
		args = append(args, "-n", slug)
	}
	b, err := quickTmux(t.Socket, args...)
	if pane := strings.TrimSpace(string(b)); err == nil && strings.HasPrefix(pane, "%") {
		return pane, "window", nil
	}
	return "", "", fail(ExitFail, "tmux", "could not open window in the recorded session")
}
