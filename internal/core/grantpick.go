package core

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
)

// A grant given by picking an option: sunstack grant --ask writes one
// question, the asking session shows it unchanged with its CLI's question
// tool, and the user's pick of the first option gives the grant. The CLI
// reports the pick to a hook: Codex as a submitted prompt in a fixed
// envelope, Claude Code as the question tool's result. Only the exact
// question and the exact option count, in the session that asked.

const (
	grantAllow   = "Allow (Recommended)"
	grantDecline = "Decline"
	// Codex reports the first 512 bytes of a question. A question must be
	// shorter, so text added after it always shows as a difference.
	questionMax = 512
	replyOpen   = "<send_user_message_question_reply>\n"
	replyClose  = "\n</send_user_message_question_reply>"
	questionTag = "Sunstack grant "
)

// GrantOptions are the two options of every grant question, in order.
var GrantOptions = []string{grantAllow, grantDecline}

// picksOn is the user's switch for that CLI (sunstack prompts), off until
// they turn it on.
func picksOn(tool string) bool {
	p := LoadPrompts()
	return tool == "claude" && p.ClaudePicks == "on" || tool == "codex" && p.CodexPicks == "on"
}

// grantQuestion is the text the user answers, on one line: "" when the scope
// is too long for a question, or this CLI's picks are off.
func grantQuestion(p *pendingGrant) string {
	if !picksOn(p.Tool) {
		return ""
	}
	q := fmt.Sprintf("%s%s: may this session %s on %s, for %d hour(s), for the task %q?", questionTag, p.Code, strings.Join(p.Kinds, ", "), strings.Join(p.Targets, ", "), p.Hours, p.Task)
	if slices.Contains(p.Kinds, "resume") {
		q += " Each resume starts a paid model session."
	}
	if q = VisibleControls(q); len(q) >= questionMax || strings.ContainsAny(q, "\n\t") {
		return ""
	}
	return q
}

// QuestionInput is the whole input of the question tool of that CLI.
func QuestionInput(tool, question string) map[string]any {
	if tool == "codex" {
		return map[string]any{"questions": []any{map[string]any{"title": question, "options": []any{grantAllow, grantDecline}}}}
	}
	return map[string]any{"questions": []any{map[string]any{"question": question, "header": "Grant", "multiSelect": false, "options": []any{
		map[string]any{"label": grantAllow, "description": "This session gets the grant, for this task only"},
		map[string]any{"label": grantDecline, "description": "Nothing is granted"},
	}}}}
}

// codexPick reads a submitted prompt as Codex's report of one answered
// question. Codex writes it on three lines; drive types one line only.
func codexPick(prompt string) (question, answer string, ok bool) {
	body, open := strings.CutPrefix(prompt, replyOpen)
	body, closed := strings.CutSuffix(body, replyClose)
	var got []struct {
		Answer, Question string
		QuestionItemID   string `json:"questionItemId"`
	}
	if !open || !closed || json.Unmarshal([]byte(body), &got) != nil || len(got) != 1 || got[0].QuestionItemID == "" {
		return "", "", false
	}
	return got[0].Question, got[0].Answer, true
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

// grantPick decides one answered question. shown is the tool call it came
// from, in Claude Code.
func grantPick(session, tool, question, answer, shown string, pid int) string {
	if !strings.HasPrefix(question, questionTag) {
		return ""
	}
	p := readPending(pendingPath(session))
	if p == nil {
		return "[sunstack] no grant: this session has no pending request (sunstack grant --ask makes one). Nothing changed."
	}
	note := func(event, result, text string) string {
		grantLog(grantLine{Event: event, Session: p.Session, Kind: strings.Join(p.Kinds, ","), Target: strings.Join(p.Targets, " "), Result: result})
		return "[sunstack] " + text
	}
	typed := " The user can still reply \"grant " + p.Code + "\"."
	switch {
	case p.expired():
		os.Remove(pendingPath(session))
		return note("refused", "request_expired", "no grant: the request is older than 10 minutes. Ask again with sunstack grant --ask.")
	case p.Tool != tool || p.Question == "" || question != p.Question:
		return note("refused", "wrong_question", "no grant: the question shown is not the one sunstack grant --ask wrote."+typed)
	case tool == "claude" && (p.Shown == "" || p.Shown != shown):
		return note("refused", "not_shown", "no grant: the question was changed, or held an answer before the user saw it."+typed)
	case answer == grantDecline:
		os.Remove(pendingPath(session))
		return note("refused", "declined", "the user declined: the pending grant request was dropped. Nothing was granted.")
	case answer != grantAllow:
		return note("refused", "no_pick", "no grant: the user did not pick \""+grantAllow+"\"."+typed)
	}
	if os.Remove(pendingPath(session)) != nil {
		return "" // another call of this hook took the request
	}
	g, err := newGrant(session, tool, p.Task, p.Targets, p.Kinds, time.Duration(p.Hours)*time.Hour, pid, "pick")
	if err != nil {
		return "[sunstack] no grant: it could not be recorded."
	}
	return givenLine(g, "by picking \""+grantAllow+"\"")
}
