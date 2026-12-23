package core

import "os"

// The module of Codex. How a window is tied to its thread is in
// cli_codex_thread.go, cli_codex_screenpair.go and cli_codex_place.go.

var codexCLI = &cliModule{
	name:    "codex",
	label:   "Codex",
	program: "codex",
	// Codex sets CODEX_THREAD_ID for every command; older builds may have
	// used CODEX_SESSION_ID.
	sessionVars: []string{"CODEX_THREAD_ID", "CODEX_SESSION_ID"},
	// The project's tested terminal baseline.
	minimum: "0.155.0",
	homeVar: "CODEX_HOME",
}

// CodexSandboxed reports whether this command runs inside Codex's sandbox,
// which blocks the tmux socket and ps: there it cannot find its own pane.
func CodexSandboxed() bool { return os.Getenv("CODEX_SANDBOX") != "" }
