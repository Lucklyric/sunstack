package core

import (
	"os"
	"regexp"
)

// The module of Codex. How a window is tied to its thread is in
// cli_codex_thread.go, cli_codex_screenpair.go and cli_codex_place.go.

func newCodex() *cliModule {
	return &cliModule{
		name:    "codex",
		label:   "Codex",
		program: "codex",
		// Codex sets CODEX_THREAD_ID for every command; older builds may have
		// used CODEX_SESSION_ID.
		sessionVars: []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID"},
		// The project's tested terminal baseline.
		minimum:      "0.155.0",
		homeVar:      "CODEX_HOME",
		launcherHome: true,

		access:      codexAccess,
		effortWords: true,
		modelFlags:  codexModelFlags,
		nameStarted: renameCodex,
		envWords:    codexEnvWords,
		resumeWord:  "resume",
		skillMark:   "$",
		readFile:    codexReadFile,
		withImages:  func(path string, _ []string) string { return codexReadFile(path) }, // it opens what the file names
		commandRan:  codexCommandRan,
		question:    codexQuestion,

		scanned:         codexScanned,
		scan:            codexScan,
		records:         codexRecords,
		recordElsewhere: codexRecordElsewhere,
		home:            codexHome,
		running:         codexRunning,
		stateNow:        codexStateNow,
		waitsOnScreen:   true,
		held:            codexHeld,
		heldElsewhere:   codexHeldElsewhere,
		launched:        launchedThread,
		commandsApart:   true,
		callerPlace:     codexCallerPlace,
		sandboxed:       codexSandboxed,

		named:    regexp.MustCompile(`(?i)(^|[^a-z0-9_])codex([^a-z0-9_]|$)`),
		coworker: "Codex",

		screen:     codexScreen,
		asks:       codexAsks,
		lateScreen: codexLateScreen,

		record:         codexRecord,
		origin:         codexThreadFolder,
		recordID:       codexRecordID,
		turns:          codexTurns,
		activity:       codexActivity,
		modelNamed:     codexModelNamed,
		subagents:      codexSubagents,
		title:          codexTitle,
		turnLine:       codexTurnLine,
		turnState:      codexBoundary,
		recordOf:       codexRecordOf,
		recordByPrompt: threadByPrompt,
		usage:          codexUsage,
	}
}

// codexSandboxed reports whether this command runs inside Codex's sandbox,
// which blocks the tmux socket and ps: there it cannot find its own pane.
func codexSandboxed() bool { return os.Getenv("CODEX_SANDBOX") != "" }
