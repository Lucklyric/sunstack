package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// How Claude Code's sessions are found: its own list of its processes, the
// files it keeps for them, and its transcripts.

// claudeSessions reads `claude agents --json` for the default config folder
// and every other one this host runs (ClaudeConfigDirs). SUNSTACK_CLAUDE_AGENTS
// names a file with the default folder's JSON instead (tests); another
// folder's then comes from its sunstack-agents.json.
func claudeSessions() ([]*HostSession, error) { return claudeSessionsFrom(nil, 0) }

// claudeSessionsFrom lists the sessions of the default folder and dirs: all,
// or only that of the process only.
func claudeSessionsFrom(dirs []string, only int) ([]*HostSession, error) {
	if !claudeListed() {
		return nil, nil
	}
	out, defErr := claudeSessionsIn("", only)
	failed := 0
	if dirs == nil {
		dirs = ClaudeConfigDirs()
	}
	for _, d := range dirs {
		list, err := claudeSessionsIn(d, only)
		if err != nil {
			failed++ // the folder's name may name an account: the note goes into the org snapshot
			continue
		}
		out = append(out, list...)
	}
	switch {
	case defErr != nil && failed > 0:
		return out, fmt.Errorf("%v; and %d other Claude config folder(s) could not be listed", defErr, failed)
	case defErr != nil:
		return out, defErr // the other folders' sessions are still listed
	case failed > 0:
		return out, fmt.Errorf("%d other Claude config folder(s) could not be listed", failed)
	}
	return out, nil
}

func claudeScan(in *scanInput) ([]*HostSession, error) {
	dirs := in.dirs
	if dirs == nil && claudeListed() {
		dirs = claudeConfigDirs(true, &in.procs)
	}
	return claudeSessionsFrom(dirs, 0)
}

// claudeListed says whether there is a claude to ask for its sessions.
func claudeListed() bool {
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") != "" {
		return true
	}
	_, err := exec.LookPath("claude")
	return err == nil
}

const backgroundStaleAfter = 7 * 24 * time.Hour

