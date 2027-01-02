package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Two local caches for the read commands (sunstack sessions, sunstack
// session), each with one rule:
//
//   - Record facts: what was read from a record file is used again only
//     while the file's size and modification time are the same.
//   - The live look: the connector's last look at the processes is used
//     only by a read, only when it began at most LiveMaxAge ago, after the
//     last time Sunstack typed into, opened or closed a pane, by a
//     connector that still runs, on the same Sunstack version.
//
// Everything that types, starts, stops or checks a grant looks at the
// processes itself. A cache file that is missing, unreadable or of another
// version is ignored and written again, never an error.

// LiveMaxAge is how old the connector's look may be for a read. The
// connector looks every 10 seconds and a look takes a few seconds.
const LiveMaxAge = 15 * time.Second

const cacheVersion = 1

func cacheFile(name string) string { return filepath.Join(Home(), "cache", name) }

// writeCache writes v to a cache file for this user only, whole or not at all.
func writeCache(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	path := cacheFile(name)
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), name+".*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), 0o600) != nil || os.Rename(tmp.Name(), path) != nil {
		os.Remove(tmp.Name())
	}
}

// ---- the live look ----

// KeepLiveLook makes BuildOrg leave its look at the processes for the read
// commands. The connector sets it.
var KeepLiveLook bool

// liveSession is a running session with the fields the snapshot form of
// HostSession leaves out.
type liveSession struct {
	*HostSession
	Socket     string       `json:"x_socket,omitempty"`
	Window     string       `json:"x_window,omitempty"`
	Starter    *SessionLink `json:"x_starter,omitempty"`
	Dup        []string     `json:"x_dup,omitempty"`
	Transcript string       `json:"x_transcript,omitempty"`
	ConfigDir  string       `json:"x_config_dir,omitempty"`
	SameAgent  int          `json:"x_same_agent,omitempty"`
}

type liveLook struct {
	V        int       `json:"v"`
	Sunstack string    `json:"sunstack"`
	At       time.Time `json:"at"` // when the look began
	// Seen is when it was last brought up to what tmux said (tmuxsync.go),
	// and Followed that it is at every change there.
	Seen       time.Time     `json:"seen"`
	Followed   bool          `json:"followed,omitempty"`
	Panes      []SeenPane    `json:"panes"`             // nil: not known
	PanesAt    time.Time     `json:"panes_at,omitzero"` // when tmux was asked for them: At and Seen can be later
	PID        int           `json:"pid"`
	Started    string        `json:"started"`
	Sessions   []liveSession `json:"sessions"`
	Notes      []string      `json:"notes,omitempty"`
	Issues     []ScanIssue   `json:"issues,omitempty"`
	CodexBlind bool          `json:"codex_blind,omitempty"`
	CodexOpen  []string      `json:"codex_open,omitempty"`
	CodexLoose []string      `json:"codex_loose,omitempty"`
}

// newLiveLook is a whole look that began at began.
func newLiveLook(began time.Time, sessions []*HostSession, notes []string, issues []ScanIssue) *liveLook {
	l := &liveLook{Seen: time.Now().UTC(), V: cacheVersion, Sunstack: IssueVersion, At: began.UTC(), PID: os.Getpid(), Started: ProcStart(os.Getpid()), Notes: notes, Issues: issues}
	for _, s := range sessions {
		l.Sessions = append(l.Sessions, liveSession{HostSession: s, Socket: s.socket, Window: s.window, Starter: s.starter, Dup: s.Dup, Transcript: s.Transcript, ConfigDir: s.ConfigDir, SameAgent: s.SameAgent})
	}
	facts := cliOf(unprovenCLI()).held.now()
	l.CodexBlind = facts.blind
	for p := range facts.open {
		l.CodexOpen = append(l.CodexOpen, p)
	}
	for p := range facts.loose {
		l.CodexLoose = append(l.CodexLoose, p)
	}
	return l
}

func saveLiveLook(began time.Time, sessions []*HostSession, notes []string, issues []ScanIssue) {
	writeCache("live.json", newLiveLook(began, sessions, notes, issues))
}

// hostSessions are the sessions of a look with every field they had.
func (l *liveLook) hostSessions() (sessions []*HostSession) {
	for _, s := range l.Sessions {
		if s.HostSession == nil {
			continue
		}
		h := s.HostSession
		h.socket, h.window, h.starter, h.Dup, h.Transcript, h.ConfigDir, h.SameAgent = s.Socket, s.Window, s.Starter, s.Dup, s.Transcript, s.ConfigDir, s.SameAgent
		sessions = append(sessions, h)
	}
	return sessions
}

// liveChanged notes that Sunstack typed into, opened or closed a pane: a
// look that began before it is no longer used.
func liveChanged() {
	path := cacheFile("live-after")
	now := time.Now()
	if os.Chtimes(path, now, now) != nil {
		if _, err := os.Stat(filepath.Dir(path)); err == nil {
			_ = os.WriteFile(path, nil, 0o600)
		}
	}
}

// tmuxChanges are the tmux commands that change what a look saw.
var tmuxChanges = map[string]bool{"send-keys": true, "paste-buffer": true, "split-window": true, "new-window": true, "new-session": true,
	"respawn-pane": true, "kill-pane": true, "kill-window": true, "kill-session": true, "kill-server": true}

// cachedLook returns the connector's look when a read may use it, and makes
// its Codex facts the current ones.
func cachedLook() (sessions []*HostSession, notes []string, issues []ScanIssue, at time.Time, ok bool) {
	l := keptLook(func(l *liveLook, changed time.Time) bool { return l.At.After(changed) })
	if l == nil {
		return
	}
	return l.hostSessions(), l.Notes, l.Issues, l.At, true
}

