package core

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// TmuxPlace is a pane with its server's socket and process ID.
type TmuxPlace struct{ Pane, Socket, Server string }

// CodexCaller is CallerPane for a Codex caller whose shell has no tmux
// variables, found once per command; empty for any other caller.
var CodexCaller = sync.OnceValue(func() TmuxPlace {
	if os.Getenv("TMUX") != "" || os.Getenv("TMUX_PANE") != "" {
		return TmuxPlace{}
	}
	if os.Getenv("CODEX_THREAD_ID") == "" && os.Getenv("CODEX_SESSION_ID") == "" {
		return TmuxPlace{}
	}
	pane, socket, server := CallerPane()
	return TmuxPlace{pane, socket, server}
})

// CodexSandboxed reports whether this command runs inside Codex's sandbox,
// which blocks the tmux socket and ps: there it cannot find its own pane.
func CodexSandboxed() bool { return os.Getenv("CODEX_SANDBOX") != "" }

// selfPane is the pane this command runs in, so a session never closes
// its own pane.
func selfPane() string {
	if p := os.Getenv("TMUX_PANE"); p != "" {
		return p
	}
	return CodexCaller().Pane
}

// CallerPane finds the tmux pane this command runs under when its shell has
// no tmux variables: Codex with shell_environment_policy inherit = "core"
// drops TMUX and TMUX_PANE, but its process still runs on the pane's
// terminal. It walks up the parent processes to the first one with a
// terminal and returns that terminal's pane, with its server's socket and
// process ID; all empty when none is found.
func CallerPane() (pane, socket, server string) {
	panes := tmuxPanes()
	if len(panes) == 0 {
		return "", "", ""
	}
	pid := os.Getppid()
	for i := 0; i < 16 && pid > 1; i++ {
		cmd, done := quick("ps", "-o", "ppid=,tty=", "-p", strconv.Itoa(pid))
		b, err := cmd.Output()
		done()
		f := strings.Fields(string(b))
		if err != nil || len(f) != 2 {
			return "", "", ""
		}
		if tty := f[1]; tty != "?" && tty != "??" {
			if p, ok := panes[strings.TrimPrefix(tty, "/dev/")]; ok {
				server, _ = serverPID(p.socket)
				return p.id, p.socket, server
			}
			return "", "", "" // a terminal outside tmux
		}
		// A detached Codex app server can serve unrelated terminals.
		// Its own parent is not evidence about the requesting client.
		cmd, done = quick("ps", "-o", "comm=", "-p", strconv.Itoa(pid))
		program, err := cmd.Output()
		done()
		if err != nil || filepath.Base(strings.TrimSpace(string(program))) == "codex" {
			break
		}
		pid, _ = strconv.Atoi(f[0])
	}
	return "", "", ""
}

// PaneOfSession finds the one tmux pane that runs the Claude Code session or
// Codex thread id, from the host scan. Codex runs a command in its
// app-server daemon, away from the pane's terminal, so CallerPane cannot
// find it there; the scan pairs the thread with its pane instead. It
// returns nothing unless exactly one pane runs id: a wrong pane is worse
// than none.
func PaneOfSession(id string) (pane, socket string) {
	if !IsSessionID(id) || CodexSandboxed() {
		return "", ""
	}
	sessions, notes, issues := scanWithIssues(nil, nil)
	if !ambiguousOnly(notes, issues) {
		return "", ""
	}
	return paneFor(sessions, id)
}

// paneFor picks the one pane in sessions that runs id; none when no pane
// or more than one does.
func paneFor(sessions []*HostSession, id string) (pane, socket string) {
	for _, s := range sessions {
		if s.SessionID != id || s.Pane == "" {
			continue
		}
		if pane != "" || len(s.Dup) > 1 {
			return "", ""
		}
		pane, socket = s.Pane, s.socket
	}
	if socket == "" && pane != "" {
		socket, _ = DefaultSocket()
	}
	return pane, socket
}
