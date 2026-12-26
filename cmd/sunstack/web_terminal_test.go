//go:build !windows

package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

// browserTerm is a page with a terminal.
type browserTerm struct {
	t    *testing.T
	conn net.Conn
	mu   sync.Mutex
	out  string
	from int               // of out: what came since the page last sent something
	told map[string]string // what it was told as text, the last of each key
	over bool
}

// openTerm opens one, as the page does. code is not 101 when it is refused.
func openTerm(t *testing.T, address, query, origin string) (b *browserTerm, code int) {
	t.Helper()
	u, err := url.Parse(address)
	must(t, err)
	conn, err := net.Dial("tcp", u.Host)
	must(t, err)
	t.Cleanup(func() { conn.Close() })
	h := "GET " + u.Path + "/api/terminal?" + query + " HTTP/1.1\r\nHost: " + u.Host + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
	if origin != "" {
		h += "Origin: " + strings.Replace(origin, "own", "http://"+u.Host, 1) + "\r\n"
	}
	_, err = io.WriteString(conn, h+"\r\n")
	must(t, err)
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, nil)
	must(t, err)
	if res.StatusCode != 101 {
		return nil, res.StatusCode
	}
	if res.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" { // the example of RFC 6455
		t.Errorf("the handshake: %v", res.Header)
	}
	b = &browserTerm{t: t, conn: conn, told: map[string]string{}}
	go b.read(r)
	return b, 101
}

func (b *browserTerm) read(r *bufio.Reader) {
	defer func() { b.mu.Lock(); b.over = true; b.mu.Unlock() }()
	for {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		n := uint64(h[1])
		switch n {
		case 126:
			var x [2]byte
			_, _ = io.ReadFull(r, x[:])
			n = uint64(binary.BigEndian.Uint16(x[:]))
		case 127:
			var x [8]byte
			_, _ = io.ReadFull(r, x[:])
			n = binary.BigEndian.Uint64(x[:])
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(r, p); err != nil {
			return
		}
		if h[0]&15 == 9 {
			b.frame(10, p) // as every browser does by itself: one that says nothing for 30 s is gone
			continue
		}
		b.mu.Lock()
		switch h[0] & 15 {
		case 2:
			b.out += string(p)
		case 1:
			var v map[string]any
			_ = json.Unmarshal(p, &v)
			for k, x := range v {
				b.told[k] = fmt.Sprint(x)
			}
		}
		b.mu.Unlock()
	}
}

func (b *browserTerm) frame(kind byte, p []byte) {
	h := []byte{0x80 | kind, 0x80 | byte(len(p)), 1, 2, 3, 4} // short ones only
	for i, c := range p {
		h = append(h, c^h[2+i%4])
	}
	_, _ = b.conn.Write(h)
}

func (b *browserTerm) keys(s string) { b.now(); b.frame(2, []byte(s)) }

// now makes shows look only at what comes from here on: a terminal begins with
// the pane's history, which has what an earlier one was sent.
func (b *browserTerm) now() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.from = len(b.out)
}

func (b *browserTerm) says(key string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.told[key]
}

// shows waits for text since the page last sent something.
func (b *browserTerm) shows(text string) time.Duration {
	b.t.Helper()
	began := time.Now()
	for time.Since(began) < 15*time.Second {
		b.mu.Lock()
		found := strings.Contains(b.out[b.from:], text)
		b.mu.Unlock()
		if found {
			return time.Since(began)
		}
		time.Sleep(time.Millisecond)
	}
	b.t.Fatalf("the terminal does not show %q; it was told %v", text, b.told)
	return 0
}

func (b *browserTerm) ended(reason string) {
	b.t.Helper()
	soon(b.t, "its end: "+reason, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.over && (reason == "" || b.told["end"] == reason)
	})
}

// text is a message of the page about the terminal.
func (b *browserTerm) text(s string) { b.now(); b.frame(1, []byte(s)) }

// seen says that the page has drawn n bytes, or all that came.
func (b *browserTerm) seen() {
	b.mu.Lock()
	n := len(b.out)
	b.mu.Unlock()
	b.text(fmt.Sprintf(`{"shown":%d}`, n))
}

// attached is a user's own tmux client on a fixture's server.
func attached(t *testing.T, s *tmuxFixture, cols, rows uint16) {
	t.Helper()
	cmd := exec.Command(realTmux, "-S", s.socket, "attach-session")
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "TMUX") }), "TERM=xterm-256color")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	must(t, err)
	go func() { _, _ = io.Copy(io.Discard, tty) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); tty.Close() })
	eventually(t, "the user's client", func() bool { return s.tmux(t, "list-clients") != "" })
}

