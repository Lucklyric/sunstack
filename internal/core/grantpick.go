package core

import (
	"fmt"
	"os"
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
	questionTag = "Sunstack grant "
)

// GrantOptions are the two options of every grant question, in order.
var GrantOptions = []string{grantAllow, grantDecline}

// picksOn is the user's switch for that CLI (sunstack prompts), off until
// they turn it on.
func picksOn(tool string) bool {
	q := cliOf(tool).question
	return q != nil && q.on(LoadPrompts())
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
	if q := cliOf(tool).question; q != nil {
		return q.input(question)
	}
	return nil
}

// QuestionTool is that tool's name, empty for a CLI with none.
func QuestionTool(tool string) string {
	if q := cliOf(tool).question; q != nil {
		return q.tool
	}
	return ""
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
	case cliOf(tool).question.shown && (p.Shown == "" || p.Shown != shown):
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
