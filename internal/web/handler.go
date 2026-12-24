package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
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
	live := &states{from: from}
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
				if out("", nil) != nil {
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
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		answer(w, map[string]any{"schema": 1, "login": r.Header.Get(loginHeader), "host": core.LocalHostName()})
	})
	mux.HandleFunc("GET /", asset)
	return mux
}

// quiet is how long nothing is sent before a sign of life. A page that gets
// none for longer says that the connection is lost.
const quiet = 10 * time.Second

// events starts a stream of server-sent events. What it returns sends one,
// or a comment when it has no name.
func events(w http.ResponseWriter) func(name string, v any) error {
	w.Header().Set("Content-Type", "text/event-stream")
	flush := http.NewResponseController(w)
	return func(name string, v any) error {
		text := ": still here\n\n"
		if name != "" {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			text = "event: " + name + "\ndata: " + string(b) + "\n\n"
		}
		if _, err := io.WriteString(w, text); err != nil {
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

var types = map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".png": "image/png", ".webmanifest": "application/manifest+json"}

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
	sum := sha256.Sum256(b)
	w.Header().Set("Content-Type", types[path.Ext(name)])
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}
