package core

import (
	"regexp"
	"strings"
)

// sunstack peek <session> --chat: a session's recent conversation from its
// transcript, for a session with no pane or a closed one. Only the prompts
// the user typed and the text of the replies: no thinking, tool calls, tool
// results or what the CLI adds as the user's (reminders, commands and their
// output, compaction summaries, side chains).

// ChatTurn is one prompt (role user) or one reply text (role assistant).
type ChatTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
	At   string `json:"at,omitempty"` // when, as its record has it
}

// chatTail is how much of a transcript's end is read.
const chatTail = 512 << 10

// injected is a user text the CLI wrote, not the user: it starts with a tag.
var injected = regexp.MustCompile(`^\s*<[a-z_-]+>`)

// ChatTurns reads the last n turns of a transcript's end. A turn is one
// prompt and the replies after it, a prompt with no reply yet too; replies
// whose prompt is before the part read count only when fewer than n turns
// are there.
func ChatTurns(path, tool string, n int) []ChatTurn {
	b := tail(path, chatTail)
	turns := turnsOf(tool, b)
	if n > 0 {
		prompts := 0
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].Role == "user" {
				if prompts++; prompts == n {
					turns = turns[i:]
					break
				}
			}
		}
	}
	for i := range turns {
		turns[i].Text = maskTokens(turns[i].Text)
	}
	return turns
}

// turnsOf are the prompts and replies in a part of a record, none for a CLI
// whose records Sunstack cannot read.
func turnsOf(tool string, b []byte) []ChatTurn {
	if f := cliOf(tool).turns; f != nil {
		return f(b)
	}
	return nil
}

// findTranscript finds a session's transcript on this host by its ID.
func findTranscript(sid string) (path, tool string) {
	for _, name := range readCLIs() {
		if f := cliOf(name).record; f != nil {
			if p := f(sid); p != "" {
				return p, name
			}
		}
	}
	return "", ""
}

// SessionChat resolves a session on this host, open or closed, and reads its
// last n turns: a session ID, a session's name or label, or an agent session
// of project p.
func SessionChat(p *Project, target string, n int) (sid, tool string, turns []ChatTurn, err error) {
	path := ""
	if IsSessionID(target) {
		sid = target
		path, tool = findTranscript(sid)
	} else {
		sessions, _ := ScanSessions()
		var found []*HostSession
		for _, s := range sessions {
			if (s.Label != "" && strings.SplitN(s.Label, "@", 2)[0] == target) || (s.Name != "" && s.Name == target) {
				found = append(found, s)
			}
		}
		switch {
		case len(found) > 1:
			return "", "", nil, fail(ExitFail, "ambiguous", "%d sessions are called %s; use a session ID", len(found), target)
		case len(found) == 1:
			sid, tool, path = found[0].SessionID, found[0].Tool, found[0].Transcript
		case p != nil:
			id, c, terr := p.target(target)
			if terr != nil {
				return "", "", nil, terr
			}
			if c.Session == "" {
				return "", "", nil, fail(ExitFail, "no_session", "%s has no session ID yet", c.Label(id))
			}
			sid = c.Session
			path, tool = findTranscript(sid)
		default:
			return "", "", nil, fail(ExitFail, "not_found", "no session %s on this host", target)
		}
	}
	if path == "" {
		return "", "", nil, fail(ExitFail, "not_found", "no transcript for session %s on this host", target)
	}
	return sid, tool, ChatTurns(path, tool, n), nil
}
