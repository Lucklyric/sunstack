package core

import (
	"os/exec"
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

func orElse(s, d string) string {
	if s != "" {
		return s
	}
	return d
}
