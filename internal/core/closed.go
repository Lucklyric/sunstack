package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"time"
)

// Recently closed sessions (sunstack org --json, closed): the sessions of
// this host's Claude Code and Codex records that no running CLI holds, from
// the session list (sessions.go), with what each did last.

const (
	closedMaxDefault = 20                 // sessions listed at most
	closedForDefault = 7 * 24 * time.Hour // ended within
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
// first, at most 20: the not_running rows of the session list (sessions.go),
// in the older views' form. A tool whose scan did not run, or was
// incomplete, lists none.
func RecentClosed(open []*HostSession, notes []string) []*HostSession {
	closed, _ := closedAndCounts(open, notes)
	return closed
}

// closedAndCounts reads the session list once for the two things org makes
// of the sessions that do not run: the recent rows, and a count per folder.
func closedAndCounts(open []*HostSession, notes []string) ([]*HostSession, []*Session) {
	pruneRan()
	rows := joinSessions(open, notes, readClaudeDirs())
	return closedRows(rows), rows
}

func recentClosed(open []*HostSession, notes, dirs []string) []*HostSession {
	return closedRows(joinSessions(open, notes, dirs))
}

// FolderCount is how many sessions of one working folder do not run, and
// when the newest of them was last active. Another host gets these counts
// instead of a row per session. Folder is relative to the counts' home
// where it is under it ("." is the home itself), so the prefix is sent once.
// Folders is set on the rest only: how many more folders it stands for.
type FolderCount struct {
	Folder     string `json:"folder,omitempty"`
	NotRunning int    `json:"not_running"`
	LastActive string `json:"last_active"`
	Folders    int    `json:"folders,omitempty"`
}

// folderCountMax is how many folders the counts name, the newest first; the
// others are one total.
const folderCountMax = 30

// folderCounts counts the rows that do not run by folder: the first
// folderCountMax folders by newest activity, and the rest as one total.
func folderCounts(rows []*Session, home string) (named []FolderCount, rest *FolderCount) {
	named = []FolderCount{}
	at := map[string]int{}
	more := map[string]bool{}
	for _, r := range rows { // newest first
		if r.State != "not_running" {
			continue
		}
		i, ok := at[r.Folder]
		if !ok && len(named) >= folderCountMax {
			if rest == nil {
				rest = &FolderCount{LastActive: r.LastActive}
			}
			more[r.Folder] = true
			rest.NotRunning, rest.Folders = rest.NotRunning+1, len(more)
			continue
		}
		if !ok {
			i = len(named)
			at[r.Folder] = i
			folder := r.Folder
			if rel, err := filepath.Rel(home, folder); home != "" && filepath.IsAbs(folder) && err == nil && filepath.IsLocal(rel) {
				folder = rel
			}
			named = append(named, FolderCount{Folder: folder, LastActive: r.LastActive})
		}
		named[i].NotRunning++
	}
	return named, rest
}

// folderCountsHome is folderCounts under the user's home.
func folderCountsHome(rows []*Session) ([]FolderCount, *FolderCount, string) {
	home, _ := os.UserHomeDir()
	named, rest := folderCounts(rows, home)
	return named, rest, home
}

// countFolder is a count's folder as the host that counted has it.
func countFolder(home, folder string) string {
	if home != "" && folder != "" && !filepath.IsAbs(folder) {
		return filepath.Join(home, folder)
	}
	return folder
}

func closedRows(rows []*Session) []*HostSession {
	since := time.Now().Add(-closedFor)
	var out []*HostSession
	// The session list, newest first: the rows no running CLI holds. A row
	// whose state is unknown (its tool's scan did not run or was incomplete)
	// is never called closed.
	for _, r := range rows {
		if len(out) >= closedMax || r.at.Before(since) {
			break
		}
		if r.State != "not_running" {
			continue
		}
		s := &HostSession{Tool: r.Tool, SessionID: r.ID, Status: legacyStatus(r), Cwd: r.Folder, Transcript: r.path}
		if r.Tool == "claude" {
			s.Activity = claudeActivity(r.path)
		} else {
			_, _, s.Activity = codexRollout(r.path)
		}
		s.EndedAt = s.Activity.LastActive
		rec := readRan(r.ID) // what the prompt hook saw while it ran
		s.Name, s.Pane, s.Launcher = rec.Name, rec.Pane, rec.Launcher
		if rec.Place != nil {
			s.window = rec.Place.Window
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
