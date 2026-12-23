package core

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Operations on any tmux pane or window, with or without an agent in it, for
// this host's commands and for the ones another host asks for. tmux is the
// truth: what Sunstack keeps of its own (who made a pane) is an option of the
// pane.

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
	Active  bool   `json:"active"`          // the current pane of its window
	Zoomed  bool   `json:"zoomed"`          // its window is zoomed on it
	Ended   bool   `json:"ended,omitempty"` // its program ended, and the pane was kept
	Exit    *int   `json:"exit_code,omitempty"`
	Signal  string `json:"signal,omitempty"`

	server, sessionID, layout, tty string
	index, windowIndex             int
	auto, windowZoomed             bool
	madeBy, starter                string
}

// WindowIndex is its window's number in the tmux session.
func (p *TmuxPane) WindowIndex() int { return p.windowIndex }

// PaneLines is the most lines a read of a pane gives.
const PaneLines = 2000

const madeByMark = "@sunstack_made_by"

var tmuxPaneFormat = strings.Join([]string{"#{pid}", "#{session_id}", "#{session_name}", "#{window_id}", "#{window_index}", "#{window_name}", "#{window_layout}", "#{window_zoomed_flag}",
	"#{automatic-rename}", "#{pane_id}", "#{pane_index}", "#{pane_active}", "#{pane_width}", "#{pane_height}", "#{pane_dead}", "#{pane_dead_status}", "#{pane_dead_signal}",
	"#{pane_current_command}", "#{pane_tty}", "#{@sunstack_label}", "#{@sunstack_run}", "#{" + madeByMark + "}", "#{@sunstack_started_by}", "#{pane_current_path}"}, "\t")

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
		f := strings.SplitN(row, "\t", 24)
		if len(f) != 24 || seen[f[9]] {
			continue
		}
		seen[f[9]] = true
		n := func(i int) int { v, _ := strconv.Atoi(f[i]); return v }
		p := &TmuxPane{server: f[0], sessionID: f[1], Session: f[2], WindowI: f[3], windowIndex: n(4), Window: f[5], layout: f[6], windowZoomed: f[7] == "1", auto: f[8] == "1",
			Pane: f[9], index: n(10), Active: f[11] == "1", Width: n(12), Height: n(13), Ended: f[14] == "1", Signal: f[16], Program: f[17], tty: strings.TrimPrefix(f[18], "/dev/"),
			Name: f[19], madeBy: f[21], starter: f[22], Folder: f[23]}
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
		ps = append(ps, p)
	}
	return ps, nil
}

// PaneOps are the operations and what each does, for the log.
var PaneOps = map[string]string{
	"new-session": "layout", "new-window": "layout", "split": "layout", "resize": "layout", "zoom": "layout", "swap": "layout", "move": "layout",
	"rename-window": "layout", "rename-session": "layout", "layout": "layout", "goto": "layout",
}

func init() {
	for op, class := range PaneOps {
		OpClasses[op] = class
	}
}

// PaneCaller is who asks for an operation.
type PaneCaller struct {
	Session string // an agent's session; empty for the user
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
	c       PaneCaller
	socket  string
	panes   []*TmuxPane
	touched []*TmuxPane // the panes that change, for the rule of the agent's own ground
	folder  string      // for a new pane or tmux session
	kind    string      // the grant it needs elsewhere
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
// needs a grant for each. The answer is the reason for the log.
func (o *paneOp) allowed() (string, error) {
	if o.c.Session == "" {
		return "user", nil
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
