package hub

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Streams: a two-way connection between two hosts, for a terminal or a live
// view. The asking host opens one at the hub under a random ID and names the
// host it is for. That host gets the ID in a sealed request and dials the
// hub too, and the hub joins the two connections. Nothing listens but the
// hub, as before.
//
// Inside runs mutual TLS 1.3 from host to host. Each side shows a certificate
// made for this one stream, signed with its host key, and accepts only the
// key it pinned for the other and only for this stream's ID. The hub carries
// bytes it cannot read, change or join to another stream.

const (
	streamProto = "sunstack-stream/1"
	streamsMax  = 64 // open or waiting at one hub
	frameMax    = 32 << 10
)

// Tests shorten these.
var (
	streamJoin  = 20 * time.Second // the hub waits this long for the other host
	streamPing  = 10 * time.Second
	streamQuiet = 30 * time.Second // a peer silent for longer is gone
	streamCheck = 2 * time.Second  // how often a permission or the roster is read again
)

var streamIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func newStreamID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- at the hub ----

type joint struct {
	from, to string
	peer     chan net.Conn
}

type joints struct {
	mu      sync.Mutex
	waiting map[string]*joint
	open    int
}

// stream is one end of a stream: the asking host names the other (to), and
// that host comes with the ID alone.
func (sv *Server) stream(w http.ResponseWriter, r *http.Request, me *Host) {
	id, to := r.URL.Query().Get("id"), r.URL.Query().Get("to")
	if !streamIDRe.MatchString(id) || r.Header.Get("Upgrade") != streamProto {
		httpError(w, http.StatusBadRequest, "not a stream")
		return
	}
	js := &sv.joints
	if to == "" {
		js.mu.Lock()
		j := js.waiting[id]
		if j == nil || j.to != me.ID {
			js.mu.Unlock()
			httpError(w, http.StatusGone, "no such stream")
			return
		}
		delete(js.waiting, id)
		js.mu.Unlock()
		if c := hijack(w); c != nil {
			j.peer <- c
		} else {
			close(j.peer)
		}
		return
	}
	ro, err := sv.s.roster()
	if err != nil || ro.byID(to) == nil || to == me.ID {
		httpError(w, http.StatusBadRequest, "no such host")
		return
	}
	j := &joint{from: me.ID, to: to, peer: make(chan net.Conn, 1)}
	js.mu.Lock()
	switch {
	case js.waiting[id] != nil:
		js.mu.Unlock()
		httpError(w, http.StatusConflict, "that stream is open")
		return
	case js.open >= streamsMax:
		js.mu.Unlock()
		httpError(w, http.StatusTooManyRequests, "too many streams are open at the hub")
		return
	}
	if js.waiting == nil {
		js.waiting = map[string]*joint{}
	}
	js.waiting[id] = j
	js.open++
	js.mu.Unlock()
	defer func() {
		js.mu.Lock()
		delete(js.waiting, id)
		js.open--
		js.mu.Unlock()
		select {
		case c := <-j.peer: // it came just as this side gave up
			if c != nil {
				c.Close()
			}
		default:
		}
	}()
	a := hijack(w)
	if a == nil {
		return
	}
	defer a.Close()
	select {
	case b := <-j.peer:
		if b != nil {
			sv.splice(a, b, j)
		}
	case <-time.After(streamJoin):
	}
}

func hijack(w http.ResponseWriter) net.Conn {
	h, ok := w.(http.Hijacker)
	if !ok {
		return nil
	}
	c, _, err := h.Hijack() // the client sends nothing before the answer below
	if err != nil {
		return nil
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+streamProto+"\r\n\r\n"); err != nil {
		c.Close()
		return nil
	}
	_ = c.SetDeadline(time.Time{})
	return c
}

