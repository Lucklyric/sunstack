package web

import (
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
