package core

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a terminal or a live view for another host needs from tmux here. It
// works on any pane: nothing asks which program runs in it.

// ViewPane is a pane to look at or to go to.
type ViewPane struct {
	Socket  string `json:"-"`
	Pane    string `json:"pane"`
	Session string `json:"session"` // tmux session ID ($1)
	Server  string `json:"server"`  // the tmux server's process ID: pane IDs start again after a restart
	Where   string `json:"where"`
}

var paneIDRe = regexp.MustCompile(`^%[0-9]+$`)

// FindView resolves a tmux pane (%12), a session's ID or name, or
// <team>/<agent>[_task] to its pane on this host.
func FindView(p *Project, addr string) (*ViewPane, error) {
	v := &ViewPane{Pane: addr}
	if paneIDRe.MatchString(addr) {
		v.Socket, _ = DefaultSocket()
	} else {
		if team, agent, ok := strings.Cut(addr, "/"); ok {
			var err error
			if p, err = ResolveTeam(team); err != nil {
				return nil, err
			}
			addr = agent
		}
		at, err := FindAttach(p, addr)
		if err != nil {
			return nil, err
		}
		v.Socket, v.Pane = at.Socket, at.Pane
	}
	out, err := v.tmux("display-message", "-p", "-t", v.Pane, "#{pane_id}\t#{session_id}\t#{pid}\t#{session_name}:#{window_index}.#{pane_index}")
	f := strings.Split(strings.TrimSpace(string(out)), "\t")
	if err != nil || len(f) != 4 || f[0] != v.Pane {
		return nil, fail(ExitFail, "no_pane", "no tmux pane %s on this host", v.Pane)
	}
	v.Session, v.Server, v.Where = f[1], f[2], f[3]
	return v, nil
}

// tmux runs one command on the pane's server, never on the one this process
// may itself run in.
func (v *ViewPane) tmux(args ...string) ([]byte, error) {
	cmd, done := quick("tmux", TmuxArgs(v.Socket, args...)...)
	defer done()
	cmd.Env = withoutTMUX(os.Environ())
	return cmd.Output()
}

