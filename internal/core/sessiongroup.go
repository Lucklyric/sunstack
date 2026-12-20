package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The list as a tool a caller shapes (sunstack sessions --group, --match,
// --fields): groups with counts, a plain text match that names the field it
// hit, and the row fields a caller picks. The core counts and reports; it
// never chooses among the hits.

// GroupKeys are the keys --group takes.
var GroupKeys = []string{"folder", "host", "team", "tool", "origin", "state", "day"}

// SessionFields are the row fields --fields takes.
var SessionFields = []string{"id", "name", "folder", "host", "tool", "origin", "state", "last_active", "reach", "team", "agent", "pane", "title", "last_prompt", "last_reply"}

// GroupDays is how far back --group shows groups unless --days, --since or
// --all says otherwise.
const GroupDays = 7

// SessionGroup is one row of --group: the values of the keys asked for
// (each present, empty when a session has none), the number of sessions,
// the counts by state and the newest activity. A folder is a place on one
// host, so a group by folder always carries its host.
type SessionGroup struct {
	Folder     *string        `json:"folder,omitempty"`
	Host       *string        `json:"host,omitempty"`
	Team       *string        `json:"team,omitempty"`
	Tool       *string        `json:"tool,omitempty"`
	Origin     *string        `json:"origin,omitempty"`
	State      *string        `json:"state,omitempty"`
	Day        *string        `json:"day,omitempty"` // UTC day of last_active
	Sessions   int            `json:"sessions"`
	States     map[string]int `json:"states"`
	LastActive string         `json:"last_active"`

	at time.Time
}

func (g *SessionGroup) field(key string) **string {
	switch key {
	case "folder":
		return &g.Folder
	case "host":
		return &g.Host
	case "team":
		return &g.Team
	case "tool":
		return &g.Tool
	case "origin":
		return &g.Origin
	case "state":
		return &g.State
	}
	return &g.Day
}

// id is the group's identity: the values of every key it carries.
func (g *SessionGroup) id() string {
	var b strings.Builder
	for _, k := range GroupKeys {
		if v := *g.field(k); v != nil {
			b.WriteString(k + "=" + *v)
		}
		b.WriteByte(0)
	}
	return b.String()
}

func (g *SessionGroup) busy() bool { return g.States["pending"]+g.States["active"] > 0 }

func (g *SessionGroup) time() time.Time {
	if g.at.IsZero() {
		g.at, _ = time.Parse("2006-01-02T15:04:05Z", g.LastActive)
	}
	return g.at
}

// GroupSessions counts rows by keys. A row's team and origin are the ones
// it carries.
func GroupSessions(rows []*Session, keys []string) []*SessionGroup {
	byID := map[string]*SessionGroup{}
	var out []*SessionGroup
	for _, s := range rows {
		at := s.at
		if at.IsZero() {
			at, _ = time.Parse("2006-01-02T15:04:05Z", s.LastActive)
		}
		g := &SessionGroup{Sessions: 1, States: map[string]int{s.State: 1}, LastActive: s.LastActive, at: at}
		origin := s.Origin
		if origin == "" {
			origin = s.origin
		}
		values := map[string]string{"folder": s.Folder, "host": s.Host, "team": s.Team, "tool": s.Tool, "origin": origin, "state": s.State, "day": at.UTC().Format("2006-01-02")}
		for _, k := range keys {
			v := values[k]
			*g.field(k) = &v
		}
		if g.Folder != nil && g.Host == nil {
			g.Host = &s.Host
		}
		id := g.id()
		if old := byID[id]; old != nil {
			old.add(g)
			continue
		}
		byID[id] = g
		out = append(out, g)
	}
	return out
}

func (g *SessionGroup) add(o *SessionGroup) {
	g.Sessions += o.Sessions
	for st, n := range o.States {
		g.States[st] += n
	}
	if o.time().After(g.time()) {
		g.at, g.LastActive = o.at, o.LastActive
	}
}

// ShapeGroups merges groups with the same key values, leaves out the ones
// whose newest activity is before since (older counts them; the zero time
// keeps all), sorts them (a group with a pending or active session first,
// then newest activity) and cuts them at limit (0: no limit).
func ShapeGroups(groups []*SessionGroup, since time.Time, limit int) (shown []*SessionGroup, older, cut int) {
	byID := map[string]*SessionGroup{}
	for _, g := range groups {
		if old := byID[g.id()]; old != nil {
			old.add(g)
			continue
		}
		byID[g.id()] = g
		shown = append(shown, g)
	}
	kept := shown[:0]
	for _, g := range shown {
		if !since.IsZero() && g.time().Before(since) {
			older++
			continue
		}
		kept = append(kept, g)
	}
	shown = kept
	sort.SliceStable(shown, func(i, j int) bool {
		a, b := shown[i], shown[j]
		if a.busy() != b.busy() {
			return a.busy()
		}
		if !a.time().Equal(b.time()) {
			return a.time().After(b.time())
		}
		return a.id() < b.id()
	})
	if limit > 0 && len(shown) > limit {
		cut = len(shown) - limit
		shown = shown[:limit]
	}
	if shown == nil {
		shown = []*SessionGroup{}
	}
	return shown, older, cut
}

// MatchRow names the first field of a row that holds text, in the order
// folder, name, team, title, with letter case ignored; "" when none does.
// It looks only at what the row carries.
func MatchRow(s *Session, text string) string {
	needle := strings.ToLower(text)
	for _, kv := range [][2]string{{"folder", s.Folder}, {"name", s.Name}, {"team", s.Team}, {"title", s.Title}} {
		if kv[1] != "" && strings.Contains(strings.ToLower(kv[1]), needle) {
			return kv[0]
		}
	}
	return ""
}

// folderKeeps is the folder filter on a path of another host: the folder
// itself, and with below what is under it. The paths are compared as
// written, since they are not on this host.
func folderKeeps(f SessionFilter, dir string) bool {
	if f.Folder == "" {
		return true
	}
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(f.Folder), filepath.Clean(dir))
	return err == nil && (rel == "." || f.Below && filepath.IsLocal(rel))
}