// Claude's agent list gives a job's start time. Its state file records
// the last change, including time spent waiting without a transcript.
func backgroundUpdated(dir, job, sid string) time.Time {
	if job == "" || job == "." || job == ".." || filepath.Base(job) != job {
		return time.Time{}
	}
	if dir == "" {
		dir = DefaultClaudeDir()
	}
	f, err := os.OpenInRoot(filepath.Join(dir, "jobs"), filepath.Join(job, "state.json"))
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	var state struct {
		SessionID string    `json:"sessionId"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	if json.NewDecoder(f).Decode(&state) != nil || state.SessionID != "" && sid != "" && state.SessionID != sid {
		return time.Time{}
	}
	return state.UpdatedAt
}

// activities: most sessions rest, and each look reads the end of all their
// transcripts.
var activities fileMemo[Activity]

// claudeLists keeps, in this process only, the list that claude gave for a
// config folder, with the files it is made from as they were before. To start
// claude costs about 100 ms of CPU, and most looks find nothing changed.
var claudeLists struct {
	sync.Mutex
	of map[string]claudeList
}

type claudeList struct {
	from string
	at   time.Time
	data []byte
}

// claudeListFor is how long a list holds when its files stay as they are:
// Claude Code does not say what else it may look at.
const claudeListFor = time.Minute

// claudeAgents is the output of claude agents --json for a config folder.
func claudeAgents(dir string) ([]byte, error) {
	from := claudeListFrom(dir)
	claudeLists.Lock()
	l, ok := claudeLists.of[dir]
	claudeLists.Unlock()
	if ok && l.from == from && time.Since(l.at) < claudeListFor {
		return l.data, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "agents", "--json")
	cmd.Env = claudeEnv(dir)    // never only the folder the caller runs on
	cmd.WaitDelay = time.Second // a child holding the pipe open must not hold the scan
	began := time.Now()
	b, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	claudeLists.Lock()
	defer claudeLists.Unlock()
	if claudeLists.of == nil {
		claudeLists.of = map[string]claudeList{}
	}
	claudeLists.of[dir] = claudeList{from, began, b}
	return b, nil
}

// claudeListFrom tells one state of the files behind a config folder's list
// from another: the file of each process and whether it runs, and the state of
// each background job.
func claudeListFrom(dir string) string {
	if dir == "" {
		dir = DefaultClaudeDir()
	}
	var b strings.Builder
	add := func(path string) {
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", path, st.Size(), st.ModTime().UnixNano())
		}
	}
	for _, n := range dirNames(filepath.Join(dir, "sessions")) {
		if pid, ok := strings.CutSuffix(n, ".json"); ok {
			add(filepath.Join(dir, "sessions", n))
			if p, err := strconv.Atoi(pid); err == nil {
				fmt.Fprintln(&b, processRuns(p))
			}
		}
	}
	for _, n := range dirNames(filepath.Join(dir, "jobs")) {
		add(filepath.Join(dir, "jobs", n, "state.json"))
	}
	add(filepath.Join(dir, "daemon.status.json"))
	return b.String()
}

// claudeSessionsIn lists the sessions of one config folder ("" the default):
// all, or only that of the process only.
func claudeSessionsIn(dir string, only int) ([]*HostSession, error) {
	var data []byte
	if f := os.Getenv("SUNSTACK_CLAUDE_AGENTS"); f != "" {
		if dir != "" {
			f = filepath.Join(dir, "sunstack-agents.json")
		}
		b, err := os.ReadFile(f)
		if err != nil {
			if dir != "" && os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		data = b
	} else {
		b, err := claudeAgents(dir)
		if err != nil {
			return nil, err
		}
		data = b
	}
	var list []struct {
		PID       int    `json:"pid"`
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
		Kind      string `json:"kind"`
		ID        string `json:"id"` // a background session's job ID
		Name      string `json:"name"`
		Status    string `json:"status"`
		State     string `json:"state"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	var out []*HostSession
	for _, e := range list {
		if only != 0 && e.PID != only {
			continue // its records are looked up and read for nothing
		}
		s := &HostSession{Tool: "claude", Kind: e.Kind, PID: e.PID, SessionID: e.SessionID, Name: e.Name, Cwd: e.Cwd, Status: e.Status, ConfigDir: dir}
		if s.Status == "" {
			s.Status = e.State // background sessions report a state instead
		}
		if s.Status == "" {
			s.Status = "unknown"
		}
		// The list calls it interactive, and busy while only a command of it
		// runs in the background: the process's own file tells both apart.
		c := claudeFile(dir, e.PID, e.SessionID)
		s.Headless = c.Entrypoint == headless
		if c.background && (s.Status == "busy" || s.Status == "idle") {
			s.Status, s.BackgroundCommand = c.Status, true
		}
		if s.SessionID != "" {
			if t := claudeTranscriptIn(dir, s.SessionID); t != "" {
				s.Transcript = t
				s.Activity = activities.get(t, func() Activity { return claudeActivity(t) })
			}
		}
		if s.Kind == "background" {
			s.Job = e.ID
			if updated := backgroundUpdated(dir, e.ID, s.SessionID); !updated.IsZero() {
				s.Activity.LastActive = updated.UTC().Format(time.RFC3339Nano)
				if time.Since(updated) > backgroundStaleAfter {
					s.Status = "stale"
				}
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// launcherConfigDirs are the Claude config folders this host's launchers set.
func launcherConfigDirs() []string {
	c, err := LoadLaunch()
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range c.Launchers {
		if d := l.Env["CLAUDE_CONFIG_DIR"]; l.Tool == "claude" && d != "" {
			out = append(out, expandHome(d))
		}
	}
	return out
}

func claudeScanned() bool {
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") != "" {
		return true
	}
	_, err := exec.LookPath("claude")
	return err == nil
}

type claudeState struct {
	SessionID  string `json:"sessionId"`
	Entrypoint string `json:"entrypoint"`
	Status     string `json:"status"`
	Cwd        string `json:"cwd"`
	background bool   // its turn is over and a command of it still runs
}

// headless is the entrypoint of claude -p.
const headless = "sdk-cli"

// claudeFile is what Claude Code keeps for one of its processes, empty when
// it is not of the session sid ("" for any).
func claudeFile(dir string, pid int, sid string) (c claudeState) {
	if dir == "" {
		dir = DefaultClaudeDir()
	}
	b, err := os.ReadFile(filepath.Join(dir, "sessions", fmt.Sprint(pid)+".json"))
	if err != nil || json.Unmarshal(b, &c) != nil || sid != "" && c.SessionID != sid {
		return claudeState{}
	}
	if c.Status == "shell" { // at its prompt, with a command in the background
		c.Status, c.background = "idle", true
	}
	return c
}

// claudeRunning is the session of Claude Code's process pid, from the file it
// keeps for the process.
func claudeRunning(p paneInfo, pid int) *HostSession {
	for _, dir := range append([]string{""}, readClaudeDirs()...) {
		c := claudeFile(dir, pid, "")
		if c.SessionID == "" || c.Status == "" {
			continue
		}
		s := &HostSession{Tool: "claude", Kind: "interactive", PID: pid, SessionID: c.SessionID, Cwd: c.Cwd, Status: c.Status, TTY: p.tty, ConfigDir: dir, Headless: c.Entrypoint == headless, BackgroundCommand: c.background}
		s.Transcript = claudeTranscriptIn(dir, c.SessionID)
		return s
	}
	return nil
}

func claudeStateNow(s *liveSession, _ *followedPane) {
	if c := claudeFile(s.ConfigDir, s.PID, s.SessionID); c.Status == "busy" || c.Status == "idle" || c.Status == "waiting" {
		s.Status, s.BackgroundCommand = c.Status, c.background
	}
}

// claudeRecords lists the transcripts of the default folder and of dirs.
func claudeRecords(dirs []string, _ bool) (rows []*Session, archived int) {
	seen := map[string]bool{}
	for _, d := range append([]string{DefaultClaudeDir()}, dirs...) {
		var files []string
		for _, p := range dirNames(filepath.Join(d, "projects")) {
			p = filepath.Join(d, "projects", p)
			for _, f := range dirNames(p) {
				if strings.HasSuffix(f, ".jsonl") {
					files = append(files, filepath.Join(p, f))
				}
			}
		}
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			st, err := os.Stat(f)
			if err != nil || !IsSessionID(id) || seen["claude "+id] {
				continue
			}
			seen["claude "+id] = true
			s := &Session{ID: id, Tool: "claude", path: f, at: st.ModTime(), origin: "cli"}
			head := recordFact(f, st, func(r *recordFacts) **recordHead { return &r.Head }, func() (h recordHead) {
				h.Folder, h.Name, h.Origin = claudeHead(f)
				return h
			})
			s.Folder, s.Name, s.origin = head.Folder, head.Name, head.Origin
			rows = append(rows, s)
		}
	}
	return rows, 0
}

// claudeHead reads the start of a Claude Code transcript: the working
// folder of its first record that names one, the name the user gave the
// session, and where it was started from. A transcript whose first 256 KB
// name no folder gets it from its end.
func claudeHead(path string) (folder, name, origin string) {
	origin = "cli"
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := func(data []byte) {
		for _, l := range bytes.Split(data, []byte("\n")) {
			if folder != "" && !bytes.Contains(l, []byte(`"custom-title"`)) {
				continue
			}
			var e struct {
				Type       string `json:"type"`
				Cwd        string `json:"cwd"`
				Title      string `json:"customTitle"`
				Entrypoint string `json:"entrypoint"`
			}
			if json.Unmarshal(l, &e) != nil {
				continue
			}
			if e.Type == "custom-title" && e.Title != "" {
				name = oneLine(e.Title)
			}
			if folder == "" && e.Cwd != "" {
				folder = e.Cwd
				if e.Entrypoint != "" && e.Entrypoint != "cli" {
					origin = "app"
				}
			}
		}
	}
	head := make([]byte, 256<<10)
	n, _ := bufio.NewReader(f).Read(head)
	for n < len(head) {
		m, err := f.Read(head[n:])
		if m == 0 || err != nil {
			break
		}
		n += m
	}
	scan(head[:n])
	if folder == "" {
		scan(tail(path, 64<<10))
	}
	return
}
