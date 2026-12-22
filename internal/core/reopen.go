package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Reopen (v0.8.2) moves a Claude Code or Codex session that ran outside tmux
// into a tmux pane, so messages can wake it at once. The session must be
// closed first: the same conversation is never open in two places.

// ReopenOptions are the inputs of `sunstack reopen`.
type ReopenOptions struct {
	workspace string // constrain a workspace resume to the requested folder
	expected  string // existing claim required by batch recovery
	SessionID string
	Socket    string // the caller's tmux server
	Server    string // its PID
	Caller    string // the caller's pane
	Window    bool   // a new window instead of a pane beside the caller
	Place     string // team, here or window; default team for a session in a team (§20.1)
	Launcher  string // the launcher to resume with; default as spawn picks it
	Pane      string // an existing pane at its shell to resume in, instead of a new one
	// Near: a session (its label, name or ID) whose own pane is split for
	// it, as spawn --near does; never another place.
	Near string

	restore *savedPane // additional constraints from a tmux-resurrect save

	// For launchedThread: whether the scan before the launch showed that no
	// process held the session's record, and when the command was sent.
	unheld   bool
	launched time.Time
}

// ReopenResult says where the session was reopened.
type ReopenResult struct {
	LaunchLocation
	Tool, Cwd, Command, Prompt string
	Launch                     *LaunchChoice
	claim                      *resumeClaim
	// Agent and TeamRoot: the agent whose claim the session keeps, if any.
	// Socket: the tmux server of the pane.
	Agent, TeamRoot, Socket string
}

// CloseTempPane closes the pane a temporary resume opened, once its reply
// is in: only when that CLI still runs there and waits at an empty input
// box with no menu. Otherwise the pane stays, and why says so.
func CloseTempPane(socket, pane, tool string) (closed bool, why string) {
	screen := paneScreen(socket, pane)
	switch {
	case !paneRunsTool(socket, pane, tool):
		return false, "the pane no longer runs that CLI"
	case !ReadyForInput(tool, screen):
		return false, "the session shows a menu or is busy"
	}
	if empty, known := boxEmpty(socket, pane, tool); !known || !empty {
		return false, "its input box is not empty"
	}
	if err := exec.Command("tmux", TmuxArgs(socket, "kill-pane", "-t", pane)...).Run(); err != nil {
		return false, "tmux could not close it"
	}
	return true, ""
}

// sessionOrigin finds a session's tool and folder from its transcript.
func sessionOrigin(sid, home string, codexOnly bool) (tool, cwd string, ok bool) {
	var t string
	if !codexOnly {
		t = claudeTranscriptIn("", sid)
	}
	if t != "" {
		f, err := os.Open(t)
		if err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 8<<20)
			for i := 0; i < 200 && sc.Scan(); i++ {
				var e struct {
					Cwd string `json:"cwd"`
				}
				if json.Unmarshal(sc.Bytes(), &e) == nil && e.Cwd != "" {
					return "claude", e.Cwd, true
				}
			}
		}
		return "claude", "", true
	}
	if m, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+sid+".jsonl")); len(m) > 0 {
		return "codex", rolloutCwd(m[0]), true
	}
	return "", "", false
}