// Attach is the tmux client for a terminal on the pane. The pane is brought
// to the front, unless the viewer comes back after a lost connection. The
// client never changes a size someone else uses (ignore-size).
func (v *ViewPane) Attach(term string, back bool) (*exec.Cmd, error) {
	if err := RequireTmux("a terminal for another host"); err != nil {
		return nil, err
	}
	if !back {
		_, _ = v.tmux("select-window", "-t", v.Pane)
		_, _ = v.tmux("select-pane", "-t", v.Pane)
	}
	cmd := exec.Command("tmux", TmuxArgs(v.Socket, "attach-session", "-f", "ignore-size", "-t", v.Session)...)
	for _, e := range withoutTMUX(os.Environ()) {
		if !strings.HasPrefix(e, "TERM=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "TERM="+KnownTerm(term))
	return cmd, nil
}

var termRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// KnownTerm is the viewer's terminal type when this host knows it, else one
// that every host does.
func KnownTerm(term string) string {
	if termRe.MatchString(term) {
		cmd, done := quick("infocmp", term)
		defer done()
		if cmd.Run() == nil {
			return term
		}
	}
	return "xterm-256color"
}

// Screen is what the pane shows, with its colors. Every other control
// sequence is taken out, so the text cannot drive the terminal it is shown in.
func (v *ViewPane) Screen() ([]byte, error) {
	out, err := v.tmux("capture-pane", "-e", "-p", "-t", v.Pane)
	if err != nil {
		return nil, fail(ExitFail, "no_pane", "pane %s is gone", v.Pane)
	}
	return OnlyColors(out), nil
}

var colorRe = regexp.MustCompile("^\x1b\\[[0-9;:]*m")

// A hyperlink or another OSC sequence goes with its text.
var oscRe = regexp.MustCompile("^\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)?")

// lineDrawing is the part of the DEC set that tmux writes between SO and SI.
var lineDrawing = map[byte]string{'j': "┘", 'k': "┐", 'l': "┌", 'm': "└", 'n': "┼", 'q': "─", 't': "├", 'u': "┤", 'v': "┴", 'w': "┬", 'x': "│", 'a': "▒", '`': "◆", '~': "·"}

// OnlyColors keeps text, line ends and color sequences.
func OnlyColors(b []byte) []byte {
	out := make([]byte, 0, len(b))
	drawing := false
	for len(b) > 0 {
		c := b[0]
		if c == 0x1b {
			if m := colorRe.Find(b); m != nil {
				out, b = append(out, m...), b[len(m):]
				continue
			}
			if m := oscRe.Find(b); m != nil {
				b = b[len(m):]
				continue
			}
		}
		if c == 0x0e || c == 0x0f {
			drawing = c == 0x0e
		}
		if u := lineDrawing[c]; drawing && u != "" {
			out, b = append(out, u...), b[1:]
			continue
		}
		// C1 controls in UTF-8 (U+0080 to U+009F) are controls too.
		if c == 0xc2 && len(b) > 1 && b[1] >= 0x80 && b[1] < 0xa0 {
			b = b[2:]
			continue
		}
		if c >= ' ' && c != 0x7f || c == '\n' || c == '\t' {
			out = append(out, c)
		}
		b = b[1:]
	}
	return out
}

// VisibleScreen is a screen another host sent, through the same filter here:
// this host does not rely on that one having used it.
func VisibleScreen(b []byte) string { return string(OnlyColors(b)) }

// Follow calls show with the pane's screen each time it changed, until stop
// closes, show fails or the pane is gone. It looks five times a second, and once a second when
// nothing has changed for a while.
func (v *ViewPane) Follow(stop <-chan struct{}, show func([]byte) error) error {
	var last []byte
	changed := time.Now()
	for {
		s, err := v.Screen()
		if err != nil {
			return err
		}
		if last == nil || !bytes.Equal(s, last) {
			if err := show(s); err != nil {
				return err
			}
			last, changed = s, time.Now()
		}
		every := 200 * time.Millisecond
		if time.Since(changed) > 10*time.Second {
			every = time.Second
		}
		select {
		case <-stop:
			return nil
		case <-time.After(every):
		}
	}
}

// ---- window sizes ----

// A viewer with a small terminal shrinks the windows of a session nobody
// else is attached to, and they stay small. So their sizes and layouts are
// written down before the first viewer comes, and put back when the last has
// left. The file outlives a crash: the connector looks for it when it starts.

type heldWindow struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Layout string `json:"layout"`
	Option string `json:"option,omitempty"` // the window's own window-size, when it had one
	// Fitted: a viewer gave it its own size, also for others who look at it.
	// Zoomed is the pane that it filled the window with.
	Fitted bool   `json:"fitted,omitempty"`
	Zoomed string `json:"zoomed,omitempty"`
	Active string `json:"active,omitempty"` // the active pane: a zoom takes that place
}

type heldSizes struct {
	Socket  string       `json:"socket"`
	Server  string       `json:"server"`
	Session string       `json:"session"`
	Windows []heldWindow `json:"windows"`
}

func sizesDir() string { return filepath.Join(Home(), "viewers") }

func (v *ViewPane) sizesPath() string {
	return filepath.Join(sizesDir(), v.Server+"-"+strings.TrimPrefix(v.Session, "$")+".json")
}

// HoldSizes writes the sizes of the session's windows down, unless they are.
func (v *ViewPane) HoldSizes() error {
	if _, err := os.Stat(v.sizesPath()); err == nil {
		return nil
	}
	out, err := v.tmux("list-windows", "-t", v.Session, "-F", "#{window_id}\t#{window_width}\t#{window_height}\t#{pane_id}\t#{window_layout}")
	if err != nil {
		return fail(ExitFail, "tmux", "could not read the windows of %s", v.Where)
	}
	h := heldSizes{Socket: v.Socket, Server: v.Server, Session: v.Session}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(l, "\t", 5)
		if len(f) != 5 {
			continue
		}
		w := heldWindow{ID: f[0], Active: f[3], Layout: f[4]}
		w.Width, _ = strconv.Atoi(f[1])
		w.Height, _ = strconv.Atoi(f[2])
		opt, _ := v.tmux("show-options", "-wqv", "-t", w.ID, "window-size")
		w.Option = strings.TrimSpace(string(opt))
		h.Windows = append(h.Windows, w)
	}
	b, _ := json.Marshal(h)
	if err := os.MkdirAll(sizesDir(), 0o700); err != nil {
		return err
	}
	return writeAtomic(v.sizesPath(), b)
}

