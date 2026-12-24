package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SpawnOptions are the inputs of `sunstack spawn`.
type SpawnOptions struct {
	Starter     *SessionLink // local CLI session which requested this launch
	Arg         string       // agent ID or title
	Tool        string       // claude or codex; empty: the agent's tool:, else DefaultTool, else claude
	DefaultTool string       // the caller's own CLI
	Task        string       // session label
	Socket      string       // tmux server of the caller, from $TMUX
	Server      string       // that server's PID
	Note        string       // what the new session should do first, in words
	Place       string       // team (default), here, window or session:<name> (§20.1)
	WindowName  string       // the new window's name, with place session:<name>
	Near        string       // a session (ID, label or name) whose pane to split; not with Place
	Window      bool         // open a new tmux window instead of a pane beside the caller (--window: place window)
	Caller      string       // the caller's pane, from $TMUX_PANE
	Brief       string       // a task brief, put in the new session's inbox (checked by the caller)
	OverCap     bool         // start it even when the team is at max_sessions
	Via         string       // the agent session that spawned it, for the brief
	FromSession string       // that session's CLI session ID, so a reply can reach it
	// FromHost names the host that asked for this spawn (§20.4); the brief
	// then comes from <host>:user and its reply goes back there.
	FromHost string
	Request  string // that request's ID, marked on the pane
	// Launcher: the name the user asked for; empty: the agent's launcher:,
	// the project's, the host default, else the plain CLI (ResolveLauncher).
	Launcher string
	// Model and Effort for this session, passed to the CLI through the
	// launcher (none when the launcher runs its own model); empty is the
	// CLI's own setting.
	Model, Effort string
}

// SpawnResult is a started session. Running is false when the CLI was not
// seen running in the pane a few seconds after launch.
type SpawnResult struct {
	LaunchLocation
	ID, Name, Token, Tool string
	Place                 string // team, here, sibling, existing or window
	Home                  string // the team's home and window, for place team: ss-alpha-a1b2:pm.lead
	Running, Window       bool
	Prompt                string // a trust screen answered, or waiting (§37)
	Launch                *LaunchChoice
}