// Reopen opens a tmux pane in the session's folder and resumes it there. A
// claim that recorded this session moves to the new pane.
func Reopen(o ReopenOptions) (*ReopenResult, error) {
	if !IsSessionID(o.SessionID) {
		return nil, fail(ExitUsage, "usage", "reopen takes a session ID (sunstack org --by host shows them)")
	}
	// Pick one Codex home before looking up the transcript. A recorded
	// launcher identifies the account even outside the original project.
	home := codexHome()
	cfg, err := LoadLaunch()
	if err != nil {
		return nil, err
	}
	last := readRan(o.SessionID)
	recorded := last.Launcher
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "reopen-"+o.SessionID))
	if err != nil {
		return nil, err
	}
	defer unlock()
	if o.Launcher == "" && recorded != "" && last.Place != nil {
		o.Launcher = recorded
	}
	name := o.Launcher
	if name == "" {
		name = recorded
	}
	if name == "" {
		if here, err := os.Getwd(); err == nil {
			name = ProjectLauncher(here)
		}
	}
	if name == "" {
		name = cfg.Default["codex"]
	}
	if l := cfg.Launchers[name]; l.Tool == "codex" && l.Env["CODEX_HOME"] != "" {
		home = expandHome(l.Env["CODEX_HOME"])
	}
	tool, cwd, ok := sessionOrigin(o.SessionID, home, o.Launcher == "codex" || cfg.Launchers[o.Launcher].Tool == "codex")
	if !ok {
		return nil, fail(ExitFail, "not_found", "no Claude Code or Codex transcript for session %s on this host", o.SessionID)
	}
	if cwd == "" {
		return nil, fail(ExitFail, "not_found", "could not tell which folder session %s ran in", o.SessionID)
	}
	if p := o.restore; p != nil && (tool != p.Tool || !SamePath(cwd, p.Cwd)) {
		return nil, fail(ExitFail, "mismatch", "transcript tool or folder differs from the saved pane")
	}
	if o.Launcher != "" && !ValidLauncherName(o.Launcher) {
		return nil, fail(ExitUsage, "usage", "invalid --launcher %q", o.Launcher)
	}
	team, terr := FindProject(realPath(cwd))
	if o.workspace != "" {
		root := cwd
		if team != nil {
			root = team.Root
		}
		if !SamePath(o.workspace, root) {
			return nil, fail(ExitClaim, "changed", "transcript belongs to a different project")
		}
	}
	// The launcher it resumes with is picked as spawn picks one, so a
	// session started on an account or in a mode comes back on it: the ask,
	// the agent whose claim recorded this session, the project, the host.
	asks := LaunchAsks{Ask: o.Launcher, Project: ProjectLauncher(cwd)}
	var original *resumeClaim
	if terr == nil {
		for _, id := range team.Agents() {
			claims, err := team.Claims(id)
			if err != nil {
				return nil, err
			}
			for _, c := range claims {
				if c.Session == o.SessionID {
					if original != nil {
						return nil, fail(ExitClaim, "ambiguous", "several claims for session %s", o.SessionID)
					}
					original = &resumeClaim{team, id, c}
					asks.Agent, _ = frontmatterValue(team.RolePath(id), "launcher")
					asks.Allowed, asks.Who = AgentLaunchers(team, id), id
				}
			}
		}
	}
	if tool == "codex" && asks.Ask == "" && recorded != "" && cfg.Launchers[recorded].Tool == "codex" {
		asks.Ask = name
	}
	if o.expected != "" && (original == nil || original.live.Token != o.expected || original.live.Tool != tool || !paneGone(original.live)) {
		return nil, fail(ExitClaim, "changed", "lost claim changed before reopen")
	}
	if o.expected != "" && last.Place != nil && !SamePath(last.Place.Dir, cwd) {
		return nil, fail(ExitClaim, "mismatch", "transcript folder differs from the last recorded folder")
	}
	launch, err := ResolveLauncher(tool, asks)
	if err != nil {
		return nil, err
	}
	cmd := launch.Launcher.Prefix() + " --resume " + o.SessionID
	if tool == "codex" {
		cmd = launch.Launcher.Prefix() + " resume " + o.SessionID
	}
	if tool == "codex" {
		selected := expandHome(launch.Launcher.Env["CODEX_HOME"])
		if selected == "" {
			selected = codexHome()
		}
		if !SamePath(selected, home) {
			return nil, fail(ExitFail, "not_found", "the launcher selects a different Codex home; specify --launcher to identify the account")
		}
	} else {
		home = codexHome()
	}
	// Whether this session still runs is a question about its own tool: a
	// window of the other tool that the scan cannot read does not block it.
	sessions, notes, issues := scanSessionsOf(nil, nil, tool == "claude", tool == "codex", cfg.codexHomes()...)
	if !ambiguousOnly(notes, issues) {
		return nil, fail(ExitFail, "scan_failed", "could not check whether session %s is still open (%s); try again", o.SessionID, strings.Join(notes, "; "))
	}
	res := &ReopenResult{Tool: tool, Cwd: cwd, Command: cmd, Launch: launch, claim: original}
	if original != nil {
		res.Agent, res.TeamRoot = original.id, original.team.Root
	}
	if original != nil {
		if pending, err := reconcileReopen(o, res, sessions); pending || err != nil {
			return res, err
		}
	}
	for _, s := range sessions {
		if s.SessionID == o.SessionID {
			where := placeOf(s)
			if s.Pane != "" {
				return nil, fail(ExitFail, "in_tmux", "session %s is already in tmux (%s)", o.SessionID, where)
			}
			return nil, fail(ExitFail, "running", "session %s is still open (%s); exit it there first (/exit), then rerun", o.SessionID, where)
		}
	}
	if tool == "codex" && codexScanned() {
		if err := mayRunUnproven(o.SessionID, issues); err != nil {
			return nil, err
		}
		facts := codexFactsNow() // of the scan just made
		o.unheld = !facts.blind
		for path := range facts.open {
			o.unheld = o.unheld && transcriptID("codex", path) != o.SessionID
		}
	}
	if o.Pane != "" {
		if o.Place != "" || o.Window {
			return nil, fail(ExitUsage, "usage", "use --pane or --place, not both")
		}
		return reopenInPane(o, res, tool, cmd)
	}
	place := o.Place
	if o.Window {
		place = "window"
	}
	if place != "" && place != "team" && place != "here" && place != "window" {
		return nil, fail(ExitUsage, "usage", "--place must be team, here or window")
	}
	if _, err := exec.LookPath(launch.Launcher.Program()); err != nil {
		return nil, fail(ExitFail, "no_cli", "launcher %s is not on PATH (launcher %s)", launch.Name, launch.Launcher.Program())
	}
	if o.Near != "" {
		if o.Place != "" || o.Window {
			return nil, fail(ExitUsage, "usage", "use --near or --place, not both; --near names a session on this host")
		}
		var near *Project
		if terr == nil {
			near = team
		}
		t, err := nearTarget(near, o.Near, o.Socket, true)
		if err != nil {
			return nil, err
		}
		pane, _, err := t.open(cwd, "")
		if err != nil {
			return nil, err
		}
		o.Socket, o.Server = t.Socket, t.Server
		return finishReopen(o, res, tool, cmd, pane)
	}
	target := placement(o.Socket, o.Server, o.Caller, place)
	if o.expected == "" {
		place, res.Reason = target.place, target.reason
		if target.Socket != "" {
			o.Socket, o.Server = target.Socket, target.Server
		}
	}
	if o.Place == "" && !o.Window && last.Place != nil && o.Socket != "" && (o.expected != "" || target.Pane != "") {
		if pane, err := previousPane(o.Socket, o.Server, last.Place, cwd); err != nil {
			return nil, err
		} else if pane != "" {
			return finishReopen(o, res, tool, cmd, pane)
		}
	}
	if place == "team" && terr != nil {
		if res.Reason == "" {
			return nil, fail(ExitUsage, "usage", "%s is in no team, so it has no home; use --place here or window", cwd)
		}
		sock, _ := DefaultSocket()
		if _, ok := serverPID(sock); !ok {
			return res, fail(ExitFail, "no_tmux", "no tmux server for this folder, start it first or run: cd %q && %s", cwd, cmd)
		}
		scope := GroupScope(cwd)
		group := strings.TrimPrefix(scope, "group:")
		h, err := openHome(HomeName(freeName(cwd, group), "", group), scope, cwd, "free")
		if err != nil {
			return nil, err
		}
		o.Socket, o.Server = h.socket, h.server
		return finishReopen(o, res, tool, cmd, h.pane)
	}
	if place == "team" {
		// The agent's window when the session holds a claim, else free.
		win := "free"
		for _, id := range team.Agents() {
			claims, _ := team.Claims(id)
			for _, c := range claims {
				if c.Session == o.SessionID {
					win = id
				}
			}
		}
		name, owner := team.homeOf()
		h, err := openHome(name, owner, cwd, win)
		if err != nil {
			return nil, err
		}
		o.Socket, o.Server = h.socket, h.server
		return finishReopen(o, res, tool, cmd, h.pane)
	}
	// A window is named for its project, as spawn names one.
	var slug string
	if terr == nil {
		slug = team.Slug()
	} else {
		g := gitRemote(cwd)
		if g == "" {
			g = cwd
		}
		slug = Slug(freeName(cwd, g))
	}
	pane, _, err := target.open(cwd, slug)
	if err != nil {
		return nil, err
	}
	return finishReopen(o, res, tool, cmd, pane)
}

