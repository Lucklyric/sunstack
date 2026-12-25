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
	typed:     claudeTyped,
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

// claudeTyped: the input line is at the left edge between two rules. A menu's
// options are indented, under its question, and the next one follows.
func claudeTyped(rows []string, at int) bool {
	if at == 0 || !claudeRule(rows[at-1]) || !strings.HasPrefix(rows[at], "❯") {
		return false
	}
	for _, l := range rows[at+1:] {
		if claudeRule(l) {
			return true
		}
		if optionLine.MatchString(l) {
			return false
		}
	}
	return false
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

// claudeFolderTrustNow is that check as Claude Code 2.1.355 shows it. It names
// the folder of the session.
var claudeFolderTrustNow = trustScreen{
	tool: "claude", title: "Trust this folder?", marker: "❯", setting: "claude", flag: "--claude-folders", mark: "Claude Code's folder trust check",
	bodyIs:  claudeTrustText,
	options: []string{"No, exit", "Yes, I trust this folder"}, answer: 1,
	footer: "enter to confirm · esc to cancel",
	short:  "Claude Code folder trust check",
	choice: func(p Prompts) string { return p.ClaudeFolders },
	inTeam: true,
}

// claudeRepositoryTrust shows when the session starts below the top of a git
// repository or in a worktree of it. Its yes trusts the whole repository, so
// more than the folder that the user's setting is for: it is never answered.
var claudeRepositoryTrust = trustScreen{
	tool: "claude", title: "Trust this repository?", marker: "❯", setting: "claude", flag: "--claude-folders", mark: "Claude Code's trust check for the whole repository",
	bodyIs: func(lines []string) bool {
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimPrefix(l, "│ "), "Opened from /") {
				from := append([]string{lines[0]}, lines[i:]...)
				from[1] = strings.Replace(from[1], "Opened from ", "", 1)
				return claudeTrustText(from) && claudePathLines(lines[1:i])
			}
		}
		return claudeTrustText(lines)
	},
	options: []string{"No, exit", "Yes, I trust this repository"}, answer: 1,
	footer: "enter to confirm · esc to cancel",
	short:  "Claude Code repository trust check",
	choice: func(Prompts) string { return "off" },
}

// claudeTrustText matches the lines from the title to the options: the
// title, the folder, and the known sentence. Any other line, such as a
// warning, makes it a screen Sunstack does not know.
func claudeTrustText(lines []string) bool {
	for i := 2; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "│ ") {
			text := strings.Join(lines[i:], " ")
			known := "Files here can run code without asking. Learn more"
			return claudePathLines(lines[1:i]) && (text == known || text == known+": https://code.claude.com/docs/en/permissions")
		}
	}
	return false
}

// claudePathLines matches how it draws a path: on one line, or over several,
// each behind a bar.
func claudePathLines(lines []string) bool {
	if len(lines) == 1 {
		return strings.HasPrefix(strings.TrimPrefix(lines[0], "│ "), "/")
	}
	for i, l := range lines {
		if t, bar := strings.CutPrefix(l, "│ "); !bar || i == 0 && !strings.HasPrefix(t, "/") {
			return false
		}
	}
	return len(lines) > 0
}
