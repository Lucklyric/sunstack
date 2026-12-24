package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// terminalsMost is how many terminals are open in browsers at once.
const terminalsMost = 8

var terminals atomic.Int32

// terminal is GET /api/terminal: a pane's tmux in the page, with its keys.
// What the page sends as bytes is typed, and as text is its size. It gets the
// output as bytes, and as text what was opened, a sign of life, and why it
// ended. Nothing is kept for a page that is gone.
func terminal(from Source) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		cols, _ := strconv.Atoi(q.Get("cols"))
		rows, _ := strconv.Atoi(q.Get("rows"))
		if r.Header.Get(readOnlyHeader) != "" {
			failed(w, &core.Error{Reason: "read_only", Msg: "the app is on for reading only"})
			return
		}
		if !known(w, q.Get("host")) {
			return
		}
		if !paneRe.MatchString(q.Get("pane")) {
			failed(w, &core.Error{Reason: "usage", Msg: "name a pane"})
			return
		}
		s, err := upgrade(w, r)
		if err != nil {
			failed(w, err)
			return
		}
		defer s.conn.Close()
		ended := func(err error) {
			reason, message := "detached", ""
			var e *core.Error
			if errors.Is(err, hub.ErrLost) {
				reason, message = "lost", "the connection to the other machine was lost"
			} else if errors.As(err, &e) {
				reason, message = e.Reason, core.VisibleControls(e.Msg)
			} else if err != nil {
				reason, message = "error", core.VisibleControls(err.Error())
			}
			_ = s.tell(map[string]string{"end": reason, "message": message})
			_ = s.send(wsClose, []byte{0x03, 0xe8})
		}
		if terminals.Add(1) > terminalsMost {
			terminals.Add(-1)
			ended(&core.Error{Reason: "too_many", Msg: "too many terminals are open in browsers now"})
			return
		}
		defer terminals.Add(-1)
		t, v, err := from.Terminal(q.Get("host"), r.Header.Get(loginHeader), hub.StreamAsk{Target: q.Get("pane"), Term: "xterm-256color", Cols: cols, Rows: rows, Server: q.Get("server"), Fit: q.Get("fit") != ""})
		if err != nil {
			ended(err)
			return
		}
		gone := &core.Error{Reason: "lost", Msg: "the page is gone"}
		defer t.End(gone) // no effect after another end
		if s.tell(map[string]string{"opened": v.Pane, "server": v.Server}) != nil {
			return
		}
		done := make(chan struct{})
		defer close(done)
		go func() { // the app is turned off, or this login taken off the list
			tick := time.NewTicker(quiet)
			defer tick.Stop()
			for {
				select {
				case <-r.Context().Done():
					t.End(&core.Error{Reason: "revoked", Msg: "the app was turned off"})
					s.conn.Close()
					return
				case <-tick.C:
					if s.tell(map[string]bool{"here": true}) != nil || s.send(wsPing, nil) != nil {
						s.conn.Close()
						return
					}
				case <-done:
					return
				}
			}
		}()
		go func() {
			err := t.Copy(func(p []byte, _ bool) {
				if s.send(wsBinary, p) != nil {
					s.conn.Close()
				}
			})
			ended(err)
			t.End(err)
			s.conn.Close()
		}()
		for {
			kind, p, err := s.next()
			if err == errLeft {
				t.Leave()
				t.End(nil)
			}
			if err != nil {
				return
			}
			if kind == wsBinary {
				if t.Type(p) != nil {
					return
				}
				continue
			}
			var size struct{ Cols, Rows int }
			if json.Unmarshal(p, &size) == nil && size.Cols > 0 && size.Rows > 0 {
				_ = t.Resize(size.Cols, size.Rows)
			}
		}
	}
}
