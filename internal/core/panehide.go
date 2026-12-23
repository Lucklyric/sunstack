package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Closing with undo, and hiding. The pane moves to a tmux session of
// Sunstack's own and its program goes on. All that is known of it is on the
// pane itself, and the time limit of a closed one is a timer in tmux. So a
// restart of Sunstack loses nothing and ends nothing early, and a pane that
// was taken out with tmux itself is left alone.

// HiddenSession is the tmux session that hidden panes are in.
const HiddenSession = "_sunstack_hidden"

const (
	hiddenMark = "@sunstack_hidden"
	undoMark   = "@sunstack_undo" // the token that the timer asks for
	// UndoFor is how long a closed pane can be brought back.
	UndoFor = 10 * time.Minute
	undoMax = 24 * time.Hour
)

// HiddenPane says why a pane is hidden, and until when.
type HiddenPane struct {
	Kind     string `json:"kind"` // closed or hidden
	By       string `json:"by"`   // user, or the agent's session
	FromHost string `json:"from_host,omitempty"`
	At       string `json:"at"`
	Until    string `json:"until,omitempty"` // of a closed one: then it ends
	From     string `json:"from"`            // where it was

	Back *hiddenBack `json:"back,omitempty"`
}

// Place says it for the user.
func (h *HiddenPane) Place() string {
	if h.Until == "" {
		return "hidden, was " + h.From
	}
	return "closed, hidden until " + clock(h.Until) + ", was " + h.From
}

func clock(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return t.Local().Format("15:04")
}

// hiddenBack is the way back.
type hiddenBack struct {
	SessionID string   `json:"session_id"`
	Session   string   `json:"session"`
	WindowID  string   `json:"window_id"`
	Window    string   `json:"window"`
	Index     int      `json:"index"`
	Auto      bool     `json:"auto,omitempty"` // tmux names the window
	Whole     bool     `json:"whole,omitempty"`
	Panes     []string `json:"panes"`
	Layout    string   `json:"layout"`
	Active    bool     `json:"active,omitempty"`
	Zoomed    bool     `json:"zoomed,omitempty"`
	WindowOpt string   `json:"window_size,omitempty"` // the window's own window-size option
}

func paneIDs(ps []*TmuxPane) (ids []string) {
	for _, p := range ps {
		ids = append(ids, p.Pane)
	}
	return ids
}

// planHide is close and hide, of a pane or, named by its place or @ID, of a
// whole window.
func (o *paneOp) planHide() error {
	r := o.r
	var ps []*TmuxPane
	if strings.ContainsAny(r.Target, "@:") {
		win, err := o.window(r.Target)
		if err != nil {
			return err
		}
		ps = win
		o.target = win[0].WindowI
	} else {
		p, err := o.pane(r.Target)
		if err != nil {
			return err
		}
		if p.Hidden != nil && !(r.Op == "close" && r.Now) {
			return fail(ExitFail, "hidden", "pane %s is hidden already (%s)", p.Pane, p.Hidden.Place())
		}
		ps, o.target = []*TmuxPane{p}, p.Pane
	}
	window := o.inWindow(ps[0].WindowI)
	whole := len(ps) == len(window)
	o.res.Pane, o.touched = ps[0].Pane, window
	if r.Op == "close" {
		o.touched = ps
	}
	for _, p := range ps {
		if o.c.Session != "" && o.c.From == "" && p.Pane == o.c.Pane {
			return fail(ExitUsage, "self", "pane %s runs the session that asks; nothing was closed or hidden", p.Pane)
		}
	}
	if r.Op == "close" && r.Now {
		o.do = func() error {
			for _, p := range ps {
				if _, err := o.tmux("kill-pane", "-t", p.Pane); err != nil {
					return err
				}
			}
			return nil
		}
		return nil
	}
	limit := time.Duration(0)
	if r.Op == "close" {
		if limit = UndoFor; r.For != 0 {
			limit = time.Duration(r.For) * time.Second
		}
		if limit < time.Second || limit > undoMax {
			return fail(ExitUsage, "usage", "an undo is possible for 1 second to 24 hours")
		}
		for _, p := range ps {
			for _, name := range readCLIs() {
				if !p.Ended && paneRunsTool(o.socket, p.Pane, name) {
					o.res.Message = "the " + cliOf(name).label + " session in pane " + p.Pane + " goes on working there, unseen, and may cost money until then"
				}
			}
		}
	}
	h := HiddenPane{Kind: "hidden", By: orElse(o.c.Session, "user"), FromHost: o.c.From, At: time.Now().UTC().Format(time.RFC3339Nano)}
	if limit > 0 {
		h.Kind, h.Until = "closed", time.Now().UTC().Add(limit).Format(time.RFC3339)
	}
	o.res.HiddenUntil, o.res.Undo = h.Until, "sunstack tmux undo "+ps[0].Pane
	o.do = func() error { return o.hide(ps, window, whole, h, limit) }
	return nil
}

