package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/web"
)

// What runs in the tmux popup: the dashboard, and in its place the pane that
// the user opens there. Nothing opens or moves in the user's own tmux.

// popupPick is the pane that the user chose in the dashboard, which ends with
// it: the file is named by SUNSTACK_POPUP_OPEN.
type popupPick struct {
	Host string `json:"host"`
	Pane string `json:"pane"`
	Row  string `json:"row"` // to select it again
}

// leftPopup is how popupPane says that the popup is to close too.
const leftPopup = 9

// popupLoop runs the dashboard, given with its arguments, and the panes that
// are opened from it, until the user closes the popup.
func popupLoop(dash []string, stderr io.Writer) error {
	if len(dash) == 0 {
		return missing("the dashboard")
	}
	dir, err := os.MkdirTemp("", "sunstack-popup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "open.json")
	var more []string
	for {
		_ = os.Remove(file)
		cmd := exec.Command(dash[0], append(dash[1:len(dash):len(dash)], more...)...)
		cmd.Env = append(os.Environ(), "SUNSTACK_POPUP_OPEN="+file)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
		if err := cmd.Run(); err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "dashboard", Msg: "the dashboard ended: " + err.Error()}
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return nil // it was closed
		}
		var p popupPick
		if err := json.Unmarshal(b, &p); err != nil {
			return err
		}
		more = []string{"--row", p.Row}
		// A process of its own: what reads the keys ends with it, and takes
		// none that are for the dashboard.
		var why bytes.Buffer
		cmd = exec.Command(selfPath(), "tmux", "popup-pane", p.Pane, "--host", p.Host)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, &why
		err = cmd.Run()
		var x *exec.ExitError
		if errors.As(err, &x) && x.ExitCode() == leftPopup {
			return nil
		}
		if err != nil {
			more = append(more, "--say", errorLine(why.String(), err))
		}
	}
}

// errorLine is what a command said when it failed, without the prefix that
// is for a shell.
func errorLine(said string, err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(said), "\n")
	if line == "" {
		return err.Error()
	}
	return errorPrefix.ReplaceAllString(line, "")
}

var errorPrefix = regexp.MustCompile(`^sunstack: (error: )?([a-z_]+: )?`)

// popupPane is the terminal of one pane, here or on another host, at the size
// of the popup and with the user's keys. Ctrl-] goes back to the list, and
// the tmux prefix, then F, closes the popup. It says whether that was it.
func popupPane(host, pane string) (closes bool, err error) {
	if err := core.TerminalOnly("a pane in the popup"); err != nil {
		return false, err
	}
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(out) {
		return false, &core.Error{Code: core.ExitUsage, Reason: "no_terminal", Msg: "a pane in the popup needs a terminal"}
	}
	old, err := term.MakeRaw(in)
	if err != nil {
		return false, &core.Error{Code: core.ExitFail, Reason: "no_terminal", Msg: err.Error()}
	}
	defer func() {
		_, _ = os.Stdout.WriteString(screenBack)
		dropInput(in)
		_ = term.Restore(in, old)
	}()
	fmt.Fprint(os.Stdout, "\x1b[2J\x1b[H Opening it. Ctrl-] goes back.")
	keys := &popupKeys{prefix: tmuxPrefixes()}
	var open atomic.Pointer[hub.Terminal]
	left := make(chan bool, 1)
	leave := func(closes bool) {
		select {
		case left <- closes:
		default:
		}
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				leave(true)
				return
			}
			send, back, closes := keys.take(buf[:n], func(late []byte) {
				if t := open.Load(); t != nil {
					_ = (*t).Type(late)
				}
			})
			// Keys typed while it opens are dropped: nobody saw where they go.
			if t := open.Load(); t != nil && len(send) > 0 {
				_ = (*t).Type(send)
			}
			if back || closes {
				leave(closes)
				return
			}
		}
	}()
	type opened struct {
		t   hub.Terminal
		err error
	}
	got := make(chan opened, 1)
	go func() {
		t, _, err := hub.UserTerminal(host, "", hub.StreamAsk{Target: pane})
		got <- opened{t, err}
	}()
	var t hub.Terminal
	select {
	case closes := <-left:
		go func() { // it may still open: then it ends at once
			if o := <-got; o.t != nil {
				o.t.End(nil)
			}
		}()
		time.Sleep(50 * time.Millisecond)
		return closes, nil
	case o := <-got:
		if o.err != nil {
			return false, o.err
		}
		t = o.t
	}
	fit := func() {
		if cols, rows, err := term.GetSize(out); err == nil {
			_ = t.Resize(cols, rows)
		}
	}
	resized := onResize()
	// The popup can be closed from outside: the pane still gets its size back.
	gone := make(chan os.Signal, 1)
	signal.Notify(gone, syscall.SIGHUP, syscall.SIGTERM)
	open.Store(&t)
	fit() // after it: a pane that has the popup's size takes the keys
	ended := make(chan error, 1)
	go func() {
		var q noQueries
		ended <- t.Copy(func(p []byte, _ bool) { _, _ = os.Stdout.Write(q.cut(p)) })
	}()
	for {
		select {
		case <-resized:
			fit()
		case <-gone:
			leave(true)
		case closes := <-left:
			open.Store(nil)
			t.Leave()
			t.End(nil)
			return closes, nil
		case err := <-ended:
			open.Store(nil)
			t.End(err)
			if errors.Is(err, hub.ErrLost) {
				err = &core.Error{Code: core.ExitFail, Reason: "lost", Msg: "The connection to " + host + " was lost. What runs there goes on."}
			}
			return false, err
		}
	}
}

