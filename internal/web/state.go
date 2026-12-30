package web

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// State is everything the lists show: each host with its sessions and panes,
// and what waits for the user.
type State struct {
	Schema  int               `json:"schema"`
	At      string            `json:"at"`
	Host    string            `json:"host"`   // where the app runs
	Tools   map[string]string `json:"tools"`  // each CLI's name as the user reads it
	Starts  []string          `json:"starts"` // the CLIs that can be started and written to
	Images  []string          `json:"images"` // those that read pictures in a message
	Hosts   []*Host           `json:"hosts"`
	Waiting []Waiting         `json:"waiting"` // the longest wait first
	News    int64             `json:"news"`    // the number of the newest thing that happened
	Rows    []Row             `json:"rows"`    // Activity, in its order
}

// Host is one host of the org.
type Host struct {
	Name string `json:"name"`
	You  bool   `json:"you,omitempty"` // the one the app runs on
	// State: live, stale, offline or not synced yet. What a host that is not
	// live shows is from SeenAt.
	State    string          `json:"state"`
	SeenAt   string          `json:"seen_at,omitempty"`
	Version  string          `json:"version,omitempty"`
	Sessions []Session       `json:"sessions"`
	Panes    []core.SeenPane `json:"panes"` // null: not known
	Notes    []string        `json:"notes,omitempty"`
}

// Session is one agent session.
type Session struct {
	ID     string           `json:"id,omitempty"`
	Tool   string           `json:"tool"`
	Name   string           `json:"name"`             // the label it has from Sunstack, else its folder's name
	Title  string           `json:"title,omitempty"`  // the CLI's own name for it
	Label  string           `json:"label"`            // what the lists call it, and
	Detail string           `json:"detail,omitempty"` // what they say beside that: set by arrange
	State  string           `json:"state"`            // pending, active, idle or unknown (core.SessionStates)
	Folder string           `json:"folder,omitempty"`
	Team   string           `json:"team,omitempty"`
	Pane   string           `json:"pane,omitempty"`
	Where  string           `json:"where,omitempty"`
	Hidden *core.HiddenPane `json:"hidden,omitempty"`
	Active string           `json:"last_active,omitempty"`
	// Background: idle, and a command it started still runs (it ends with it).
	Background bool `json:"background,omitempty"`
	// Pinned: the user keeps it on top. Its place among those of its host.
	Pinned int `json:"pinned,omitempty"`
}

// Waiting is one session that waits for the user, and since when it was seen.
type Waiting struct {
	Host    string `json:"host"`
	Session string `json:"session"`
	Since   string `json:"since"`
}

// Source is what the app shows. Here is the real one.
type Source interface {
	// States calls show with the state now and at each change, until stop.
	States(stop <-chan struct{}, show func(*State))
	// Panes are a host's tmux panes with the names, sizes and places that a
	// state does not have: a CLI can write a window's name from what is said.
	Panes(host string) ([]*core.TmuxPane, error)
	// Chat is the last prompts and replies of a session.
	Chat(host, session string, turns int) (*core.SessionTurns, error)
	// View calls show with a pane's screen, text and colors only, now and
	// each time it changed, until stop or until it cannot be followed.
	View(stop <-chan struct{}, host, pane string, show func(screen string) error) error
	// Asks are the questions of a host's waiting sessions.
	Asks(host string) ([]core.PaneAsked, error)
	// Do is one thing that the user does: an answer, or an operation on a
	// pane or a session. The host that has it checks it itself.
	Do(host, login string, r core.PaneRequest) (*core.PaneResult, error)
	// Terminal opens a pane's tmux for the user to type in.
	Terminal(host, login string, a hub.StreamAsk) (hub.Terminal, *core.ViewPane, error)
	// Pin keeps a session on top of the lists, or no more.
	Pin(host, session string, on bool) error
	// News is what happened, the newest first, before one when it is not 0.
	// Seen is the last that a login has looked at; upTo sets it.
	News(before int64) []News
	Seen(login string, upTo int64) (int64, error)
}

// Here is this host's connector and what it knows of the org.
type Here struct{}

// States asks no host and scans nothing that the connector does not: it
// reads what the connector knows, and wakes when that changes.
func (Here) States(stop <-chan struct{}, show func(*State)) {
	w, since := &hub.Watcher{}, waitedSince()
	for {
		w.Poll()
		show(stateNow(w, since))
		select {
		case <-stop:
			return
		default:
		}
		w.Rest(hub.WatchEvery)
	}
}

// Panes asks the host itself, by the read that sunstack peek uses.
func (Here) Panes(host string) ([]*core.TmuxPane, error) {
	if host == core.LocalHostName() {
		return core.HostPanes()
	}
	var ps []*core.TmuxPane
	return ps, hub.PaneRead(host, hub.PaneAsk{Read: "panes"}, &ps)
}

// Asks reads the questions as they are on the screens now.
func (Here) Asks(host string) ([]core.PaneAsked, error) {
	if host == core.LocalHostName() {
		return core.HostAsks(), nil
	}
	var as []core.PaneAsked
	return as, hub.PaneRead(host, hub.PaneAsk{Read: "asks"}, &as)
}

