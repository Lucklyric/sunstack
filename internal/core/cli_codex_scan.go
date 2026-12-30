package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How Codex's sessions are found: the rollout that each of its processes, or
// its shared process, holds open.

// codexSessions finds codex processes with a terminal and the thread each
// holds open, or, for Codex 0.172 and later, the thread the shared
// background process writes for it.
func codexSessions() ([]*HostSession, error) {
	return codexSessionsIn(&processTable{}, tmuxPanes(), nil, codexHome())
}

// codexScan looks in the home of every launcher too.
func codexScan(in *scanInput) ([]*HostSession, error) {
	homes := []string{codexHome()}
	if in.cfg != nil {
		homes = in.cfg.codexHomes()
	}
	return codexSessionsIn(&in.procs, in.panes, in.blocked, homes...)
}

func codexSessionsIn(procs *processTable, panes map[string]paneInfo, blocked map[string]string, homes ...string) ([]*HostSession, error) {
	if runtime.GOOS == "windows" || os.Getenv("SUNSTACK_CODEX_SCAN") == "off" {
		codexHeld.scanned(codexFacts{})
		return nil, nil
	}
	pool, err := codexPoolIn(procs)
	if err != nil {
		codexHeld.scanned(codexFacts{blind: true})
		return nil, err
	}
	pool.homes = homes
	// What this look at the processes proves about threads with no window
	// of their own: the session list reads it (sessions.go).
	facts := codexFacts{open: map[string]bool{}, loose: map[string]bool{}}
	// Published when this look is complete: the connector scans from more
	// than one goroutine, and a published value is never written again.
	defer func() { codexHeld.scanned(facts) }()
	for _, f := range pool.shared {
		if strings.HasSuffix(f, ".jsonl") && strings.HasPrefix(filepath.Base(f), "rollout-") && inCodexHomes(f, homes) {
			facts.open[realPath(f)] = true
		}
	}
	for _, w := range pool.windows {
		facts.blind = facts.blind || w.unreadable
	}
	facts.blind = facts.blind || len(pool.failed) > 0
	pool.matchRecorded(panes)
	pool.matchScreens(panes)
	var list []*HostSession
	var issues []ScanIssue
	var ambiguousPane bool
	for _, w := range pool.windows {
		rollout, ambiguous := pool.pair(w)
		if rollout == "" {
			facts.unpaired = append(facts.unpaired, w.pid)
		}
		if rollout == "" && w.cwd != "" {
			facts.loose[realPath(w.cwd)] = true
		}
		if ambiguous || w.unreadable {
			reason := strconv.Itoa(w.pid)
			issue := ScanIssue{PID: w.pid, Reason: "unreadable"}
			if ambiguous {
				reason += " (ambiguous thread)"
				issue.Reason = "ambiguous_thread"
				issue.Folder, issue.Compare, issue.VisiblePrompts, issue.Candidates = w.cwd, w.compare, w.visible, w.cands
				if p, ok := panes[w.tty]; ok {
					reason += " in pane " + p.id
					issue.Pane, issue.Where = p.id, p.where
					ambiguousPane = true
				}
			}
			if blocked != nil && w.tty != "" {
				blocked[w.tty] = reason
			} else {
				pool.failed = append(pool.failed, reason)
				issues = append(issues, issue)
			}
			continue
		}
		if rollout == "" || !inCodexHomes(rollout, homes) {
			continue // a helper, another Codex home's process, or no thread to tell
		}
		s := &HostSession{Tool: "codex", Kind: "interactive", PID: w.pid, TTY: w.tty, Cwd: w.cwd, Transcript: rollout, PaneProof: w.proof}
		s.SessionID, s.Status, s.Activity = codexRollout(rollout)
		if s.Cwd == "" {
			s.Cwd = rolloutCwd(rollout)
		}
		list = append(list, s)
	}
	if len(pool.failed) > 0 {
		note := strings.Join(pool.failed, ", ")
		if ambiguousPane {
			note += ". Several Codex windows in one folder share one writer, and nothing ties a window's process to its thread. To label each affected pane, run sunstack name <label> in that pane or sunstack name <pane> <label> from its tmux server. A label alone cannot verify a thread. A prompt sent with sunstack drive <pane> ties that pane to the thread that records it."
		}
		return list, &unprovenError{msg: fmt.Sprintf("could not inspect codex process(es) %s", note), issues: issues}
	}
	return list, nil
}