func (o *paneOp) hide(ps, window []*TmuxPane, whole bool, h HiddenPane, limit time.Duration) error {
	first, token := ps[0], NewToken()
	width, height := first.Width, first.Height
	size, _ := o.tmux("show-options", "-wqv", "-t", first.WindowI, "window-size")
	if whole {
		// The window goes with its panes, and keeps its own size.
		if s, err := o.tmux("display-message", "-p", "-t", first.WindowI, "#{window_width} #{window_height}"); err == nil {
			_, _ = fmt.Sscan(s, &width, &height)
		}
	}
	// The marks come before the move and all is one command: a look at the
	// panes never finds one missing, or in the hidden session with no mark.
	var args []string
	then := func(a ...string) {
		if len(args) > 0 {
			args = append(args, ";")
		}
		args = append(args, a...)
	}
	for _, p := range ps {
		h.From = p.Where
		h.Back = &hiddenBack{SessionID: p.sessionID, Session: p.Session, WindowID: p.WindowI, Window: p.Window, Index: p.windowIndex, Auto: p.auto, Whole: whole,
			Panes: paneIDs(window), Layout: p.layout, Active: p.Active, Zoomed: p.Zoomed, WindowOpt: size}
		b, err := json.Marshal(h)
		if err != nil {
			return err
		}
		then("set-option", "-p", "-t", p.Pane, hiddenMark, string(b))
		then("set-option", "-p", "-t", p.Pane, undoMark, token)
	}
	holder, err := o.holder(width, height)
	if err != nil {
		return err
	}
	if holder != "" {
		defer func() { _, _ = o.tmux("kill-pane", "-t", holder) }()
	}
	if whole {
		then("move-window", "-d", "-s", first.WindowI, "-t", "="+HiddenSession+":")
	} else {
		then("break-pane", "-d", "-s", first.Pane, "-t", "="+HiddenSession+":")
	}
	// The size of what it shows stays: its program is not made to draw anew.
	then("resize-window", "-t", first.Pane, "-x", strconv.Itoa(width), "-y", strconv.Itoa(height))
	if limit > 0 {
		for _, p := range ps {
			then("run-shell", "-b", "-d", strconv.Itoa(int(limit.Round(time.Second)/time.Second)), "-t", p.Pane, "-C", undoTimer(p.Pane, token))
		}
	}
	_, err = o.tmux(args...)
	return err
}

// undoTimer ends a closed pane when its time is over: only when it is still
// hidden, and under the same close. run-shell expands its text once, so what
// is asked later is written with ##.
func undoTimer(pane, token string) string {
	still := "##{&&:##{==:##{session_name}," + HiddenSession + "},##{==:##{" + undoMark + "}," + token + "}}"
	own := "set-option -gF @sunstack_ended \"" + strings.ReplaceAll(endedKept, "#", "##") + " own:" + pane + "\""
	return "if-shell -F -t " + pane + " '" + still + "' { kill-pane -t " + pane + " ; " + own + " }"
}

// holder makes the hidden session when it is not there, with a pane that
// keeps it until the first one is in it.
func (o *paneOp) holder(width, height int) (string, error) {
	for _, p := range o.panes {
		if p.Session == HiddenSession {
			return "", nil
		}
	}
	// A server can be set to end every session that nobody is attached to.
	return o.tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", HiddenSession, "-x", strconv.Itoa(width), "-y", strconv.Itoa(height), "sleep 60", ";",
		"set-option", "-t", "="+HiddenSession+":", "destroy-unattached", "off")
}

