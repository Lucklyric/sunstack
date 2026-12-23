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
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The session scanner (org design, v0.8): every Claude Code and Codex session
// running on this host, found from the processes themselves.
//
//   - Claude Code: `claude agents --json`, its documented session list.
//   - Codex: no list exists, so each codex process with a terminal is asked
//     which transcript (rollout) file it holds open; that names its thread,
//     and the process's working directory names its folder.
//
// The tmux pane of either comes from matching the process's terminal against
// the panes of the default tmux server and the caller's.

// HostSession is one running CLI session on this host.
type HostSession struct {
	Tool      string `json:"tool"`                 // claude or codex
	Kind      string `json:"kind,omitempty"`       // interactive or background (Claude)
	PID       int    `json:"pid,omitempty"`        // 0 for a Claude background session
	SessionID string `json:"session_id,omitempty"` // Claude session ID or Codex thread ID
	Name      string `json:"name,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Status    string `json:"status"`            // idle, busy, waiting, blocked, stale, unknown
	Reach     string `json:"reach"`             // nudge (a tmux pane: woken at once), next prompt (no pane), background
	Pending   int    `json:"pending,omitempty"` // messages in its host inbox (sessions without an agent)
	// A run of claude -p: no window and nobody at it, often a plugin's helper.
	Headless bool   `json:"headless,omitempty"`
	TTY      string `json:"tty,omitempty"`
	Pane     string `json:"pane,omitempty"`
	Where    string `json:"where,omitempty"` // tmux session:window.pane
	// How a Codex pane was tied to its thread when no process evidence did:
	// screen (the pane shows prompts of this thread only) or stated (an
	// agent or the user said so, not verified).
	PaneProof string `json:"pane_proof,omitempty"`
	// The launcher sunstack started it with (spawn, spawn --free, reopen);
	// absent for a session sunstack did not start.
	Launcher string `json:"launcher,omitempty"`
	// A background session's Claude Code job ID, and the tmux panes where a
	// claude attach of it runs in the foreground, in tmux order.
	Job        string         `json:"job,omitempty"`
	Attached   []AttachedPane `json:"attached,omitempty"`
	EndedAt    string         `json:"ended_at,omitempty"` // a closed session's last transcript write
	socket     string         // tmux server the pane was found on
	Dup        []string       `json:"-"` // every pane running this session ID, when more than one (§34.1)
	Transcript string         `json:"-"`
	ConfigDir  string         `json:"-"` // Claude config folder other than ~/.claude; never leaves the host (it may name an account)
	Activity   Activity       `json:"activity"`

	// Local views only. Keep window titles out of the hub snapshot.
	WindowName string `json:"window_name,omitempty"`
	Project    string `json:"project,omitempty"`
	window     string
	starter    *SessionLink

	// Classification
	Team      string `json:"team,omitempty"` // team ID, or the root when the team has no TEAM file
	TeamName  string `json:"team_name,omitempty"`
	Agent     string `json:"agent,omitempty"` // the agent it works as, if it holds a claim
	Label     string `json:"label,omitempty"` // <id>_<task>
	Doing     string `json:"doing,omitempty"`
	DoingAt   string `json:"doing_at,omitempty"`
	TeamRoot  string `json:"team_root,omitempty"`
	Group     string `json:"group,omitempty"` // free sessions outside a team: git remote, else folder
	SameAgent int    `json:"-"`
}

// AttachedPane is a tmux pane that shows a background session through
// claude attach.
type AttachedPane struct {
	Pane  string `json:"pane"`
	Where string `json:"where"` // tmux session:window.pane
}

// Activity is what a session did last, read from its transcript.
type Activity struct {
	Title      string `json:"title,omitempty"`
	LastPrompt string `json:"last_prompt,omitempty"`
	LastReply  string `json:"last_reply,omitempty"`
	LastActive string `json:"last_active,omitempty"`
}

// ScanSessions lists this host's sessions. Notes say which part of the scan
// could not run; a failed check never empties the list silently.
func ScanSessions() ([]*HostSession, []string) { return scanWithDirs(nil) }

// A non-nil list lets a read-only caller supply the discovered Claude
// folders without updating the host's cache.
func scanWithDirs(dirs []string) ([]*HostSession, []string) {
	return scanWithFailures(dirs, nil)
}

// Only workspace actions can localize a failed inspection to the terminal
// it affects. Inventory and recovery still need the complete list of notes.
func scanWithFailures(dirs []string, blocked map[string]string) ([]*HostSession, []string) {
	ss, notes, _ := scanWithIssues(dirs, blocked)
	return ss, notes
}

func scanWithIssues(dirs []string, blocked map[string]string) ([]*HostSession, []string, []ScanIssue) {
	return scanTools(dirs, blocked, true, true)
}

// scanTools looks at the processes of the tools asked for only. A view that
// needs one tool's sessions does not pay for the other's look (each takes
// about a second on a busy host).
func scanTools(dirs []string, blocked map[string]string, claude, codex bool) ([]*HostSession, []string, []ScanIssue) {
	cfg, err := LoadLaunch()
	if err != nil {
		ss, notes, issues := scanSessionsOf(dirs, blocked, claude, codex, codexHome())
		if codex {
			notes = append(notes, "Codex sessions not listed: "+err.Error())
		}
		return ss, notes, issues
	}
	return scanSessionsOf(dirs, blocked, claude, codex, cfg.codexHomes()...)
}

// ScanIssue is a Codex window the scan left unlisted, with the reason code.
// ambiguous_thread: several windows in one folder share a writer and no
// evidence ties this window's process to one thread.
type ScanIssue struct {
	Pane   string `json:"pane,omitempty"`
	Where  string `json:"where,omitempty"` // tmux session:window.pane
	PID    int    `json:"pid"`
	Reason string `json:"reason"`
	Folder string `json:"folder,omitempty"`
	// The facts of the screen comparison for an ambiguous window, with no
	// score and no best guess. Compare says how it ended: no_pane,
	// no_visible_prompt, no_match (the visible prompts are in no candidate),
	// several_match (in more than one), shared_match (another pane shows
	// prompts of the same thread). VisiblePrompts counts the prompts of 20
	// characters or more the pane shows.
	Compare        string            `json:"compare,omitempty"`
	VisiblePrompts int               `json:"visible_prompts"`
	Candidates     []ThreadCandidate `json:"candidates,omitempty"`
}

type codexScanError struct {
	msg    string
	issues []ScanIssue
}

func (e *codexScanError) Error() string { return e.msg }

func scanSessionsIn(homes ...string) ([]*HostSession, []string) {
	return scanSessionsFrom(nil, nil, homes...)
}

func scanSessionsFrom(dirs []string, blocked map[string]string, homes ...string) ([]*HostSession, []string) {
	ss, notes, _ := scanSessionsIssues(dirs, blocked, homes...)
	return ss, notes
}

func scanSessionsIssues(dirs []string, blocked map[string]string, homes ...string) ([]*HostSession, []string, []ScanIssue) {
	return scanSessionsOf(dirs, blocked, true, true, homes...)
}

func scanSessionsOf(dirs []string, blocked map[string]string, claude, codex bool, homes ...string) ([]*HostSession, []string, []ScanIssue) {
	var out []*HostSession
	var notes []string
	var issues []ScanIssue
	panes := tmuxPanes()
	if claude {
		cl, err := claudeSessionsFrom(dirs)
		if err != nil {
			notes = append(notes, "Claude Code sessions not listed: "+err.Error())
		}
		out = append(out, cl...)
	}
	if codex {
		cx, err := codexSessionsIn(panes, blocked, homes...)
		if err != nil {
			notes = append(notes, "Codex sessions not listed: "+err.Error())
			if e, ok := err.(*codexScanError); ok {
				issues = e.issues
			}
		}
		out = append(out, cx...)
	}
	for _, s := range out {
		if s.TTY == "" && s.PID > 0 {
			s.TTY = processTTY(s.PID)
		}
		if p, ok := panes[s.TTY]; ok && s.TTY != "" {
			s.Pane, s.Where, s.socket, s.window = p.id, p.where, p.socket, p.window
			if p.label != "" {
				// A free session started by spawn --free (§20.2).
				s.Name = p.label
			}
			// The mark names the CLI process it was set for: the pane may run
			// another session since.
			if name, pid, ok := strings.Cut(p.launcher, " "); ok && s.PID > 0 && pid == strconv.Itoa(s.PID) {
				s.Launcher = name
				s.starter = StarterMark(p.starter, p.launcher)
			}
		}
		switch {
		case s.Kind == "background":
			s.Reach = "background"
		case s.Pane != "":
			s.Reach = "nudge"
		default:
			s.Reach = "next prompt"
		}
		s.Pending = HostPending(s.SessionID)
		// Codex reports no waiting state of its own; an approval prompt in the
		// middle of a turn leaves it busy, so the pane is read in either case.
		if s.Tool == "codex" && s.Pane != "" {
			if screen := paneScreen(s.socket, s.Pane); screen != "" && paneWaits("codex", screen) {
				s.Status = "waiting"
			}
		}
	}
	attachViews(out, panes)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cwd != out[j].Cwd {
			return out[i].Cwd < out[j].Cwd
		}
		return out[i].PID < out[j].PID
	})
	return out, notes, issues
}

// paneWaits reports a menu or an approval prompt where the input box would
// be: what the user must answer. Text quoted above the box does not count.
func paneWaits(tool, screen string) bool {
	if ReadyForInput(tool, screen) {
		return false
	}
	area := strings.Join(promptArea(tool, screenTail(screen, 15)), "\n")
	return hasDialog(area) || hasMenu(area)
}

func hasDialog(screen string) bool {
	low := strings.ToLower(strings.Join(screenTail(screen, 15), "\n"))
	for _, m := range dialogMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

// claudeSessions reads `claude agents --json` for the default config folder
// and every other one this host runs (ClaudeConfigDirs). SUNSTACK_CLAUDE_AGENTS
// names a file with the default folder's JSON instead (tests); another
// folder's then comes from its sunstack-agents.json.
func claudeSessions() ([]*HostSession, error) { return claudeSessionsFrom(nil) }

func claudeSessionsFrom(dirs []string) ([]*HostSession, error) {
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") == "" {
		if _, err := exec.LookPath("claude"); err != nil {
			return nil, nil
		}
	}
	out, defErr := claudeSessionsIn("")
	failed := 0
	if dirs == nil {
		dirs = ClaudeConfigDirs()
	}
	for _, d := range dirs {
		list, err := claudeSessionsIn(d)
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

// claudeSessionsIn lists the sessions of one config folder ("" the default).
func claudeSessionsIn(dir string) ([]*HostSession, error) {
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
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "claude", "agents", "--json")
		cmd.Env = claudeEnv(dir)    // never only the folder the caller runs on
		cmd.WaitDelay = time.Second // a child holding the pipe open must not hold the scan
		b, err := cmd.Output()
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
		s := &HostSession{Tool: "claude", Kind: e.Kind, PID: e.PID, SessionID: e.SessionID, Name: e.Name, Cwd: e.Cwd, Status: e.Status, ConfigDir: dir}
		if s.Status == "" {
			s.Status = e.State // background sessions report a state instead
		}
		if s.Status == "" {
			s.Status = "unknown"
		}
		s.Headless = claudeHeadless(dir, e.PID, e.SessionID)
		if s.SessionID != "" {
			if t := claudeTranscriptIn(dir, s.SessionID); t != "" {
				s.Transcript = t
				s.Activity = claudeActivity(s.Transcript)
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

// claudeHeadless reports whether a listed process is claude -p. The list
// calls it interactive. Only the file Claude Code keeps for each process
// says how it was started.
func claudeHeadless(dir string, pid int, sid string) bool {
	if dir == "" {
		dir = DefaultClaudeDir()
	}
	b, err := os.ReadFile(filepath.Join(dir, "sessions", strconv.Itoa(pid)+".json"))
	var f struct {
		SessionID  string `json:"sessionId"`
		Entrypoint string `json:"entrypoint"`
	}
	return err == nil && json.Unmarshal(b, &f) == nil && f.SessionID == sid && f.Entrypoint == "sdk-cli"
}

// codexSessions finds codex processes with a terminal and the thread each
// holds open, or, for Codex 0.172 and later, the thread the shared
// background process writes for it.
func codexSessions() ([]*HostSession, error) { return codexSessionsIn(tmuxPanes(), nil, codexHome()) }

func codexSessionsIn(panes map[string]paneInfo, blocked map[string]string, homes ...string) ([]*HostSession, error) {
	if runtime.GOOS == "windows" || os.Getenv("SUNSTACK_CODEX_SCAN") == "off" {
		publishCodexFacts(codexFacts{})
		return nil, nil
	}
	pool, err := readCodexPool()
	if err != nil {
		publishCodexFacts(codexFacts{blind: true})
		return nil, err
	}
	pool.homes = homes
	// What this look at the processes proves about threads with no window
	// of their own: the session list reads it (sessions.go).
	facts := codexFacts{open: map[string]bool{}, loose: map[string]bool{}}
	// Published when this look is complete: the connector scans from more
	// than one goroutine, and a published value is never written again.
	defer func() { publishCodexFacts(facts) }()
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
		return list, &codexScanError{msg: fmt.Sprintf("could not inspect codex process(es) %s", note), issues: issues}
	}
	return list, nil
}

// codexFacts is what the last process scan proved about Codex threads with
// no window of their own: the rollout files a running Codex process holds
// open, the folders where a Codex window has no proven thread (loose), and
// whether the look was incomplete (blind), so that an absent file proves
// nothing. The shared process keeps a thread's file open after its window
// closed, so an open file alone does not prove a session runs.
type codexFacts struct {
	blind bool
	open  map[string]bool
	loose map[string]bool
	// unpaired are the windows with no proven thread.
	unpaired []int
}

// ambiguousOnly reports whether the look at the processes was complete and
// its notes only name Codex windows whose thread cannot be told: every
// session the scan lists is then proven, and a window is left out only for
// a thread that a Codex process holds. issues are those of the same scan.
func ambiguousOnly(notes []string, issues []ScanIssue) bool {
	if len(notes) == 0 {
		return true
	}
	if len(notes) > 1 || len(issues) == 0 || !strings.HasPrefix(notes[0], "Codex sessions not listed") || codexFactsNow().blind {
		return false
	}
	for _, i := range issues {
		if i.Reason != "ambiguous_thread" {
			return false
		}
	}
	return true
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
		if transcriptID("codex", path) != sid {
			continue
		}
		if len(panes) == 0 {
			return fail(ExitFail, "ambiguous_thread", "a Codex process holds the record of session %s, and a Codex window outside tmux may show it: close Codex where it runs. Nothing was started", sid)
		}
		return fail(ExitFail, "ambiguous_thread", "a Codex process holds the record of session %s, and a Codex window with no proven thread may show it: settle pane %s first (sunstack pair <pane> <session id> states its thread, a prompt sent with sunstack drive <pane> proves it, or close it). Nothing was started", sid, strings.Join(panes, ", "))
	}
	return nil
}

// codexLive is the last complete look, set by each scan. A command scans
// once, so the closed list and the session list read the same look.
var (
	codexLiveMu sync.Mutex
	codexLive   codexFacts
)

func publishCodexFacts(f codexFacts) {
	codexLiveMu.Lock()
	codexLive = f
	codexLiveMu.Unlock()
}

func codexFactsNow() codexFacts {
	codexLiveMu.Lock()
	defer codexLiveMu.Unlock()
	return codexLive
}

// codexWindow is a codex process with a terminal.
type codexWindow struct {
	pid                  int
	tty, cwd             string
	rollout              string // held directly or verified against a recorded session
	conflict, unreadable bool
	started              time.Time
	// From the screen comparison (screenpair.go): how the thread was found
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

func readCodexPool() (*codexPool, error) {
	pc, done := quick("ps", "-axo", "pid=,tty=,lstart=,comm=")
	pc.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C") // one format to parse
	out, err := pc.Output()
	done()
	if err != nil {
		return nil, err
	}
	pool := &codexPool{}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		// pid, tty, lstart as five fields (Sat Oct 24 14:58:22 2026), comm.
		if len(f) < 8 || filepath.Base(strings.Join(f[7:], " ")) != "codex" {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		files, cwd, ferr := openFiles(pid)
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

// openFiles lists the files a process holds open and its working directory.
func openFiles(pid int) ([]string, string, error) {
	if runtime.GOOS == "linux" {
		cwd, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
		if err != nil {
			return nil, "", err
		}
		fds, err := filepath.Glob("/proc/" + strconv.Itoa(pid) + "/fd/*")
		if err != nil {
			return nil, "", err
		}
		var files []string
		var ferr error
		for _, fd := range fds {
			if t, err := os.Readlink(fd); err == nil {
				files = append(files, t)
			} else if !os.IsNotExist(err) {
				ferr = err
			}
		}
		return files, cwd, ferr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lc := exec.CommandContext(ctx, "lsof", "-p", strconv.Itoa(pid), "-Fftn")
	lc.WaitDelay = time.Second
	out, err := lc.Output()
	var lerr error
	if err != nil {
		lerr = fmt.Errorf("lsof: %v", err) // the caller decides with what was listed
	}
	var files []string
	cwd, fd := "", ""
	for _, l := range strings.Split(string(out), "\n") {
		if len(l) < 2 {
			continue
		}
		switch l[0] {
		case 'f':
			fd = l[1:]
		case 'n':
			if fd == "cwd" {
				cwd = l[1:]
			} else {
				files = append(files, l[1:])
			}
		}
	}
	return files, cwd, lerr
}

// processAlive reports whether pid still exists, so a process that exited
// during the scan is not reported as a failed check.
// A ps that does not answer in time counts as alive: the check is then
// reported as failed, never hidden.
func processAlive(pid int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), cmdWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid))
	cmd.WaitDelay = time.Second
	return cmd.Run() == nil || ctx.Err() != nil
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
				Timestamp time.Time       `json:"timestamp"`
				Cwd       string          `json:"cwd"`
				Source    json.RawMessage `json:"source"`
			} `json:"payload"`
		}
		if json.Unmarshal(firstLine(f), &m) != nil || m.Type != "session_meta" {
			continue
		}
		if len(m.Payload.Source) > 0 && m.Payload.Source[0] != '"' {
			continue // a subagent's thread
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

// rolloutSource reads the session_meta line: ok, and whether the thread is a
// top-level session rather than a subagent.
func rolloutSource(path string) (bool, bool) {
	line := firstLine(path)
	var m struct {
		Type    string `json:"type"`
		Payload struct {
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "session_meta" {
		return false, false
	}
	return true, len(m.Payload.Source) == 0 || m.Payload.Source[0] == '"'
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

func firstLine(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	l, _ := r.ReadBytes('\n')
	return l
}

// tail returns up to the last n bytes of a file, from a line start.
func tail(path string, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := st.Size() - n
	if off < 0 {
		off = 0
	}
	b := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(b, off); err != nil {
		return nil
	}
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b
}

func modTime(path string) string {
	if st, err := os.Stat(path); err == nil {
		return st.ModTime().UTC().Format("2006-01-02T15:04:05Z")
	}
	return ""
}

// A large tool result can push the last turn boundary outside an ordinary
// tail. Look farther back, but never infer idle from a truncated history.
func codexBoundary(path string) (state, id string) {
	for _, limit := range []int64{2 << 20, 32 << 20} {
		b := tail(path, limit)
		for len(b) > 0 {
			b = bytes.TrimSuffix(b, []byte("\n"))
			i := bytes.LastIndexByte(b, '\n') + 1
			line := b[i:]
			b = b[:i]
			if !bytes.Contains(line, []byte("event_msg")) && !bytes.Contains(line, []byte("session_meta")) {
				continue
			}
			var e struct {
				Type    string
				Payload struct {
					Type   string
					TurnID string `json:"turn_id"`
				}
			}
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if e.Type == "session_meta" {
				return "idle", ""
			}
			if e.Type != "event_msg" {
				continue
			}
			switch e.Payload.Type {
			case "task_started":
				return "busy", e.Payload.TurnID
			case "task_complete", "turn_aborted":
				return "idle", ""
			}
		}
	}
	return "unknown", ""
}

// codexRollout reads a rollout's tail: the thread ID, busy or idle (a turn
// started and not yet complete), and the last prompt and reply.
func codexRollout(path string) (id, status string, a Activity) {
	var meta struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(firstLine(path), &meta)
	id = meta.Payload.ID
	status = ""
	for _, l := range bytes.Split(tail(path, 2<<20), []byte("\n")) {
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"message"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		if e.Type == "response_item" && e.Payload.Type == "message" {
			// Newer Codex builds record prompts and replies only here.
			for _, c := range e.Payload.Content {
				t := oneLine(c.Text)
				switch {
				case t == "":
				case e.Payload.Role == "user" && c.Type == "input_text" && !strings.HasPrefix(t, "<"):
					a.LastPrompt = t
				case e.Payload.Role == "assistant" && c.Type == "output_text":
					a.LastReply = t
				}
			}
			continue
		}
		if e.Type != "event_msg" {
			continue
		}
		switch e.Payload.Type {
		case "task_started":
			status = "busy"
		case "task_complete", "turn_aborted":
			status = "idle"
		case "user_message":
			if t := oneLine(e.Payload.Message); t != "" && !strings.HasPrefix(t, "<") {
				a.LastPrompt = t
			}
		case "agent_message":
			if t := oneLine(e.Payload.Message); t != "" {
				a.LastReply = t
			}
		}
	}
	if status == "" {
		status, _ = codexBoundary(path)
	}
	a.LastActive = modTime(path)
	return id, status, a
}

// claudeActivity reads a Claude Code transcript's tail: its title, the last
// prompt the user typed and the first line of the last text reply.
func claudeActivity(path string) Activity {
	var a Activity
	for _, l := range bytes.Split(tail(path, 512<<10), []byte("\n")) {
		var e struct {
			Type       string `json:"type"`
			AITitle    string `json:"aiTitle"`
			LastPrompt string `json:"lastPrompt"`
			Message    struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		switch e.Type {
		case "ai-title":
			a.Title = oneLine(e.AITitle)
		case "last-prompt":
			if t := oneLine(e.LastPrompt); t != "" {
				a.LastPrompt = t
			}
		case "user":
			var s string
			if json.Unmarshal(e.Message.Content, &s) == nil {
				if t := oneLine(s); t != "" && !strings.HasPrefix(t, "<") {
					a.LastPrompt = t
				}
			}
		case "assistant":
			var parts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(e.Message.Content, &parts) == nil {
				for _, p := range parts {
					if p.Type == "text" {
						if t := oneLine(p.Text); t != "" {
							a.LastReply = t
						}
					}
				}
			}
		}
	}
	a.LastActive = modTime(path)
	return a
}

// oneLine is the first non-empty line of s, at most 160 characters.
func oneLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 160 {
				return string(r[:159]) + "…"
			}
			return l
		}
	}
	return ""
}

type paneInfo struct {
	id, where, socket, label, cmd, window, starter string
	server, resume                                 string
	launcher                                       string // @sunstack_launcher: "<name> <pid>"
	order                                          int    // its place in tmux's list
}

// tmuxPanes maps terminal names (ttys001, pts/3) to panes, on the default
// tmux server and the caller's.
// cmdWait bounds each tmux and ps call on the snapshot path: a stuck tmux
// server or ps must not hold the connector's snapshot (v0.13.2).
var cmdWait = 5 * time.Second

// quick is name args bounded by cmdWait, and a second more for its output
// when a child holds the pipe open. Call the cancel func when done.
func quick(name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdWait)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

// quickTmux runs one tmux command bounded by cmdWait, for calls made while
// a lock is held: a tmux server that stopped answering must not hold it.
func quickTmux(socket string, args ...string) ([]byte, error) {
	cmd, cancel := quick("tmux", TmuxArgs(socket, args...)...)
	defer cancel()
	return cmd.Output()
}

func tmuxPanes() map[string]paneInfo {
	out := map[string]paneInfo{}
	if _, err := exec.LookPath("tmux"); err != nil {
		return out
	}
	sockets := []string{""}
	if sock, override := DefaultSocket(); override {
		// Tests name their stand-in default server (§20.1).
		sockets[0] = sock
	}
	if t := os.Getenv("TMUX"); t != "" {
		sockets = append(sockets, strings.SplitN(t, ",", 2)[0])
	}
	for _, sock := range sockets {
		cmd, done := quick("tmux", TmuxArgs(sock, "list-panes", "-a", "-F", "#{pane_tty}\t#{pane_id}\t#{session_name}:#{window_index}.#{pane_index}\t#{@sunstack_label}\t#{pane_current_command}\t#{@sunstack_launcher}\t#{@sunstack_started_by}\t#{window_name}\t#{pid}\t#{@sunstack_resume}")...)
		defer done()
		if sock == "" {
			// The default server: inside another server, $TMUX would
			// point tmux there instead.
			cmd.Env = withoutTMUX(os.Environ())
		}
		b, err := cmd.Output()
		if err != nil {
			continue
		}
		if sock == "" {
			// Name the default server by its path, so later commands reach it
			// even from inside another server.
			q, qdone := quick("tmux", "-u", "list-sessions", "-F", "#{socket_path}")
			defer qdone()
			q.Env = withoutTMUX(os.Environ())
			if out, err := q.Output(); err == nil {
				if path := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]; path != "" {
					sock = path
				}
			}
			if sock == "" {
				// Unnamed, later commands would reach $TMUX's server instead
				// and could match another server's pane of the same ID.
				continue
			}
		}
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(l, "\t")
			if len(f) == 10 {
				tty := strings.TrimPrefix(f[0], "/dev/")
				if _, seen := out[tty]; !seen {
					out[tty] = paneInfo{id: f[1], where: f[2], socket: sock, label: f[3], cmd: f[4], launcher: f[5], starter: f[6], window: f[7], server: f[8], resume: f[9], order: len(out)}
				}
			}
		}
	}
	return out
}

func processTTY(pid int) string {
	cmd, done := quick("ps", "-o", "tty=", "-p", strconv.Itoa(pid))
	defer done()
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	t := strings.TrimPrefix(strings.TrimSpace(string(b)), "/dev/")
	if t == "??" || t == "?" {
		return ""
	}
	return t
}

// withoutTMUX is the environment for a tmux command: without the caller's
// tmux, which would point it at the wrong server, and without its agent
// session, which a server started here would pass to every pane.
func withoutTMUX(env []string) []string {
	var out []string
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		switch {
		case k == "TMUX" || k == "TMUX_PANE" || k == "CLAUDE_PID" || callerVar(k):
		case strings.HasPrefix(k, "CLAUDE_CODE_"):
		default:
			out = append(out, e)
		}
	}
	return out
}

// Socket is the tmux server the session's pane was found on.
func (s *HostSession) Socket() string { return s.socket }

// scanMissed says whether a scan could not list a tool's sessions, from its
// notes: then an absent session proves nothing (§34.1).
func scanMissed(notes []string, tool string) bool {
	for _, n := range notes {
		if (tool != "codex" && strings.HasPrefix(n, "Claude Code sessions not listed")) ||
			(tool != "claude" && strings.HasPrefix(n, "Codex sessions not listed")) {
			return true
		}
	}
	return false
}
