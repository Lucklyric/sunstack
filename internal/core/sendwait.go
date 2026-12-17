package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SendWait hands a message already in an agent's inbox to one of its live
// sessions the way drive hands a prompt to a free session: it types the check
// skill's command into the session's input box (waiting for a turn that is
// running to end first), follows the turn that command starts, and returns
// its reply. The message, its take and its done reply still go through the
// inbox, so the board and the ledger record the work as for any message.
// session names one session of the agent, or is empty for its most recently
// active one.
func (p *Project) SendWait(id, session, msgID, msgType string, timeout time.Duration, sender *SessionLink) (*DriveResult, error) {
	if timeout <= 0 {
		timeout = driveTimeout
	}
	claims, err := p.Claims(id)
	if err != nil || len(claims) == 0 {
		return nil, fail(ExitWait, "not_reached", "the message waits in %s's inbox; it has no live session to wait for (sunstack spawn starts one)", id)
	}
	sort.Slice(claims, func(i, j int) bool { return claims[i].LastContact > claims[j].LastContact })
	sc := &scanCache{}
	var c *Live
	why := ""
	for _, cl := range claims {
		if session != "" && cl.Label(id) != session {
			continue
		}
		if cl.TmuxPane == "" || cl.TmuxSocket == "" || !sameServer(cl) || !paneRunsTool(cl.TmuxSocket, cl.TmuxPane, cl.Tool) {
			why = cl.Label(id) + " runs in no tmux pane here"
			continue
		}
		if h := claimPaneHeld(cl, sc); h != "" {
			why = cl.Label(id) + ": " + h
			continue
		}
		c = cl
		break
	}
	if c == nil {
		if why == "" {
			why = "no session of " + id + " has a live Claude Code or Codex pane here"
		}
		return nil, fail(ExitWait, "not_reached", "the message waits in the inbox and shows at the session's next prompt; nothing to wait for (%s)", why)
	}
	sender.messaged(c.Session)
	label, socket, pane, tool := c.Label(id), c.TmuxSocket, c.TmuxPane, c.Tool
	res := &DriveResult{Pane: pane, Tool: tool}
	prompt := NudgePrompt(tool, &Message{Type: msgType})

	// A turn already running: the check goes in once it has ended. No lock
	// is held while waiting, so other senders are not turned away meanwhile.
	if path := paneTranscript(socket, pane, tool); path != "" {
		tr := &transcript{tool: tool, path: path}
		if err := tr.recent(); err != nil {
			return nil, err
		}
		tr.settle(socket, pane)
		if tr.started && !tr.ended {
			tr.pin = true
			if err := follow(tr, socket, pane, timeout); err != nil {
				holdOnBlock(err, socket, pane, tool, label, held{Stage: "held", Text: prompt, Line: prompt})
				if e, ok := err.(*Error); ok && e.Reason == "timeout" {
					e.Msg += "; the message waits in the inbox and shows at the session's next prompt"
				}
				return nil, err
			}
			// That turn may have checked the inbox itself and handled the
			// message: then its reply is the answer, and no check is typed.
			if m := p.findMessage(msgID); m != nil && m.State != "pending" {
				if m.State == "acked" {
					for _, reply := range p.allMessages() {
						if reply.ReplyTo == msgID && reply.From == id && reply.To == m.From &&
							(reply.Type == "done" || m.Type == "question" && reply.Type == "fyi") {
							res.Status, res.Reply = "done", reply.Body
							res.Note = "reply linked to message " + msgID
							return res, nil
						}
					}
				}
				if m.State != "taken" || m.takenBy != c.Token {
					return nil, fail(ExitWait, "unconfirmed", "message %s is %s but the reply cannot be attributed to this turn; check the inbox, do not resend", msgID, m.State)
				}
				res.Status, res.Reply = tr.how, strings.Join(tr.reply, "\n\n")
				res.Note = "the turn that was running took the message; its reply follows"
				return res, nil
			}
		}
	}
	// The locks cover only the typing, as for a nudge and a drive.
	unlock, lerr := p.lock("_nudge_" + id)
	if lerr != nil {
		return nil, fail(ExitClaim, "busy", "another nudge to %s is in progress; the message waits in the inbox", id)
	}
	if err := os.MkdirAll(filepath.Join(Home(), "locks"), 0o700); err != nil {
		unlock()
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	dunlock, derr := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if derr != nil {
		unlock()
		return nil, fail(ExitClaim, "busy", "another sunstack command is typing into pane %s", pane)
	}
	markNudged(p.nudgedPath(id, c.Token))
	tr, note, stage, err := sendPrompt(socket, pane, tool, prompt, label)
	dunlock()
	unlock()
	res.Note = note
	if err != nil {
		if stage != "sent" {
			os.Remove(p.nudgedPath(id, c.Token))
		}
		holdOnBlock(err, socket, pane, tool, label, held{Stage: stage, Text: prompt, Line: prompt})
		return res, err
	}
	clearHeld(socket, pane)
	p.LogEvent("nudge", label, "wait")
	r, err := finish(res, tr, socket, pane, label, timeout)
	holdOnBlock(err, socket, pane, tool, label, held{Stage: "sent", Text: prompt, Line: prompt})
	return r, err
}
