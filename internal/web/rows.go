package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// Row is one agent session on Activity. The web app and the tmux popup show
// these, so both have the same order and the same words.
type Row struct {
	Host    string `json:"host"`
	You     bool   `json:"you,omitempty"` // on the host that says it
	Session string `json:"session,omitempty"`
	Pane    string `json:"pane,omitempty"`
	Tool    string `json:"tool"`
	State   string `json:"state"`
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Sub     string `json:"sub"`             // the folder, the CLI and the host
	Place   string `json:"place,omitempty"` // said of its tmux pane, when there is something to say
	Folder  string `json:"folder,omitempty"`
	Where   string `json:"where,omitempty"` // tmux session:window.pane
	Active  string `json:"last_active,omitempty"`
	Since   string `json:"since,omitempty"` // it waits since then
	Pinned  int    `json:"pinned,omitempty"`

	at []string // its place on its host, to sort by
}

// Away is a host that is not connected.
type Away struct {
	Name     string `json:"name"`
	SeenAt   string `json:"seen_at,omitempty"`
	Sessions int    `json:"sessions"`
}

// arrange gives the sessions the names the user reads, and the rows.
func arrange(from *State) *State {
	s := *from
	s.Hosts, s.Rows = nil, []Row{}
	since := map[string]string{}
	for _, w := range s.Waiting {
		since[w.Host+" "+w.Session] = w.Since
	}
	for _, h := range from.Hosts {
		x := *h
		x.Sessions = slices.Clone(h.Sessions)
		s.Hosts = append(s.Hosts, &x)
		var rows []Row
		for i := range x.Sessions {
			o := &x.Sessions[i]
			folder := ""
			if o.Folder != "" {
				folder = filepath.Base(o.Folder)
			}
			// One with no name of its own is called after its folder: then
			// its title says more.
			o.Label, o.Detail = o.Name, strings.TrimPrefix(o.Title, folder+"/")
			if o.Detail != "" && o.Name == folder {
				o.Label, o.Detail = o.Detail, ""
			}
			if sameWords(strings.TrimPrefix(o.Detail, o.Team+"/"), o.Label) {
				o.Detail = ""
			}
			if x.State != "live" {
				continue
			}
			sub := cmp.Or(s.Tools[o.Tool], o.Tool)
			if len(from.Hosts) > 1 {
				sub += " on " + x.Name
			}
			if folder != "" {
				sub = folder + ", " + sub
			}
			rows = append(rows, Row{Host: x.Name, You: x.You, Session: o.ID, Pane: o.Pane, Tool: o.Tool, State: o.State, Name: o.Label, Title: o.Detail,
				Sub: sub, Place: placeOf(&x, o), Folder: o.Folder, Where: o.Where, Active: o.Active, Since: since[x.Name+" "+o.ID], Pinned: o.Pinned, at: atOf(o)})
		}
		slices.SortStableFunc(rows, func(a, b Row) int { return slices.Compare(a.at, b.at) })
		s.Rows = append(s.Rows, rows...)
	}
	if s.Hosts == nil {
		s.Hosts = []*Host{}
	}
	// The one order of every list: what waits, the longest wait first, what
	// the user pinned, as they pinned it, what works, by its place, which does
	// not change all the time, and what is idle, the most recent first.
	order := []string{"pending", "pinned", "active", "idle"}
	rank := func(r Row) int {
		if r.Pinned > 0 && r.State != "pending" {
			return 1
		}
		if i := slices.Index(order, r.State); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(s.Rows, func(a, b Row) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		switch {
		case rank(a) == 1:
			return cmp.Compare(a.Pinned, b.Pinned)
		case a.State == "pending":
			return strings.Compare(cmp.Or(a.Since, "9"), cmp.Or(b.Since, "9"))
		case a.State == "active":
			return 0
		}
		return strings.Compare(b.Active, a.Active)
	})
	return &s
}

// sameWords says that a and b differ in no letter and no digit: lead_docs and
// lead:docs.
func sameWords(a, b string) bool {
	return strings.EqualFold(notWordRe.ReplaceAllString(a, ""), notWordRe.ReplaceAllString(b, ""))
}

// atOf is a session's tmux session, window and pane. One with no pane is after
// them.
func atOf(s *Session) []string {
	name, rest, ok := strings.Cut(s.Where, ":")
	if s.Pane == "" || !ok {
		return []string{"1"}
	}
	win, pane, _ := strings.Cut(rest, ".")
	return []string{"0", name, fmt.Sprintf("%6s", win), fmt.Sprintf("%6s", pane)}
}

// placeOf says that a session has no tmux pane only when that is known: the
// host's panes were read, and it can be told what the session does.
func placeOf(h *Host, s *Session) string {
	switch {
	case s.Hidden != nil:
		return "hidden"
	case s.Pane != "":
		return ""
	case h.Panes == nil || s.State == "unknown":
		return "tmux pane not known"
	}
	return "no tmux pane"
}

// Kept is what the connector keeps for the popup, so that it opens at once.
// It has no question and no text of a conversation.
type Kept struct {
	Schema int    `json:"schema"`
	At     string `json:"at"`
	// Connector: it comes from one that runs, and not from a look of its own.
	Connector bool   `json:"connector"`
	Rows      []Row  `json:"rows"`
	Away      []Away `json:"away"`
}

// RowsPath is the file with them. Only the user can read it.
func RowsPath() string { return filepath.Join(core.Home(), "cache", "activity.json") }

// keptFor is how long the file holds without a new word: the connector
// writes it again after keepEvery, also when nothing changed.
const (
	keepEvery = 10 * time.Second
	keptFor   = 30 * time.Second
)

