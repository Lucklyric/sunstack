package core

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// The read log: every session list, facts, chat or transcript call another
// host made on this one, and every pane it asked this host to close, one
// JSON line each, in ~/.sunstack/log/reads.jsonl (the file before it in
// reads.1.jsonl). Never a prompt or a reply.

// ReadEntry is one call.
type ReadEntry struct {
	At      string `json:"at"`
	From    string `json:"from"`              // the asking host
	By      string `json:"by,omitempty"`      // its session, as it said; absent: a terminal there
	Kind    string `json:"kind"`              // sessions, session, chat, transcript, or close (a pane closed for that host)
	Session string `json:"session,omitempty"` // the session read, or what was asked for when none was found
	Result  string `json:"result"`            // ok, or the reason code of the refusal
}

// ReadLogPath is where the read log is.
func ReadLogPath() string { return filepath.Join(Home(), "log", "reads.jsonl") }

// RecordRead appends e. Best effort, as the issue log is.
func RecordRead(e ReadEntry) {
	cut := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			s = string(r[:n])
		}
		return VisibleControls(s)
	}
	e.At, e.From, e.By, e.Kind, e.Session, e.Result = now(), cut(e.From, 64), cut(e.By, 80), cut(e.Kind, 20), cut(e.Session, 64), cut(e.Result, issueCodeMax)
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	path := ReadLogPath()
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	unlock, err := LockDir(filepath.Join(filepath.Dir(path), "reads.lock"), "the read log")
	if err != nil {
		return
	}
	defer unlock()
	if fi, err := os.Stat(path); err == nil && fi.Size()+int64(len(line)) > issueMax {
		if os.Rename(path, filepath.Join(filepath.Dir(path), "reads.1.jsonl")) != nil {
			return
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