// ---- the keys ----

// popupKeys finds the keys that are for the popup in what is typed.
type popupKeys struct {
	prefix [][]byte
	held   atomic.Pointer[[]byte] // the prefix, until the next key or heldFor
}

// heldFor is how long the tmux prefix waits for its F before it goes to the
// pane like any other key.
const heldFor = 500 * time.Millisecond

// backKeys is Ctrl-], also as a program with extended keys gets it.
var backKeys = [][]byte{{0x1d}, []byte("\x1b[93;5u"), []byte("\x1b[27;5;93~")}

// take gives what is for the pane, and whether the user goes back to the list
// or closes the popup. late gets a prefix that no F came after.
func (k *popupKeys) take(p []byte, late func([]byte)) (send []byte, back, closes bool) {
	if h := k.held.Swap(nil); h != nil {
		if len(p) > 0 && p[0] == 'F' {
			return nil, false, true
		}
		send = append(send, *h...)
	}
	if string(p) == "\x1b[I" || string(p) == "\x1b[O" { // the popup's own focus
		return send, false, false
	}
	// A paste is text, whatever is in it.
	if !bytes.Contains(p, []byte("\x1b[200~")) {
		for _, b := range backKeys {
			if at := bytes.Index(p, b); at >= 0 {
				return append(send, p[:at]...), true, false
			}
		}
		for _, one := range k.prefix {
			if bytes.HasSuffix(p, append(bytes.Clone(one), 'F')) {
				return append(send, p[:len(p)-len(one)-1]...), false, true
			}
			if bytes.HasSuffix(p, one) {
				held := bytes.Clone(one)
				k.held.Store(&held)
				time.AfterFunc(heldFor, func() {
					if k.held.CompareAndSwap(&held, nil) {
						late(held)
					}
				})
				return append(send, p[:len(p)-len(one)]...), false, false
			}
		}
	}
	return append(send, p...), false, false
}

// tmuxPrefixes are the keys of tmux's prefix and prefix2, when they are Ctrl
// and a letter.
func tmuxPrefixes() (all [][]byte) {
	for _, name := range []string{"prefix", "prefix2"} {
		v, err := tmuxOut("show-options", "-gv", name)
		if c := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v), "C-")); err == nil && strings.HasPrefix(strings.TrimSpace(v), "C-") && len(c) == 1 && c[0] >= 'a' && c[0] <= 'z' {
			all = append(all, []byte{c[0] & 31}, fmt.Appendf(nil, "\x1b[%d;5u", c[0]), fmt.Appendf(nil, "\x1b[27;5;%d~", c[0]))
		}
	}
	return all
}

// ---- the output ----

// noQueries takes out what a program asks of its terminal. The tmux of the
// pane answers it: a second answer, from the popup, would be typed there.
type noQueries struct{ rest []byte }

var (
	queryRe = regexp.MustCompile("\x1b\\[[>=]?[0-9;]*c|\x1b\\[\\??[0-9;]*n|\x1b\\[[0-9;]*t|\x1b\\[\\??[0-9;]*\\$p|\x1b\\[>[0-9;]*q|\x1b\\[\\?u" +
		"|\x1bP[$+]q[^\x1b]*\x1b\\\\|\x1b\\](?:4|1[0-9]|52);[^\x07\x1b]*\\?(?:\x07|\x1b\\\\)|\x1b\\]7718;[^\x07]*\x07")
	// partRe is a sequence that goes on in the next piece.
	partRe = regexp.MustCompile("\x1b(?:\\[[?>=]?[0-9;$]*|\\][^\x07\x1b]*\x1b?|P[^\x1b]*\x1b?)?$")
)

func (q *noQueries) cut(p []byte) []byte {
	p = append(q.rest, p...)
	q.rest = nil
	if m := partRe.FindIndex(p); m != nil && m[1]-m[0] < 4096 {
		q.rest = bytes.Clone(p[m[0]:])
		p = p[:m[0]]
	}
	return queryRe.ReplaceAll(p, nil)
}

// windowNames are the names of a host's tmux windows by pane. They are asked
// for when they are shown, and kept nowhere: a CLI can write what is said
// into them.
func windowNames(host string) (map[string]string, error) {
	ps, err := web.Here{}.Panes(host)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range ps {
		out[p.Pane] = p.Window
	}
	return out, nil
}
