package hub

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// paneClient is the terminal of one pane, at the pane's own size: a client of
// tmux's control mode (core.Control). What it gives is what the pane's
// program writes. It begins with the screen as it is, and does so again when
// the pane got another size or the viewer fell behind.
type paneClient struct {
	v     *core.ViewPane
	cmd   *exec.Cmd
	in    io.WriteCloser
	from  *bufio.Reader
	gone  chan struct{}
	typed atomic.Int64
	wmu   sync.Mutex // one command line after the other
	fits  bool       // under viewers

	mu    sync.Mutex
	bell  chan struct{}
	out   []byte // for the viewer
	stale bool   // it fell behind: what follows is dropped until the next screen
	asked bool   // that screen is asked for
	size  string
	alt   bool // the program uses the other screen, which has no history
	end   *StreamEnd
	title titleCut
}

const (
	// paneBehind is what waits for a viewer at most. tmux is read all the
	// time: it would hold up the pane's program for a slow client.
	paneBehind = 256 << 10
	// paneAgain is the least time between two whole screens.
	paneAgain   = 100 * time.Millisecond
	paneHistory = 500 // lines above the screen
)

func newPaneClient(v *core.ViewPane) (*paneClient, error) {
	cmd, err := v.Control()
	return &paneClient{v: v, cmd: cmd, gone: make(chan struct{}), bell: make(chan struct{}, 1)}, err
}

func (c *paneClient) start() (err error) {
	if c.in, err = c.cmd.StdinPipe(); err != nil {
		return err
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.cmd.Start(); err != nil {
		return failErr("tmux", "tmux could not attach: %v", err)
	}
	c.from = bufio.NewReaderSize(out, 64<<10)
	c.stale, c.asked = true, true
	c.ask(true)
	go c.read()
	return nil
}

func (c *paneClient) tell(lines ...string) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, _ = io.WriteString(c.in, strings.Join(lines, "\n")+"\n") // a client that ended is noticed by its output
}

// The answer to ask begins with paneMark. It names the pane: asked for one
// that is gone, tmux tells of another.
const (
	paneMark   = "sunstack-pane "
	paneFormat = "#{pane_id} #{session_id} #{pane_width}x#{pane_height} #{cursor_x} #{cursor_y} #{alternate_on} " +
		"#{keypad_cursor_flag} #{keypad_flag} #{mouse_standard_flag} #{mouse_button_flag} #{mouse_all_flag} #{mouse_sgr_flag} #{cursor_flag} #{scroll_region_upper} #{scroll_region_lower}"
)

// ask asks how the pane is, and with whole for its screen: both at once, so
// that no output comes between them.
func (c *paneClient) ask(whole bool) {
	line := "display-message -p -t " + c.v.Pane + " '" + paneMark
	if !whole {
		c.tell(line + "only " + paneFormat + "'")
		return
	}
	c.tell(line + "screen " + paneFormat + fmt.Sprintf("' ; capture-pane -e -p -S -%d -t %s", paneHistory, c.v.Pane))
}

// ---- what tmux says ----

