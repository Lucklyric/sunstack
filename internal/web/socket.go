package web

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A WebSocket (RFC 6455) as far as a terminal needs it: messages both ways,
// each from a browser in one or more frames, and no extensions.

const (
	wsText   = 1
	wsBinary = 2
	wsClose  = 8
	wsPing   = 9
	wsPong   = 10

	wsMost = 1 << 20 // the largest message, such as a paste
)

// wsQuiet is how long a page may say nothing: it is pinged every quiet. A
// phone that sleeps is gone after that, and its terminal ends. Tests shorten it.
var wsQuiet = 30 * time.Second

type socket struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex // one frame at a time
}

// upgrade takes the connection over. The access rules have checked the login
// and that the page is the app's own. A browser always says which page asks:
// a request that does not is refused.
func upgrade(w http.ResponseWriter, r *http.Request) (*socket, error) {
	has := func(name, word string) bool {
		for _, v := range strings.Split(r.Header.Get(name), ",") {
			if strings.EqualFold(strings.TrimSpace(v), word) {
				return true
			}
		}
		return false
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if !has("Connection", "upgrade") || !has("Upgrade", "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || key == "" || r.Header.Get("Origin") == "" {
		return nil, &core.Error{Reason: "usage", Msg: "only the app itself opens a terminal"}
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	_ = conn.SetDeadline(time.Time{})
	_, err = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"))
	if err != nil {
		conn.Close()
		return nil, err
	}
	// What came with the request, then the connection itself: the server's
	// own reader ends the request's context when a read fails, as if the app
	// was turned off.
	first := io.LimitReader(rw.Reader, int64(rw.Reader.Buffered()))
	return &socket{conn: conn, r: bufio.NewReader(io.MultiReader(first, conn))}, nil
}

func (s *socket) send(kind byte, p []byte) error {
	h := []byte{0x80 | kind}
	switch n := len(p); {
	case n < 126:
		h = append(h, byte(n))
	case n < 1<<16:
		h = binary.BigEndian.AppendUint16(append(h, 126), uint16(n))
	default:
		h = binary.BigEndian.AppendUint64(append(h, 127), uint64(n))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	_, err := s.conn.Write(append(h, p...))
	return err
}

func (s *socket) tell(v any) error {
	b, _ := json.Marshal(v)
	return s.send(wsText, b)
}

var (
	errSocket = errors.New("not a message of a WebSocket")
	errLeft   = errors.New("the page closed it")
)

// next is the next whole message. It answers pings, and fails when the
// other side has said nothing for a while: it is pinged before that.
func (s *socket) next() (kind byte, msg []byte, err error) {
	for {
		_ = s.conn.SetReadDeadline(time.Now().Add(wsQuiet))
		var h [8]byte
		if _, err := io.ReadFull(s.r, h[:2]); err != nil {
			return 0, nil, err
		}
		op, last := h[0]&15, h[0]&0x80 != 0
		n := uint64(h[1] & 127)
		if h[0]&0x70 != 0 || h[1]&0x80 == 0 { // a browser masks every frame
			return 0, nil, errSocket
		}
		switch n {
		case 126:
			_, err = io.ReadFull(s.r, h[:2])
			n = uint64(binary.BigEndian.Uint16(h[:2]))
		case 127:
			_, err = io.ReadFull(s.r, h[:8])
			n = binary.BigEndian.Uint64(h[:8])
		}
		if err != nil {
			return 0, nil, err
		}
		if n > wsMost || uint64(len(msg))+n > wsMost || op >= 8 && (n > 125 || !last) {
			return 0, nil, errSocket
		}
		p := make([]byte, 4+n)
		if _, err := io.ReadFull(s.r, p); err != nil {
			return 0, nil, err
		}
		mask := p[:4]
		p = p[4:]
		for i := range p {
			p[i] ^= mask[i%4]
		}
		switch op {
		case wsClose:
			_ = s.send(wsClose, p[:min(len(p), 2)])
			return 0, nil, errLeft
		case wsPing:
			if err := s.send(wsPong, p); err != nil {
				return 0, nil, err
			}
			continue
		case wsPong:
			continue
		case 0:
			if kind == 0 {
				return 0, nil, errSocket
			}
		case wsText, wsBinary:
			if kind != 0 {
				return 0, nil, errSocket
			}
			kind = op
		default:
			return 0, nil, errSocket
		}
		if msg = append(msg, p...); last {
			return kind, msg, nil
		}
	}
}
