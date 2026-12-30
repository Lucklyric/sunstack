package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

//go:embed app
var app embed.FS

// Handler serves the app and its reads from a source, behind the access
// rules.
func Handler(from Source) http.Handler {
	mux := http.NewServeMux()
	live, log := &states{from: from}, &reads{last: map[string]time.Time{}}
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		news, leave := live.join()
		defer leave()
		select {
		case s := <-news:
			answer(w, s)
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		news, leave := live.join()
		defer leave()
		out := events(w)
		for {
			select {
			case s := <-news:
				if out("state", s) != nil {
					return
				}
				select { // not more often than this
				case <-time.After(sendMost):
				case <-r.Context().Done():
					return
				}
			case <-time.After(quiet):
				if out("here", nil) != nil {
					return
				}
			case <-r.Context().Done():
				return
			}
		}
	})
	trees := &recent[[]*core.TmuxPane]{}
	mux.HandleFunc("GET /api/tree", func(w http.ResponseWriter, r *http.Request) {
		host := r.URL.Query().Get("host")
		if !known(w, host) {
			return
		}
		ps, err := trees.get(host, func() ([]*core.TmuxPane, error) { return from.Panes(host) })
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "host": host, "panes": ps})
	})
	screens := &views{from: from, open: map[string]*view{}}
	mux.HandleFunc("GET /api/view", func(w http.ResponseWriter, r *http.Request) { screens.serve(w, r, log) })
	chats := &recent[*core.SessionTurns]{}
	mux.HandleFunc("GET /api/chat", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		host, sid := q.Get("host"), q.Get("session")
		if !known(w, host) {
			return
		}
		turns, err := strconv.Atoi(q.Get("turns"))
		if !core.IsSessionID(sid) || err != nil || turns < 1 || turns > 200 {
			failed(w, &core.Error{Reason: "usage", Msg: "name a session and 1 to 200 turns"})
			return
		}
		c, err := chats.get(fmt.Sprint(host, " ", sid, " ", turns), func() (*core.SessionTurns, error) { return from.Chat(host, sid, turns) })
		log.read(r, "chat", host+":"+sid, err)
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, struct {
			*core.SessionTurns
			Options []core.ReplyOption `json:"options,omitempty"`
		}{c, core.OptionsOf(c.Turns)})
	})
	asks := &recent[[]core.PaneAsked]{}
	mux.HandleFunc("GET /api/asks", func(w http.ResponseWriter, r *http.Request) {
		host := r.URL.Query().Get("host")
		if !known(w, host) {
			return
		}
		as, err := asks.get(host, func() ([]core.PaneAsked, error) { return from.Asks(host) })
		log.read(r, "asks", host, err)
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "host": host, "asks": as})
	})
	mux.HandleFunc("POST /api/answer", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host, Pane, Session, Question, Kind string
			Choice                              int
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil || !hostRe.MatchString(q.Host) || !paneRe.MatchString(q.Pane) || !core.IsSessionID(q.Session) || q.Question == "" || q.Choice < 1 {
			failed(w, &core.Error{Reason: "usage", Msg: "name the question and the choice"})
			return
		}
		if _, err := from.Do(q.Host, r.Header.Get(loginHeader), core.PaneRequest{Op: "answer", Target: q.Pane, Session: q.Session, Ask: q.Question, Choice: q.Choice, Kind: q.Kind}); err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "result": "done"})
	})
	mux.HandleFunc("POST /api/do", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host string `json:"host"`
			core.PaneRequest
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil || !hostRe.MatchString(q.Host) || !slices.Contains(doable, q.Op) {
			failed(w, &core.Error{Reason: "usage", Msg: "name the host and the operation"})
			return
		}
		res, err := from.Do(q.Host, r.Header.Get(loginHeader), q.PaneRequest)
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, res)
	})
	mux.HandleFunc("POST /api/pin", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Host, Session string
			On            bool
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil || !hostRe.MatchString(q.Host) || !core.IsSessionID(q.Session) {
			failed(w, &core.Error{Reason: "usage", Msg: "name the host and the session"})
			return
		}
		if err := from.Pin(q.Host, q.Session, q.On); err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "result": "done"})
	})
	mux.HandleFunc("GET /api/terminal", terminal(from))
	mux.HandleFunc("GET /api/news", func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		seen, err := from.Seen(r.Header.Get(loginHeader), 0)
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "news": from.News(before), "seen": seen})
	})
	mux.HandleFunc("POST /api/news/seen", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ N int64 }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil || q.N < 1 {
			failed(w, &core.Error{Reason: "usage", Msg: "name the last one"})
			return
		}
		seen, err := from.Seen(r.Header.Get(loginHeader), q.N)
		if err != nil {
			failed(w, err)
			return
		}
		answer(w, map[string]any{"schema": 1, "seen": seen})
	})
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		answer(w, map[string]any{"schema": 1, "login": r.Header.Get(loginHeader), "host": core.LocalHostName(), "read_only": r.Header.Get(readOnlyHeader) != ""})
	})
	mux.HandleFunc("GET /", asset)
	return zipped(mux)
}