// reopenInPane resumes the session in o.Pane, an existing pane of this
// host's tmux at its shell with nothing else running: the pane a session ran
// in, kept after it ended. Anything else is refused and nothing changes.
func reopenInPane(o ReopenOptions, res *ReopenResult, tool, cmd string) (*ReopenResult, error) {
	if !strings.HasPrefix(o.Pane, "%") {
		return nil, fail(ExitUsage, "usage", "--pane takes a tmux pane ID (%%N)")
	}
	if o.Socket == "" {
		o.Socket, _ = DefaultSocket()
	}
	q := exec.Command("tmux", TmuxArgs(o.Socket, "display-message", "-p", "-t", o.Pane, "#{pane_id}\t#{pane_dead}\t#{pane_current_command}\t#{pane_pid}\t#{pane_current_path}\t#{pid}\t"+tmuxPosition)...)
	q.Env = withoutTMUX(os.Environ())
	out, err := q.Output()
	f := strings.Split(strings.TrimRight(string(out), "\r\n"), "\t")
	switch {
	case err != nil || len(f) != 7 || f[0] != o.Pane:
		return nil, fail(ExitFail, "no_pane", "there is no pane %s on this host's tmux", o.Pane)
	case o.restore != nil && (f[6] != o.restore.Position || !SamePath(f[4], o.restore.Cwd)):
		return nil, fail(ExitFail, "mismatch", "pane position or folder changed")
	case f[1] == "1":
		return nil, fail(ExitFail, "pane_busy", "pane %s is dead (its program ended); close it, or reopen without --pane", o.Pane)
	case !isShell(f[2]) || !onlyShells(f[3]):
		return nil, fail(ExitFail, "pane_busy", "pane %s is not at its shell with nothing else running (it runs %s)", o.Pane, f[2])
	}
	if _, err := exec.LookPath(res.Launch.Launcher.Program()); err != nil {
		return nil, fail(ExitFail, "no_cli", "%s is not on PATH (launcher %s)", res.Launch.Launcher.Program(), res.Launch.Name)
	}
	if o.Server == "" {
		o.Server = f[5]
	}
	// The shell may be in another folder: the session runs in its own.
	if realPath(f[4]) != realPath(res.Cwd) {
		cmd = "cd " + ShellQuote(res.Cwd) + " && " + cmd
	}
	if !emptyShellPrompt(o.Socket, o.Pane) {
		return nil, fail(ExitFail, "pane_busy", "cannot confirm an empty shell prompt in pane %s; leave it untouched and reopen in a new pane", o.Pane)
	}
	// A released mark names an earlier session here; clean must not take
	// this one for it.
	quickTmux(o.Socket, "set-option", "-p", "-u", "-t", o.Pane, "@sunstack_released")
	return finishReopen(o, res, tool, cmd, o.Pane)
}