// mayRunUnproven refuses a resume of a Codex session that a window with no
// proven thread may already run: one started as codex resume <sid>, or, with
// a Codex process holding the record, an ambiguous one. The last scan was
// complete (ambiguousOnly).
func mayRunUnproven(sid string, issues []ScanIssue) error {
	facts := codexFactsNow()
	at := map[int]string{}
	var panes []string
	for _, i := range issues {
		if i.Pane != "" {
			at[i.PID] = " in pane " + i.Pane
			panes = append(panes, i.Pane)
		}
	}
	for _, pid := range facts.unpaired {
		if startedToResume(pid, sid) {
			return fail(ExitFail, "ambiguous_thread", "Codex process %d%s was started to resume session %s, and its thread is not proven yet: look at that window, and answer or close it there. Nothing was started", pid, at[pid], sid)
		}
	}
	if len(issues) == 0 {
		return nil
	}
	for path := range facts.open {
		if codexRecordID(path) != sid {
			continue
		}
		if len(panes) == 0 {
			return fail(ExitFail, "ambiguous_thread", "a Codex process holds the record of session %s, and a Codex window outside tmux may show it: close Codex where it runs. Nothing was started", sid)
		}
		return fail(ExitFail, "ambiguous_thread", "a Codex process holds the record of session %s, and a Codex window with no proven thread may show it: settle pane %s first (sunstack pair <pane> <session id> states its thread, a prompt sent with sunstack drive <pane> proves it, or close it). Nothing was started", sid, strings.Join(panes, ", "))
	}
	return nil
}

// codexFacts are the rollout files a running Codex process holds open, and
// the folders where a Codex window has no proven thread. The shared process
// keeps a thread's file open after its window closed.
type codexFacts = heldRecords

var codexHeld = &heldStore{}

func publishCodexFacts(f codexFacts) { codexHeld.publish(f) }
func codexFactsNow() codexFacts      { return codexHeld.now() }

// codexWindow is a codex process with a terminal.
type codexWindow struct {
	pid                  int
	tty, cwd             string
	rollout              string // held directly or verified against a recorded session
	conflict, unreadable bool
	started              time.Time
	// From the screen comparison (cli_codex_screenpair.go): how the thread was found
	// (screen or stated), or, for a window that stays ambiguous, its facts.
	proof, compare string
	visible        int
	cands          []ThreadCandidate
}

// codexPool is one look at this user's codex processes: the windows, and the
// files the shared background processes (no terminal) hold open.
type codexPool struct {
	homes   []string
	windows []codexWindow
	shared  []string
	failed  []string
}

func readCodexPool() (*codexPool, error) { return codexPoolIn(&processTable{}) }

func codexPoolIn(t *processTable) (*codexPool, error) {
	rows, open, err := cliProcesses(t, cliOf("codex"))
	if err != nil {
		return nil, err
	}
	pool := &codexPool{}
	for _, f := range rows {
		pid, _ := strconv.Atoi(f[0])
		files, cwd, ferr := open(pid)
		if f[1] == "??" || f[1] == "?" {
			if ferr != nil {
				pool.failed = append(pool.failed, f[0]+" (shared process)")
				continue
			}
			pool.shared = append(pool.shared, files...)
			continue
		}
		rollout := mainRollout(files)
		if ferr != nil && rollout == "" {
			// The check failed before it found the transcript: that is not
			// the same as "no session here".
			if processAlive(pid) {
				pool.windows = append(pool.windows, codexWindow{pid: pid, tty: strings.TrimPrefix(f[1], "/dev/"), unreadable: true})
			}
			continue
		}
		started, _ := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(f[2:7], " "), time.UTC)
		pool.windows = append(pool.windows, codexWindow{pid: pid, tty: strings.TrimPrefix(f[1], "/dev/"), cwd: cwd, rollout: rollout, started: started})
	}
	return pool, nil
}