// planUndo brings back a hidden pane, or with no target the last one closed.
func (o *paneOp) planUndo() error {
	var p *TmuxPane
	if o.r.Target == "" {
		for _, x := range o.panes {
			if x.Hidden != nil && x.Hidden.Kind == "closed" && (o.c.Session == "" || x.Hidden.By == o.c.Session) && (p == nil || x.Hidden.At > p.Hidden.At) {
				p = x
			}
		}
		if p == nil {
			return fail(ExitFail, "nothing_closed", "no closed pane is waiting for an undo (sunstack tmux hidden lists the hidden ones)")
		}
	} else {
		x, err := o.pane(o.r.Target)
		if e, ok := err.(*Error); ok && e.Reason == "no_pane" {
			return fail(ExitFail, "no_pane", "no pane %s: it was never here, or its time for an undo is over", o.r.Target)
		}
		if err != nil {
			return err
		}
		if x.Hidden == nil {
			return fail(ExitFail, "not_hidden", "pane %s is not hidden", x.Pane)
		}
		p = x
	}
	if p.back == nil {
		return fail(ExitFail, "not_hidden", "what is known of pane %s does not say where it was", p.Pane)
	}
	o.res.Pane, o.target = p.Pane, p.Pane
	group := []*TmuxPane{p}
	if p.back.Whole {
		group = nil
		for _, x := range o.panes {
			if x.Hidden != nil && x.undo == p.undo {
				group = append(group, x)
			}
		}
	}
	var there []*TmuxPane
	for _, x := range o.panes {
		if x.WindowI == p.back.WindowID && x.Session != HiddenSession {
			there = append(there, x)
		}
	}
	if p.Hidden.By != o.c.Session || o.c.Session == "" {
		o.touched = append(slices.Clone(group), there...)
	}
	o.do = func() error {
		if err := o.bring(p, group, there); err != nil {
			return err
		}
		for _, x := range group {
			_, _ = o.tmux("set-option", "-pu", "-t", x.Pane, undoMark, ";", "set-option", "-pu", "-t", x.Pane, hiddenMark)
		}
		return nil
	}
	return nil
}

func (o *paneOp) bring(p *TmuxPane, group, there []*TmuxPane) error {
	b := p.back
	if !b.Whole && len(there) > 0 {
		if err := o.rejoin(p, there); err == nil {
			return nil
		}
		o.res.Message = "its old window has no room for it, so it has one of its own"
	} else if !b.Whole {
		o.res.Message = "its old window has ended, so it has one of its own"
	}
	// Its window comes along. Only when someone split the hidden window does
	// the pane leave it alone.
	alone := len(o.inWindow(p.WindowI)) == len(group)
	session, taken := "", false
	for _, byID := range []bool{true, false} {
		for _, x := range o.panes {
			if session == "" && x.Session != HiddenSession && (byID && x.sessionID == b.SessionID || !byID && x.Session == b.Session) {
				session = x.sessionID
			}
		}
	}
	for _, x := range o.panes {
		taken = taken || x.sessionID == session && x.windowIndex == b.Index
	}
	holder := ""
	if session == "" {
		out, err := o.tmux("new-session", "-d", "-P", "-F", "#{session_id} #{pane_id} #{window_index}", "-s", b.Session, "-x", strconv.Itoa(p.Width), "-y", strconv.Itoa(p.Height), "sleep 60", ";",
			"set-option", "-t", "="+b.Session+":", "destroy-unattached", "off")
		f := strings.Fields(out)
		if err != nil || len(f) != 3 {
			return fail(ExitFail, "tmux", "could not make the tmux session %s again: %v", b.Session, err)
		}
		session, holder, taken = f[0], f[1], f[2] == strconv.Itoa(b.Index)
		if taken { // out of the way
			if _, err := o.tmux("move-window", "-d", "-s", holder, "-t", session+":"+strconv.Itoa(b.Index+1)); err != nil {
				return err
			}
			taken = false
		}
		o.res.Message = strings.TrimPrefix(o.res.Message+". Its tmux session had ended and was made again", ". ")
	}
	to := session + ":"
	if !taken {
		to += strconv.Itoa(b.Index)
	}
	var err error
	if alone {
		_, err = o.tmux("move-window", "-d", "-s", p.WindowI, "-t", to)
	} else {
		_, err = o.tmux("break-pane", "-d", "-s", p.Pane, "-t", to)
	}
	if holder != "" {
		_, _ = o.tmux("kill-pane", "-t", holder)
	}
	if err != nil {
		return err
	}
	if b.WindowOpt != "" {
		_, _ = o.tmux("set-option", "-w", "-t", p.Pane, "window-size", b.WindowOpt)
	} else {
		_, _ = o.tmux("set-option", "-wu", "-t", p.Pane, "window-size")
	}
	if !b.Whole && !b.Auto {
		_, _ = o.tmux("rename-window", "-t", p.Pane, b.Window)
	}
	return nil
}