func (Here) Terminal(host, login string, a hub.StreamAsk) (hub.Terminal, *core.ViewPane, error) {
	return hub.UserTerminal(host, login, a)
}

func (Here) Do(host, login string, r core.PaneRequest) (*core.PaneResult, error) {
	return hub.UserDo(host, login, r)
}

func (Here) News(before int64) []News { return feed.page(before) }

func (Here) Seen(login string, upTo int64) (int64, error) { return seenBy(login, upTo) }

// Chat is what sunstack session --chat reads, for every CLI.
func (Here) Chat(host, session string, turns int) (*core.SessionTurns, error) {
	if host == core.LocalHostName() {
		return core.SessionRecent(session, turns)
	}
	return hub.SessionTurns(host, "chat", session, turns, 0, 0)
}

func stateNow(w *hub.Watcher, since map[string]string) *State {
	return stateOf(w, since, hub.OrgHere())
}

// stateOf is the state with here as what this host knows of itself. With no
// watcher it does not say what waits.
func stateOf(w *hub.Watcher, since map[string]string, here *core.Org) *State {
	now := time.Now()
	s := &State{Schema: 1, At: stamp(now), Host: core.LocalHostName(), Tools: map[string]string{}, Hosts: []*Host{}, Waiting: []Waiting{}, News: feed.last()}
	for _, c := range core.ListCLIs() {
		if s.Tools[c.Name] = c.Label; c.Supported {
			s.Starts = append(s.Starts, c.Name)
			if core.TakesImages(c.Name) {
				s.Images = append(s.Images, c.Name)
			}
		}
	}
	v := hub.LoadSeen(now)
	if v == nil { // in no org
		v = &hub.OrgView{Hosts: []*hub.HostView{{ID: core.ThisHost().ID, Name: s.Host, You: true, State: "live"}}}
	}
	pins, _, _ := readPins()
	for _, h := range v.Hosts {
		o := h.Org
		if h.You {
			o = here
		}
		x := hostOf(h, o, pins[h.ID])
		if !h.You && o != nil {
			x.SeenAt = stamp(now.Add(-max(h.ContactAge, 0)))
		}
		s.Hosts = append(s.Hosts, x)
	}
	if w == nil {
		return s
	}
	for _, x := range hub.WaitingNow(w, since).Sessions {
		s.Waiting = append(s.Waiting, Waiting{x.Host, x.Session, x.Since})
	}
	return s
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func hostOf(h *hub.HostView, o *core.Org, pins []pin) *Host {
	x := &Host{Name: h.Name, You: h.You, State: h.State, Version: h.Version, Sessions: []Session{}}
	if o == nil {
		return x
	}
	x.Notes, x.Panes = o.Notes, o.Panes
	here := sessionIDs(o)
	eachSession(o, func(s *core.HostSession, team string) {
		name, _, _ := strings.Cut(s.Label, "@")
		name = cmp.Or(name, filepath.Base(s.Cwd))
		title := s.Name
		if title == name || title == s.Label {
			title = ""
		}
		x.Sessions = append(x.Sessions, Session{ID: s.SessionID, Tool: s.Tool, Name: name, Title: title, State: core.StateOf(s.Status), Folder: s.Cwd, Team: team,
			Pane: s.Pane, Where: s.Where, Hidden: s.Hidden, Active: s.Activity.LastActive, Background: s.BackgroundCommand, Pinned: pinned(pins, here, s)})
	})
	slices.SortStableFunc(x.Sessions, func(a, b Session) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return x
}

// news is what a page is sent again for: not the time, and not how long ago
// a host was heard from while it is live.
func (s *State) news() [32]byte {
	c := *s
	c.At, c.Hosts = "", nil
	for _, h := range s.Hosts {
		x := *h
		if x.State == "live" {
			x.SeenAt = ""
		}
		c.Hosts = append(c.Hosts, &x)
	}
	b, _ := json.Marshal(c)
	return sha256.Sum256(b)
}

// states runs the source while a page is open, once for all pages.
type states struct {
	from Source

	mu   sync.Mutex
	open map[chan *State]bool
	last *State
	sum  [32]byte
	stop chan struct{}
}

// sendMost is how often a page is sent a new state at most.
const sendMost = 500 * time.Millisecond

// join gives the state now, when it is known, and each later one. A page
// that is slow gets only the newest.
func (st *states) join() (news chan *State, leave func()) {
	news = make(chan *State, 1)
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.open) == 0 {
		st.open, st.last, st.stop = map[chan *State]bool{}, nil, make(chan struct{})
		stop := st.stop
		go st.from.States(stop, func(s *State) { st.show(stop, s) })
	}
	st.open[news] = true
	if st.last != nil {
		news <- st.last
	}
	return news, func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		if delete(st.open, news); len(st.open) == 0 {
			close(st.stop)
		}
	}
}

func (st *states) show(stop chan struct{}, s *State) {
	s = arrange(s)
	sum := s.news()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.stop != stop || st.last != nil && sum == st.sum {
		return
	}
	st.last, st.sum = s, sum
	for c := range st.open {
		select {
		case <-c: // not taken yet: the new one is instead of it
		default:
		}
		c <- s
	}
}
