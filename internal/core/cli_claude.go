package core

import (
	"regexp"
	"strings"
)

// The module of Claude Code. Its config folders are in cli_claude_dirs.go.

func newClaude() *cliModule {
	return &cliModule{
		name:         "claude",
		label:        "Claude Code",
		program:      "claude",
		sessionVars:  []string{"CLAUDE_CODE_SESSION_ID"},
		markVars:     []string{"CLAUDECODE"},
		callerPrefix: []string{"CLAUDE_CODE_", "CLAUDE_PID"},
		// Its background id and state fields arrived in this version.
		minimum:  "2.1.169",
		homeVar:  "CLAUDE_CONFIG_DIR",
		paneName: claudePane,

		access:     claudeAccess,
		modelFlags: claudeModelFlags,
		titleFlag:  claudeTitleFlag,
		resumeWord: "--resume",
		skillMark:  "/",
		readFile:   claudeReadFile,
		question:   claudeQuestion,

		screen: claudeScreen,
		trust:  []trustScreen{claudeFolderTrust},

		record:     claudeRecord,
		origin:     claudeOrigin,
		recordID:   claudeRecordID,
		turns:      claudeTurns,
		activity:   claudeActivity,
		modelNamed: claudeModelNamed,
		subagents:  claudeSubagents,
		title:      claudeTitle,
		turnLine:   claudeTurnLine,
		reported:   claudeReport,
		recordOf:   claudeRecordOf,
		usage:      claudeUsage,
	}
}

// claudeVersion is the process name Claude Code gives itself: its version.
var claudeVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// claudePane says whether a pane's foreground is Claude Code, from tmux's
// pane_current_command: "claude", "claude.exe" or its version. Codex runs as
// "node", like a dev server, so it is not told apart here.
func claudePane(cmd string) bool {
	switch strings.ToLower(cmd) {
	case "claude", "claude.exe":
		return true
	}
	return claudeVersion.MatchString(cmd)
}