// rejoin puts a pane back into its window, in its old place when the window
// has the same panes as then, else beside its old neighbor.
func (o *paneOp) rejoin(p *TmuxPane, there []*TmuxPane) error {
	b, ids := p.back, paneIDs(there)
	at := slices.Index(b.Panes, p.Pane)
	near, before := ids[0], false
	for i := range b.Panes {
		if j := at - 1 - i; j >= 0 && slices.Contains(ids, b.Panes[j]) {
			near, before = b.Panes[j], false
			break
		}
		if j := at + 1 + i; j < len(b.Panes) && slices.Contains(ids, b.Panes[j]) {
			near, before = b.Panes[j], true
			break
		}
	}
	args := []string{"join-pane", "-d", "-s", p.Pane, "-t", near}
	if before {
		args = append(args, "-b")
	}
	if _, err := o.tmux(args...); err != nil {
		// A small pane cannot give half of itself: make room in the window.
		if _, err := o.tmux("select-layout", "-t", near, "tiled"); err != nil {
			return err
		}
		if _, err := o.tmux(args...); err != nil {
			return err
		}
	}
	want := slices.Clone(b.Panes)
	now := append(slices.Clone(ids), p.Pane)
	slices.Sort(want)
	slices.Sort(now)
	if !slices.Equal(want, now) {
		o.res.Message = "the window has changed since: it is beside pane " + near + ", and the layout is not the old one"
	} else {
		for i, id := range b.Panes {
			out, err := o.tmux("list-panes", "-t", b.WindowID, "-F", "#{pane_id}")
			if have := strings.Fields(out); err == nil && i < len(have) && have[i] != id {
				_, _ = o.tmux("swap-pane", "-d", "-s", id, "-t", have[i])
			}
		}
		if _, err := o.tmux("select-layout", "-t", b.WindowID, b.Layout); err != nil {
			o.res.Message = "it is back in its window, and the old layout could not be set"
		}
	}
	if b.Active {
		_, _ = o.tmux("select-pane", "-t", p.Pane)
	}
	if b.Zoomed {
		_, _ = o.tmux("resize-pane", "-Z", "-t", p.Pane)
	}
	return nil
}

// HiddenPanes lists the hidden panes of a server, the last one first.
func HiddenPanes(socket string) ([]*TmuxPane, error) {
	if socket == "" {
		socket, _ = DefaultSocket()
	}
	ps, err := tmuxPaneList(socket)
	if err != nil {
		return nil, err
	}
	out := []*TmuxPane{}
	for _, p := range ps {
		if p.Hidden != nil {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b *TmuxPane) int { return strings.Compare(b.Hidden.At, a.Hidden.At) })
	return out, nil
}

// hiddenPane reads the mark of a pane, from the same look as its place: a
// pane that comes back between two looks would seem to be gone.
func hiddenPane(where, mark string) *HiddenPane {
	var h HiddenPane
	if !inHidden(where) || mark == "" || json.Unmarshal([]byte(mark), &h) != nil {
		return nil
	}
	h.Back = nil
	return &h
}

func inHidden(where string) bool { return strings.HasPrefix(where, HiddenSession+":") }

// outOfHiding is where something new opens for a caller whose own pane is
// hidden: the current pane of the tmux session it came from.
func outOfHiding(socket, pane string) (string, error) {
	ps, err := tmuxPaneList(socket)
	if err != nil {
		return pane, nil
	}
	o := &paneOp{panes: ps}
	p := o.byID(pane)
	if p == nil || p.Session != HiddenSession {
		return pane, nil
	}
	for _, x := range ps {
		if p.back != nil && x.sessionID == p.back.SessionID && x.Active {
			return x.Pane, nil
		}
	}
	return "", fail(ExitFail, "hidden", "pane %s is hidden, and its tmux session has ended: sunstack tmux undo %s brings it back", pane, pane)
}
