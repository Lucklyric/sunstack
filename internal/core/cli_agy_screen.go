package core

import (
	"regexp"
	"strings"
)

// How agy's screen is read, as version 1.6.3 draws it: its input box between
// two rules over the whole width, the subagents that run under it, and a last
// line that says what Esc does.

var agyScreen = &cliScreen{
	mark: func(string) string { return ">" },
	line: agyLineTyped,
	area: agyArea,
	box:  agyRows,
	// Its vi mode was not seen, so no line of it is known.
	insert: func(string) bool { return false },
}

// agySubagentsRun: a session whose subagents work shows itself as idle.
var agySubagentsRun = regexp.MustCompile(` · [0-9]+ subagents?( ·|$)`)

func agyRule(l string) bool {
	t := strings.TrimSpace(l)
	return len(t) >= len("───") && strings.Trim(t, "─") == ""
}

// agyRows finds the box: the last two rules with nothing between them but the
// line with the mark and the wrapped lines under it. A menu has one rule, and
// what is above that one is not indented as a wrapped line is.
func agyRows(lines []string) (start, end int, ok bool) {
	end = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if !agyRule(lines[i]) {
			continue
		}
		if end >= 0 {
			if agyTyped(lines[i+1 : end]) {
				return i + 1, end, true
			}
			if !agyAgents(lines[i+1 : end]) {
				return 0, 0, false
			}
		}
		end = i
	}
	return 0, 0, false
}

func agyTyped(rows []string) bool {
	if len(rows) == 0 || rows[0] != ">" && !strings.HasPrefix(rows[0], "> ") {
		return false
	}
	for _, r := range rows[1:] {
		if strings.TrimSpace(r) != "" && !strings.HasPrefix(r, "  ") {
			return false
		}
	}
	return true
}

// agyAgents reports the list of running subagents, which has a rule under it.
func agyAgents(rows []string) bool {
	for _, r := range rows {
		if !strings.HasPrefix(r, "  ● ") {
			return false
		}
	}
	return len(rows) > 0
}

func agyLineTyped(tail []string) (string, bool) {
	start, _, ok := agyRows(tail)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(tail[start], ">")), true
}

// agyArea leaves the last line out: its "esc to cancel" shows in every turn,
// and is no question.
func agyArea(tail []string) []string {
	if start, _, ok := agyRows(tail); ok {
		return tail[start-1 : len(tail)-1]
	}
	return tail
}

// agyStopped: right above the box, agy says that the last turn was stopped.
// Its record does not.
func agyStopped(screen string) bool {
	tail := screenTail(screen, 40)
	start, _, ok := agyRows(tail)
	return ok && start > 1 && strings.HasPrefix(strings.TrimSpace(tail[start-2]), "⎿  Interrupted · ")
}

// agyScreenState is what the screen says of the session: waiting, busy, idle,
// or unknown for a screen that is none of the known ones. A stopped turn
// leaves nothing in the record, so only the screen tells.
func agyScreenState(screen string) string {
	if paneWaits(agyCLI.name, screen) {
		return "waiting"
	}
	tail := screenTail(screen, 40)
	_, end, ok := agyRows(tail)
	if !ok || end == len(tail)-1 {
		return "unknown"
	}
	for _, l := range tail[end+1 : len(tail)-1] {
		if strings.Contains(l, "↑/↓ Navigate") {
			return "unknown" // the list of commands hides what the last line said
		}
	}
	last := strings.TrimSpace(tail[len(tail)-1])
	switch {
	case strings.HasPrefix(last, "esc to cancel"), agySubagentsRun.MatchString(last):
		return "busy"
	case strings.HasPrefix(last, "? for shortcuts"), agyFolderTrust.below.MatchString(last):
		return "idle"
	}
	return "unknown"
}
