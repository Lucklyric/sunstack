package core

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Codex 0.172 and later write the threads of every window from one shared
// process, so two windows in one folder cannot be told apart by their files.
// A drive that typed a prompt can: the thread whose new user message is that
// prompt is the window's. It is remembered for the pane, bound to the CLI's
// process, so later waits, replies and resumes find it too.

type threadBinding struct {
	PID  int    `json:"pid"`
	Path string `json:"path"`
}

func threadBindPath(socket, pane string) string {
	return filepath.Join(driveDir(), "thread-"+paneKey(socket, pane)+".json")
}

// boundThread is the thread a drive found for the pane, while the same CLI
// process runs there.
func boundThread(socket, pane string, pid int) string {
	b, err := os.ReadFile(threadBindPath(socket, pane))
	if err != nil {
		return ""
	}
	var t threadBinding
	if json.Unmarshal(b, &t) != nil || t.PID != pid || pid == 0 {
		return ""
	}
	if _, err := os.Stat(t.Path); err != nil {
		return ""
	}
	return t.Path
}

func bindThread(socket, pane string, pid int, path string) {
	if os.MkdirAll(driveDir(), 0o700) != nil {
		return
	}
	if b, err := json.Marshal(threadBinding{PID: pid, Path: path}); err == nil {
		os.WriteFile(threadBindPath(socket, pane), b, 0o600)
	}
}

// threadByPrompt looks through the folder's shared threads for the one where
// a turn began after tr.since with tr.expect as its prompt. Exactly one must
// match; then it is bound to the pane and returned as the transcript to follow.
func threadByPrompt(socket, pane string, tr *transcript) *transcript {
	pid, started, ok := paneToolProc(socket, pane, "codex")
	if !ok {
		return nil
	}
	_, cwd, _ := openFiles(pid)
	var found *transcript
	for _, f := range sharedCodexThreads(cwd, started) {
		t := &transcript{tool: "codex", path: f, since: tr.since, expect: tr.expect, pin: true}
		t.poll()
		if t.started && t.matched {
			if found != nil {
				return nil // two threads took the same prompt: cannot tell
			}
			found = t
		}
	}
	if found != nil {
		bindThread(socket, pane, pid, found.path)
	}
	return found
}
