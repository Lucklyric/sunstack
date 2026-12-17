package core

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"time"
)

// Recently closed sessions (sunstack org --json, closed): the sessions this
// host's Claude Code and Codex took a prompt in lately that run no more.
// Both CLIs keep a prompt history with the session ID ($dir/history.jsonl,
// and the Codex home's history.jsonl); its end names the recent sessions, and
// each one's transcript says where it ran, what it did last and when.

const (
	closedMaxDefault = 20                 // sessions listed at most
	closedForDefault = 7 * 24 * time.Hour // ended within
	historyTail      = 256 << 10          // how much of a history's end is read
	closedPerFile    = 200                // history entries looked at per file
)

// The closed list's limits: the defaults, or what sunstack org --closed-days
// and --closed-max asked for.
var (
	closedMax = closedMaxDefault
	closedFor = closedForDefault
)

// SetClosedLimits sets how many days back and how many sessions the closed
// list goes; 0 is the default (7 days, 20 sessions).
func SetClosedLimits(days, max int) {
	closedFor, closedMax = closedForDefault, closedMaxDefault
	if days > 0 {
		closedFor = time.Duration(days) * 24 * time.Hour
	}
	if max > 0 {
		closedMax = max
	}
}

// closedEntry is one session a history names, newest prompt first.
type closedEntry struct {
	tool, sid, project, dir string
	at                      time.Time
}

// historyEntries reads the end of a prompt history: Claude Code's lines are
// {sessionId, project, timestamp in ms}, Codex's {session_id, ts in s}.
func historyEntries(path, tool, dir string) []closedEntry {
	var out []closedEntry
	for _, l := range bytes.Split(tail(path, historyTail), []byte("\n")) {
		var e struct {
			SessionID  string `json:"sessionId"`
			Project    string `json:"project"`
			Timestamp  int64  `json:"timestamp"`
			CodexID    string `json:"session_id"`
			CodexStamp int64  `json:"ts"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		switch {
		case tool == "claude" && e.SessionID != "":
			out = append(out, closedEntry{tool, e.SessionID, e.Project, dir, time.UnixMilli(e.Timestamp)})
		case tool == "codex" && e.CodexID != "":
			out = append(out, closedEntry{tool, e.CodexID, "", dir, time.Unix(e.CodexStamp, 0)})
		}
	}
	if len(out) > closedPerFile {
		out = out[len(out)-closedPerFile:]
	}
	return out
}

var notSlug = regexp.MustCompile(`[^a-zA-Z0-9]`)

// claudeScanned and codexScanned say whether the scan listed that tool's
// sessions at all: without it, an open session would look closed.
func claudeScanned() bool {
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") != "" {
		return true
	}
	_, err := exec.LookPath("claude")
	return err == nil
}

func codexScanned() bool {
	return runtime.GOOS != "windows" && os.Getenv("SUNSTACK_CODEX_SCAN") != "off"
}

// RecentClosed lists the sessions that ended in the last 7 days, newest
// first, at most 20: those in a prompt history that the scan does not list
// as open and whose transcript is on this host. A tool whose scan did not
// run, or failed (notes), lists none.
func RecentClosed(open []*HostSession, notes []string) []*HostSession {
	pruneRan()
	return recentClosed(open, notes, readClaudeDirs())
}

func recentClosed(open []*HostSession, notes, dirs []string) []*HostSession {
	running := map[string]bool{}
	for _, s := range open {
		running[s.SessionID] = true
	}
	var entries []closedEntry
	if claudeScanned() && !scanMissed(notes, "claude") {
		for _, d := range append([]string{DefaultClaudeDir()}, dirs...) {
			entries = append(entries, historyEntries(filepath.Join(d, "history.jsonl"), "claude", d)...)
		}
	}
	if codexScanned() && !scanMissed(notes, "codex") {
		if cfg, err := LoadLaunch(); err == nil {
			for _, home := range cfg.codexHomes() {
				entries = append(entries, historyEntries(filepath.Join(home, "history.jsonl"), "codex", home)...)
			}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.After(entries[j].at) })
	since := time.Now().Add(-closedFor)
	seen := map[string]bool{}
	var out []*HostSession
	for _, e := range entries {
		if len(out) >= closedMax || e.at.Before(since) {
			break
		}
		if seen[e.sid] || running[e.sid] {
			continue
		}
		seen[e.sid] = true
		s := &HostSession{Tool: e.tool, SessionID: e.sid, Status: "closed"}
		if e.tool == "claude" {
			path := filepath.Join(e.dir, "projects", notSlug.ReplaceAllString(e.project, "-"), e.sid+".jsonl")
			if _, err := os.Stat(path); err != nil {
				continue
			}
			s.Cwd, s.Transcript, s.Activity = e.project, path, claudeActivity(path)
		} else {
			path := codexRolloutIn(e.dir, e.sid, e.at)
			if path == "" {
				continue
			}
			s.Transcript, s.Cwd = path, rolloutCwd(path)
			_, _, s.Activity = codexRollout(path)
		}
		s.EndedAt = s.Activity.LastActive
		r := readRan(e.sid) // what the prompt hook saw while it ran
		s.Name, s.Pane, s.Launcher = r.Name, r.Pane, r.Launcher
		if r.Place != nil {
			s.window = r.Place.Window
		}
		if t, err := time.Parse("2006-01-02T15:04:05Z", s.EndedAt); err == nil && t.Before(since) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// codexRolloutFor finds a Codex thread's rollout, filed by the day it began:
// the day of its prompt and the 7 before.
func codexRolloutFor(sid string, at time.Time) string {
	return codexRolloutIn(codexHome(), sid, at)
}

func codexRolloutIn(home, sid string, at time.Time) string {
	for d := 0; d <= 7; d++ {
		day := at.AddDate(0, 0, -d)
		pattern := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"), "rollout-*-"+sid+".jsonl")
		if m, _ := filepath.Glob(pattern); len(m) > 0 {
			return m[0]
		}
	}
	// A resumed thread can be much older than its latest prompt.
	if IsSessionID(sid) {
		m, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+sid+".jsonl"))
		if len(m) == 1 {
			return m[0]
		}
	}
	return ""
}
