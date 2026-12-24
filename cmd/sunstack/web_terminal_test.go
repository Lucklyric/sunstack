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
	"strings"
	"sync"
	"testing"
	"time"
)

// browserTerm is a page with a terminal.
type browserTerm struct {
	t    *testing.T
	conn net.Conn
	mu   sync.Mutex
	out  string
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

func (b *browserTerm) keys(s string) { b.frame(2, []byte(s)) }

func (b *browserTerm) says(key string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.told[key]
}

func (b *browserTerm) shows(text string) time.Duration {
	b.t.Helper()
	began := time.Now()
	for time.Since(began) < 15*time.Second {
		b.mu.Lock()
		found := strings.Contains(b.out, text)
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

// The user types into a pane from the app, here and on another host. While
// it is fitted to a phone the pane fills its window, and all is as before
// when the terminal ends, however it ends. Nothing typed is in a log.
func TestWebTerminal(t *testing.T) {
	t.Parallel()
	l := newWebLab(t)
	openPage(t, l.address)
	windows := func(s *tmuxFixture) string {
		return s.tmux(t, "list-windows", "-a", "-F", "#{window_width}x#{window_height} #{window_layout} #{window_zoomed_flag}")
	}
	at := func(host, pane string) string {
		return "host=" + host + "&pane=" + url.QueryEscape(pane) + "&cols=45&rows=30&fit=1"
	}
	expect(t, l.laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	for _, c := range []struct {
		host string
		tm   *tmuxFixture
	}{{"hub-host", l.here}, {"laptop", l.far}} {
		before := windows(c.tm)
		b, code := openTerm(t, l.address, at(c.host, c.tm.pane), "own")
		if code != 101 {
			t.Fatalf("%s: %d", c.host, code)
		}
		soon(t, "it is open", func() bool { return b.says("opened") == c.tm.pane })
		soon(t, "the pane fills a window of the phone's size", func() bool {
			w := windows(c.tm)
			return strings.HasPrefix(w, "45x29 ") && strings.HasSuffix(w, " 1")
		})
		b.keys("echo se''cret-key\r")
		b.shows("secret-key")
		var took []string
		for i := range 5 {
			time.Sleep(50 * time.Millisecond)
			b.keys(fmt.Sprintf("echo %d''%d\r", 7000+i, i))
			took = append(took, b.shows(fmt.Sprintf("%d%d", 7000+i, i)).Round(time.Millisecond).String())
		}
		t.Logf("key to screen on %s: %s", c.host, strings.Join(took, " "))
		b.frame(1, []byte(`{"cols":60,"rows":20}`)) // the phone was turned
		soon(t, "the new size", func() bool { return strings.HasPrefix(windows(c.tm), "60x19 ") })
		b.frame(8, nil)
		b.ended("")
		soon(t, "the window is as it was on "+c.host, func() bool { return windows(c.tm) == before })
		if n := c.tm.tmux(t, "list-clients"); n != "" {
			t.Errorf("a client is left on %s: %s", c.host, n)
		}
	}

	// Another website, a page that does not say who it is, and a pane that is not there.
	if _, code := openTerm(t, l.address, at("hub-host", l.here.pane), "https://evil.example"); code != 403 {
		t.Errorf("another website: %d", code)
	}
	if _, code := openTerm(t, l.address, at("hub-host", l.here.pane), ""); code != 409 {
		t.Errorf("no origin: %d", code)
	}
	b, _ := openTerm(t, l.address, at("hub-host", "%99"), "own")
	b.ended("no_pane")

	// The other host takes its control back.
	b, _ = openTerm(t, l.address, at("laptop", l.far.pane), "own")
	soon(t, "it is open", func() bool { return b.says("opened") != "" })
	expect(t, l.laptop.run(t, "org", "trust", "hub-host", "--no-control"), 0, "no control")
	b.ended("revoked")
	b, _ = openTerm(t, l.address, at("laptop", l.far.pane), "own")
	b.ended("no_control")

	// The page is lost with no word, and the app is turned off.
	before := windows(l.here)
	b, _ = openTerm(t, l.address, at("hub-host", l.here.pane), "own")
	soon(t, "it is open", func() bool { return strings.HasPrefix(windows(l.here), "45x29 ") })
	b.conn.Close()
	soon(t, "the window is as it was after a lost page", func() bool { return windows(l.here) == before })
	// The connector is killed, and starts again.
	b, _ = openTerm(t, l.address, at("hub-host", l.here.pane), "own")
	soon(t, "it is open", func() bool { return strings.HasPrefix(windows(l.here), "45x29 ") })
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
