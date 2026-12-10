package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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
	var turns []ChatTurn
	if tool == "codex" {
		turns = codexTurns(b)
	} else {
		turns = claudeTurns(b)
	}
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

func claudeTurns(b []byte) []ChatTurn {
	var turns []ChatTurn
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e struct {
			Type      string `json:"type"`
			Meta      bool   `json:"isMeta"`
			Sidechain bool   `json:"isSidechain"`
			Compact   bool   `json:"isCompactSummary"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(l, &e) != nil || (e.Type != "user" && e.Type != "assistant") || e.Meta || e.Sidechain || e.Compact {
			continue
		}
		var texts []string
		var s string
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &s) == nil {
			texts = append(texts, s)
		} else if json.Unmarshal(e.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type == "text" && p.Text != "" {
					texts = append(texts, p.Text)
				}
			}
		}
		for _, t := range texts {
			if strings.TrimSpace(t) == "" || (e.Type == "user" && injected.MatchString(t)) {
				continue
			}
			turns = append(turns, ChatTurn{Role: e.Type, Text: strings.TrimSpace(t)})
		}
	}
	return turns
}

// codexTurns reads Codex's user and agent messages; builds that record them
// only as response items are read from those.
func codexTurns(b []byte) []ChatTurn {
	var events, items []ChatTurn
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Message string `json:"message"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		add := func(list *[]ChatTurn, role, text string) {
			if text = strings.TrimSpace(text); text != "" && !(role == "user" && injected.MatchString(text)) {
				*list = append(*list, ChatTurn{Role: role, Text: text})
			}
		}
		switch {
		case e.Type == "event_msg" && e.Payload.Type == "user_message":
			add(&events, "user", e.Payload.Message)
		case e.Type == "event_msg" && e.Payload.Type == "agent_message":
			add(&events, "assistant", e.Payload.Message)
		case e.Type == "response_item" && e.Payload.Type == "message":
			for _, c := range e.Payload.Content {
				switch {
				case e.Payload.Role == "user" && c.Type == "input_text":
					add(&items, "user", c.Text)
				case e.Payload.Role == "assistant" && c.Type == "output_text":
					add(&items, "assistant", c.Text)
				}
			}
		}
	}
	if len(events) > 0 {
		return events
	}
	return items
}

// codexHome is $CODEX_HOME, else ~/.codex.
func codexHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".codex")
}

// findTranscript finds a session's transcript on this host by its ID: a
// Claude Code one in any config folder, else a Codex rollout.
func findTranscript(sid string) (path, tool string) {
	if t := claudeTranscriptIn("", sid); t != "" {
		return t, "claude"
	}
	if m, _ := filepath.Glob(filepath.Join(codexHome(), "sessions", "*", "*", "*", "rollout-*-"+sid+".jsonl")); len(m) > 0 {
		return m[0], "codex"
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
