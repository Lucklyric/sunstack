package core

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
	Headless bool `json:"headless,omitempty"`
	// Its turn is over and a command it started still runs in the background
	// (Claude Code). It takes a prompt, and a close would end the command.
	BackgroundCommand bool   `json:"background_command,omitempty"`
	TTY               string `json:"tty,omitempty"`
	Pane              string `json:"pane,omitempty"`
	Where             string `json:"where,omitempty"` // tmux session:window.pane
	// Hidden: the pane was closed with an undo, or hidden (panehide.go).
	Hidden *HiddenPane `json:"hidden,omitempty"`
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
	return scanTools(dirs, blocked, readCLIs())
}

// scanTools looks at the processes of the tools asked for only. A view that
// needs one tool's sessions does not pay for the other's look (each takes
// about a second on a busy host).
func scanTools(dirs []string, blocked map[string]string, tools []string) ([]*HostSession, []string, []ScanIssue) {
	in := &scanInput{dirs: dirs, blocked: blocked, panes: tmuxPanes()}
	cfg, err := LoadLaunch()
	if err == nil {
		in.cfg = cfg
	}
	ss, notes, issues := scanSessionsOf(in, tools)
	for _, name := range tools {
		if c := cliOf(name); err != nil && c.launcherHome {
			notes = append(notes, c.label+notListed+": "+err.Error())
		}
	}
	return ss, notes, issues
}

// scanInput is what a scan of one CLI starts from.
type scanInput struct {
	dirs    []string // the folders found already; nil: find them
	blocked map[string]string
	panes   map[string]paneInfo
	cfg     *LaunchConfig // nil when it cannot be read
	procs   processTable
}

// processTable is ps's list of all processes, asked for once in a look: each
// question costs the time of naming every process of the host.
type processTable struct {
	once  sync.Once
	lines []string
	err   error
}

// all gives a line for each process: its pid, its terminal, the five fields
// of its start (Sat Oct 24 14:58:22 2026) and its name.
func (t *processTable) all() ([]string, error) {
	t.once.Do(func() { t.lines, t.err = psTTY("pid=,tty=,lstart=,comm=") })
	return t.lines, t.err
}

// notListed follows a CLI's label in the note of a scan that could not list
// its sessions.
const notListed = " sessions not listed"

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

// unprovenError is a scan that left windows out.
type unprovenError struct {
	msg    string
	issues []ScanIssue
}

func (e *unprovenError) Error() string { return e.msg }

