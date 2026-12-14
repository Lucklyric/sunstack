package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// What a session was while it ran, for its entry in the closed list: the
// name sunstack gave it, the tmux pane it ran in and the launcher sunstack
// started it with. The plugin's prompt hook records it at each prompt, from
// inside the session, in $SUNSTACK_HOME/ran/<session-id>.json; a record is
// written only when it changes and goes after 7 days.

// Ran is one session's record.
type Ran struct {
	Name     string     `json:"name,omitempty"`
	Pane     string     `json:"pane,omitempty"`
	Launcher string     `json:"launcher,omitempty"`
	Place    *lastPlace `json:"place,omitempty"`
}

func ranPath(sid string) string { return filepath.Join(Home(), "ran", sid+".json") }

// RecordRan keeps r as session sid's record. A session ID that is not one
// (it names the file) records nothing.
func RecordRan(sid string, r Ran) {
	if !IsSessionID(sid) || r == (Ran{}) {
		return
	}
	unlock, err := LockDir(filepath.Join(Home(), "locks", "ran-"+sid), "session location")
	if err != nil {
		return
	}
	defer unlock()
	old := readRan(sid)
	if r.Name == "" {
		r.Name = old.Name
	}
	if r.Launcher == "" {
		r.Launcher = old.Launcher
	}
	if r.Place == nil {
		r.Place = old.Place
		if r.Place != nil {
			r.Pane = old.Pane
		}
	} else if old.Place != nil {
		before := *old.Place
		before.Seen = r.Place.Seen
		if before == *r.Place {
			r.Place.Seen = old.Place.Seen
		}
	}
	b, _ := json.Marshal(r)
	path := ranPath(sid)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		_ = publishFile(path, b, 0o600, true)
	}
}

// readRan is session sid's record, or none.
func readRan(sid string) Ran {
	var r Ran
	if IsSessionID(sid) {
		if b, err := os.ReadFile(ranPath(sid)); err == nil {
			_ = json.Unmarshal(b, &r)
		}
	}
	return r
}

// pruneRan removes the records not written for the closed list's days, and
// never sooner than its default 7: a shorter list asked for once must not
// lose what the next default one shows.
func pruneRan() {
	dir := filepath.Join(Home(), "ran")
	list, _ := os.ReadDir(dir)
	since := time.Now().Add(-max(closedFor, closedForDefault))
	var held map[string]bool
	for _, e := range list {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".json") && info.ModTime().Before(since) {
			if held == nil {
				held = map[string]bool{}
				for _, p := range IndexedProjects() {
					for _, id := range p.Agents() {
						cs, err := p.Claims(id)
						if err != nil {
							return
						}
						for _, c := range cs {
							held[c.Session] = true
						}
					}
				}
			}
			if !held[strings.TrimSuffix(e.Name(), ".json")] {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// LauncherMark is the launcher a pane's @sunstack_launcher mark ("<name>
// <pid>") names, when its pid is this process's parent or one of the two
// above it: the hook runs under the CLI it was set for, often through a
// shell. A mark left by a CLI that ended names no launcher.
func LauncherMark(mark string) string {
	name, p, ok := strings.Cut(mark, " ")
	pid, err := strconv.Atoi(p)
	if !ok || err != nil || pid <= 1 {
		return ""
	}
	at := os.Getppid()
	for i := 0; i < 3 && at > 1; i++ {
		if at == pid {
			return name
		}
		at = parentPID(at)
	}
	return ""
}

// parentPID is a process's parent, or 0.
func parentPID(pid int) int {
	cmd, done := quick("ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	defer done()
	b, err := cmd.Output()
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}
