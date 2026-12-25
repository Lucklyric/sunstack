package web

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// quietTerminal says nothing, and tells how it ended.
type quietTerminal struct {
	typed chan string
	ended chan error
	over  chan struct{}
}

func (q *quietTerminal) Type(p []byte) error         { q.typed <- string(p); return nil }
func (q *quietTerminal) Paste(p []byte) error        { return nil }
func (q *quietTerminal) Resize(cols, rows int) error { return nil }
func (q *quietTerminal) Copy(func([]byte, bool)) error {
	<-q.over
	return nil
}
func (q *quietTerminal) Leave() {}
func (q *quietTerminal) End(err error) {
	select {
	case <-q.over:
	default:
		q.ended <- err
		close(q.over)
	}
}

type quietSource struct {
	Here
	t *quietTerminal
}

func (q quietSource) Terminal(string, string, hub.StreamAsk) (hub.Terminal, *core.ViewPane, error) {
	return q.t, &core.ViewPane{}, nil
}

// A phone that sleeps answers no more, and its terminal ends by itself. A
// message can come in pieces, and one that no browser sends ends it at once.
func TestTerminalSocket(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	was := wsQuiet
	wsQuiet = 400 * time.Millisecond
	defer func() { wsQuiet = was }()
	for name, c := range map[string]struct {
		send   []byte
		typed  string
		atOnce bool
	}{
		"asleep":      {[]byte{0x02, 0x81, 0, 0, 0, 0, 'a', 0x80, 0x81, 0, 0, 0, 0, 'b'}, "ab", false},
		"not masked":  {[]byte{0x82, 0x01, 'a'}, "", true},
		"far too big": {[]byte{0x82, 0xff, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0}, "", true},
	} {
		q := &quietTerminal{typed: make(chan string, 1), ended: make(chan error, 1), over: make(chan struct{})}
		s := httptest.NewServer(terminal(quietSource{t: q}))
		conn, err := net.Dial("tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET /?host=kite&pane=%251 HTTP/1.1\r\nHost: x\r\nOrigin: http://x\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: a\r\n\r\n")
		if res, err := http.ReadResponse(bufio.NewReader(conn), nil); err != nil || res.StatusCode != 101 {
			t.Fatal(err, res)
		}
		began := time.Now()
		_, _ = conn.Write(c.send)
		select {
		case err := <-q.ended:
			var e *core.Error
			if !errors.As(err, &e) || e.Reason != "lost" || (time.Since(began) < 300*time.Millisecond) != c.atOnce {
				t.Errorf("%s: ended after %v: %v", name, time.Since(began), err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the terminal goes on", name)
		}
		got := ""
		select {
		case got = <-q.typed:
		default:
		}
		if got != c.typed {
			t.Errorf("%s: typed %q", name, got)
		}
		conn.Close()
		s.Close()
	}
}