// Spawn opens a pane beside the caller's (or, with Window or outside a known
// pane, a new tmux window) in the project root, claims the agent for the
// new session (marked spawned, so kill may close it), and starts
// Claude Code or Codex there with a first prompt that takes on the identity
// with that claim's token and checks the inbox.
func (p *Project) Spawn(o SpawnOptions) (*SpawnResult, error) {
	if o.Tool != "" {
		if err := CheckCLI(o.Tool, "--tool must be"); err != nil {
			return nil, err
		}
	}
	if date, reason, ok := p.Halted(); ok {
		return nil, fail(ExitFail, "halted", "the team is halted since %s: %s; nothing new starts until the user runs sunstack halt --off", date, reason)
	}
	if o.Task != "" && !ValidTask(o.Task) {
		return nil, fail(ExitUsage, "usage", "invalid task %q: lowercase letters, digits and -, at most 20 characters", o.Task)
	}
	if !noteOK(o.Note) {
		return nil, fail(ExitUsage, "usage", "keep single quotes, line breaks and other control characters out of the note")
	}
	// One spawn at a time per team, from the cap check until the new claim
	// is written, so two spawns cannot both pass a cap of one.
	unlockSpawn, err := p.lock("_spawn_")
	if err != nil {
		return nil, err
	}
	defer func() { unlockSpawn() }()
	if !o.OverCap {
		if err := p.checkCap(); err != nil {
			return nil, err
		}
	}
	id, err := p.resolve(o.Arg)
	if err != nil {
		return nil, err
	}
	if err := p.checkIdentityFiles(id); err != nil {
		return nil, err
	}
	if o.Tool == "" {
		// The agent's own tool (§17.5), then the caller's CLI.
		agentTool, _ := frontmatterValue(p.RolePath(id), "tool")
		switch {
		case takesMessages(agentTool):
			o.Tool = agentTool
		case CLISupported(agentTool):
			return nil, checkMessages(agentTool)
		case agentTool != "":
			return nil, CheckCLI(agentTool, fmt.Sprintf("%s/%s says tool: %s; it must be", id, filepath.Base(p.RolePath(id)), agentTool))
		case takesMessages(o.DefaultTool):
			o.Tool = o.DefaultTool
		default:
			o.Tool = DefaultCLI()
		}
	}
	if err := checkMessages(o.Tool); err != nil {
		return nil, err
	}
	place := o.Place
	named := strings.HasPrefix(place, "session:") && !o.Window
	switch {
	case o.WindowName != "" && !named:
		return nil, fail(ExitUsage, "usage", "--window-name goes with --place session:<name>")
	case named:
	case o.Window:
		place = "window"
	case place == "":
		place = "here"
	case place != "team" && place != "here" && place != "window":
		return nil, fail(ExitUsage, "usage", "--place must be team, here, window or session:<name>")
	}
	var target launchTarget
	if named {
		if o.Near != "" {
			return nil, fail(ExitUsage, "usage", "use --near or --place, not both")
		}
		var err error
		if target, err = sessionTarget(o.Socket, o.Server, o.Caller, place, o.WindowName); err != nil {
			return nil, err
		}
	} else if o.Near != "" {
		if o.Place != "" || o.Window {
			return nil, fail(ExitUsage, "usage", "use --near or --place, not both")
		}
		var err error
		if target, err = nearTarget(p, o.Near, o.Socket, false); err != nil {
			return nil, err
		}
	} else {
		target = placement(o.Socket, o.Server, o.Caller, place)
	}
	place, o.Socket, o.Server = target.place, target.Socket, target.Server
	if _, err := exec.LookPath("tmux"); err != nil {
		return nil, fail(ExitFail, "no_tmux", "spawn opens a tmux pane, and tmux is not on PATH; start %s yourself and take on the agent there", o.Tool)
	}
	if o.Launcher != "" && !ValidLauncherName(o.Launcher) {
		return nil, fail(ExitUsage, "usage", "invalid --launcher %q", o.Launcher)
	}
	if o.Model != "" && !modelRe.MatchString(o.Model) {
		return nil, fail(ExitUsage, "usage", "invalid --model %q: a model name or alias, like sonnet or gpt-5", o.Model)
	}
	if !validEffort(o.Tool, o.Effort) {
		return nil, fail(ExitUsage, "usage", "--effort is low, medium, high, xhigh or max (Codex also takes the other levels its models list, such as ultra)")
	}
	agentLauncher, _ := frontmatterValue(p.RolePath(id), "launcher")
	launch, err := ResolveLauncher(o.Tool, LaunchAsks{Ask: o.Launcher, Agent: agentLauncher, Project: ProjectLauncher(p.Root), Allowed: AgentLaunchers(p, id), Who: id})
	if err != nil {
		return nil, err
	}
	modelArg, modelNote, err := launch.Launcher.ModelArg(launch.Name, o.Model)
	if err != nil {
		return nil, err
	}
	if modelNote != "" {
		launch.Notes = append(launch.Notes, modelNote)
	}
	if _, err := exec.LookPath(launch.Launcher.Program()); err != nil {
		return nil, fail(ExitFail, "no_cli", "%s is not on PATH (launcher %s)", launch.Launcher.Program(), launch.Name)
	}
	name := (&Live{Task: o.Task}).Label(id)
	if claims, _ := p.Claims(id); labelTaken(claims, id, name, nil) {
		return nil, taskTaken(id, name)
	}
	var pane, homeAt string
	switch place {
	case "team":
		h, err := p.home(id)
		if err != nil {
			return nil, err
		}
		pane, homeAt = h.pane, h.at
		o.Socket, o.Server = h.socket, h.server
	default:
		var err error
		if pane, place, err = target.open(p.Root, p.Slug()); err != nil {
			return nil, err
		}
		if n := windowNote(o.Socket, pane, p.Slug()); place != "window" && n != "" {
			launch.Notes = append(launch.Notes, n)
		}
	}
	window := place == "window"
	closePane := func() { quickTmux(o.Socket, "kill-pane", "-t", pane) }
	// Mark the pane, so kill can tell it from the user's own panes.
	quickTmux(o.Socket, "set-option", "-p", "-t", pane, "@sunstack", p.Root+"|"+id)
	if o.Request != "" {
		quickTmux(o.Socket, "set-option", "-p", "-t", pane, "@sunstack_request", o.Request)
	}

	unlock, err := p.lock(id)
	if err != nil {
		closePane()
		return nil, err
	}
	host, _ := os.Hostname()
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	l := &Live{Tool: o.Tool, Launcher: launch.Name, Host: host, Token: NewToken(), Claimed: now(), LastContact: now(),
		TmuxPane: pane, TmuxSocket: o.Socket, TmuxServer: o.Server, Task: o.Task, Spawned: true}
	claims, _ := p.Claims(id)
	claims, _ = p.pruneStale(id, claims, "", false)
	if labelTaken(claims, id, name, nil) {
		unlock()
		closePane()
		return nil, taskTaken(id, name)
	}
	werr := p.writeLive(id, l)
	unlock()
	unlockSpawn()
	unlockSpawn = func() {}
	if werr != nil {
		closePane()
		return nil, fail(ExitFail, "fs", "%v", werr)
	}
	if o.Brief != "" {
		// Before the CLI starts, so its first inbox check finds it; no
		// nudge, since the first prompt checks the inbox. It keeps the
		// caller's session, so the reply has a way back.
		so := SendOptions{To: name, Body: o.Brief, Type: "task", NoNudge: true, Via: o.Via, FromSession: o.FromSession}
		if o.FromHost != "" {
			so.FromLabel, so.FromHost = o.FromHost+":user", o.FromHost
			// The brief takes the spawn request's ID, so its reply answers
			// an ID the asking host sent (§25.5).
			if IsMessageID(o.Request) {
				so.ID = o.Request
				// The same request tried again finds its brief already
				// there, instead of being refused as a different message.
				sum := sha256.Sum256([]byte(o.Request))
				so.Op = "sp" + hex.EncodeToString(sum[:16])
			}
		}
		if _, err := p.Send(so); err != nil {
			p.removeLive(l)
			closePane()
			return nil, fail(ExitFail, "brief", "could not deliver the brief to %s: %v", name, err)
		}
	}
	title := l.Title(p, id)
	quickTmux(o.Socket, "select-pane", "-t", pane, "-T", title)

	note := o.Note
	if note == "" {
		note = "then check the inbox and handle what is there"
	}
	skill := cliOf(o.Tool).skillMark + "sunstack:as"
	task := ""
	if o.Task != "" {
		task = " --task " + o.Task
	}
	first := fmt.Sprintf("%s %s --token %s%s (you were started by sunstack spawn; this claim is yours), %s", skill, id, l.Token, task, note)
	// Single quotes: the shell must not expand $sunstack in the Codex prompt.
	cmd := fmt.Sprintf("%s%s%s '%s'", launch.Launcher.Prefix(), titleFlag(o.Tool, title), modelFlags(o.Tool, modelArg, o.Effort), first)
	if err = sendKeys(o.Socket, pane, "-l", cmd); err == nil {
		err = sendKeys(o.Socket, pane, "Enter")
	}
	if err != nil {
		p.removeLive(l)
		closePane()
		return nil, fail(ExitFail, "tmux", "could not start %s: %v", o.Tool, err)
	}
	p.LogEvent("spawn", name, "tool="+o.Tool, "pane="+pane)
	running := false
	for i := 0; i < 20 && !running; i++ {
		time.Sleep(250 * time.Millisecond)
		running = paneRunsTool(o.Socket, pane, o.Tool)
	}
	prompt := StartPrompt(o.Socket, pane, o.Tool, true, running)
	// The claim names the CLI it started, so a later CLI in this pane is
	// not taken for it (§34.10).
	if pid, _, ok := paneToolProc(o.Socket, pane, o.Tool); running && ok {
		markLauncher(o.Socket, pane, launch.Name, pid)
		recordStarter(o.Socket, pane, o.Tool, name, launch.Name, pid, o.Starter)
		if unlock, err := p.lock(id); err == nil {
			if cs, _ := p.Claims(id); findToken(cs, l.Token) != nil {
				c := findToken(cs, l.Token)
				if c.CLIPID == 0 {
					c.CLIPID = pid
					p.writeLive(id, c)
				}
			}
			unlock()
		}
	}
	return &SpawnResult{ID: id, Name: name, LaunchLocation: launchLocation(o.Socket, pane, target.reason), Token: l.Token, Tool: o.Tool, Place: place, Home: homeAt, Running: running, Window: window, Prompt: prompt, Launch: launch}, nil
}

