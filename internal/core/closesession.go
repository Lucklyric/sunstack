package core

import (
	"os/exec"
	"strconv"
	"strings"
)

// CloseResult is a session's pane closed for another host's request.
type CloseResult struct {
	Schema  int    `json:"schema"`
	Result  string `json:"result"` // closed
	Session string `json:"session"`
	Tool    string `json:"tool"`
	Pane    string `json:"pane"`
	Where   string `json:"where,omitempty"`
}

// CloseSession closes the tmux pane of one running session of this host for
// a request from another host, as sunstack kill closes one here: at once,
// whatever the session is doing, so unsaved work in it is lost. The checks
// are kill's own, made on a look by this call: the session must run
// (not_running), in a tmux pane that is proven to be that session alone
// (no_pane, two_panes, pane_not_proven), the pane must still run its CLI
// (changed), and it is never the pane this command runs in (self). A session
// that works as an agent is not closed for another host: it ends with a
// shutdown message on its own host (agent_session). The record stays, so
// the session can be resumed again.
func CloseSession(sid string) (*CloseResult, error) {
	if !IsSessionID(sid) {
		return nil, fail(ExitUsage, "usage", "a close names one session by its session ID")
	}
	host := LocalHostName()
	d, err := SessionRead(sid, false, true)
	if err != nil || d.State == "not_running" || d.Pane == "" {
		if r, e := closeUnconfirmed(sid); r != nil || e != nil {
			return r, e
		}
	}
	if err != nil {
		return nil, err
	}
	var socket string
	if d.live != nil {
		socket = d.live.socket
	}
	switch {
	case d.State == "not_running":
		return nil, fail(ExitFail, "not_running", "session %s does not run on %s, so it has no pane to close", sid, host)
	case d.Agent != "":
		return nil, fail(ExitFail, "agent_session", "session %s works as %s on %s: an agent session ends with a shutdown message, which does not cross hosts. On %s: sunstack dismiss %s", sid, d.Agent, host, host, orElse(d.Label, d.Agent))
	case d.Pane == "":
		return nil, fail(ExitFail, "no_pane", "session %s is in no tmux pane sunstack knows on %s; nothing closed. Close it there", sid, host)
	case d.Reach != "now" || socket == "":
		return nil, fail(ExitFail, orElse(d.ReachReason, "no_pane"), "pane %s is not proven to be session %s alone; nothing closed. %s", d.Pane, sid, d.ReachFix)
	case selfPane() == d.Pane:
		return nil, fail(ExitUsage, "self", "session %s runs the command that closes it; nothing closed", sid)
	case !paneRunsTool(socket, d.Pane, d.Tool):
		return nil, fail(ExitFail, "changed", "pane %s no longer runs %s for session %s; nothing closed", d.Pane, d.Tool, sid)
	}
	if err := exec.Command("tmux", TmuxArgs(socket, "kill-pane", "-t", d.Pane)...).Run(); err != nil {
		return nil, fail(ExitFail, "tmux", "could not close pane %s: %v", d.Pane, err)
	}
	return &CloseResult{Schema: 1, Result: "closed", Session: d.ID, Tool: d.Tool, Pane: d.Pane, Where: d.Where}, nil
}

// unconfirmedMark is set on a pane a resume opened when the session was not
// confirmed there: the session ID and the process ID of the CLI in it.
const unconfirmedMark = "@sunstack_unconfirmed"

// closeUnconfirmed closes the pane a resume of sid opened and could not
// confirm, for a session that shows as not running: for example one that
// waits at a first screen. The pane is the one with the mark for sid whose
// CLI process is still the marked one, and never the caller's own. No such
// pane: nil, nil.
func closeUnconfirmed(sid string) (*CloseResult, error) {
	socket, _ := DefaultSocket()
	out, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id} #{"+unconfirmedMark+"}")
	if err != nil {
		return nil, nil
	}
	for _, row := range paneRows(out) {
		f := strings.Fields(row)
		if len(f) != 3 || f[1] != sid {
			continue
		}
		for _, tool := range []string{"codex", "claude"} {
			if pid, _, ok := paneToolProc(socket, f[0], tool); !ok || strconv.Itoa(pid) != f[2] {
				continue
			}
			if selfPane() == f[0] {
				return nil, fail(ExitUsage, "self", "session %s runs the command that closes it; nothing closed", sid)
			}
			if err := exec.Command("tmux", TmuxArgs(socket, "kill-pane", "-t", f[0])...).Run(); err != nil {
				return nil, fail(ExitFail, "tmux", "could not close pane %s: %v", f[0], err)
			}
			return &CloseResult{Schema: 1, Result: "closed", Session: sid, Tool: tool, Pane: f[0], Where: "the pane a resume opened and did not confirm"}, nil
		}
	}
	return nil, nil
}

// CloseUnconfirmed is closeUnconfirmed for the host that ran the resume.
func CloseUnconfirmed(sid string) (*CloseResult, error) { return closeUnconfirmed(sid) }

func orElse(s, d string) string {
	if s != "" {
		return s
	}
	return d
}