// doable are the operations of the page. An answer has a request of its own.
var doable = []string{"new-session", "new-window", "split", "run", "resize", "zoom", "swap", "move", "rename-window", "rename-session", "layout", "close", "hide", "undo",
	"prompt", "image", "stop", "start", "resume", "end"}

// quiet is how long nothing is sent before a sign of life. A page that gets
// none for longer says that the connection is lost.
const quiet = 10 * time.Second

// events starts a stream of server-sent events. What it returns sends one.
func events(w http.ResponseWriter) func(name string, v any) error {
	w.Header().Set("Content-Type", "text/event-stream")
	flush := http.NewResponseController(w)
	return func(name string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, "event: "+name+"\ndata: "+string(b)+"\n\n"); err != nil {
			return err
		}
		return flush.Flush()
	}
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func known(w http.ResponseWriter, host string) bool {
	if !hostRe.MatchString(host) {
		failed(w, &core.Error{Reason: "usage", Msg: "name a host"})
		return false
	}
	return true
}

// failed answers with the reason code and its words, which have the fix.
func failed(w http.ResponseWriter, err error) {
	reason, message := "error", err.Error()
	var e *core.Error
	if errors.As(err, &e) {
		reason, message = e.Reason, e.Msg
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(map[string]any{"schema": 1, "reason": reason, "message": core.VisibleControls(message)})
}

// reads writes what a browser opens to the read log. A page reads again
// while it is open: that is one line, and another after an hour.
type reads struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *reads) read(r *http.Request, kind, target string, err error) {
	result := "ok"
	if err != nil {
		result = "error"
		var e *core.Error
		if errors.As(err, &e) {
			result = e.Reason
		}
	}
	login := r.Header.Get(loginHeader)
	k := strings.Join([]string{login, kind, target, result}, " ")
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.last) > 5000 {
		clear(l.last)
	}
	if time.Since(l.last[k]) > time.Hour {
		l.last[k] = time.Now()
		record(login, kind, target, result)
	}
}

// recent keeps an answer for a second, so that several pages, or one that
// asks at each change, make one read.
type recent[T any] struct {
	mu sync.Mutex
	m  map[string]*kept[T]
}

type kept[T any] struct {
	mu  sync.Mutex
	at  time.Time
	v   T
	err error
}

func (r *recent[T]) get(key string, read func() (T, error)) (T, error) {
	r.mu.Lock()
	if r.m == nil || len(r.m) > 200 {
		r.m = map[string]*kept[T]{}
	}
	k := r.m[key]
	if k == nil {
		k = &kept[T]{}
		r.m[key] = k
	}
	r.mu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	if time.Since(k.at) > time.Second {
		k.v, k.err = read()
		k.at = time.Now()
	}
	return k.v, k.err
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

var types = map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2", ".txt": "text/plain; charset=utf-8", ".webmanifest": "application/manifest+json"}

// asset serves one file of the app. A browser asks each time whether it
// changed, so an update shows at the next visit.
func asset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	b, err := fs.ReadFile(app, "app/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	etag := ""
	if ext := path.Ext(name); ext != ".png" && ext != ".woff2" && takesZip(r) {
		b, etag = zippedFile(name, b), "-gz"
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Vary", "Accept-Encoding")
	sum := sha256.Sum256(b)
	w.Header().Set("Content-Type", types[path.Ext(name)])
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+etag+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}
