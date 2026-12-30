package core

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Operations on any tmux pane or window, with or without an agent in it, for
// this host's commands and for the ones another host asks for. tmux is the
// truth: what Sunstack keeps of its own (who made a pane, where a hidden one
// came from) is an option of the pane.

// TmuxPane is one pane as tmux has it now.
type TmuxPane struct {
	Pane    string `json:"pane"`
	Where   string `json:"where"` // tmux session:window.pane
	Session string `json:"tmux_session"`
	Window  string `json:"window"` // its name
	WindowI string `json:"window_id"`
	Name    string `json:"name,omitempty"` // the label or the run's name it has from Sunstack
	Program string `json:"program,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Left    int    `json:"left"` // its place in the window, in cells
	Top     int    `json:"top"`
	Active  bool   `json:"active"`          // the current pane of its window
	Zoomed  bool   `json:"zoomed"`          // its window is zoomed on it
	Ended   bool   `json:"ended,omitempty"` // its program ended, and the pane was kept
	Exit    *int   `json:"exit_code,omitempty"`
	Signal  string `json:"signal,omitempty"`
	// Hidden: out of sight in a tmux session of Sunstack's own.
	Hidden *HiddenPane `json:"hidden,omitempty"`

	server, sessionID, layout, tty string
	index, windowIndex             int
	auto, windowZoomed             bool
	madeBy, starter, undo          string
	back                           *hiddenBack
}

// WindowIndex is its window's number in the tmux session.
func (p *TmuxPane) WindowIndex() int { return p.windowIndex }

// PaneLines is the most lines a read of a pane gives.
const PaneLines = 2000

const madeByMark = "@sunstack_made_by"

var tmuxPaneFormat = strings.Join([]string{"#{pid}", "#{session_id}", "#{session_name}", "#{window_id}", "#{window_index}", "#{window_name}", "#{window_layout}", "#{window_zoomed_flag}",
	"#{automatic-rename}", "#{pane_id}", "#{pane_index}", "#{pane_active}", "#{pane_width}", "#{pane_height}", "#{pane_dead}", "#{pane_dead_status}", "#{pane_dead_signal}",
	"#{pane_current_command}", "#{pane_tty}", "#{@sunstack_label}", "#{@sunstack_run}", "#{" + madeByMark + "}", "#{@sunstack_started_by}", "#{" + undoMark + "}", "#{" + hiddenMark + "}", "#{pane_left}", "#{pane_top}", "#{pane_current_path}"}, "\t")

// tmuxPaneList reads every pane of a server. Of a window that is linked in
// several tmux sessions, the first place counts.
func tmuxPaneList(socket string) ([]*TmuxPane, error) {
	out, err := quickTmux(socket, "list-panes", "-a", "-F", tmuxPaneFormat)
	if err != nil {
		return nil, fail(ExitFail, "no_tmux", "no tmux server answers here")
	}
	seen := map[string]bool{}
	var ps []*TmuxPane
	for _, row := range paneRows(out) {
		f := strings.SplitN(row, "\t", 28)
		if len(f) != 28 || seen[f[9]] {
			continue
		}
		seen[f[9]] = true
		n := func(i int) int { v, _ := strconv.Atoi(f[i]); return v }
		p := &TmuxPane{server: f[0], sessionID: f[1], Session: f[2], WindowI: f[3], windowIndex: n(4), Window: f[5], layout: f[6], windowZoomed: f[7] == "1", auto: f[8] == "1",
			Pane: f[9], index: n(10), Active: f[11] == "1", Width: n(12), Height: n(13), Ended: f[14] == "1", Signal: f[16], Program: f[17], tty: strings.TrimPrefix(f[18], "/dev/"),
			Name: f[19], madeBy: f[21], starter: f[22], undo: f[23], Left: n(25), Top: n(26), Folder: f[27]}
		p.Where = f[2] + ":" + f[4] + "." + f[10]
		p.Zoomed = p.windowZoomed && p.Active
		if p.Name == "" {
			p.Name = f[20]
		}
		if p.Ended {
			if v, err := strconv.Atoi(f[15]); err == nil {
				p.Exit = &v
			}
			p.Program = ""
		}
		if p.Session == HiddenSession && f[24] != "" {
			var h HiddenPane
			if json.Unmarshal([]byte(f[24]), &h) == nil {
				p.back, h.Back = h.Back, nil
				p.Hidden = &h
			}
		}
		ps = append(ps, p)
	}
	return ps, nil
}

// PaneRequest is one operation, as a command, another host or a later client
// gives it.
type PaneRequest struct {
	Op     string `json:"op"`               // see PaneOps
	Target string `json:"target,omitempty"` // a pane, a session's ID or label, a window or a tmux session
	To     string `json:"to,omitempty"`     // move: the window; swap: the other pane
	Name   string `json:"name,omitempty"`
	Dir    string `json:"dir,omitempty"`
	Side   string `json:"side,omitempty"` // split, run: right, left, above or below
	Size   string `json:"size,omitempty"` // of the new pane: cells or a percentage
	Width  string `json:"width,omitempty"`
	Height string `json:"height,omitempty"`
	Layout string `json:"layout,omitempty"`
	Zoom   string `json:"zoom,omitempty"` // on or off; empty: the other one
	New    bool   `json:"new_window,omitempty"`
	Focus  bool   `json:"focus,omitempty"`
	For    int    `json:"for_seconds,omitempty"` // close: how long an undo is possible
	Now    bool   `json:"now,omitempty"`         // close: at once, with no undo
	// Run: the command, as one line for a shell. It is in no log.
	Command string `json:"command,omitempty"`
	Lines   int    `json:"lines,omitempty"` // result: how many of its last lines
	Keep    string `json:"keep,omitempty"`  // run: failed closes the pane when it exits with 0
	// Answer: the session, the ID of its question as it was read, which
	// choice, counted from 1, and the kind it was shown with.
	Session string `json:"session,omitempty"`
	Ask     string `json:"ask,omitempty"`
	Choice  int    `json:"choice,omitempty"`
	Kind    string `json:"kind,omitempty"`
	// Prompt: what is typed, in no log. Start: the CLI.
	Text string `json:"text,omitempty"`
	Tool string `json:"tool,omitempty"`
	// Image: a part of a picture. Prompt: the pictures that go with it.
	Part   *ImagePart `json:"part,omitempty"`
	Images []string   `json:"images,omitempty"`
}

// PaneOps are the operations and what each does, for the log.
var PaneOps = map[string]string{
	"new-session": "layout", "new-window": "layout", "split": "layout", "resize": "layout", "zoom": "layout", "swap": "layout", "move": "layout",
	"rename-window": "layout", "rename-session": "layout", "layout": "layout", "goto": "layout", "hide": "layout", "undo": "layout", "close": "closes", "run": "starts", "answer": "types",
}

func init() {
	for op, class := range PaneOps {
		if op != "close" {
			OpClasses[op] = class
		}
	}
}

// PaneResult is the answer to an operation, with the pane it is about as it
// is now.
type PaneResult struct {
	Schema  int    `json:"schema"`
	Op      string `json:"op"`
	OpID    string `json:"op_id,omitempty"`
	Host    string `json:"host"`
	Result  string `json:"result"` // done or refused
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`

	Server   string `json:"server,omitempty"`
	Session  string `json:"tmux_session,omitempty"`
	WindowID string `json:"window_id,omitempty"`
	Window   string `json:"window,omitempty"`
	Pane     string `json:"pane,omitempty"`
	Where    string `json:"where,omitempty"`

	OtherPane   string `json:"other_pane,omitempty"`   // swap
	HiddenUntil string `json:"hidden_until,omitempty"` // close; empty for a hide, which has no limit
	Undo        string `json:"undo,omitempty"`         // the command that takes it back

	// Run.
	Running  *bool    `json:"running,omitempty"`
	ExitCode *int     `json:"exit_code,omitempty"`
	Signal   string   `json:"signal,omitempty"`
	Lines    []string `json:"lines,omitempty"`
	Cut      bool     `json:"cut,omitempty"` // older lines were left out
}