func keptOf(s *State, connector bool) *Kept {
	k := &Kept{Schema: 1, At: stamp(time.Now()), Connector: connector, Rows: arrange(s).Rows, Away: []Away{}}
	for _, h := range s.Hosts {
		if h.State != "live" {
			k.Away = append(k.Away, Away{h.Name, h.SeenAt, len(h.Sessions)})
		}
	}
	return k
}

func loadKept() *Kept {
	b, err := os.ReadFile(RowsPath())
	var k Kept
	if err != nil || json.Unmarshal(b, &k) != nil {
		return nil
	}
	if at, err := time.Parse(time.RFC3339, k.At); err != nil || time.Since(at) > keptFor {
		return nil
	}
	return &k
}

// waitedSince is when each session was first seen to wait, from who has
// followed them for longer than this reader.
func waitedSince() map[string]string {
	since := map[string]string{}
	if k := loadKept(); k != nil {
		for _, r := range k.Rows {
			if r.Since != "" {
				since[r.Host+" "+r.Session] = r.Since
			}
		}
	}
	if l, recent := hub.Waiting(time.Now()); recent {
		for _, s := range l.Sessions {
			since[s.Host+" "+s.Session] = s.Since
		}
	}
	return since
}

// KeepRows writes the rows at each change, for as long as the connector runs.
func KeepRows(logw io.Writer) {
	w, since := &hub.Watcher{}, waitedSince()
	var last [32]byte
	var wrote time.Time
	said := ""
	// A change ends the wait at once, on every host.
	for ; ; w.Rest(keepEvery) {
		here := hub.OrgHere()
		for ; here == nil; here = hub.OrgHere() {
			time.Sleep(hub.WatchEvery / 2) // it has not looked yet: that is not "no session"
		}
		w.Poll()
		s := stateOf(w, since, here)
		sum := s.news()
		if sum == last && time.Since(wrote) < keepEvery/2 {
			continue
		}
		last = sum
		b, err := json.Marshal(keptOf(s, true))
		if err == nil {
			err = core.WriteFile(RowsPath(), append(b, '\n'), 0o600)
		}
		wrote = time.Now()
		if err != nil && err.Error() != said {
			said = err.Error()
			fmt.Fprintf(logw, "%s activity: the rows are not kept: %v\n", stamp(wrote), err)
		}
	}
}

// RowsNow is a look of this process, for when no connector keeps the rows:
// it takes as long as sunstack org. Other hosts are as last heard from.
func RowsNow() *Kept {
	o := core.BuildOrg()
	core.PatchOrg(o)
	if _, err := core.HostPanes(); err == nil && o.Panes == nil {
		o.Panes = []core.SeenPane{} // it was asked, and has none
	}
	s, since := stateOf(nil, nil, o), waitedSince()
	for _, h := range s.Hosts {
		for _, x := range h.Sessions {
			if at := since[h.Name+" "+x.ID]; at != "" && x.State == "pending" {
				s.Waiting = append(s.Waiting, Waiting{h.Name, x.ID, at})
			}
		}
	}
	return keptOf(s, false)
}

// Question is what a session waits with, short, for the popup. End is the
// end of its screen, when the question cannot be read.
type Question struct {
	Session string   `json:"session,omitempty"`
	Pane    string   `json:"pane,omitempty"`
	Title   string   `json:"title,omitempty"`
	About   string   `json:"about,omitempty"`
	Choices []string `json:"choices,omitempty"`
	End     []string `json:"end,omitempty"`
	Why     string   `json:"why,omitempty"`
}

// Offer is what the last reply of an idle session on this host lets the user
// choose, for the popup. It is in no file.
type Offer struct {
	Session string               `json:"session"`
	Pane    string               `json:"pane"`
	Options []core.OfferedOption `json:"options"`
}

// Offers reads the replies of this host's idle sessions now.
func Offers() []Offer {
	k := loadKept()
	if k == nil {
		k = RowsNow()
	}
	out := []Offer{}
	for _, r := range k.Rows {
		if !r.You || r.State != "idle" || r.Session == "" || r.Pane == "" {
			continue
		}
		if all := core.OfferedOptions(r.Session); len(all) > 0 {
			out = append(out, Offer{r.Session, r.Pane, all})
		}
	}
	return out
}

// Questions reads the questions of a host from its screens now.
func Questions(host string) ([]Question, error) {
	asks, err := Here{}.Asks(host)
	if err != nil {
		return nil, err
	}
	out := []Question{}
	for _, a := range asks {
		q := Question{Session: a.Session, Pane: a.Pane, Why: a.Why}
		if a.Ask != nil {
			q.Title, q.About = a.Ask.Title, a.Ask.About
			for _, c := range a.Ask.Choices {
				q.Choices = append(q.Choices, c.Text)
			}
		} else if a.Pane != "" {
			q.End = endOf(host, a.Pane)
		}
		out = append(out, q)
	}
	return out, nil
}

var (
	colorRe = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	wordRe  = regexp.MustCompile(`[\pL\pN]`)

	notWordRe = regexp.MustCompile(`[^\pL\pN]+`)
)

// endOf is the last lines with words on a pane's screen.
func endOf(host, pane string) (end []string) {
	stop := make(chan struct{})
	done := sync.OnceFunc(func() { close(stop) })
	late := time.AfterFunc(endWait, done)
	defer late.Stop()
	_ = Here{}.View(stop, host, pane, func(screen string) error {
		for _, l := range strings.Split(colorRe.ReplaceAllString(screen, ""), "\n") {
			if wordRe.MatchString(l) {
				end = append(end, strings.TrimSpace(l))
			}
		}
		end = end[max(0, len(end)-3):]
		done()
		return errRead
	})
	return end
}

const endWait = 5 * time.Second

var errRead = errors.New("read")