func (c *paneClient) read() {
	ours := []byte("%output " + c.v.Pane + " ")
	var began string // of the answer that is read
	var lines []string
	var how []string // the pane, when its screen follows
	for {
		l, err := c.from.ReadBytes('\n')
		if err != nil {
			break
		}
		l = bytes.TrimSuffix(l, []byte("\n"))
		switch {
		case began != "":
			kind, rest, _ := strings.Cut(string(l), " ")
			if rest != began || kind != "%end" && kind != "%error" {
				lines = append(lines, string(l))
				continue
			}
			hook := !strings.HasSuffix(began, " 1") // what a hook of the user's ran, not an answer
			if began = ""; hook {
				lines = nil
				continue
			}
			if how != nil && kind == "%end" {
				c.screen(how, lines)
				how = nil
			} else if how = nil; len(lines) == 1 && strings.HasPrefix(lines[0], paneMark) {
				f := strings.Fields(lines[0])
				if c.pane(f[2:]) && f[1] == "screen" {
					how = f[2:]
				}
			}
			lines = nil
		case bytes.HasPrefix(l, ours):
			c.output(l[len(ours):])
		case bytes.HasPrefix(l, []byte("%begin ")):
			began = string(l[len("%begin "):])
		case bytes.HasPrefix(l, []byte("%session-changed ")) && !bytes.HasPrefix(l, []byte("%session-changed "+c.v.Session+" ")):
			// Somebody's switch-client took this client along. It hears nothing
			// of the pane there: the viewer comes back.
			c.over(StreamEnd{"lost", "tmux took the terminal to another session"})
		case bytes.HasPrefix(l, []byte("%layout-change")), bytes.HasPrefix(l, []byte("%window-")), bytes.HasPrefix(l, []byte("%unlinked-window-")), bytes.HasPrefix(l, []byte("%session")):
			c.ask(false)
		}
	}
	_ = c.cmd.Wait()
	close(c.gone)
	e := StreamEnd{Reason: "detached"}
	if _, err := core.FindView(nil, c.v.Pane); err != nil {
		e = StreamEnd{"no_pane", "the pane was closed"}
	}
	c.over(e)
}

// pane takes in how the pane is, and says whether it is there.
func (c *paneClient) pane(f []string) bool {
	if len(f) < 3 || f[0] != c.v.Pane {
		c.over(StreamEnd{"no_pane", "the pane was closed"})
		return false
	}
	if f[1] != c.v.Session {
		c.over(StreamEnd{"lost", "the pane is in another tmux session now"}) // the viewer comes back, to that one
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if f[2] != c.size && !c.stale {
		c.out, c.stale = nil, true
		c.ring()
	}
	return true
}

// screen is the pane from here on: its size, its history and screen, and the
// modes of a terminal that its program has set.
func (c *paneClient) screen(f, lines []string) {
	n := func(i int) int {
		if i >= len(f) {
			return 0
		}
		v, _ := strconv.Atoi(f[i])
		return v
	}
	cols, rows, _ := strings.Cut(f[2], "x")
	height, _ := strconv.Atoi(rows)
	var b strings.Builder
	fmt.Fprintf(&b, "\x1bc\x1b]%s;%s;%s\x07", sizeSaid, cols, rows)
	if n(5) == 1 {
		b.WriteString("\x1b[?1049h")
		lines = lines[max(0, len(lines)-height):]
	}
	b.WriteString(strings.Join(lines, "\r\n") + "\x1b[0m")
	if low := n(14); low > 0 && (n(13) > 0 || low < height-1) {
		fmt.Fprintf(&b, "\x1b[%d;%dr", n(13)+1, low+1)
	}
	for i, mode := range []string{6: "?1", 8: "?1000", 9: "?1002", 10: "?1003", 11: "?1006"} {
		if mode != "" && n(i) == 1 {
			b.WriteString("\x1b[" + mode + "h")
		}
	}
	if n(7) == 1 {
		b.WriteString("\x1b=")
	}
	if n(12) == 0 {
		b.WriteString("\x1b[?25l")
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", n(4)+1, n(3)+1)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stale && !c.asked {
		return // it changed since: another one is asked for
	}
	c.out, c.stale, c.asked, c.size, c.alt, c.title = []byte(b.String()), false, false, f[2], n(5) == 1, titleCut{}
	c.ring()
}

// sizeSaid is the number of the control sequence that tells the page the
// pane's columns and rows. It stands where they changed.
const sizeSaid = "7718"

func (c *paneClient) output(p []byte) {
	p = c.title.cut(unescaped(p))
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.stale:
		return
	case len(c.out)+len(p) > paneBehind, c.alt && (bytes.Contains(p, []byte("\x1b[?1049l")) || bytes.Contains(p, []byte("\x1b[?47l"))):
		c.out, c.stale = nil, true // the screen below the other one is not known here
	default:
		c.out = append(c.out, p...)
	}
	c.ring()
}

