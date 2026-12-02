package core

import (
	"regexp"
	"strings"
)

// Task briefs (design §16.1): a message of type task carries labeled lines,
// so the receiver knows the outcome, its limits and how to prove it without
// asking. A brief with a missing required label is refused at the door.

// BriefLabels are the labels every task brief needs.
var BriefLabels = []string{"Goal", "Scope", "Done when", "Verify", "Report"}

// briefLabelRe matches any brief label, required or optional, at a line
// start: "Goal: text", "**Goal:** text" or "**Goal**: text".
var briefLabelRe = regexp.MustCompile(`(?i)^(?:\*\*)?(goal|scope|done when|verify|report|context|timebox|not)(?:\*\*)?:(?:\*\*)?(.*)$`)

// briefHeadingRe matches a label as a Markdown heading: "## Goal",
// "# Goal:" or "### Scope: core".
var briefHeadingRe = regexp.MustCompile(`(?i)^#{1,6}\s+(?:\*\*)?(goal|scope|done when|verify|report|context|timebox|not)(?:\*\*)?(?:\s*:(.*))?$`)

// briefFields reads a brief's labels and the first text under each. A
// label's text is on its own line, or on the lines below it up to the next
// label or heading; blank lines between them are skipped.
func briefFields(body string) map[string]string {
	have := map[string]string{}
	cur := ""
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		l = strings.TrimRight(l, " \t")
		m := briefLabelRe.FindStringSubmatch(l)
		if m == nil {
			m = briefHeadingRe.FindStringSubmatch(l)
		}
		if m != nil {
			cur = strings.ToLower(m[1])
			if t := strings.TrimSpace(m[2]); t != "" && have[cur] == "" {
				have[cur] = t
			}
			continue
		}
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			continue // a blank line between a label and its block
		case strings.HasPrefix(t, "#"):
			cur = "" // another heading ends the label's block
		case cur != "" && have[cur] == "":
			have[cur] = strings.TrimSpace(briefItemPrefix.ReplaceAllString(t, ""))
		}
	}
	return have
}

// briefItemPrefix is a list item's marker: "- ", "* ", "• " or "1. ".
var briefItemPrefix = regexp.MustCompile(`^([-*•]|[0-9]+[.)])\s+`)

// MissingBrief lists the required labels a brief lacks. A label counts only
// with text after it, or on the lines below it.
func MissingBrief(body string) []string {
	have := briefFields(body)
	var out []string
	for _, l := range BriefLabels {
		if have[strings.ToLower(l)] == "" {
			out = append(out, l)
		}
	}
	return out
}

// BriefGoal is a brief's Goal line ("Goal: ..."), however it was written.
func BriefGoal(body string) string {
	if g := briefFields(body)["goal"]; g != "" {
		return "Goal: " + g
	}
	return ""
}

// CheckBrief refuses a task brief with a missing required label.
func CheckBrief(body string) error {
	if miss := MissingBrief(body); len(miss) > 0 {
		return fail(ExitUsage, "missing_brief", "a task brief needs %s, each as a label with its text after it or on the lines below (Goal: ..., **Goal:** ... or a ## Goal heading); missing: %s", strings.Join(BriefLabels, ", "), strings.Join(miss, ", "))
	}
	return nil
}