// threadFor is the thread the shared process writes for window w, or "" when
// it cannot be told: another window without its own thread works in the same
// folder, or several threads there could be its.
func (pool *codexPool) threadFor(w codexWindow) string {
	path, _ := pool.pair(w)
	return path
}

// pair distinguishes a window without a thread from an ambiguous match.
func (pool *codexPool) pair(w codexWindow) (path string, ambiguous bool) {
	if w.conflict {
		return "", true
	}
	if w.rollout != "" {
		return w.rollout, false
	}
	if w.cwd == "" {
		return "", false
	}
	for _, o := range pool.windows {
		if o.pid != w.pid && o.rollout == "" && realPath(o.cwd) == realPath(w.cwd) {
			return "", true
		}
	}
	all, after := sharedThreads(pool.shared, w.cwd, w.started, pool.homes...)
	switch {
	case len(after) == 1:
		return after[0], false
	case len(after) == 0 && len(all) == 1:
		return all[0], false
	}
	return "", len(all) > 0
}

// inCodexHome reports whether a transcript lies under this user's Codex home
// ($CODEX_HOME, else ~/.codex). A codex process that writes elsewhere runs
// with another home and is not one of this host's sessions.
func inCodexHome(rollout string) bool {
	return inHome(rollout, codexHome())
}

func inCodexHomes(path string, homes []string) bool {
	if len(homes) == 0 {
		return inCodexHome(path)
	}
	for _, home := range homes {
		if inHome(path, home) {
			return true
		}
	}
	return false
}

