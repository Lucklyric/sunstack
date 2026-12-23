package core

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Who runs this command: the user in a terminal, or an agent's CLI session.
// UserOnly, the grant checks, the logs and the commands all ask here.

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
	for _, c := range cliModules {
		for _, k := range c.sessionVars {
			if s := os.Getenv(k); s != "" {
				return CallerID{Agent: true, Tool: c.name, Session: s}
			}
		}
		for _, k := range c.markVars {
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

// TerminalOnly is UserOnly for what gives full control of a terminal: it also
// looks for an agent's CLI above this process, for one whose variables did
// not reach it.
func TerminalOnly(what string) error {
	if err := UserOnly(what); err != nil {
		return err
	}
	for pid, n := os.Getppid(), 0; pid > 1 && n < 12; n++ {
		cmd, done := quick("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid))
		b, err := cmd.Output()
		done()
		up, comm, ok := strings.Cut(strings.TrimSpace(string(b)), " ")
		if err != nil || !ok {
			break
		}
		if c := cliProcess(comm); c != nil {
			return fail(ExitUsage, "user_only", "%s is for the user: this runs under %s", what, c.name)
		}
		pid, _ = strconv.Atoi(up)
	}
	return nil
}