// PaneCaller is who asks for an operation.
type PaneCaller struct {
	Session string // an agent's session; empty for the user
	By      string // the user in a browser: web:<login>
	Dir     string
	Team    *Project
	Grant   string
	Socket  string // empty: the default server
	Pane    string // the pane the caller runs in
	// From is the asking host. It has checked the grant, and this host the
	// permission; the log lines are written there and by the request.
	From string
}

type paneOp struct {
	r       PaneRequest
	c       PaneCaller
	socket  string
	panes   []*TmuxPane
	res     *PaneResult
	touched []*TmuxPane // the panes that change, for the rule of the agent's own ground
	folder  string      // for a new pane or tmux session
	kind    string      // the grant it needs elsewhere
	target  string      // for the log
	do      func() error
}

func (o *paneOp) tmux(args ...string) (string, error) {
	out, err := quickTmux(o.socket, args...)
	if err != nil {
		var e *exec.ExitError
		why := err.Error()
		if errors.As(err, &e) && len(e.Stderr) > 0 {
			why = strings.TrimSpace(string(e.Stderr))
		}
		return "", fail(ExitFail, "tmux", "tmux %s: %s", args[0], VisibleControls(why))
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (o *paneOp) read() (err error) {
	o.panes, err = tmuxPaneList(o.socket)
	return err
}

// PaneAct does one operation. It acts at once: whether to ask first is the
// caller's.
func PaneAct(r PaneRequest, c PaneCaller) (*PaneResult, error) {
	o := &paneOp{r: r, c: c, socket: c.Socket, kind: "layout"}
	o.res = &PaneResult{Schema: 1, Op: r.Op, Host: localHostName(), Result: "done"}
	if PaneOps[r.Op] == "" {
		return nil, fail(ExitUsage, "usage", "unknown operation %q", r.Op)
	}
	for _, what := range []string{r.Op, r.Layout} {
		if err := RequireTmux(what); what != "" && err != nil {
			return nil, err
		}
	}
	if o.socket == "" {
		o.socket, _ = DefaultSocket()
	}
	o.res.Server = o.socket
	// One operation at a time on this host: each reads the panes and acts on
	// what it read.
	if err := os.MkdirAll(filepath.Join(Home(), "locks"), 0o700); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	unlock, err := lockFile(filepath.Join(Home(), "locks", "panes.flock"), 10*time.Second)
	if err != nil {
		return nil, fail(ExitClaim, "busy", "another operation on this host's panes has not ended: %v", err)
	}
	defer unlock()
	if err := o.read(); err != nil && r.Op != "new-session" {
		return nil, err
	}
	if err := o.plan(); err != nil {
		return nil, err
	}
	basis, err := o.allowed()
	if err != nil {
		return nil, err
	}
	var line OpLine
	if c.From == "" {
		here := localHostName()
		o.res.OpID = NewMessageID("user")
		line = NewOpInfo(basis).Begin("here", o.res.OpID, here, here, r.Op, o.target)
		line.About(r)
		if c.By != "" {
			line.By = c.By
		}
		if err := RecordOp(line); err != nil {
			return nil, err
		}
	}
	err = o.do()
	liveChanged() // a look kept from before is older than this
	if c.From == "" {
		EndOp(line, err)
	}
	if err != nil {
		return nil, err
	}
	if o.read() == nil {
		o.place(o.res.Pane)
	}
	return o.res, nil
}

// place fills in where the pane is now.
func (o *paneOp) place(pane string) {
	if p := o.byID(pane); p != nil {
		o.res.Session, o.res.WindowID, o.res.Window, o.res.Where = p.Session, p.WindowI, p.Window, p.Where
		if p.Hidden == nil && p.Session == HiddenSession {
			o.res.Session = ""
		}
	}
}

func (o *paneOp) byID(pane string) *TmuxPane {
	for _, p := range o.panes {
		if pane != "" && p.Pane == pane {
			return p
		}
	}
	return nil
}

func (o *paneOp) inWindow(id string) (ps []*TmuxPane) {
	for _, p := range o.panes {
		if p.WindowI == id {
			ps = append(ps, p)
		}
	}
	return ps
}

// pane finds the pane a target names: %12, or an agent's session by its ID,
// label or name.
func (o *paneOp) pane(target string) (*TmuxPane, error) {
	id := target
	if !strings.HasPrefix(target, "%") {
		if target == "" {
			return nil, fail(ExitUsage, "usage", "name a pane (%%12) or a session")
		}
		at, err := FindAttach(o.c.Team, target)
		if err != nil {
			return nil, err
		}
		if !sameSocket(at.Socket, o.socket) {
			if o.c.From != "" {
				return nil, fail(ExitFail, "other_server", "session %s runs on another tmux server", target)
			}
			o.socket, o.res.Server = at.Socket, at.Socket
			if err := o.read(); err != nil {
				return nil, err
			}
		}
		id = at.Pane
	}
	p := o.byID(id)
	if p == nil {
		return nil, fail(ExitFail, "no_pane", "no pane %s on this tmux server", id)
	}
	return p, nil
}

// shown is pane, for an operation that a hidden pane cannot take.
func (o *paneOp) shown(target string) (*TmuxPane, error) {
	p, err := o.pane(target)
	if err == nil && p.Hidden != nil {
		return nil, fail(ExitFail, "hidden", "pane %s is hidden: sunstack tmux undo %s brings it back", p.Pane, p.Pane)
	}
	return p, err
}

// window finds the panes of the window a target names: @3, kite:2, kite:logs,
// a name that only one window has, or a pane in it.
func (o *paneOp) window(target string) ([]*TmuxPane, error) {
	id := ""
	for _, p := range o.panes {
		place, _, _ := strings.Cut(p.Where, ".")
		if target == "" || p.Session == HiddenSession || target != p.WindowI && target != p.Pane && target != place && target != p.Window && target != p.Session+":"+p.Window {
			continue
		}
		if id != "" && id != p.WindowI {
			return nil, fail(ExitUsage, "ambiguous", "several windows match %q, use session:index", target)
		}
		id = p.WindowI
	}
	if id == "" {
		if strings.HasPrefix(target, "%") || IsSessionID(target) {
			if p, err := o.shown(target); err != nil {
				return nil, err
			} else {
				return o.inWindow(p.WindowI), nil
			}
		}
		return nil, fail(ExitFail, "no_window", "window %q not found", target)
	}
	return o.inWindow(id), nil
}

// session finds the panes of a tmux session by its name.
func (o *paneOp) session(name string) (ps []*TmuxPane, err error) {
	for _, p := range o.panes {
		if p.Session == name && name != HiddenSession {
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 {
		return nil, fail(ExitFail, "no_tmux_session", "no tmux session %q", name)
	}
	return ps, nil
}

// own reports whether a pane is the asking agent's own ground: one it made or
// started, or one whose folder is its team's or below its own.
func (c PaneCaller) own(p *TmuxPane) bool {
	if c.Session == "" || c.made(p) || IsSessionID(c.Session) && strings.Contains(p.starter, `"`+c.Session+`"`) {
		return true
	}
	return c.ownFolder(p.Folder)
}

// made reports whether the asking agent made this pane.
func (c PaneCaller) made(p *TmuxPane) bool { return IsSessionID(c.Session) && p.madeBy == c.Session }

func (c PaneCaller) ownFolder(dir string) bool {
	return dir != "" && (c.Team != nil && under(dir, c.Team.Root) || under(dir, c.Dir))
}

// allowed is the one rule: the user may do everything. An agent is free on
// its own ground, and that is every pane the operation changes. Elsewhere it
// needs a grant for each. It ends only panes it made. The answer is the
// reason for the log.
func (o *paneOp) allowed() (string, error) {
	if o.c.Session == "" {
		return "user", nil
	}
	if o.r.Op == "close" {
		for _, p := range o.touched {
			if !o.c.made(p) {
				return "", fail(ExitClaim, "not_yours", "pane %s was not made by this session, and an agent closes only panes it made. A session is closed with sunstack kill, under a grant that covers resume for it", p.Pane)
			}
		}
		return "started", nil
	}
	if o.c.From != "" {
		return "", nil // the asking host has checked the grant and has the line
	}
	var outside []GrantTarget
	add := func(t GrantTarget) {
		if !slices.Contains(outside, t) {
			outside = append(outside, t)
		}
	}
	var held map[string]string
	for _, p := range o.touched {
		if o.c.own(p) {
			continue
		}
		if held == nil {
			held = map[string]string{}
			ss, _ := ScanSessions()
			for _, s := range ss {
				held[s.Pane+s.socket] = s.SessionID
			}
		}
		add(LocalTarget(held[p.Pane+o.socket], p.Folder))
	}
	if o.folder != "" && !o.c.ownFolder(o.folder) {
		add(LocalTarget("", o.folder))
	}
	if len(outside) == 0 {
		return "own", nil
	}
	for _, t := range outside {
		if err := UseGrant(o.c.Session, o.c.Grant, o.kind, t); err != nil {
			return "", err
		}
	}
	return "grant:" + o.c.Grant, nil
}

// made marks a pane that an agent's operation made.
func (o *paneOp) made(pane string) {
	if IsSessionID(o.c.Session) {
		_, _ = o.tmux("set-option", "-p", "-t", pane, madeByMark, o.c.Session)
	}
}

var (
	sizeRe = regexp.MustCompile(`^[1-9][0-9]{0,3}%?$`)
	sides  = map[string][]string{"right": {"-h"}, "left": {"-h", "-b"}, "below": {"-v"}, "above": {"-v", "-b"}}
	// PaneLayouts are the presets by the name a user gives.
	PaneLayouts = map[string]string{"tiled": "tiled", "rows": "even-vertical", "columns": "even-horizontal", "main-left": "main-vertical", "main-top": "main-horizontal", "main-right": "main-vertical-mirrored", "main-bottom": "main-horizontal-mirrored"}
)

// SafeTmuxName checks a name for a window or a tmux session.
func SafeTmuxName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 80 && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, ";\r\n\t") && VisibleControls(name) == name
}

// newDir is the folder a new pane starts in.
func (o *paneOp) newDir(beside *TmuxPane) (string, error) {
	dir := o.r.Dir
	if dir == "" && beside != nil {
		return beside.Folder, nil
	}
	if dir == "" {
		dir = o.c.Dir
	}
	if dir == "" || o.c.From != "" {
		dir = expandHome(orElse(dir, "~"))
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || !filepath.IsAbs(dir) {
		return "", fail(ExitUsage, "no_folder", "%s is no folder here", dir)
	}
	return dir, nil
}

// splitArgs starts a pane beside another, or in a window of its own.
func (o *paneOp) splitArgs(at *TmuxPane, dir string) ([]string, error) {
	if o.r.New {
		args := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-c", dir, "-t", at.sessionID + ":"}
		if o.r.Name != "" {
			args = append(args, "-n", o.r.Name)
		}
		return args, nil
	}
	side, ok := sides[orElse(o.r.Side, "below")]
	if !ok {
		return nil, fail(ExitUsage, "usage", "a side is right, left, above or below")
	}
	args := append([]string{"split-window", "-d", "-P", "-F", "#{pane_id}", "-c", dir, "-t", at.Pane}, side...)
	if o.r.Size != "" {
		if !sizeRe.MatchString(o.r.Size) {
			return nil, fail(ExitUsage, "usage", "--size is a number of cells, or a percentage such as 40%%")
		}
		args = append(args, "-l", o.r.Size)
	}
	return args, nil
}

func (o *paneOp) focus(pane string) error {
	if _, err := o.tmux("select-window", "-t", pane); err != nil {
		return err
	}
	_, err := o.tmux("select-pane", "-t", pane)
	return err
}

// plan checks an operation against the panes read, and sets what it changes
// and how.
func (o *paneOp) plan() error {
	r := o.r
	if r.Name != "" && !SafeTmuxName(r.Name) {
		return fail(ExitUsage, "invalid_name", "use a nonempty single-line name of at most 80 characters, without a leading dash or a semicolon")
	}
	about := func(p *TmuxPane, touched ...*TmuxPane) {
		o.res.Pane, o.target, o.touched = p.Pane, p.Pane, touched
	}
	start := func(args []string) {
		o.do = func() error {
			pane, err := o.tmux(args...)
			if err != nil {
				return err
			}
			o.res.Pane = pane
			o.made(pane)
			if r.Focus {
				return o.focus(pane)
			}
			return nil
		}
	}
	switch r.Op {
	case "answer":
		return o.planAnswer()
	case "new-session":
		if !tmuxNameRe.MatchString(r.Target) || r.Target == HiddenSession {
			return fail(ExitUsage, "invalid_name", "a tmux session's name has letters, digits, - and _, at most 40, and starts with a letter or digit")
		}
		for _, p := range o.panes {
			if p.Session == r.Target {
				return fail(ExitFail, "session_exists", "a tmux session %s is there already", r.Target)
			}
		}
		dir, err := o.newDir(nil)
		if err != nil {
			return err
		}
		o.folder, o.target = dir, r.Target
		args := []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", r.Target, "-x", "160", "-y", "48", "-c", dir}
		if r.Name != "" {
			args = append(args, "-n", r.Name)
		}
		o.do = func() error {
			// It may start the server: without the caller's own session.
			cmd := exec.Command("tmux", TmuxArgs(o.socket, args...)...)
			cmd.Env = withoutTMUX(os.Environ())
			out, err := cmd.Output()
			if err != nil {
				return fail(ExitFail, "tmux", "tmux new-session: %v", err)
			}
			o.res.Pane = strings.TrimSpace(string(out))
			o.made(o.res.Pane)
			return nil
		}
	case "new-window":
		ps, err := o.session(r.Target)
		if err != nil {
			return err
		}
		at := ps[0]
		for _, p := range ps {
			if o.c.own(p) {
				at = p // a tmux session with the agent's own work in it
			}
		}
		o.touched, o.target = []*TmuxPane{at}, r.Target
		dir, err := o.newDir(at)
		if err != nil {
			return err
		}
		if r.Dir != "" {
			o.folder = dir
		}
		o.r.New = true
		args, err := o.splitArgs(at, dir)
		if err != nil {
			return err
		}
		start(args)
	case "split", "run":
		at, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		about(at, o.inWindow(at.WindowI)...)
		if r.New {
			o.touched = []*TmuxPane{at}
		}
		dir, err := o.newDir(at)
		if err != nil {
			return err
		}
		if r.Dir != "" {
			o.folder = dir
		}
		args, err := o.splitArgs(at, dir)
		if err != nil {
			return err
		}
		if start(args); r.Op == "run" {
			return o.planRun(at, args, dir)
		}
	case "resize":
		p, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		about(p, o.inWindow(p.WindowI)...)
		if r.Width+r.Height == "" || r.Width != "" && !sizeRe.MatchString(r.Width) || r.Height != "" && !sizeRe.MatchString(r.Height) {
			return fail(ExitUsage, "usage", "give --width, --height or both: a number of cells, or a percentage such as 50%%")
		}
		args := []string{"resize-pane", "-t", p.Pane}
		if r.Width != "" {
			args = append(args, "-x", r.Width)
		}
		if r.Height != "" {
			args = append(args, "-y", r.Height)
		}
		o.do = func() error { _, err := o.tmux(args...); return err }
	case "zoom":
		p, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		about(p, o.inWindow(p.WindowI)...)
		on := !p.Zoomed
		switch r.Zoom {
		case "on", "off":
			on = r.Zoom == "on"
		case "":
		default:
			return fail(ExitUsage, "usage", "zoom is on or off")
		}
		if on && len(o.touched) == 1 {
			return fail(ExitFail, "alone", "pane %s is alone in its window: there is nothing to zoom over", p.Pane)
		}
		o.do = func() error {
			toggle := []string{"resize-pane", "-Z", "-t", p.Pane}
			if p.windowZoomed && (!on && p.Zoomed || on && !p.Zoomed) {
				if _, err := o.tmux(toggle...); err != nil { // off, or off the other pane first
					return err
				}
			}
			if on && !p.Zoomed {
				_, err := o.tmux(toggle...)
				return err
			}
			return nil
		}
	case "swap":
		a, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		b, err := o.shown(r.To)
		if err != nil {
			return err
		}
		if a = o.byID(a.Pane); a == nil || a.Pane == b.Pane {
			return fail(ExitUsage, "usage", "swap takes two panes of one tmux server")
		}
		about(a, o.inWindow(a.WindowI)...)
		if a.WindowI != b.WindowI {
			o.touched = append(o.touched, o.inWindow(b.WindowI)...)
		}
		o.res.OtherPane = b.Pane
		o.do = func() error { _, err := o.tmux("swap-pane", "-d", "-s", a.Pane, "-t", b.Pane); return err }
	case "move":
		p, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		about(p, o.inWindow(p.WindowI)...)
		if r.New == (r.To != "") {
			return fail(ExitUsage, "usage", "choose --to <window> or --new-window")
		}
		if r.New {
			if len(o.touched) == 1 {
				return fail(ExitUsage, "already_alone", "pane %s already has its own window", p.Pane)
			}
			args := []string{"break-pane", "-d", "-s", p.Pane, "-t", p.sessionID + ":"}
			if r.Name != "" {
				args = append(args, "-n", r.Name)
			}
			o.do = func() error { _, err := o.tmux(args...); return err }
			return nil
		}
		to, err := o.window(r.To)
		if err != nil {
			return err
		}
		if to[0].WindowI == p.WindowI {
			return fail(ExitUsage, "same_window", "already in that window")
		}
		o.touched = append(o.touched, to...)
		dest := to[0]
		for _, t := range to {
			if t.Pane == r.To || t.Active && dest.Pane != r.To {
				dest = t
			}
		}
		o.do = func() error { _, err := o.tmux("join-pane", "-d", "-s", p.Pane, "-t", dest.Pane); return err }
	case "rename-window", "layout":
		ps, err := o.window(r.Target)
		if err != nil {
			return err
		}
		about(ps[0], ps...)
		o.target = ps[0].WindowI
		args := []string{"rename-window", "-t", ps[0].WindowI, r.Name}
		if r.Op == "layout" {
			if PaneLayouts[r.Layout] == "" {
				return fail(ExitUsage, "usage", "--layout is tiled, rows, columns, main-left, main-right, main-top or main-bottom")
			}
			args = []string{"select-layout", "-t", ps[0].WindowI, PaneLayouts[r.Layout]}
		} else if r.Name == "" {
			return fail(ExitUsage, "invalid_name", "give the new name")
		}
		o.do = func() error { _, err := o.tmux(args...); return err }
	case "rename-session":
		ps, err := o.session(r.Target)
		if err != nil {
			return err
		}
		if !tmuxNameRe.MatchString(r.Name) || r.Name == HiddenSession {
			return fail(ExitUsage, "invalid_name", "a tmux session's name has letters, digits, - and _, at most 40, and starts with a letter or digit")
		}
		about(ps[0], ps...)
		o.target = r.Target
		o.do = func() error { _, err := o.tmux("rename-session", "-t", ps[0].sessionID, r.Name); return err }
	case "goto":
		p, err := o.shown(r.Target)
		if err != nil {
			return err
		}
		about(p, o.inWindow(p.WindowI)...)
		o.do = func() error { return o.focus(p.Pane) }
	case "close", "hide":
		return o.planHide()
	case "undo":
		return o.planUndo()
	}
	return nil
}

// PanePreview checks an operation and does nothing: the answer has the pane
// as it is now, and key stands for what was read.
func PanePreview(r PaneRequest, c PaneCaller) (res *PaneResult, key string, err error) {
	o := &paneOp{r: r, c: c, socket: c.Socket, kind: "layout"}
	o.res = &PaneResult{Schema: 1, Op: r.Op, Host: localHostName(), Result: "preview"}
	if o.socket == "" {
		o.socket, _ = DefaultSocket()
	}
	o.res.Server = o.socket
	if err := o.read(); err != nil {
		return nil, "", err
	}
	if err := o.plan(); err != nil {
		return nil, "", err
	}
	o.place(o.res.Pane)
	b, _ := json.Marshal(r)
	for _, p := range o.touched {
		b = append(b, p.server+p.Where+p.Pane+p.layout...)
	}
	return o.res, fmt.Sprintf("%x", sha256.Sum256(b))[:24], nil
}

// PaneFacts is a pane as tmux has it now, nil when it is not there.
func PaneFacts(socket, pane string) *TmuxPane {
	ps, _ := tmuxPaneList(socket)
	for _, p := range ps {
		if p.Pane == pane {
			return p
		}
	}
	return nil
}

// GroundGrant lets an agent use a grant for windows outside its own ground
// where the user would else be asked in a terminal.
func GroundGrant(socket string, windows []string, c PaneCaller) error {
	ps, err := tmuxPaneList(socket)
	if err != nil {
		return err
	}
	o := &paneOp{c: c, socket: socket, kind: "layout"}
	for _, p := range ps {
		if slices.Contains(windows, p.WindowI) {
			o.touched = append(o.touched, p)
		}
	}
	_, err = o.allowed()
	return err
}

// HostPanes are the panes of the default server, none when it does not run.
// What only holds the hidden session open is left out.
func HostPanes() ([]*TmuxPane, error) {
	socket, _ := DefaultSocket()
	out := []*TmuxPane{}
	if !tmuxRuns(socket) {
		return out, nil
	}
	ps, err := tmuxPaneList(socket)
	for _, p := range ps {
		if p.Session != HiddenSession || p.Hidden != nil {
			out = append(out, p)
		}
	}
	return out, err
}

// AllPanes are the panes of the default server and the caller's, by server.
func AllPanes() map[string][]*TmuxPane {
	out := map[string][]*TmuxPane{}
	def, _ := DefaultSocket()
	mine, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	for _, sock := range []string{mine, def} {
		same := func(k string) bool { return sameSocket(k, sock) }
		if sock == "" || slices.ContainsFunc(slices.Collect(maps.Keys(out)), same) {
			continue
		}
		if ps, err := tmuxPaneList(sock); err == nil {
			out[sock] = ps
		}
	}
	return out
}
