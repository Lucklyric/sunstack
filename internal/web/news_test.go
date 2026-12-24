package web

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// What happened is kept over a restart, with an end to it, and each login
// has its own mark of what it has seen.
func TestNewsKept(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	var f newsFeed
	old := News{At: stamp(time.Now().Add(-newsAge - time.Hour)), Event: "gone", Name: "old"}
	if err := f.add(old, old); err != nil {
		t.Fatal(err)
	}
	for range 3 * newsMost / 100 {
		var ns []News
		for range 100 {
			ns = append(ns, News{At: stamp(time.Now()), Event: "turn_ended", Host: "kite", Name: "billing"})
		}
		if err := f.add(ns...); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(newsPath())
	if n := strings.Count(string(b), "\n"); n > 2*newsMost || strings.Contains(string(b), `"old"`) {
		t.Errorf("%d lines are kept", n)
	}
	var again newsFeed // after a restart
	last := again.last()
	if last != 3*newsMost+2 || last != f.last() {
		t.Errorf("the count goes on from %d, not %d", last, f.last())
	}
	p := again.page(0)
	if q := again.page(p[len(p)-1].N); len(p) != newsPage || len(q) != newsPage || p[0].N != last || q[0].N != p[len(p)-1].N-1 {
		t.Errorf("pages: %d %d", len(p), len(q))
	}
	for _, c := range []struct {
		login      string
		upTo, want int64
	}{{"ana@example.com", 7, 7}, {"Ana@example.com", 0, 7}, {"ana@example.com", 3, 7}, {"ben@example.com", 0, 0}} {
		if n, err := seenBy(c.login, c.upTo); n != c.want || err != nil {
			t.Errorf("%s has seen %d (%v), want %d", c.login, n, err, c.want)
		}
	}
	if fi, err := os.Stat(newsPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi, err)
	}
}

// Which changes are news, and that a session that closed with its pane is
// told once.
func TestNewsOf(t *testing.T) {
	change := func(event string) core.Change {
		return core.Change{Event: event, Host: "kite", At: "2026-12-01T10:00:00Z", SeenSession: core.SeenSession{ID: "s", Folder: "/work/billing"}}
	}
	got := newsOf([]core.Change{change("turn_started"), change("gone"), change("unclear")},
		[]core.PaneChange{{Event: "pane_closed", SeenPane: core.SeenPane{Pane: "%1", Session: "s"}}, {Event: "pane_opened"}, {Event: "pane_closed", At: "2026-12-01T10:00:01Z", SeenPane: core.SeenPane{Pane: "%2", Command: "npm"}}},
		[]*core.HostChange{{Event: "host_lost", Host: "kite", Reason: "no_contact", At: "2026-12-01T09:00:00Z"}})
	var said []string
	for _, n := range got {
		said = append(said, n.Event+" "+n.Name)
	}
	if s := strings.Join(said, ", "); s != "host_lost , gone billing, pane_closed npm" {
		t.Errorf("the news: %s", s)
	}
}
