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

// SessionLink records a local caller at the time of a successful action.
// Names are for display only. Never address a session by a saved name.
type SessionLink struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	At        string `json:"at"`
}

// Ran is one session's record.
type Ran struct {
	StartedBy      *SessionLink `json:"started_by,omitempty"`
	LastDrivenBy   *SessionLink `json:"last_driven_by,omitempty"`
	LastMessagedBy *SessionLink `json:"last_messaged_by,omitempty"`
	Name           string       `json:"name,omitempty"`
	Pane           string       `json:"pane,omitempty"`
	Launcher       string       `json:"launcher,omitempty"`
	Place          *lastPlace   `json:"place,omitempty"`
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
	if old.StartedBy != nil {
		r.StartedBy = old.StartedBy
	}
	if r.LastDrivenBy == nil || old.LastDrivenBy != nil && old.LastDrivenBy.At > r.LastDrivenBy.At {
		r.LastDrivenBy = old.LastDrivenBy
	}
	if r.LastMessagedBy == nil || old.LastMessagedBy != nil && old.LastMessagedBy.At > r.LastMessagedBy.At {
		r.LastMessagedBy = old.LastMessagedBy
	}
	if r.Pane == "" {
		r.Pane = old.Pane
	}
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

// Link a spawn to the launched process, not just the reusable pane ID.
// The session ID may arrive later (notably on Codex's first prompt).
func recordStarter(socket, pane, tool, name, launcher string, pid int, parent *SessionLink) {
	if parent == nil || !IsSessionID(parent.SessionID) {
		return
	}
	link := parent.stamped()
	b, _ := json.Marshal(link)
	quickTmux(socket, "set-option", "-p", "-t", pane, "@sunstack_started_by", strconv.Itoa(pid)+" "+string(b))
	var sid string
	if tool == "claude" {
		list, _ := claudeSessionsOf(pid)
		for _, s := range list {
			if s.PID == pid {
				sid = s.SessionID
				break
			}
		}
	} else if path := paneTranscript(socket, pane, tool); path != "" {
		sid = transcriptID(tool, path)
	}
	if IsSessionID(sid) && sid != link.SessionID {
		RecordRan(sid, Ran{Name: name, Launcher: launcher, Pane: pane, StartedBy: link})
	}
}

// StarterMark is valid only with a launcher mark checked against the CLI PID.
func StarterMark(mark, launcher string) *SessionLink {
	_, pid, _ := strings.Cut(launcher, " ")
	p, data, ok := strings.Cut(mark, " ")
	var link SessionLink
	if !ok || pid == "" || pid != p || json.Unmarshal([]byte(data), &link) != nil || !IsSessionID(link.SessionID) {
		return nil
	}
	return &link
}

func (l *SessionLink) stamped() *SessionLink {
	c := *l
	if c.Name == "" {
		c.Name = readRan(c.SessionID).Name
	}
	c.At = time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	return &c
}

// SessionRecord reads the local links, including a newly started session
// whose prompt hook hasn't run yet. Tree never writes a record.
func (s *HostSession) SessionRecord() Ran {
	r := readRan(s.SessionID)
	if r.StartedBy == nil {
		r.StartedBy = s.starter
	}
	return r
}

func (l *SessionLink) messaged(sid string) {
	if l != nil && l.SessionID != sid {
		RecordRan(sid, Ran{LastMessagedBy: l.stamped()})
	}
}

// The accepted turn identifies the target even if the pane later exits.
func transcriptID(tool, path string) string {
	if tool == "claude" {
		return strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	var meta struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(firstLine(path), &meta)
	return meta.Payload.ID
}

func (l *SessionLink) drove(tr *transcript, socket, pane string) {
	if l == nil || tr == nil {
		return
	}
	sid := transcriptID(tr.tool, tr.path)
	if !IsSessionID(sid) || l.SessionID == sid {
		return
	}
	r := Ran{LastDrivenBy: l.stamped()}
	// Bind a delayed first prompt to its spawn before the pane disappears.
	if mark, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{@sunstack_launcher}\t#{@sunstack_started_by}\t#{@sunstack_label}"); err == nil {
		parts := strings.SplitN(strings.TrimSuffix(string(mark), "\n"), "\t", 3)
		if len(parts) == 3 && parts[1] != "" {
			launcher, pid, _ := strings.Cut(parts[0], " ")
			if current, _, ok := paneToolProc(socket, pane, tr.tool); ok && strconv.Itoa(current) == pid {
				r.StartedBy = StarterMark(parts[1], parts[0])
				r.Name, r.Launcher = parts[2], launcher
			}
		}
	}
	RecordRan(sid, r)
}
