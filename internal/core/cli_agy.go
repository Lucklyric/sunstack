package core

import (
	"os"
	"path/filepath"
	"regexp"
)

// The module of Antigravity's CLI. Sunstack's hooks and skills are not in it
// yet, so it gets no messages and works as no agent.

func newAgy() *cliModule {
	return &cliModule{
		name:        "agy",
		label:       "Antigravity CLI",
		program:     "agy",
		sessionVars: []string{"ANTIGRAVITY_CONVERSATION_ID"},
		markVars:    []string{"ANTIGRAVITY_AGENT"},
		minimum:     "1.6.3",
		limits: []string{
			"it gets no Sunstack messages and works as no agent yet: use drive",
			"it cannot be started read-only: its plan mode can be left",
			"a turn is told from the screen of its tmux pane, so outside tmux its state is unknown",
			"a window on a shared agy server does not tell its conversation, and while one runs the state of every agy record is unknown",
		},
		sessionUntold: true,

		access:      agyAccess,
		modelFlags:  agyModelFlags,
		nameStarted: renameAgy,
		resumeWord:  "--conversation",
		promptWord:  "--prompt-interactive",
		readFile:    agyReadFile,

		record:     agyRecordPath,
		origin:     agyOrigin,
		turnLine:   agyTurnLine,
		recordOf:   agyRecordOf,
		stopped:    agyStopped,
		recordID:   agyRecordID,
		turns:      agyTurns,
		activity:   agyActivity,
		modelNamed: agyModelNamed,
		subagents:  agySubagents,
		title:      agyTitle,
		usage:      agyUsage,

		scanned:       agyScanned,
		scan:          agyScan,
		records:       agyRecords,
		home:          agyHome,
		stateNow:      agyStateNow,
		waitsOnScreen: true,
		screenState:   agyScreenState,
		screen:        agyScreen,
		trust:         []trustScreen{agyFolderTrust},
		asks:          agyAsks,
	}
}

// agyHome is its data folder. No variable moves it.
func agyHome() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".gemini", "antigravity-cli")
}

// agyFolderTrust is its check of a folder it does not know, as version 1.6.3
// shows it. "Yes" is selected at the start. Only the user answers it.
var agyFolderTrust = trustScreen{
	tool: "agy", title: "Do you trust the contents of this project?", marker: ">", setting: "agy", mark: "Antigravity CLI's folder trust check",
	body:    regexp.MustCompile(`^Do you trust the contents of this project\? Antigravity CLI requires permission to read, edit, and execute files here\.$`),
	options: []string{"Yes, I trust this folder", "No, exit"}, answer: 0,
	footer: "↑/↓ Navigate · enter Confirm",
	short:  "Antigravity CLI folder trust check",
	choice: func(Prompts) string { return "off" },
	below:  regexp.MustCompile(`^(?:[a-z-]+ · )?[^·]+ · [a-z]+$`), // mode, model, effort
}
