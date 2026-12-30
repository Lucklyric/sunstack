package core

import (
	"encoding/json"
	"reflect"
	"strings"
)

// How Claude Code is started, resumed, named and asked.

// claudeAccess: Claude Code has no read-only sandbox, and its permission
// modes do not hold (auto mode writes, plan mode ends at a menu that leaves
// it), so read-only gives it only the tools that read and no MCP servers: no
// edit, no write and no shell, which also stops a slash command that writes.
// full-auto accepts edits.
var claudeAccess = map[string]string{
	"read-only": ` --tools "Read,Glob,Grep,WebFetch,WebSearch" --strict-mcp-config`,
	"full-auto": " --permission-mode acceptEdits",
}

func claudeModelFlags(model, effort string) string {
	out := ""
	if model != "" {
		out += " --model '" + model + "'"
	}
	if effort != "" {
		out += " --effort " + effort
	}
	return out
}

// claudeTitleFlag is empty for a Claude Code that lacks the option.
func claudeTitleFlag(name string) string {
	cmd, done := quick("claude", "--help")
	defer done()
	if out, _ := cmd.Output(); !strings.Contains(string(out), "--name <") {
		return ""
	}
	return " --name '" + name + "'"
}

// claudeReadFile: Claude Code takes the file as an @ mention, which it reads
// without asking.
func claudeReadFile(path string) string {
	return "Read @" + path + " and follow the instructions in it."
}

// claudeWithImages: it asks before it opens a picture outside the session's
// folder that a file names, and not for an @ mention.
func claudeWithImages(path string, images []string) string {
	return "Read @" + path + " with the images @" + strings.Join(images, " @") + " and follow the instructions in it."
}

var claudeQuestion = &cliQuestion{
	tool:  "AskUserQuestion",
	shown: true,
	on:    func(p Prompts) bool { return p.ClaudePicks == "on" },
	input: func(question string) map[string]any {
		return map[string]any{"questions": []any{map[string]any{"question": question, "header": "Grant", "multiSelect": false, "options": []any{
			map[string]any{"label": grantAllow, "description": "This session gets the grant, for this task only"},
			map[string]any{"label": grantDecline, "description": "Nothing is granted"},
		}}}}
	},
}

// ToolCall is what Claude Code's hooks say of one use of a tool.
type ToolCall struct {
	ID       string          `json:"tool_use_id"`
	Name     string          `json:"tool_name"`
	Input    json.RawMessage `json:"tool_input"`
	Response json.RawMessage `json:"tool_response"`
}

func (c ToolCall) question() (question string, input map[string]any) {
	var first struct{ Questions []struct{ Question string } }
	if c.Name != "AskUserQuestion" || c.ID == "" || json.Unmarshal(c.Input, &first) != nil || json.Unmarshal(c.Input, &input) != nil {
		return "", nil
	}
	for _, q := range first.Questions {
		if strings.HasPrefix(q.Question, questionTag) {
			return q.Question, input
		}
	}
	return "", nil
}

// QuestionShown is the hook before Claude Code's question tool: it notes
// which call shows this session's pending question, exactly as written and
// with no answer in it. A model can fill in answers; those are not the
// user's, so such a call is never noted.
func QuestionShown(session string, c ToolCall) {
	q, input := c.question()
	p := readPending(pendingPath(session))
	if q == "" || !IsSessionID(session) || p == nil || !picksOn("claude") {
		return
	}
	p.Shown = ""
	if p.Question == q && reflect.DeepEqual(input, QuestionInput("claude", q)) {
		p.Shown = c.ID
	}
	b, _ := json.Marshal(p)
	_ = writeAtomicMode(pendingPath(session), b, 0o600)
}

// QuestionAnswered is the hook after Claude Code's question tool. It returns
// the line for the session, or "" when the question is not a grant's.
func QuestionAnswered(session string, c ToolCall, pid int) string {
	q, _ := c.question()
	if q == "" || !IsSessionID(session) || !picksOn("claude") {
		return ""
	}
	// Closed on anything unknown: a question that timed out says so in a
	// field of its own beside the answers.
	var got map[string]json.RawMessage
	var answers map[string]string
	_ = json.Unmarshal(c.Response, &got)
	_ = json.Unmarshal(got["answers"], &answers)
	answer := answers[q]
	for k, v := range got {
		if k != "questions" && k != "answers" && string(v) != "{}" && string(v) != "null" {
			answer = ""
		}
	}
	if len(answers) != 1 {
		answer = ""
	}
	return grantPick(session, "claude", q, answer, c.ID, pid)
}
