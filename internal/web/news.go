package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// News is one thing that happened. It has no title and no text of a
// conversation: a CLI writes a title from what is said.
type News struct {
	N       int64  `json:"n"` // counts up
	At      string `json:"at"`
	Event   string `json:"event"` // a kind of core.ChangeKinds or PaneKinds, host_lost, host_back, or not_watched
	Host    string `json:"host,omitempty"`
	Session string `json:"session,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Name    string `json:"name,omitempty"` // the label it has from Sunstack, else its folder's name
	Pane    string `json:"pane,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Since: not_watched is a time in which no connector looked.
	Since string `json:"since,omitempty"`
}

// newsKinds are the ones a user wants to hear of. A turn that starts is not.
var newsKinds = []string{"needs_user", "answered", "at_prompt", "turn_ended", "appeared", "gone"}

const (
	newsMost = 2000
	newsAge  = 14 * 24 * time.Hour
	newsPage = 100
	newsGap  = 2 * time.Minute // a restart that is shorter is not told
)

// newsFeed keeps what happened, in log/news.jsonl.
type newsFeed struct {
	mu    sync.Mutex
	list  []News // the oldest first
	lines int    // in the file
	ready bool
}

var feed newsFeed

func newsPath() string { return filepath.Join(core.Home(), "log", "news.jsonl") }
func seenPath() string { return filepath.Join(core.Home(), "news-seen.json") }

func (f *newsFeed) load() {
	if f.ready {
		return
	}
	f.ready = true
	b, _ := os.ReadFile(newsPath())
	for l := range bytes.Lines(b) {
		var n News
		if f.lines++; json.Unmarshal(l, &n) == nil && n.N > 0 {
			f.list = append(f.list, n)
		}
	}
}

func (f *newsFeed) add(ns ...News) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	var out []byte
	for _, n := range ns {
		if n.N = 1; len(f.list) > 0 {
			n.N = f.list[len(f.list)-1].N + 1
		}
		f.list = append(f.list, n)
		b, _ := json.Marshal(n)
		out = append(append(out, b...), '\n')
	}
	old := stamp(time.Now().Add(-newsAge))
	first := max(0, len(f.list)-newsMost)
	for first < len(f.list)-1 && f.list[first].At < old {
		first++ // the last one stays: the count goes on from it
	}
	f.list = f.list[first:]
	if f.lines += len(ns); f.lines > 2*newsMost || first > newsMost/4 {
		out = nil
		for _, n := range f.list {
			b, _ := json.Marshal(n)
			out = append(append(out, b...), '\n')
		}
		f.lines = len(f.list)
		return core.WriteFile(newsPath(), out, 0o600)
	}
	if err := os.MkdirAll(filepath.Dir(newsPath()), 0o700); err != nil {
		return err
	}
	w, err := os.OpenFile(newsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return cmp.Or(err, w.Close())
}

func (f *newsFeed) last() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.load(); len(f.list) == 0 {
		return 0
	}
	return f.list[len(f.list)-1].N
}

// page is the newest first, before one of them when before is not 0.
func (f *newsFeed) page(before int64) []News {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.load()
	out := []News{}
	for i := len(f.list) - 1; i >= 0 && len(out) < newsPage; i-- {
		if before == 0 || f.list[i].N < before {
			out = append(out, f.list[i])
		}
	}
	return out
}

var seenMu sync.Mutex

// seenBy is the last one that a login has looked at. upTo sets it.
func seenBy(login string, upTo int64) (int64, error) {
	seenMu.Lock()
	defer seenMu.Unlock()
	all := map[string]int64{}
	if b, err := os.ReadFile(seenPath()); err == nil {
		_ = json.Unmarshal(b, &all)
	}
	login = strings.ToLower(login)
	if upTo <= all[login] {
		return all[login], nil
	}
	all[login] = upTo
	b, _ := json.Marshal(all)
	return upTo, core.WriteFile(seenPath(), append(b, '\n'), 0o600)
}

// follow writes down what happens on every host, also while no page is open,
// until the app is turned off.
func (f *newsFeed) follow(ctx context.Context, logw io.Writer) {
	w := &hub.Watcher{History: true}
	w.Poll() // how things stand is no news
	if at, err := time.Parse(time.RFC3339, watchedUntil()); err == nil && time.Since(at) > newsGap {
		_ = f.add(News{At: stamp(time.Now()), Event: "not_watched", Since: stamp(at)})
	}
	said := ""
	var noted time.Time
	for ; ctx.Err() == nil; w.Rest(hub.WatchEvery) {
		if time.Since(noted) > newsGap/2 { // for the next start
			noted = time.Now()
			_ = core.WriteFile(watchedPath(), []byte(stamp(noted)+"\n"), 0o600)
		}
		changes, panes, hosts := w.Poll()
		ns := newsOf(changes, panes, hosts)
		if len(ns) == 0 {
			continue
		}
		if err := f.add(ns...); err != nil && err.Error() != said {
			said = err.Error()
			fmt.Fprintf(logw, "%s web: the news are not kept: %v\n", stamp(time.Now()), err)
		}
	}
}

func watchedPath() string { return filepath.Join(core.Home(), "cache", "news-watched") }

func watchedUntil() string {
	b, _ := os.ReadFile(watchedPath())
	return strings.TrimSpace(string(b))
}

func newsOf(changes []core.Change, panes []core.PaneChange, hosts []*core.HostChange) (ns []News) {
	for _, c := range changes {
		if c.SeenSession.Headless() || !slices.Contains(newsKinds, c.Event) {
			continue
		}
		name, _, _ := strings.Cut(c.Label, "@")
		n := News{At: c.At, Event: c.Event, Host: c.Host, Session: c.ID, Tool: c.Tool, Name: cmp.Or(name, filepath.Base(c.Folder))}
		n.Pane, _ = c.Place()
		ns = append(ns, n)
	}
	for _, p := range panes {
		if p.Event == "pane_closed" && p.Session == "" { // of one with a session, its end is told
			ns = append(ns, News{At: p.At, Event: p.Event, Host: p.Host, Pane: p.Pane, Name: cmp.Or(p.Command, p.Pane)})
		}
	}
	for _, h := range hosts {
		ns = append(ns, News{At: h.At, Event: h.Event, Host: h.Host, Reason: h.Reason})
	}
	slices.SortStableFunc(ns, func(a, b News) int { return strings.Compare(a.At, b.At) })
	return ns
}