var looksSeen fileMemo[time.Time]

// lookSeen is when the connector last knew the state that it keeps.
func lookSeen() time.Time {
	path := cacheFile("live.json")
	return looksSeen.get(path, func() time.Time {
		var l struct {
			Seen time.Time `json:"seen"`
		}
		if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &l) != nil {
			return time.Time{}
		}
		return l.Seen
	})
}

// keptLook is the connector's look, or nil when it is too old, another
// version's or its writer is gone, or when fits says that it does not fit
// with Sunstack's last action on a pane.
func keptLook(fits func(l *liveLook, changed time.Time) bool) *liveLook {
	data, err := os.ReadFile(cacheFile("live.json"))
	if err != nil {
		return nil
	}
	var l liveLook
	if json.Unmarshal(data, &l) != nil || l.V != cacheVersion || l.Sunstack != IssueVersion {
		return nil
	}
	if age := time.Since(l.At); age < 0 || age > LiveMaxAge {
		return nil
	}
	if st, err := os.Stat(cacheFile("live-after")); err == nil && !fits(&l, st.ModTime()) {
		return nil
	}
	if l.PID <= 0 || procGone(l.PID, l.Started) {
		return nil
	}
	facts := heldRecords{blind: l.CodexBlind, open: map[string]bool{}, loose: map[string]bool{}}
	for _, p := range l.CodexOpen {
		facts.open[p] = true
	}
	for _, p := range l.CodexLoose {
		facts.loose[p] = true
	}
	cliOf(unprovenCLI()).held.publish(facts)
	return &l
}

// cachedLookFor is cachedLook for a caller that may use it.
func cachedLookFor(allowed bool) ([]*HostSession, []string, []ScanIssue, time.Time, bool) {
	if !allowed {
		return nil, nil, nil, time.Time{}, false
	}
	return cachedLook()
}

func liveStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// fileMemo keeps, in this process only, what was read from a file for as long
// as the file has the same size and time.
type fileMemo[T any] struct {
	mu   sync.Mutex
	read map[string]memoOf[T]
}

type memoOf[T any] struct {
	size int64
	at   time.Time
	v    T
}

func (f *fileMemo[T]) get(path string, read func() T) T {
	v, _ := f.at(path, read)
	return v
}

// at is get, and what the file was like: nil when it could not be seen.
func (f *fileMemo[T]) at(path string, read func() T) (T, os.FileInfo) {
	st, err := os.Stat(path)
	if err != nil {
		return read(), nil
	}
	f.mu.Lock()
	m, ok := f.read[path]
	f.mu.Unlock()
	if ok && m.size == st.Size() && m.at.Equal(st.ModTime()) {
		return m.v, st
	}
	v := read()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.read == nil || len(f.read) > 20000 { // files that are gone are not looked for
		f.read = map[string]memoOf[T]{}
	}
	f.read[path] = memoOf[T]{st.Size(), st.ModTime(), v}
	return v, st
}

// ---- record facts ----

// recordFacts is what was read from one record file of this size and time.
type recordFacts struct {
	Size  int64 `json:"size"`
	Mtime int64 `json:"mtime"` // nanoseconds
	// The head of a Claude Code transcript, or of a Codex thread.
	Head     *recordHead      `json:"head,omitempty"`
	Codex    *json.RawMessage `json:"codex,omitempty"`
	Activity *Activity        `json:"activity,omitempty"`
	Model    *string          `json:"model,omitempty"`
	Prompts  *int             `json:"prompts,omitempty"`
}

type recordHead struct {
	Folder string `json:"folder,omitempty"`
	Name   string `json:"name,omitempty"`
	Origin string `json:"origin,omitempty"`
	Parent string `json:"parent,omitempty"` // of a subagent
}

var records struct {
	sync.Mutex
	home   string
	facts  map[string]*recordFacts
	dirty  bool
	loaded bool
}

// recordReads counts the reads of a record file the cache did not answer,
// for the tests.
var recordReads atomic.Int64

// recordFact returns one fact of the record file at path: the kept one
// while the file's size and modification time are as they were when it was
// read, otherwise what read returns now, which is then kept.
func recordFact[T any](path string, st os.FileInfo, slot func(*recordFacts) **T, read func() T) T {
	records.Lock()
	defer records.Unlock()
	if !records.loaded || records.home != Home() {
		records.loaded, records.home, records.dirty, records.facts = true, Home(), false, map[string]*recordFacts{}
		var file struct {
			V        int                     `json:"v"`
			Sunstack string                  `json:"sunstack"`
			Records  map[string]*recordFacts `json:"records"`
		}
		if data, err := os.ReadFile(cacheFile("records.json")); err == nil && json.Unmarshal(data, &file) == nil && file.V == cacheVersion && file.Sunstack == IssueVersion && file.Records != nil {
			records.facts = file.Records
		}
	}
	size, mtime := st.Size(), st.ModTime().UnixNano()
	f := records.facts[path]
	if f == nil || f.Size != size || f.Mtime != mtime {
		f = &recordFacts{Size: size, Mtime: mtime}
		records.facts[path] = f
	}
	if p := slot(f); *p == nil {
		recordReads.Add(1)
		v := read()
		*p = &v
		records.dirty = true
	}
	return **slot(f)
}

// saveRecords writes the record facts when a read added to them, without
// the files that are gone.
func saveRecords() {
	records.Lock()
	defer records.Unlock()
	if !records.dirty || records.home != Home() {
		return
	}
	for path := range records.facts {
		if _, err := os.Stat(path); err != nil {
			delete(records.facts, path)
		}
	}
	records.dirty = false
	writeCache("records.json", map[string]any{"v": cacheVersion, "sunstack": IssueVersion, "records": records.facts})
}
