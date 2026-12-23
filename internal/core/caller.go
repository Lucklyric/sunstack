package core

import (
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Who runs this command: the user in a terminal, or an agent's CLI session.
// UserOnly, the grant checks, the logs and the commands all ask here.

// callerCLIs has one entry per CLI: its name, the variables that hold its
// session's ID, and the ones that only say that it runs the command.
var callerCLIs = []struct {
	name           string
	session, marks []string
}{
	{"claude", []string{"CLAUDE_CODE_SESSION_ID"}, []string{"CLAUDECODE"}},
	// Codex sets CODEX_THREAD_ID for every command; older builds may have
	// used CODEX_SESSION_ID.
	{"codex", []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID"}, nil},
	// Antigravity: the names are in its binary. That it sets them for the
	// commands it runs is not proven.
	{"agy", []string{"ANTIGRAVITY_CONVERSATION_ID"}, []string{"ANTIGRAVITY_AGENT"}},
}

// CallerID is the caller. The zero value is the user.
type CallerID struct {
	Agent   bool   // an agent's session, known or not
	Tool    string // its CLI, "" when only the pane says it is one
	Session string // its session ID, "" when unknown
}

// By is the caller in a log: user, agent (with Tool and Session beside it),
// or agent:unknown.
func (c CallerID) By() string {
	switch {
	case !c.Agent:
		return "user"
	case c.Session == "":
		return "agent:unknown"
	}
	return "agent"
}

// CallerCLI is the CLI session this command's variables name.
func CallerCLI() CallerID {
	for _, c := range callerCLIs {
		for _, k := range c.session {
			if s := os.Getenv(k); s != "" {
				return CallerID{Agent: true, Tool: c.name, Session: s}
			}
		}
		for _, k := range c.marks {
			if os.Getenv(k) != "" {
				return CallerID{Agent: true, Tool: c.name}
			}
		}
	}
	return CallerID{}
}

// Caller is CallerCLI, or an unknown agent in a tmux pane Sunstack recorded
// for a session. It stops agents acting on their own; it is not a boundary
// against another process of the same user.
func Caller() CallerID {
	c := CallerCLI()
	pane := os.Getenv("TMUX_PANE")
	if c.Agent || pane == "" {
		return c
	}
	socket := strings.SplitN(os.Getenv("TMUX"), ",", 2)[0]
	for _, opt := range []string{"@sunstack", "@sunstack_launch"} {
		out, _ := exec.Command("tmux", TmuxArgs(socket, "show-options", "-p", "-v", "-t", pane, opt)...).Output()
		if strings.TrimSpace(string(out)) != "" {
			return CallerID{Agent: true}
		}
	}
	return c
}

// callerVar reports whether a variable names a CLI session: a pane started
// from one must not inherit it.
func callerVar(name string) bool {
	for _, c := range callerCLIs {
		if slices.Contains(c.session, name) || slices.Contains(c.marks, name) {
			return true
		}
	}
	return false
}