// Only a recognized, empty primary prompt is safe. Never clear a shell
// line to probe it. Unknown themes and continuation prompts stay untouched.
var shellPrompt = regexp.MustCompile(`^((ba)?sh-[0-9.]+|[[:alnum:]_.-]+@[[:alnum:]_.-]+ [^[:space:]]+)?[$#%]$`)

func emptyShellPrompt(socket, pane string) bool {
	out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{cursor_x} #{cursor_y} #{pane_in_mode}", ";", "capture-pane", "-p", "-t", pane)
	if err != nil {
		return false
	}
	meta, body, ok := strings.Cut(string(out), "\n")
	f := strings.Fields(meta)
	if !ok || len(f) != 3 || f[2] != "0" {
		return false
	}
	x, y := atoiOr(f[0], -1), atoiOr(f[1], -1)
	rows := strings.Split(body, "\n")
	if y < 0 || y >= len(rows) {
		return false
	}
	line := strings.TrimRight(rows[y], " ")
	return shellPrompt.MatchString(line) && x == len(line)+1
}

// unconfirmedScreen says what the pane of a resume that was not confirmed
// shows, from one read: a first screen by its title, read with the pane's
// history because a short pane scrolls the title off its screen (the pane is
// new, so its history is this launch alone); else the size of the pane and
// whether the CLI's input box shows, so the refusal always carries the read.
func unconfirmedScreen(socket, pane, tool string) string {
	hist, _ := quickTmux(socket, "capture-pane", "-p", "-J", "-S", "-200", "-t", pane)
	ready := ReadyForInput(tool, paneScreen(socket, pane))
	for _, ts := range trustScreens {
		if ts.tool == tool && !ready && strings.Contains(string(hist), ts.title) {
			return "The pane shows " + ts.mark + ": the session starts once that is answered there"
		}
	}
	size, _ := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pane_width}x#{pane_height}")
	what := "no first screen sunstack knows"
	if ready {
		what = toolName(tool) + "'s input box, and nothing there says it is this session"
	}
	return "The pane (" + strings.TrimSpace(string(size)) + ") shows " + what + ": look at it on its host (sunstack peek " + pane + ")"
}

