package core

import "time"

// ResumeTextLost ends the refusal of a resume that was not confirmed when a
// text came with it: no message is stored before the session runs.
const ResumeTextLost = "The text was not delivered and no message was stored: send it again once the session runs"

// ResumeDeliver gives a session that Reopen just started its message. A
// session with no agent gets the text as drive types a prompt. An agent
// session keeps its identity: the message goes into its inbox as always,
// and the check line is what is typed. wait follows the turn and returns
// its reply. callerSocket and callerPane are the caller's own pane, if any.
func ResumeDeliver(r *ReopenResult, o SendOptions, wait bool, timeout time.Duration, callerSocket, callerPane string, driver *SessionLink) (msgID string, dr *DriveResult, err error) {
	drive := DriveOptions{Target: r.Pane, Text: o.Body, NoWait: !wait, Timeout: timeout, Socket: r.Socket, Driver: driver}
	if r.Socket == callerSocket {
		drive.Pane = callerPane
	}
	var team *Project
	if r.Agent != "" {
		if team, err = FindProject(r.TeamRoot); err != nil {
			return "", nil, err
		}
		o.To, o.NoNudge, o.From = r.Agent, true, ""
		sent, err := team.Send(o)
		if err != nil {
			return "", nil, err
		}
		typ := o.Type
		if typ == "" {
			typ = "fyi"
		}
		msgID = sent.ID
		drive.Text, drive.AllowAgent = NudgePrompt(r.Tool, &Message{Type: typ}), true
	}
	dr, err = Drive(team, drive)
	return msgID, dr, err
}
