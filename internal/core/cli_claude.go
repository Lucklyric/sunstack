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
		withImages: claudeWithImages,
		question:   claudeQuestion,

		scanned:   claudeScanned,
		scan:      func(in *scanInput) ([]*HostSession, error) { return claudeSessionsFrom(in.dirs, 0) },
		records:   claudeRecords,
		foundDirs: func() []string { return claudeConfigDirs(false) },
		keptDirs:  readClaudeDirs,
		home:      DefaultClaudeDir,
		running:   claudeRunning,
		stateNow:  claudeStateNow,
		attach: func(job, dir string) string {
			cmd := "claude attach " + ShellQuote(job)
			if dir != "" {
				cmd = "CLAUDE_CONFIG_DIR=" + ShellQuote(dir) + " " + cmd
			}
			return cmd
		},

		named:    regexp.MustCompile(`(?i)(^|[^a-z0-9_])((spawn|launch|start|drive|open|another|second)[a-z ]{0,24} claude([^a-z0-9_]|$)|claude +(pane|co-?worker|worker|instance|cli))`),
		coworker: "a Claude Code co-worker",

		screen: claudeScreen,
		asks:   claudeAsks,
		trust:  []trustScreen{claudeFolderTrust, claudeFolderTrustNow, claudeRepositoryTrust},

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