// groupText is the groups, one line each. A folder is printed under the
// nearest listed folder above it that has the same other key values.
func (l *SessionList) groupText(b *strings.Builder) {
	keys := l.GroupBy
	hostKey := slices.Contains(keys, "host")
	parent := map[*SessionGroup]*SessionGroup{}
	children := map[*SessionGroup][]*SessionGroup{}
	rest := func(g *SessionGroup) string {
		c := *g
		c.Folder = nil
		return c.id()
	}
	var roots []*SessionGroup
	for _, g := range l.Groups {
		if g.Folder != nil && *g.Folder != "" {
			for _, p := range l.Groups {
				if p == g || p.Folder == nil || *p.Folder == "" || rest(p) != rest(g) {
					continue
				}
				rel, err := filepath.Rel(*p.Folder, *g.Folder)
				if err != nil || rel == "." || !filepath.IsLocal(rel) {
					continue
				}
				if old := parent[g]; old == nil || len(*p.Folder) > len(*old.Folder) {
					parent[g] = p
				}
			}
		}
		if p := parent[g]; p != nil {
			children[p] = append(children[p], g)
		} else {
			roots = append(roots, g)
		}
	}
	type row struct{ label, rest string }
	var rows []row
	var walk func(g *SessionGroup, depth int)
	walk = func(g *SessionGroup, depth int) {
		var parts []string
		for _, k := range keys {
			v := **g.field(k)
			if k == "folder" {
				if p := parent[g]; p != nil {
					v, _ = filepath.Rel(*p.Folder, v)
				}
			}
			if v == "" {
				v = "(none)"
			}
			parts = append(parts, v)
		}
		var states []string
		for _, st := range SessionStates {
			if n := g.States[st[0]]; n > 0 {
				states = append(states, strconv.Itoa(n)+" "+st[0])
			}
		}
		tail := fmt.Sprintf("%4d  %s  %s", g.Sessions, g.LastActive, strings.Join(states, ", "))
		if !hostKey && g.Host != nil && *g.Host != l.Host {
			tail += "  on " + *g.Host
		}
		rows = append(rows, row{strings.Repeat("  ", depth) + strings.Join(parts, "  "), tail})
		for _, c := range children[g] {
			walk(c, depth+1)
		}
	}
	for _, g := range roots {
		walk(g, 0)
	}
	width := 0
	for _, r := range rows {
		if len(r.label) > width && len(r.label) <= 60 {
			width = len(r.label)
		}
	}
	for _, r := range rows {
		b.WriteString(pad(r.label, width) + " " + r.rest + "\n")
	}
}
