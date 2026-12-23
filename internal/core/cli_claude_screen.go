package core

import (
	"regexp"
	"strings"
)

// How Claude Code's screen is read: its input box, and its trust check.

var claudeScreen = &cliScreen{
	mark:      func(string) string { return "❯" },
	line:      claudeLine,
	area:      claudeArea,
	box:       claudeRows,
	insert:    func(l string) bool { return strings.Contains(l, "-- INSERT --") },
	hardSpace: true,
}

func claudeRule(l string) bool {
	t := strings.TrimSpace(l)
	return strings.HasPrefix(t, "───") || strings.HasSuffix(t, "───")
}

func claudeLine(tail []string) (string, bool) {
	if i, ok := claudeBox(tail); ok {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tail[i]), "❯")), true
	}
	return "", false
}

func claudeArea(tail []string) []string {
	if i, ok := claudeBox(tail); ok {
		return tail[i-1:]
	}
	return tail
}

// claudeBox finds Claude Code's input line: a "❯" line right under the input
// box's top border, with its bottom border below it (a few lines further down
// when the typed text wraps).
func claudeBox(tail []string) (int, bool) {
	for i := len(tail) - 1; i > 0; i-- {
		if !strings.HasPrefix(strings.TrimSpace(tail[i]), "❯") || !claudeRule(tail[i-1]) {
			continue
		}
		for j := i + 1; j < len(tail) && j <= i+8; j++ {
			if claudeRule(tail[j]) {
				return i, true
			}
		}
	}
	return 0, false
}

// claudeRows: from the mark under the top border to the bottom border.
func claudeRows(lines []string) (start, end int, ok bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "❯") || i == 0 || !claudeRule(lines[i-1]) {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if claudeRule(lines[j]) {
				return i, j, true
			}
		}
		return 0, 0, false
	}
	return 0, 0, false
}

// claudeFolderTrust is Claude Code's check of a folder it does not know.
var claudeFolderTrust = trustScreen{
	tool: "claude", title: "Quick safety check: Is this a project you created or one you trust?", marker: "❯", setting: "claude", flag: "--claude-folders", mark: "Claude Code's folder trust check",
	body:    regexp.MustCompile(`^` + regexp.QuoteMeta("Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this folder first. Claude Code'll be able to read, edit, and execute files here. Security guide") + `$`),
	options: []string{"No, exit", "Yes, I trust this folder"}, answer: 1,
	footer:    "Enter to confirm · Esc to cancel",
	short:     "Claude Code folder trust check",
	choice:    func(p Prompts) string { return p.ClaudeFolders },
	titleMore: true,
	inTeam:    true,
}