func (c *paneClient) over(e StreamEnd) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.end == nil {
		c.end = &e
	}
	c.ring()
}

func (c *paneClient) ring() {
	select {
	case c.bell <- struct{}{}:
	default:
	}
}

// unescaped is a piece of output as control mode writes it: \ooo for a
// control character and for \.
func unescaped(p []byte) []byte {
	out := make([]byte, 0, len(p))
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+3 < len(p) {
			out = append(out, (p[i+1]-'0')<<6|(p[i+2]-'0')<<3|(p[i+3]-'0'))
			i += 3
		} else {
			out = append(out, p[i])
		}
	}
	return out
}

// titleCut takes out the way of screen and tmux to name a window (ESC k name
// ESC \), which another terminal would write on the screen.
type titleCut struct{ in, esc bool }

func (t *titleCut) cut(p []byte) []byte {
	if !t.in && !t.esc && !bytes.Contains(p, []byte("\x1bk")) && !bytes.HasSuffix(p, []byte("\x1b")) {
		return p
	}
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		was := t.esc
		t.esc = b == 0x1b
		switch {
		case t.in:
			if was && b == '\\' || b == 0x07 {
				t.in, t.esc = false, false
			}
		case was && b == 'k':
			t.in = true
		case was:
			out = append(out, 0x1b)
			if !t.esc {
				out = append(out, b)
			}
		case !t.esc:
			out = append(out, b)
		}
	}
	return out
}

// ---- the viewer ----

// copy hands the output to show until the pane or the client ends, or show
// fails.
func (c *paneClient) copy(show func(p []byte) error) StreamEnd {
	last := time.Now()
	for {
		c.mu.Lock()
		p, end, again := c.out, c.end, c.stale && !c.asked
		c.out = nil
		c.mu.Unlock()
		if len(p) > 0 && show(p) != nil {
			return StreamEnd{Reason: "lost"}
		}
		if end != nil {
			return *end
		}
		if again {
			time.Sleep(paneAgain - time.Since(last))
			last = time.Now()
			c.mu.Lock()
			c.asked = true
			c.mu.Unlock()
			c.ask(true)
		}
		if len(p) == 0 {
			<-c.bell
		}
	}
}

func (c *paneClient) write(p []byte) {
	c.typed.Add(int64(len(p)))
	for ; len(p) > 0; p = p[min(len(p), 400):] {
		c.tell(c.v.KeysLine(p[:min(len(p), 400)]))
	}
}

func (c *paneClient) paste(p []byte) {
	c.typed.Add(int64(len(p)))
	if len(p) > 0 {
		c.tell(c.v.PasteLines(p)...)
	}
}

func (c *paneClient) sent() int64 { return c.typed.Load() }

// resize gives the pane's window the viewer's size, and 0 its own again.
func (c *paneClient) resize(cols, rows int) {
	if cols < 0 || rows < 0 || cols > 2000 || rows > 2000 {
		return
	}
	viewers.Lock()
	defer viewers.Unlock()
	key := c.v.Server + c.v.Session
	switch fit := cols > 0 && rows > 0; {
	case fit && !c.fits:
		if c.v.HoldSizes() != nil {
			return
		}
		c.fits = true
		viewers.n[key]++
		fallthrough
	case fit:
		_ = c.v.Fit(cols, rows, true)
	case c.fits:
		c.fits = false
		if viewers.n[key]--; viewers.n[key] <= 0 {
			delete(viewers.n, key)
			c.v.ReleaseSizes()
		}
	}
}

// close ends the client on every way out. It ends when its input does.
func (c *paneClient) close() {
	if c.from != nil {
		c.in.Close()
		select {
		case <-c.gone:
		case <-time.After(2 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.gone
		}
	}
	c.resize(0, 0)
}