func scanSessionsOf(in *scanInput, tools []string) ([]*HostSession, []string, []ScanIssue) {
	var out []*HostSession
	var notes []string
	var issues []ScanIssue
	panes := in.panes
	for _, name := range readCLIs() {
		c := cliOf(name)
		if c.scan == nil || !slices.Contains(tools, name) {
			continue
		}
		list, err := c.scan(in)
		if err != nil {
			notes = append(notes, c.label+notListed+": "+err.Error())
			if e, ok := err.(*unprovenError); ok {
				issues = append(issues, e.issues...)
			}
		}
		out = append(out, list...)
	}
	ttys := processTTYsIn(&in.procs, out)
	for _, s := range out {
		if s.TTY == "" && s.PID > 0 {
			s.TTY = ttys[s.PID]
		}
		if p, ok := panes[s.TTY]; ok && s.TTY != "" {
			s.Pane, s.Where, s.socket, s.window, s.Hidden = p.id, p.where, p.socket, p.window, p.hidden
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
		case !takesMessages(s.Tool):
			s.Reach = "none"
		case s.Kind == "background":
			s.Reach = "background"
		case s.Pane != "":
			s.Reach = "nudge"
		default:
			s.Reach = "next prompt"
		}
		s.Pending = HostPending(s.SessionID)
		// For a CLI that reports no waiting state of its own: an approval
		// prompt in the middle of a turn leaves it busy, so the pane is read in
		// either case.
		if cliOf(s.Tool).waitsOnScreen && s.Pane != "" {
			if screen := paneScreen(s.socket, s.Pane); screen != "" && paneWaits(s.Tool, screen) {
				s.Status = "waiting"
			} else if f := cliOf(s.Tool).screenState; f != nil && screen != "" {
				s.Status = f(screen)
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
	if c := cliOf(tool); c.screen == nil {
		// Its input box is not known: only a screen that is known in full.
		return slices.ContainsFunc(c.trust, func(ts trustScreen) bool { _, ok := parseMenu(screen, ts); return ok })
	}
	if ReadyForInput(tool, screen) {
		return false
	}
	area := promptArea(tool, screenTail(screen, 15))
	return hasDialog(strings.Join(area, "\n")) || menuIn(tool, area)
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
	if files, cwd, ok := kernelOpenFiles(pid); ok {
		return files, cwd, nil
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

// cliProcesses are the processes of a CLI in a table, each as its fields, and
// what gives the files one holds open.
func cliProcesses(t *processTable, c *cliModule) (rows [][]string, open func(pid int) ([]string, string, error), err error) {
	lines, err := t.all()
	if err != nil {
		return nil, nil, err
	}
	var pids []int
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 8 || cliProcess(strings.Join(f[7:], " ")) != c {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		rows, pids = append(rows, f), append(pids, pid)
	}
	return rows, openFilesOf(pids), nil
}

// openFilesOf is openFiles for several processes. On macOS, lsof is started
// once for all that the kernel did not answer for, and again for each one that
// lsof did not.
func openFilesOf(pids []int) func(pid int) ([]string, string, error) {
	type open struct {
		files []string
		cwd   string
	}
	found := map[int]*open{}
	asked := pids
	pids = nil
	for _, pid := range asked {
		if files, cwd, ok := kernelOpenFiles(pid); ok {
			found[pid] = &open{files, cwd}
		} else {
			pids = append(pids, pid)
		}
	}
	if runtime.GOOS == "darwin" && len(pids) > 1 {
		var list []string
		for _, pid := range pids {
			list = append(list, strconv.Itoa(pid))
		}
		cmd, done := quick("lsof", "-p", strings.Join(list, ","), "-Fpftn")
		defer done()
		if out, err := cmd.Output(); err == nil {
			var at *open
			fd := ""
			for _, l := range strings.Split(string(out), "\n") {
				switch {
				case len(l) < 2:
				case l[0] == 'p':
					pid, _ := strconv.Atoi(l[1:])
					at, fd = &open{}, ""
					found[pid] = at
				case l[0] == 'f':
					fd = l[1:]
				case l[0] == 'n' && at != nil && fd == "cwd":
					at.cwd = l[1:]
				case l[0] == 'n' && at != nil:
					at.files = append(at.files, l[1:])
				}
			}
		}
	}
	return func(pid int) ([]string, string, error) {
		if o := found[pid]; o != nil {
			return o.files, o.cwd, nil
		}
		return openFiles(pid)
	}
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

func firstLine(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 16<<10) // a longer line takes more reads, no error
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
	tty, windowID, cwd                             string
	in, own, seen                                  int64 // inputs (tmuxsync.go)
	hidden                                         *HiddenPane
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
		cmd, done := quick("tmux", TmuxArgs(sock, "list-panes", "-a", "-F", paneFormat)...)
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
		for _, p := range parsePanes(sock, string(b)) {
			if _, seen := out[p.tty]; !seen {
				p.order = len(out)
				out[p.tty] = p
			}
		}
	}
	return out
}

// psTTY asks ps about at least these processes, or about all, with a format
// that has tty= in it, and gives its lines with single spaces. The ps of macOS
// takes half a second of CPU to name terminals or to pick processes: it is
// asked for all, with the numbers of the terminals.
func psTTY(format string, pids ...string) ([]string, error) {
	if lines, ok := kernelPS(format, pids...); ok {
		return lines, nil
	}
	run := func(format string, pids ...string) ([]string, error) {
		args := []string{"-axo", format}
		if len(pids) > 0 {
			args = []string{"-o", format, "-p", strings.Join(pids, ",")}
		}
		cmd, done := quick("ps", args...)
		defer done()
		cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C") // one format to parse
		out, err := cmd.Output()
		var lines []string
		for _, l := range strings.Split(string(out), "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				lines = append(lines, strings.Join(f, " "))
			}
		}
		return lines, err
	}
	if runtime.GOOS == "darwin" {
		at := slices.Index(strings.Split(format, ","), "tty=")
		if lines, err := run(strings.Replace(format, "tty=", "tdev=", 1)); len(lines) > 0 {
			for i, l := range lines {
				if f := strings.Split(l, " "); len(f) > at {
					f[at] = ttyNamed(f[at])
					lines[i] = strings.Join(f, " ")
				}
			}
			return lines, err
		}
	}
	return run(format, pids...)
}

var ttyNames struct {
	sync.Mutex
	of map[string]string
}

// ttyNamed is the name of a terminal by its number (16/3), "??" when it has
// none. The number of a name does not change, and new ones come.
func ttyNamed(number string) string {
	if major, _, ok := strings.Cut(number, "/"); !ok || strings.Trim(major, "0123456789") != "" {
		return number // none, or a name
	}
	t := &ttyNames
	t.Lock()
	defer t.Unlock()
	if t.of[number] == "" {
		t.of = terminals()
	}
	if name := t.of[number]; name != "" {
		return name
	}
	return "??"
}

func processTTY(pid int) string { return processTTYs([]*HostSession{{PID: pid}})[pid] }

// processTTYs is the terminal of each session's process that has none yet,
// from one question.
func processTTYs(ss []*HostSession) map[int]string {
	var pids []string
	for _, s := range ss {
		if s.TTY == "" && s.PID > 0 {
			pids = append(pids, strconv.Itoa(s.PID))
		}
	}
	out := map[int]string{}
	if len(pids) == 0 {
		return out
	}
	lines, _ := psTTY("pid=,tty=", pids...) // it fails when one of them is gone, and tells of the others
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) != 2 || f[1] == "??" || f[1] == "?" {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil {
			out[pid] = strings.TrimPrefix(f[1], "/dev/")
		}
	}
	return out
}

// processTTYsIn is processTTYs from a table that was read already. It asks
// again only when a process is newer than the table.
func processTTYsIn(t *processTable, ss []*HostSession) map[int]string {
	at := map[string]string{}
	lines, _ := t.all()
	for _, l := range lines {
		if f := strings.Fields(l); len(f) > 1 {
			at[f[0]] = f[1]
		}
	}
	out := map[int]string{}
	for _, s := range ss {
		if s.TTY != "" || s.PID <= 0 {
			continue
		}
		switch tty, ok := at[strconv.Itoa(s.PID)]; {
		case !ok:
			return processTTYs(ss)
		case tty != "??" && tty != "?":
			out[s.PID] = strings.TrimPrefix(tty, "/dev/")
		}
	}
	return out
}

// withoutTMUX is the environment for a tmux command: without the caller's
// tmux, which would point it at the wrong server, and without its agent
// session, which a server started here would pass to every pane.
func withoutTMUX(env []string) []string {
	var out []string
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		switch {
		case k == "TMUX" || k == "TMUX_PANE" || callerVar(k):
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
		for _, c := range cliModules {
			if (tool == "" || tool == c.name) && strings.HasPrefix(n, c.label+notListed) {
				return true
			}
		}
	}
	return false
}

// ambiguousOnly reports whether the look at the processes was complete and
// its notes only name windows whose session cannot be told: every
// session the scan lists is then proven, and a window is left out only for
// a session whose record a process holds. issues are those of the same scan.
func ambiguousOnly(notes []string, issues []ScanIssue) bool {
	// Of a CLI Sunstack only reads nothing is started or claimed.
	notes = slices.DeleteFunc(slices.Clone(notes), func(n string) bool {
		return slices.ContainsFunc(cliModules, func(c *cliModule) bool { return c.readOnly && strings.HasPrefix(n, c.label+notListed) })
	})
	if len(notes) == 0 {
		return true
	}
	c := cliOf(unprovenCLI())
	if len(notes) > 1 || len(issues) == 0 || c.held == nil || !strings.HasPrefix(notes[0], c.label+notListed) || c.held.now().blind {
		return false
	}
	for _, i := range issues {
		if i.Reason != "ambiguous_thread" {
			return false
		}
	}
	return true
}

// heldRecords is what the last process scan proved about sessions with no
// window of their own, for a CLI whose windows do not tell their session: the
// records a running process holds open, the folders where a window has no
// proven session (loose), and whether the look was incomplete (blind), so
// that an absent record proves nothing. A process can keep a record open
// after its window closed, so an open one alone does not prove a session
// runs.
type heldRecords struct {
	blind bool
	open  map[string]bool
	loose map[string]bool
	// unpaired are the windows with no proven session.
	unpaired []int
}

// heldStore keeps the last complete look, set by each scan. A command scans
// once, so the closed list and the session list read the same look.
type heldStore struct {
	mu         sync.Mutex
	live, last heldRecords // last: the last scan's own
}

func (h *heldStore) publish(f heldRecords) {
	h.mu.Lock()
	h.live = f
	h.mu.Unlock()
}

// scanned publishes what a scan proved, and keeps it for the look the scan is
// part of: a reader of an older look may publish that one's.
func (h *heldStore) scanned(f heldRecords) {
	h.mu.Lock()
	h.live, h.last = f, f
	h.mu.Unlock()
}

func (h *heldStore) now() heldRecords {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live
}

// publishScan publishes again what the last scan proved.
func publishScan() {
	if h := cliOf(unprovenCLI()).held; h != nil {
		h.mu.Lock()
		h.live = h.last
		h.mu.Unlock()
	}
}

// unprovenCLI is the CLI whose windows a scan can leave out because they do
// not tell their session.
func unprovenCLI() string {
	for _, c := range cliModules {
		if c.held != nil {
			return c.name
		}
	}
	return ""
}

// scanFailed reports whether the scan of a CLI was incomplete, so that an
// absent session proves nothing.
func scanFailed(notes []string, tool string) bool {
	if h := cliOf(tool).held; h != nil {
		return h.now().blind
	}
	return scanMissed(notes, tool)
}

// cliScanned says whether a scan lists that CLI's sessions on this host at
// all: without it, an open session would look closed.
func cliScanned(tool string) bool {
	f := cliOf(tool).scanned
	return f != nil && f()
}

// foundDirs are the config folders this host's CLIs run on, beside their
// default ones. keptDirs are the ones found before.
func foundDirs() []string {
	for _, c := range cliModules {
		if c.foundDirs != nil {
			return c.foundDirs()
		}
	}
	return nil
}

func keptDirs() []string {
	for _, c := range cliModules {
		if c.keptDirs != nil {
			return c.keptDirs()
		}
	}
	return nil
}

// SamePath reports whether two paths name the same folder.
func SamePath(a, b string) bool { return realPath(a) == realPath(b) }
