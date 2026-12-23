package core

import (
	"os"
	"path/filepath"
	"regexp"
)

// The module of Antigravity's CLI. Sunstack only reads its sessions so far:
// no live turn has been seen, so what needs one is off, and limits says so.

func newAgy() *cliModule {
	return &cliModule{
		name:    "agy",
		label:   "Antigravity CLI",
		program: "agy",
		// The names are in its binary. That it sets them for the commands it
		// runs is not proven.
		sessionVars: []string{"ANTIGRAVITY_CONVERSATION_ID"},
		markVars:    []string{"ANTIGRAVITY_AGENT"},
		readOnly:    true,
		limits: []string{
			"which conversation a running agy has is not told, so its row has no ID, and while one runs the state of every agy record is unknown",
			"of a running agy only the wait at its folder trust check is told, not a turn or an approval",
			"a folder is known only while it runs, and a title is not read",
			"a reply is shown when the record has its text; that every reply is there is not proven",
			"a subagent's conversation is listed as a session of its own",
		},
		sessionUntold: true,

		record:     agyRecordPath,
		recordID:   agyRecordID,
		turns:      agyTurns,
		activity:   agyActivity,
		modelNamed: agyModelNamed,
		usage:      agyUsage,

		scanned:       agyScanned,
		scan:          agyScan,
		records:       agyRecords,
		home:          agyHome,
		stateNow:      agyStateNow,
		waitsOnScreen: true,
		trust:         []trustScreen{agyFolderTrust},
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
