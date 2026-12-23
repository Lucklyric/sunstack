package core

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// codexCallerPlace finds the pane of the thread that calls.
func codexCallerPlace(id, socket, server string) launchTarget {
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
	parent := CallerByProcess()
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