// finishReopen resumes the session in its new pane and moves a claim that
// recorded it there.
func finishReopen(o ReopenOptions, res *ReopenResult, tool, cmd, pane string) (*ReopenResult, error) {
	if res.claim != nil {
		if _, err := quickTmux(o.Socket, "set-option", "-p", "-t", pane, "@sunstack_reopening", o.SessionID+" "+res.Launch.Name); err != nil {
			return nil, fail(ExitFail, "tmux", "could not track resume in pane %s: %v", pane, err)
		}
	}
	o.launched = time.Now()
	err := exec.Command("tmux", TmuxArgs(o.Socket, "send-keys", "-t", pane, "-l", cmd)...).Run()
	if err == nil {
		err = exec.Command("tmux", TmuxArgs(o.Socket, "send-keys", "-t", pane, "Enter")...).Run()
	}
	if err != nil && o.Pane != "" {
		// The user's own pane: it stays.
		return nil, fail(ExitFail, "tmux", "could not start %s in pane %s: %v", tool, pane, err)
	}
	if err != nil {
		exec.Command("tmux", TmuxArgs(o.Socket, "kill-pane", "-t", pane)...).Run()
		return nil, fail(ExitFail, "tmux", "could not start %s in the new pane: %v", tool, err)
	}
	res.Pane, res.Socket = pane, o.Socket
	done, err := finishVerified(o, res, time.Now().Add(8*time.Second))
	var e *Error
	if errors.As(err, &e) && e.Reason == "unconfirmed" && o.Pane == "" {
		// The pane this resume opened stays, with what stops the session
		// there when its screen says so, and a mark that lets a close for
		// this session find the pane (CloseSession).
		e.Msg += ". " + unconfirmedScreen(o.Socket, pane, tool)
		if pid, _, ok := paneToolProc(o.Socket, pane, tool); ok && res.claim == nil {
			quickTmux(o.Socket, "set-option", "-p", "-t", pane, unconfirmedMark, o.SessionID+" "+strconv.Itoa(pid))
		}
	}
	return done, err
}