// splice carries bytes both ways until one side ends or falls silent, or
// one of the two hosts leaves the org.
func (sv *Server) splice(a, b net.Conn, j *joint) {
	done := make(chan struct{}, 2)
	carry := func(dst, src net.Conn) {
		buf := make([]byte, frameMax)
		for {
			_ = src.SetReadDeadline(time.Now().Add(streamQuiet + streamPing))
			n, err := src.Read(buf)
			if n > 0 {
				_ = dst.SetWriteDeadline(time.Now().Add(streamQuiet))
				if _, werr := dst.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		done <- struct{}{}
	}
	go carry(a, b)
	go carry(b, a)
	tick := time.NewTicker(streamCheck)
	defer tick.Stop()
	left := 2
	for left == 2 {
		select {
		case <-done:
			left--
		case <-tick.C:
			if ro, err := sv.s.roster(); err == nil && (ro.byID(j.from) == nil || ro.byID(j.to) == nil) {
				a.Close()
			}
		}
	}
	a.Close()
	b.Close()
	<-done
}

// ---- from a host ----

// dialStream opens this host's end at the hub. to is the other host's ID on
// the asking side, "" on the other. Its refusals: hub_unreachable, old_hub.
func (cl *client) dialStream(id, to string) (net.Conn, error) {
	base, err := cl.url()
	if err != nil {
		return nil, failErr("hub_unreachable", "%v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, failErr("hub_unreachable", "%v", err)
	}
	c, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
	if err != nil {
		return nil, failErr("hub_unreachable", "the hub was not reached: %v", err)
	}
	q := url.Values{"id": {id}}
	if to != "" {
		q.Set("to", to)
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, err = fmt.Fprintf(c, "GET /v1/stream?%s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-Sunstack-Version: %s\r\nX-Sunstack-Machine: %s\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n",
		q.Encode(), u.Host, cl.c.Token, headerText(Version), headerText(core.MachineName()), streamProto)
	var resp *http.Response
	if err == nil {
		// A byte at a time to the end of the header: what follows is TLS.
		resp, err = http.ReadResponse(bufio.NewReaderSize(&oneByte{c}, 16), nil)
	}
	if err != nil {
		c.Close()
		return nil, failErr("hub_unreachable", "the hub did not answer: %v", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		msg := readError(resp)
		c.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, failErr("old_hub", "the hub runs a version before streams: update it (on the hub, sunstack update)")
		}
		return nil, failErr("refused", "the hub refused the stream: %s", msg)
	}
	_ = c.SetDeadline(time.Time{})
	return c, nil
}

func headerText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, s)
}

type oneByte struct{ c net.Conn }

func (o *oneByte) Read(p []byte) (int, error) { return o.c.Read(p[:1]) }

// streamTLS is this host's end of the TLS for one stream with the host whose
// pinned key is peer.
func streamTLS(k *Keys, peer PublicKeys, id string) (*tls.Config, error) {
	want, err := base64.StdEncoding.DecodeString(peer.Sign)
	if err != nil || len(want) != ed25519.PublicKeySize {
		return nil, errors.New("no key pinned for the other host")
	}
	key := ed25519.PrivateKey(k.Sign)
	t := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "sunstack"}, DNSNames: []string{id},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, NextProtos: []string{streamProto}, ServerName: id, SessionTicketsDisabled: true,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		ClientAuth:   tls.RequireAnyClientCert,
		// There is no certificate authority: the check below is the whole
		// check, and TLS has proven that the other side holds the key.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 || cs.NegotiatedProtocol != streamProto {
				return errors.New("not a stream of the other host")
			}
			c := cs.PeerCertificates[0]
			got, ok := c.PublicKey.(ed25519.PublicKey)
			if !ok || !got.Equal(ed25519.PublicKey(want)) || !slices.Equal(c.DNSNames, []string{id}) {
				return &noTrust{}
			}
			return nil
		},
	}, nil
}

// noTrust is a key that is not the pinned one, or a certificate for another
// stream.
type noTrust struct{}

func (*noTrust) Error() string {
	return "the other side is not the host this one trusts, or it is another stream"
}

// Frames: one byte of type, two of length, then the payload.
const (
	frameData   = 'd' // terminal bytes, or the last part of a live view's screen
	framePart   = 'D' // more of the same follows
	frameSize   = 'r' // columns and rows, two bytes each
	framePaste  = 'v' // what the viewer pasted, into a terminal of one pane
	framePing   = 'p'
	frameOpened = 's' // JSON: what was opened
	frameEnd    = 'x' // JSON: why it ended; nothing follows
)

// wire is one end of an open stream.
type wire struct {
	c    net.Conn
	wmu  sync.Mutex
	out  [3 + frameMax]byte
	in   [frameMax]byte
	stop chan struct{} // closed with the connection
	once sync.Once
	// ended: the asked side has a reason to end it, which it still sends.
	ended chan struct{}
	// reads: someone reads it until it breaks, and closes it then.
	reads bool
}

// newWire does the handshake and starts the pings. server is the asked side.
func newWire(raw net.Conn, conf *tls.Config, server bool, limit time.Duration) (*wire, error) {
	c := tls.Client(raw, conf)
	if server {
		c = tls.Server(raw, conf)
	}
	_ = c.SetDeadline(time.Now().Add(limit))
	if err := c.Handshake(); err != nil {
		raw.Close()
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	w := &wire{c: c, stop: make(chan struct{}), ended: make(chan struct{})}
	go func() {
		t := time.NewTicker(streamPing)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				if w.send(framePing, nil) != nil {
					return
				}
			}
		}
	}()
	return w, nil
}

func (w *wire) close() { w.once.Do(func() { close(w.stop); w.c.Close() }) }

// send writes p as frames of one type. A write that cannot finish in time
// ends the stream.
func (w *wire) send(kind byte, p []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	for {
		n := copy(w.out[3:], p)
		w.out[0] = kind
		if n < len(p) {
			w.out[0] = framePart
		}
		binary.BigEndian.PutUint16(w.out[1:], uint16(n))
		_ = w.c.SetWriteDeadline(time.Now().Add(streamQuiet))
		if _, err := w.c.Write(w.out[:3+n]); err != nil {
			w.close()
			return err
		}
		if p = p[n:]; len(p) == 0 {
			return nil
		}
	}
}

// next returns the next frame that is not a ping. Its payload is valid until
// the next call. Silence for streamQuiet is an error.
func (w *wire) next() (byte, []byte, error) {
	var h [3]byte
	for {
		_ = w.c.SetReadDeadline(time.Now().Add(streamQuiet))
		if _, err := io.ReadFull(w.c, h[:]); err != nil {
			return 0, nil, err
		}
		n := int(binary.BigEndian.Uint16(h[1:]))
		if n > frameMax {
			return 0, nil, errors.New("bad frame")
		}
		if _, err := io.ReadFull(w.c, w.in[:n]); err != nil {
			return 0, nil, err
		}
		if h[0] != framePing {
			return h[0], w.in[:n], nil
		}
	}
}
