package web

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// View follows a pane as sunstack peek --follow does, until stop. It takes
// no keys and attaches nothing to tmux. Claim tokens are hidden.
func (Here) View(stop <-chan struct{}, host, pane string, show func(screen string) error) error {
	if host == core.LocalHostName() {
		v, err := core.FindView(nil, pane)
		if err != nil {
			return err
		}
		return v.Follow(stop, func(b []byte) error { return show(core.HideTokens(string(b))) })
	}
	if way, err := hub.WayTo(host); err == nil && way.SSH != "" {
		return &core.Error{Reason: way.Reason, Msg: "no live view of " + host + ": " + way.SSH}
	}
	r, err := hub.OpenStream(host, hub.StreamAsk{Mode: hub.ModeFollow, Target: pane}, core.NewOpInfo("user"))
	if err != nil {
		return err
	}
	defer r.End(nil)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			r.End(nil)
		case <-done:
		}
	}()
	var part []byte
	err = r.Copy(func(p []byte, whole bool) {
		if part = append(part, p...); len(part) > 8<<20 {
			part = nil
		}
		if whole {
			_ = show(core.HideTokens(core.VisibleScreen(part)))
			part = nil
		}
	})
	if errors.Is(err, hub.ErrLost) {
		err = &core.Error{Reason: "lost", Msg: "the connection to " + host + " was lost"}
	}
	return err
}

var (
	// viewLinger is how long a pane is still followed after the last page
	// has left: a page that changes what it shows comes back at once.
	viewLinger = 10 * time.Second // tests shorten it
)

const (
	viewsMost = 8  // on one page
	panesMost = 24 // followed at once, for all pages
)

// screen is what a page gets of a pane: its screen, or why there is none.
type screen struct {
	Host    string `json:"host"`
	Pane    string `json:"pane"`
	Text    string `json:"text,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// inbox holds the newest screen of each pane for one page.
type inbox struct {
	mu   sync.Mutex
	news map[string]screen
	bell chan struct{}
}

func (in *inbox) put(key string, s screen) {
	in.mu.Lock()
	in.news[key] = s
	in.mu.Unlock()
	select {
	case in.bell <- struct{}{}:
	default:
	}
}

func (in *inbox) take() map[string]screen {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := in.news
	in.news = map[string]screen{}
	return out
}

// views follows each pane once, for all pages that show it.
type views struct {
	from Source
	mu   sync.Mutex
	open map[string]*view
}

type view struct {
	pages map[*inbox]bool
	last  *screen
	stop  chan struct{}
	end   *time.Timer
}

func (vs *views) join(host, pane string, page *inbox) (leave func()) {
	key := host + ":" + pane
	vs.mu.Lock()
	defer vs.mu.Unlock()
	v := vs.open[key]
	if v == nil {
		if len(vs.open) >= panesMost {
			page.put(key, screen{Host: host, Pane: pane, Reason: "too_many", Message: "too many panes are open in browsers now"})
			return func() {}
		}
		v = &view{pages: map[*inbox]bool{}, stop: make(chan struct{})}
		vs.open[key] = v
		go vs.follow(key, v, host, pane)
	}
	if v.end != nil {
		v.end.Stop()
		v.end = nil
	}
	v.pages[page] = true
	if v.last != nil {
		page.put(key, *v.last)
	}
	return func() {
		vs.mu.Lock()
		defer vs.mu.Unlock()
		if delete(v.pages, page); len(v.pages) == 0 && vs.open[key] == v && v.end == nil {
			v.end = time.AfterFunc(viewLinger, func() {
				vs.mu.Lock()
				defer vs.mu.Unlock()
				if len(v.pages) == 0 && vs.open[key] == v {
					delete(vs.open, key)
					close(v.stop)
				}
			})
		}
	}
}

func (vs *views) follow(key string, v *view, host, pane string) {
	tell := func(s screen) {
		s.Host, s.Pane = host, pane
		vs.mu.Lock()
		defer vs.mu.Unlock()
		v.last = &s
		for p := range v.pages {
			p.put(key, s)
		}
	}
	err := vs.from.View(v.stop, host, pane, func(text string) error { tell(screen{Text: text}); return nil })
	s := screen{Reason: "ended", Message: "the pane is no longer shown"}
	var e *core.Error
	if errors.As(err, &e) {
		s.Reason, s.Message = e.Reason, core.VisibleControls(e.Msg)
	} else if err != nil {
		s.Reason, s.Message = "error", core.VisibleControls(err.Error())
	}
	vs.mu.Lock()
	if vs.open[key] == v { // the next page starts it anew
		delete(vs.open, key)
	}
	vs.mu.Unlock()
	tell(s)
}

var paneRe = regexp.MustCompile(`^%[0-9]{1,9}$`)

// serve sends the screens of the panes that a page names (at=<host>:<pane>),
// each when it changed. All share one connection: over plain HTTP a browser
// opens only six to a host.
func (vs *views) serve(w http.ResponseWriter, r *http.Request, log *reads) {
	at := r.URL.Query()["at"]
	if len(at) == 0 || len(at) > viewsMost {
		failed(w, &core.Error{Reason: "usage", Msg: "name 1 to 8 panes"})
		return
	}
	page := &inbox{news: map[string]screen{}, bell: make(chan struct{}, 1)}
	for _, a := range at {
		host, pane, _ := strings.Cut(a, ":")
		if !hostRe.MatchString(host) || !paneRe.MatchString(pane) {
			failed(w, &core.Error{Reason: "usage", Msg: "a pane is <host>:%12"})
			return
		}
		defer vs.join(host, pane, page)()
	}
	send := events(w)
	told := map[string]bool{}
	for {
		select {
		case <-page.bell:
			for key, s := range page.take() {
				if !told[key] {
					told[key] = true
					var err error
					if s.Reason != "" {
						err = &core.Error{Reason: s.Reason}
					}
					log.read(r, "follow", key, err)
				}
				if send("screen", s) != nil {
					return
				}
			}
		case <-time.After(quiet):
			if send("here", nil) != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}