func inHome(rollout, home string) bool {
	if home == "" {
		home = codexHome()
	}
	rel, err := filepath.Rel(realPath(home), realPath(rollout))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// mainRollout prefers a top-level session to a subagent thread.
func mainRollout(files []string) string {
	var cands []string
	for _, f := range files {
		if strings.HasSuffix(f, ".jsonl") && strings.HasPrefix(filepath.Base(f), "rollout-") {
			cands = append(cands, f)
		}
	}
	for _, f := range cands {
		if src, ok := rolloutSource(f); ok && src {
			return f
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return ""
}

// sharedCodexRollout finds the thread of the Codex window pid (working in
// cwd, started at started) that a shared Codex process writes (codexPool).
func sharedCodexRollout(pid int, cwd string, started time.Time) string {
	if cwd == "" || runtime.GOOS == "windows" {
		return ""
	}
	pool, err := readCodexPool()
	if err != nil {
		return ""
	}
	pool.matchRecorded(tmuxPanes())
	for _, w := range pool.windows {
		if w.pid == pid && SamePath(w.cwd, cwd) {
			return pool.threadFor(w)
		}
	}
	return ""
}

// pickSharedRollout picks the window's thread among the files a shared
// process holds open: the top-level threads of its folder, the one that began
// after the window started (a thread begins with its first prompt), else the
// only one there (a resumed thread). Several possible threads: "", since
// another client (an app, a second window) may own the newest.
func pickSharedRollout(files []string, cwd string, started time.Time) string {
	pool := codexPool{shared: files}
	return pool.threadFor(codexWindow{cwd: cwd, started: started})
}

// sharedCodexThreads lists the top-level threads a shared Codex process
// writes for the folder: those begun since the window started, else all of
// them. Drive picks among them by the prompt it typed.
func sharedCodexThreads(cwd string, started time.Time) []string {
	if cwd == "" {
		return nil
	}
	pool, err := readCodexPool()
	if err != nil {
		return nil
	}
	all, after := sharedThreads(pool.shared, cwd, started, codexHome())
	if len(after) > 0 {
		return after
	}
	return all
}

// sharedThreads reads the threads among files: every top-level one of the
// folder, and those begun at or after started.
func sharedThreads(files []string, cwd string, started time.Time, homes ...string) (all, after []string) {
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f] || !strings.HasSuffix(f, ".jsonl") || !strings.HasPrefix(filepath.Base(f), "rollout-") || !inCodexHomes(f, homes) {
			continue
		}
		seen[f] = true
		var m struct {
			Type    string `json:"type"`
			Payload struct {
				Timestamp time.Time `json:"timestamp"`
				Cwd       string    `json:"cwd"`
				codexOrigin
			} `json:"payload"`
		}
		if json.Unmarshal(firstLine(f), &m) != nil || m.Type != "session_meta" || !m.Payload.main() {
			continue
		}
		if realPath(m.Payload.Cwd) != realPath(cwd) {
			continue
		}
		all = append(all, f)
		if !m.Payload.Timestamp.Before(started) {
			after = append(after, f)
		}
	}
	return all, after
}

// codexOrigin says in a thread's session_meta line where it comes from.
type codexOrigin struct {
	Source       json.RawMessage `json:"source"`
	ThreadSource string          `json:"thread_source"`
}

// main: the thread is a window's own conversation. A subagent's is not, and
// neither is a side chat, which ends its turns while the window's goes on.
func (o codexOrigin) main() bool {
	return (len(o.Source) == 0 || o.Source[0] == '"') && o.ThreadSource != "tui_side_chat"
}

// rolloutSource reads the session_meta line: ok, and whether the thread is a
// window's own (main).
func rolloutSource(path string) (bool, bool) {
	line := firstLine(path)
	var m struct {
		Type    string      `json:"type"`
		Payload codexOrigin `json:"payload"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "session_meta" {
		return false, false
	}
	return true, m.Payload.main()
}

func rolloutCwd(path string) string {
	var m struct {
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(firstLine(path), &m)
	return m.Payload.Cwd
}

func codexScanned() bool {
	return runtime.GOOS != "windows" && os.Getenv("SUNSTACK_CODEX_SCAN") != "off"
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
		m := codexRollouts(filepath.Join(home, "sessions"), "-"+sid+".jsonl")
		if len(m) == 1 {
			return m[0]
		}
	}
	return ""
}

// Include non-default Codex accounts in both identification and duplicate checks.
func (cfg *LaunchConfig) codexHomes() []string {
	homes := []string{codexHome()}
	for _, l := range cfg.Launchers {
		if d := expandHome(l.Env["CODEX_HOME"]); l.Tool == "codex" && d != "" && !slices.ContainsFunc(homes, func(h string) bool { return SamePath(h, d) }) {
			homes = append(homes, d)
		}
	}
	return homes
}

// codexHeldElsewhere checks a resume of sid after a complete scan: it is
// refused when a window with no proven thread may run it. unheld: no Codex
// process holds its record.
func codexHeldElsewhere(sid string, issues []ScanIssue) (unheld bool, err error) {
	if err := mayRunUnproven(sid, issues); err != nil {
		return false, err
	}
	facts := codexFactsNow() // of the scan just made
	unheld = !facts.blind
	for path := range facts.open {
		unheld = unheld && codexRecordID(path) != sid
	}
	return unheld, nil
}

// codexRecordElsewhere looks for a thread's rollout in every Codex home.
func codexRecordElsewhere(sid string) string {
	cfg, err := LoadLaunch()
	if err != nil {
		return ""
	}
	for _, home := range cfg.codexHomes() {
		if path := codexRolloutIn(home, sid, time.Now()); path != "" {
			return path
		}
	}
	return ""
}

// codexRunning is the thread whose file Codex's process pid itself holds.
func codexRunning(p paneInfo, pid int) *HostSession {
	files, cwd, err := openFiles(pid)
	r := mainRollout(files)
	if err != nil && r == "" || r == "" || !inCodexHomes(r, []string{codexHome()}) {
		return nil
	}
	s := &HostSession{Tool: "codex", Kind: "interactive", PID: pid, TTY: p.tty, Cwd: cwd, Transcript: r}
	s.SessionID, s.Status, s.Activity = codexRollout(r)
	if s.SessionID == "" || s.Status == "" {
		return nil // its file has only begun
	}
	return s
}

func codexStateNow(s *liveSession, p *followedPane) {
	if s.Transcript == "" {
		return
	}
	if _, st, a := codexRollout(s.Transcript); st != "" {
		s.Status, s.Activity = st, a
	}
	if p != nil {
		if screen := paneScreen(p.socket, p.id); screen != "" && paneWaits("codex", screen) {
			s.Status = "waiting"
		}
	}
}

// codexRecords lists the threads of every Codex home.
func codexRecords(_ []string, withArchived bool) (rows []*Session, archived int) {
	homes := []string{codexHome()}
	if cfg, err := LoadLaunch(); err == nil {
		homes = cfg.codexHomes()
	}
	children := map[string]int{}
	byID := map[string]*Session{}
	for _, home := range homes {
		files := codexRollouts(filepath.Join(home, "sessions"), ".jsonl")
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil {
				continue
			}
			var m struct {
				ID      string `json:"id"` // the older form, with no payload
				Payload struct {
					ID         string          `json:"id"`
					Cwd        string          `json:"cwd"`
					Source     json.RawMessage `json:"source,omitempty"`
					Originator string          `json:"originator"`
					Parent     string          `json:"parent_thread_id"`
				} `json:"payload"`
			}
			// Only what the list needs of the first line is kept.
			meta := recordFact(f, st, func(r *recordFacts) **json.RawMessage { return &r.Codex }, func() json.RawMessage {
				_ = json.Unmarshal(firstLine(f), &m)
				raw, _ := json.Marshal(m)
				return raw
			})
			_ = json.Unmarshal(meta, &m)
			id := m.Payload.ID
			if id == "" {
				id = m.ID
			}
			if base := strings.TrimSuffix(filepath.Base(f), ".jsonl"); id == "" && len(base) > 36 {
				id = base[len(base)-36:]
			}
			if !IsSessionID(id) {
				continue
			}
			if m.Payload.Parent != "" || len(m.Payload.Source) > 0 && m.Payload.Source[0] != '"' {
				children[m.Payload.Parent]++
				continue
			}
			if old := byID[id]; old != nil && !st.ModTime().After(old.at) {
				continue
			}
			s := &Session{ID: id, Tool: "codex", Folder: m.Payload.Cwd, path: f, at: st.ModTime(), origin: "app"}
			var source string
			_ = json.Unmarshal(m.Payload.Source, &source)
			switch {
			case source == "exec":
				s.origin = "exec"
			case m.Payload.Originator == "codex-tui" || m.Payload.Originator == "" && source == "cli":
				s.origin = "cli"
			}
			if old := byID[id]; old != nil {
				*old = *s
				continue
			}
			byID[id] = s
			rows = append(rows, s)
		}
	}
	for id, n := range children {
		if s := byID[id]; s != nil {
			s.subagents = n
		}
	}
	for _, home := range homes {
		files, _ := filepath.Glob(filepath.Join(home, "archived_sessions", "rollout-*"))
		for _, f := range files {
			base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f), ".zst"), ".jsonl")
			st, err := os.Stat(f)
			if err != nil || len(base) < 36 || !IsSessionID(base[len(base)-36:]) || byID[base[len(base)-36:]] != nil {
				continue
			}
			if !withArchived {
				archived++
				continue
			}
			s := &Session{ID: base[len(base)-36:], Tool: "codex", Archived: true, path: f, at: st.ModTime(), origin: "app"}
			byID[s.ID] = s
			rows = append(rows, s)
		}
	}
	return rows, archived
}