// noteOK says whether a note can be typed into the pane's shell inside
// single quotes: no quote and no control character, which could end the
// quote or edit the line.
func noteOK(s string) bool {
	for _, r := range s {
		if r == '\'' || r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// labelTaken reports whether a claim other than skip already uses the label.
func labelTaken(claims []*Live, id, label string, skip *Live) bool {
	for _, c := range claims {
		if c != skip && c.Label(id) == label {
			return true
		}
	}
	return false
}

func taskTaken(id, label string) error {
	return fail(ExitClaim, "task_taken", "another session of %s is already named %s; pick a different --task", id, label)
}

// Peek returns the last n lines of a session's tmux pane: a session name
// (<id> or <id>_<task>) in this project, a free session's label, or a pane ID like %12 on the
// caller's or the default tmux server. Read only.
func (p *Project) Peek(t, socket string, n int, back bool) (string, error) {
	pane := t
	scope := ""
	if p != nil {
		scope = p.HomeScope()
	}
	if fp, sock, _, err := FindFree(t, scope); err == nil && !strings.HasPrefix(t, "%") {
		// A free session by its label, in a team or not (§47).
		pane, socket = fp, sock
	} else if !strings.HasPrefix(t, "%") {
		if p == nil {
			return "", fail(ExitFail, "no_root", "name a pane (%%N), or run inside a Sunstack project to name a session")
		}
		id, c, err := p.target(t)
		if err != nil {
			return "", err
		}
		if c.TmuxPane == "" || !sameServer(c) {
			return "", fail(ExitFail, "no_pane", "%s is not in a tmux pane sunstack knows", c.Label(id))
		}
		pane, socket = c.TmuxPane, c.TmuxSocket
	}
	screen := paneScreen(socket, pane)
	if screen == "" {
		return "", fail(ExitFail, "no_pane", "could not read tmux pane %s", pane)
	}
	if tail := screenTail(screen, n); back && len(tail) < n {
		// More than the screen holds was asked for: what scrolled off it too.
		if out, err := quickTmux(socket, "capture-pane", "-p", "-J", "-S", "-"+strconv.Itoa(n), "-t", pane); err == nil {
			screen = string(out)
		}
	}
	return maskTokens(strings.Join(screenTail(screen, n), "\n")) + "\n", nil
}

// target resolves an ID or a session name to exactly one live session.
func (p *Project) target(t string) (string, *Live, error) {
	id, session, err := p.resolveRecipient(t)
	if err != nil {
		return "", nil, err
	}
	claims, err := p.Claims(id)
	if err != nil {
		return "", nil, err
	}
	var c *Live
	for _, x := range claims {
		if session == "" || x.Label(id) == session {
			if c != nil {
				e := fail(ExitUsage, "missing_arguments", "%s has several sessions; name one", id)
				e.Stdout = "missing_arguments: session\n"
				for _, y := range claims {
					e.Stdout += y.Label(id) + "\n"
				}
				return "", nil, e
			}
			c = x
		}
	}
	if c == nil {
		return "", nil, fail(ExitFail, "not_found", "%s has no live session", t)
	}
	return id, c, nil
}

// Dismiss asks a session to finish: a shutdown message to it, with a nudge.
func (p *Project) Dismiss(t string) (string, error) {
	id, c, err := p.target(t)
	if err != nil {
		return "", err
	}
	name := c.Label(id)
	to := id
	if c.Task != "" {
		to = name
	} else if claims, _ := p.Claims(id); len(claims) > 1 {
		return "", fail(ExitUsage, "usage", "that session has no task label, so a message cannot reach it alone; ask it in its pane, or use sunstack kill")
	}
	res, err := p.Send(SendOptions{To: to, Type: "shutdown", Body: "Please finish: save, reply done, release, then stop."})
	if err != nil {
		return "", err
	}
	p.LogEvent("dismiss", name, res.ID)
	if res.Nudged != "" {
		return fmt.Sprintf("asked %s to finish (message %s); it saves and releases itself, and sunstack team --sessions no longer lists it once done", name, res.ID), nil
	}
	return fmt.Sprintf("left a shutdown message %s for %s; %s", res.ID, name, res.Note), nil
}

// KillPlan describes what kill would close, for the confirmation.
func (p *Project) KillPlan(t string) (string, error) {
	id, c, err := p.target(t)
	if err != nil {
		return "", err
	}
	if c.TmuxPane == "" || c.TmuxSocket == "" {
		return "", fail(ExitFail, "no_pane", "%s is not in a tmux pane sunstack knows; close it yourself", c.Label(id))
	}
	return fmt.Sprintf("close tmux pane %s (%s) running %s as %s, drop its claim, and put its taken messages back", c.TmuxPane, TmuxWhere(c.TmuxSocket, c.TmuxPane), c.Tool, c.Label(id)), nil
}

// Kill closes one session's tmux pane at once, whoever started it, then
// drops its claim and requeues its taken messages. Unsaved work in that
// session is lost. It refuses a pane that no longer runs the recorded CLI,
// unless sunstack spawned it and the pane still carries its mark.
func (p *Project) Kill(t string) (msg string, err error) {
	return p.KillExpected(t, "")
}

func (p *Project) KillExpected(t, sid string) (msg string, err error) {
	id, c, err := p.target(t)
	if err != nil {
		return "", err
	}
	if sid != "" && c.Session != sid {
		return "", fail(ExitClaim, "changed", "the session changed; nothing closed")
	}
	name := c.Label(id)
	if c.TmuxPane == "" || c.TmuxSocket == "" {
		return "", fail(ExitFail, "no_pane", "%s is not in a tmux pane sunstack knows; close it yourself", name)
	}
	if selfPane() == c.TmuxPane && sameServer(c) {
		return "", fail(ExitUsage, "self", "%s is this pane; kill closes another session, so ask the user to close this one", name)
	}
	if !sameServer(c) {
		return "", fail(ExitFail, "not_running", "tmux has restarted since %s was claimed, so pane %s is not that session; run sunstack release %s --stale", name, c.TmuxPane, name)
	}
	mark, _ := exec.Command("tmux", TmuxArgs(c.TmuxSocket, "show-options", "-p", "-v", "-t", c.TmuxPane, "@sunstack")...).Output()
	ours := c.Spawned && strings.TrimSpace(string(mark)) == p.Root+"|"+id
	if !ours && !paneRunsTool(c.TmuxSocket, c.TmuxPane, c.Tool) {
		return "", fail(ExitFail, "not_running", "pane %s no longer runs %s for %s, so it is left alone; if that session is gone, close the pane, then sunstack release %s --stale", c.TmuxPane, c.Tool, name, name)
	}
	var returned []*Message
	var stuck []string
	defer func() { // after the unlock below
		if failed := p.notifyReturned(id, returned); len(failed) > 0 && err == nil {
			err = fail(ExitFail, "notice", "%s, but %s", msg, strings.Join(failed, "; "))
		}
		var ce *Error
		if len(stuck) > 0 && (err == nil || errors.As(err, &ce) && ce.Reason == "notice") {
			err = fail(ExitFail, "stranded", "%s, but message(s) %s could not go back to its inbox and stay taken with no session: fix the inbox folder's permissions, then run sunstack check as %s", msg, strings.Join(stuck, ", "), id)
		}
	}()
	unlock, err := p.lock(id)
	if err != nil {
		return "", err
	}
	defer unlock()
	// A resume may have moved the claim while kill waited (§34.4).
	claims, _ := p.Claims(id)
	if now := findToken(claims, c.Token); now == nil || now.TmuxPane != c.TmuxPane || now.TmuxSocket != c.TmuxSocket || now.TmuxServer != c.TmuxServer || now.Session != c.Session {
		return "", fail(ExitFail, "changed", "%s changed while kill waited (resumed, moved or released); run kill again to close it where it is now", name)
	}
	// A CLI running there must be the claimed session; a pane whose CLI has
	// exited may still be closed (§34.1).
	if paneRunsTool(c.TmuxSocket, c.TmuxPane, c.Tool) {
		if why := claimPaneHeld(c, &scanCache{}); why != "" {
			return "", fail(ExitFail, "not_running", "%s: %s; it is left alone (sunstack release %s --stale drops the claim)", name, why, name)
		}
	}
	if err := exec.Command("tmux", TmuxArgs(c.TmuxSocket, "kill-pane", "-t", c.TmuxPane)...).Run(); err != nil {
		return "", fail(ExitFail, "tmux", "could not close pane %s: %v", c.TmuxPane, err)
	}
	msg = "closed " + name + " (pane " + c.TmuxPane + ")"
	p.LogEvent("kill", name, "pane="+c.TmuxPane)
	if err := p.removeLive(c); err != nil {
		return "", fail(ExitFail, "fs", "%s, but its claim could not be dropped: %v; run sunstack release %s --stale", msg, err, name)
	}
	os.RemoveAll(p.sessionTmp(id, c.Token))
	rest, _ := p.Claims(id)
	returned, stuck = p.requeue(id, rest, map[string]string{c.Token: name}) // a stuck one is tried again at the next check
	return msg, nil
}

// checkCap refuses a spawn when the team already has max_sessions live
// sessions (§16.7), listing them so the user can choose one to finish.
func (p *Project) checkCap() error {
	tf, _ := p.Team()
	if tf.MaxSessions <= 0 {
		tf.MaxSessions = DefaultMaxSessions
	}
	var live []string
	for _, id := range p.Agents() {
		// Read only: a claim whose pane is gone is not counted, and is left
		// for release --stale, which takes the agent's lock.
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if paneGone(c) {
				continue
			}
			line := c.Label(id)
			if c.Doing != "" {
				line += " (doing: " + c.Doing + ")"
			}
			live = append(live, line)
		}
	}
	// Free sessions count too (§20.2).
	_, owner := p.homeOf()
	live = append(live, freeCount(owner)...)
	if len(live) < tf.MaxSessions {
		return nil
	}
	return fail(ExitClaim, "team_full", "the team has %d live session(s), at its max_sessions: %d (sunstack/TEAM): %s; finish one first (sunstack dismiss), or pass --over-cap after the user agrees", len(live), tf.MaxSessions, strings.Join(live, ", "))
}

// frontmatterValue reads one key of a file's leading --- block.
func frontmatterValue(path, key string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return "", false
	}
	end := strings.Index(s[4:], "\n---")
	if end < 0 {
		return "", false
	}
	for _, l := range strings.Split(s[4:4+end], "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// titleFlag is the option that starts a session already titled with its
// Sunstack title (§48), so the user need not /rename it. Empty for a CLI
// with no such option.
func titleFlag(tool, name string) string {
	if f := cliOf(tool).titleFlag; f != nil && name != "" {
		return f(name)
	}
	return ""
}
