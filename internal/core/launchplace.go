package core

import (
	"os"
	"strconv"
	"strings"
	"time"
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
}

// An app server can inherit the terminal of a different Codex client.
// Resolve its thread independently, even when TMUX_PANE is populated.
func placement(socket, server, caller, place string) launchTarget {
	if place == "team" {
		return launchTarget{place: "team"}
	}
	if place == "" {
		place = "here"
	}
	unknown := launchTarget{place: "team", reason: "caller_unknown"}
	id, old := os.Getenv("CODEX_THREAD_ID"), os.Getenv("CODEX_SESSION_ID")
	if id == "" {
		id = old
	}
	if id != "" {
		if !IsSessionID(id) || old != "" && old != id {
			return unknown
		}
		if socket == "" {
			socket, _ = DefaultSocket()
		}
		pid, ok := serverPID(socket)
		if !ok || server != "" && server != pid {
			return unknown
		}
		origin := codexOrigin(id, socket, pid)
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

func codexOrigin(id, socket, server string) launchTarget {
	target := launchTarget{TmuxPlace: TmuxPlace{Socket: socket, Server: server}}
	r := readRan(id)
	loc := r.Place
	// A saved window still identifies a session after its pane disappears.
	// Names alone can be reused, including after a server restart.
	if loc != nil && !loc.Missing && loc.Tool == "codex" && loc.sameServer(socket, server) && loc.WindowID != "" {
		b, err := quickTmux(socket, "list-windows", "-a", "-F", "#{session_id}\t#{session_name}\t#{window_id}")
		if err == nil {
			for _, row := range paneRows(b) {
				f := strings.Split(row, "\t")
				if len(f) == 3 && f[1] == loc.Session && f[2] == loc.WindowID {
					target.session = f[0]
				}
			}
		}
	}
	panes := tmuxPanes()
	// Use the same pairing as the session tree. The rollout must name
	// the caller's exact thread, with only one matching foreground CLI.
	confirmed := map[string]int{}
	conflicting := map[string]bool{}
	if codexScanned() {
		pool, err := readCodexPool()
		if err != nil {
			return target
		}
		cfg, err := LoadLaunch()
		if err != nil {
			return target
		}
		pool.homes = cfg.codexHomes()
		pool.matchRecorded(panes)
		for _, w := range pool.windows {
			if w.conflict || w.unreadable {
				conflicting[w.tty] = true
			}
			// An unreadable shared writer could hide a second candidate.
			if w.rollout == "" && len(pool.failed) != 0 {
				continue
			}
			path, ambiguous := pool.pair(w)
			if ambiguous || path == "" {
				continue
			}
			if !inCodexHomes(path, pool.homes) || transcriptID("codex", path) != id {
				conflicting[w.tty] = true
				continue
			}
			if len(confirmed) > 0 {
				return launchTarget{}
			}
			confirmed[w.tty] = w.pid
		}
	}
	// A command with a controlling terminal can prove the session directly.
	// Never walk through a detached daemon to its launcher's terminal.
	direct := processTTY(os.Getpid())
	parent := CodexCaller()
	for tty, p := range panes {
		labelled := target.session != "" && p.id == r.Pane && r.Name != "" && p.label == r.Name
		if !sameSocket(socket, p.socket) || p.server != server || conflicting[tty] {
			continue
		}
		if direct == "" && parent.Pane == p.id && parent.Server == server && sameSocket(parent.Socket, socket) {
			direct = tty
		}
		resume := strings.HasPrefix(p.resume, id+" ")
		if !labelled && !resume && confirmed[tty] == 0 && direct != tty {
			continue
		}
		pid, started, ok := paneToolProc(socket, p.id, "codex")
		if ok && !resume && strings.HasSuffix(p.resume, " "+strconv.Itoa(pid)) {
			continue
		}
		match := direct != "" && tty == direct || ok && (confirmed[tty] == pid || p.resume == id+" "+strconv.Itoa(pid))
		if ok && labelled && !match {
			seen, err := time.Parse(time.RFC3339, loc.Seen)
			_, marked, _ := strings.Cut(p.launcher, " ")
			match = err == nil && !started.IsZero() && (marked == "" && seen.After(started) || marked == strconv.Itoa(pid) && !seen.Before(started))
		}
		if match {
			if target.Pane != "" {
				return launchTarget{}
			}
			target.Pane = p.id
		}
	}
	return target
}

func (t launchTarget) open(cwd, slug string) (string, string, error) {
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