// looks is all that a user of a tmux server sees of it: the sizes and
// layouts, what is active and in front, and their own clients.
func looks(t *testing.T, s *tmuxFixture) string {
	return s.tmux(t, "list-panes", "-a", "-F", "#{pane_id} #{pane_width}x#{pane_height} #{pane_active} #{window_active} #{window_width}x#{window_height} #{window_layout} #{window_zoomed_flag}") +
		"\n" + s.tmux(t, "list-clients", "-f", "#{!=:#{client_control_mode},1}", "-F", "#{client_width}x#{client_height} #{window_id} #{pane_id}")
}

func noClient(t *testing.T, s *tmuxFixture) {
	t.Helper()
	soon(t, "no control client is left", func() bool { return s.tmux(t, "list-clients", "-f", "#{client_control_mode}") == "" })
}

// The user types into one pane from the app, here and on another host. It is
// in a window that is not in front, and is not the active pane there. For
// another client of that tmux, and for windows that nobody is attached to,
// nothing changes, however the terminal ends. Fitted to a phone the pane
// fills its window until that is taken back. Nothing typed is in a log.
func TestWebTerminal(t *testing.T) {
	t.Parallel()
	l := newWebLab(t)
	openPage(t, l.address)
	at := func(host, pane string) string { return "host=" + host + "&pane=" + url.QueryEscape(pane) }
	expect(t, l.laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	behind := map[*tmuxFixture]string{}
	for _, c := range []struct {
		host string
		tm   *tmuxFixture
	}{{"hub-host", l.here}, {"laptop", l.far}} {
		pane := c.tm.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "env PS1='$ ' sh")
		c.tm.tmux(t, "split-window", "-h", "-t", pane, "exec sleep 600")
		behind[c.tm] = pane
		for _, user := range []bool{false, true} {
			if user {
				attached(t, c.tm, 132, 40)
			}
			before := looks(t, c.tm)
			same := func(when string) {
				t.Helper()
				if now := looks(t, c.tm); now != before {
					t.Errorf("%s, %s (a user attached: %v): %s\nbefore: %s", c.host, when, user, now, before)
				}
			}
			b, code := openTerm(t, l.address, at(c.host, pane), "own")
			if code != 101 {
				t.Fatalf("%s: %d", c.host, code)
			}
			soon(t, "it is open", func() bool { return b.says("opened") == pane })
			b.shows("\x1b]7718;" + c.tm.show(t, pane, "#{pane_width};#{pane_height}") + "\a")
			b.keys("echo se''cret-key\r")
			b.shows("secret-key")
			var took []string
			for i := range 5 {
				time.Sleep(50 * time.Millisecond)
				b.keys(fmt.Sprintf("echo %d''%d\r", 7000+i, i))
				took = append(took, b.shows(fmt.Sprintf("%d%d", 7000+i, i)).Round(time.Millisecond).String())
			}
			t.Logf("key to screen on %s: %s", c.host, strings.Join(took, " "))
			same("while typing")
			soon(t, "the keys count as Sunstack's own", func() bool {
				n := c.tm.show(t, pane, "#{@sunstack_in} #{@sunstack_own}")
				in, own, _ := strings.Cut(n, " ")
				return in != "" && in == own
			})

			// A second page on the same pane: both see it all, and both type.
			b2, _ := openTerm(t, l.address, at(c.host, pane), "own")
			b2.shows("70044")
			b2.keys("echo from-t''wo\r")
			b.shows("from-two")
			b2.shows("from-two")
			b2.frame(8, nil)
			b2.ended("")
			same("after the second page")

			// What is pasted is told as such to a program that asks for that.
			b.keys("printf '\\033[?2004h'; cat -v; printf '\\033[?2004l'\r")
			soon(t, "cat", func() bool { return c.tm.show(t, pane, "#{pane_current_command}") == "cat" })
			b.text(`{"paste":"line \"one\" $HOME\nline \\two ~\n"}`)
			b.shows("^[[200~line \"one\" $HOME")
			b.shows("line \\two ~")
			// What says that the paste is over, in the text itself, is no
			// such thing: the line ends after it would submit.
			b.text(`{"paste":"odd\u001b[201~ \u009b201~\u0000\u007fone\r\ntwo\n"}`)
			b.shows("^[[200~odd[201~ 201~one\r\ntwo\r\n^[[201~")
			b.keys("\x03")
			soon(t, "the shell", func() bool { return c.tm.show(t, pane, "#{pane_current_command}") != "cat" })

			// Fitted, turned, and back at its own size.
			fit := func(size string) {
				t.Helper()
				cols, rows, _ := strings.Cut(size, "x")
				b.text(`{"cols":` + cols + `,"rows":` + rows + `}`)
				soon(t, "the pane fills a window of "+size, func() bool {
					return c.tm.show(t, pane, "#{window_width}x#{window_height} #{window_zoomed_flag}") == size+" 1"
				})
				b.shows("\x1b]7718;" + cols + ";" + rows + "\a")
			}
			fit("45x30")
			fit("60x20")
			b.text(`{"cols":0,"rows":0}`)
			soon(t, "the window is as it was on "+c.host, func() bool { return looks(t, c.tm) == before })
			fit("45x30")
			b.frame(8, nil)
			b.ended("")
			soon(t, "and when it ends", func() bool { return looks(t, c.tm) == before })
			noClient(t, c.tm)
		}
	}

	// Very much output. The page that is slow gets the end of it, and the
	// program is not held up.
	pane := behind[l.here]
	b, _ := openTerm(t, l.address, at("hub-host", pane), "own")
	soon(t, "it is open", func() bool { return b.says("opened") != "" })
	b.keys("yes 0123456789012345678901234567890123456789 | head -c 10000000; echo all-d''one\r")
	soon(t, "the program ended while the page took nothing", func() bool {
		return strings.Contains(l.here.tmux(t, "capture-pane", "-p", "-t", pane), "all-done")
	})
	got := func() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.out) }
	if n := got(); n > 2<<20 {
		t.Errorf("a page that draws nothing was sent %d bytes", n)
	}
	soon(t, "the end of it", func() bool {
		b.seen()
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.over {
			t.Fatalf("the terminal ended before the page had the end of the output; it was told %v", b.told)
		}
		return strings.Contains(b.out[max(0, len(b.out)-4000):], "all-done")
	})
	t.Logf("10 MB of output came as %d kB", got()>>10)
	b.conn.Close()
	noClient(t, l.here)

	// The pane closes. Its number is not another one's then.
	b, _ = openTerm(t, l.address, at("hub-host", pane), "own")
	soon(t, "it is open", func() bool { return b.says("opened") != "" })
	l.here.tmux(t, "kill-pane", "-t", pane)
	b.keys("echo nowhere\r")
	b.ended("no_pane")
	if all := l.here.tmux(t, "capture-pane", "-p", "-t", l.here.pane); strings.Contains(all, "nowhere") {
		t.Error("keys went to another pane")
	}
	noClient(t, l.here)

	// Another website, a page that does not say who it is, and a pane that is not there.
	if _, code := openTerm(t, l.address, at("hub-host", l.here.pane), "https://evil.example"); code != 403 {
		t.Errorf("another website: %d", code)
	}
	if _, code := openTerm(t, l.address, at("hub-host", l.here.pane), ""); code != 409 {
		t.Errorf("no origin: %d", code)
	}
	b, _ = openTerm(t, l.address, at("hub-host", "%99"), "own")
	b.ended("no_pane")

	// The other host takes its control back.
	b, _ = openTerm(t, l.address, at("laptop", l.far.pane), "own")
	soon(t, "it is open", func() bool { return b.says("opened") != "" })
	expect(t, l.laptop.run(t, "org", "trust", "hub-host", "--no-control"), 0, "no control")
	b.ended("revoked")
	b, _ = openTerm(t, l.address, at("laptop", l.far.pane), "own")
	b.ended("no_control")

	// The page is lost with no word, and the app is turned off.
	windows := func(s *tmuxFixture) string { return looks(t, s) }
	fitted := func() *browserTerm {
		b, _ := openTerm(t, l.address, at("hub-host", l.here.pane), "own")
		b.text(`{"cols":45,"rows":30}`)
		soon(t, "it is fitted", func() bool { return l.here.show(t, l.here.pane, "#{window_width}") == "45" })
		return b
	}
	before := windows(l.here)
	b = fitted()
	b.conn.Close()
	soon(t, "the window is as it was after a lost page", func() bool { return windows(l.here) == before })
	// The connector is killed, and starts again.
	b = fitted()
	l.hub.stop()
	b.ended("")
	if windows(l.here) == before {
		t.Error("the window is as it was with no connector, so the test proves nothing")
	}
	l.hub.connector(t)
	soon(t, "the window is as it was after a crash", func() bool { return windows(l.here) == before })
	soon(t, "the app again", func() bool { code, _ := webGet(t, l.address+"/api/me"); return code == 200 })
	b, _ = openTerm(t, l.address, at("hub-host", l.here.pane), "own")
	soon(t, "it is open", func() bool { return b.says("opened") != "" })
	expect(t, l.hub.run(t, "web", "off"), 0, "off")
	b.ended("")
	soon(t, "the window is as it was after off", func() bool { return windows(l.here) == before })
	logs := readText(t, l.hub.file("log/ops.jsonl")) + readText(t, l.laptop.file("log/ops.jsonl"))
	requireContains(t, logs, `"op":"terminal"`, `"by":"web:ana@example.com"`, `"path":"web"`, `"typed_bytes":`, `"result":"revoked"`, `"result":"no_control"`, `"result":"lost"`, `"result":"ok"`)
	if strings.Contains(logs, "secret") || strings.Contains(logs, "echo") {
		t.Errorf("keys in a log: %s", logs)
	}
}