// Fit gives the pane's window the size of the viewer's terminal and fills it
// with the pane. It is for a small screen, where panes side by side cannot be
// read. HoldSizes has to come before it, and ReleaseSizes takes it back. With
// bare the viewer shows no status line, so the window gets all its rows.
func (v *ViewPane) Fit(cols, rows int, bare bool) error {
	out, err := v.tmux("display-message", "-p", "-t", v.Pane, "#{window_id}\t#{window_panes}\t#{window_zoomed_flag}\t#{status}")
	f := strings.Split(strings.TrimSpace(string(out)), "\t")
	if err != nil || len(f) != 4 {
		return fail(ExitFail, "no_pane", "pane %s is gone", v.Pane)
	}
	var h heldSizes
	b, err := os.ReadFile(v.sizesPath())
	if err == nil {
		err = json.Unmarshal(b, &h)
	}
	i := slices.IndexFunc(h.Windows, func(w heldWindow) bool { return w.ID == f[0] })
	if err != nil || i < 0 {
		return fail(ExitFail, "tmux", "the size of window %s is not written down", f[0])
	}
	w := &h.Windows[i]
	zoom := f[1] != "1" && f[2] == "0"
	if !w.Fitted || zoom {
		if w.Fitted = true; zoom {
			w.Zoomed = v.Pane
		}
		if b, err = json.Marshal(h); err == nil {
			err = writeAtomic(v.sizesPath(), b)
		}
		if err != nil {
			return err
		}
	}
	if zoom {
		_, _ = v.tmux("resize-pane", "-Z", "-t", v.Pane)
	}
	status := map[string]int{"off": 0, "2": 2, "3": 3, "4": 4, "5": 5}
	lines, known := status[f[3]]
	if !known {
		lines = 1
	}
	if bare {
		lines = 0
	}
	_, err = v.tmux("resize-window", "-t", w.ID, "-x", strconv.Itoa(max(cols, 1)), "-y", strconv.Itoa(max(rows-lines, 1)))
	return err
}

// ReleaseSizes puts the sizes back. Call it when no viewer of the session is
// left. A window someone is attached to keeps the size it has.
func (v *ViewPane) ReleaseSizes() { releaseSizes(v.sizesPath()) }

// ReleaseAllSizes puts back what a connector that ended without a word left.
// Its viewers' tmux clients end with it, a moment later.
func ReleaseAllSizes() {
	files, _ := filepath.Glob(filepath.Join(sizesDir(), "*.json"))
	if len(files) > 0 {
		time.Sleep(500 * time.Millisecond)
	}
	for _, f := range files {
		releaseSizes(f)
	}
}

func releaseSizes(path string) {
	var h heldSizes
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &h) != nil {
		return
	}
	defer os.Remove(path)
	v := &ViewPane{Socket: h.Socket}
	// Who looks at them. A client of control mode has no size to give.
	looking, _ := v.tmux("list-clients", "-F", "#{client_control_mode} #{session_id} #{window_id}")
	looks := func(w heldWindow) bool {
		return slices.ContainsFunc(strings.Split(string(looking), "\n"), func(l string) bool {
			f := strings.Fields(l)
			return len(f) == 3 && f[0] != "1" && (f[1] == h.Session || f[2] == w.ID)
		})
	}
	for _, w := range h.Windows {
		out, err := v.tmux("display-message", "-p", "-t", w.ID, "#{pid}\t#{window_width}\t#{window_height}")
		f := strings.Split(strings.TrimSpace(string(out)), "\t")
		if err != nil || len(f) != 3 || f[0] != h.Server {
			continue
		}
		if w.Zoomed != "" {
			if z, err := v.tmux("display-message", "-p", "-t", w.Zoomed, "#{window_id} #{window_zoomed_flag}"); err == nil && strings.TrimSpace(string(z)) == w.ID+" 1" {
				_, _ = v.tmux("resize-pane", "-Z", "-t", w.Zoomed)
			}
		}
		active := func() { // after the layout, and only when the user chose no other since
			if now, err := v.tmux("display-message", "-p", "-t", w.ID, "#{pane_id}"); err == nil && w.Active != "" && w.Zoomed != "" && strings.TrimSpace(string(now)) == w.Zoomed {
				_, _ = v.tmux("select-pane", "-t", w.Active)
			}
		}
		if looks(w) {
			if w.Fitted { // it takes the size of who looks at it again
				v.windowSize(w)
				_, _ = v.tmux("select-layout", "-t", w.ID, w.Layout)
				active()
			}
			continue
		}
		if !w.Fitted && f[1] == strconv.Itoa(w.Width) && f[2] == strconv.Itoa(w.Height) {
			continue
		}
		_, _ = v.tmux("resize-window", "-t", w.ID, "-x", strconv.Itoa(w.Width), "-y", strconv.Itoa(w.Height))
		// The panes' own shares, when they are the same panes.
		_, _ = v.tmux("select-layout", "-t", w.ID, w.Layout)
		active()
		// resize-window fixes the size for good: the next real client must
		// be able to change it again.
		v.windowSize(w)
	}
}

// windowSize gives a window its own window-size option again.
func (v *ViewPane) windowSize(w heldWindow) {
	if w.Option == "" {
		_, _ = v.tmux("set-option", "-wu", "-t", w.ID, "window-size")
	} else {
		_, _ = v.tmux("set-option", "-w", "-t", w.ID, "window-size", w.Option)
	}
}
