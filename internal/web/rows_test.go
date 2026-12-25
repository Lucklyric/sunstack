package web

import (
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A session with no pane is said to have none only when that is known.
func TestPlaceOf(t *testing.T) {
	read := []core.SeenPane{}
	for _, c := range []struct {
		panes []core.SeenPane
		s     Session
		want  string
	}{
		{read, Session{State: "idle"}, "no tmux pane"},
		{nil, Session{State: "idle"}, "tmux pane not known"},
		{read, Session{State: "unknown"}, "tmux pane not known"},
		{nil, Session{State: "idle", Pane: "%1"}, ""},
		{read, Session{State: "idle", Pane: "%1", Hidden: &core.HiddenPane{}}, "hidden"},
	} {
		s := arrange(&State{Hosts: []*Host{{Name: "kite", State: "live", Panes: c.panes, Sessions: []Session{c.s}}}})
		if got := s.Rows[0].Place; got != c.want {
			t.Errorf("%+v with panes %v: %q, want %q", c.s, c.panes, got, c.want)
		}
	}
}

// The order of every list: the longest wait, then what works, by its place
// however often it does something, then the latest.
func TestOrder(t *testing.T) {
	one := func(id, state, where, active string) Session {
		s := Session{ID: id, State: state, Where: where, Active: active}
		if where != "" {
			s.Pane = "%" + id
		}
		return s
	}
	got := func(now string) string {
		s := arrange(&State{Waiting: []Waiting{{"kite", "waits-long", "2026-01-01T08:00:00Z"}, {"studio", "waits", "2026-01-01T09:00:00Z"}}, Hosts: []*Host{
			{Name: "studio", State: "live", Sessions: []Session{
				one("a-no-pane", "active", "", now), one("b-shop", "active", "shop:0.0", "1"), one("c-tenth", "active", "billing:10.0", now), one("d-second", "active", "billing:2.1", "2"), one("e-first", "active", "billing:2.0", "1"),
				one("idle-old", "idle", "billing:0.0", "1"), one("idle", "idle", "shop:4.0", "5"), one("waits", "pending", "shop:1.0", "9"),
			}},
			{Name: "kite", State: "live", Sessions: []Session{one("on-kite", "active", "a:0.0", now), one("waits-long", "pending", "office:1.0", "1"), one("not-known", "unknown", "office:2.0", "9")}},
		}})
		var ids []string
		for _, r := range s.Rows {
			ids = append(ids, r.Session)
		}
		return strings.Join(ids, " ")
	}
	const want = "waits-long waits e-first d-second c-tenth b-shop a-no-pane on-kite idle idle-old not-known"
	for _, now := range []string{"0", "9"} {
		if g := got(now); g != want {
			t.Errorf("%s\nwant %s", g, want)
		}
	}
}
