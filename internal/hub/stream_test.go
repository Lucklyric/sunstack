package hub

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A stream opens only between the two pinned keys and for one ID: a hub that
// puts itself in between, or joins two different streams, gets nothing.
func TestStreamKeys(t *testing.T) {
	dir := t.TempDir()
	keys := func(name string) *Keys {
		t.Setenv("SUNSTACK_HOME", filepath.Join(dir, name))
		k, err := LoadKeys()
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	a, b, other := keys("a"), keys("b"), keys("other")
	one, two := newStreamID(), newStreamID()
	for _, c := range []struct {
		what         string
		asker, asked *Keys // who really is at each end
		idA, idB     string
		ok           bool
	}{
		{"the two hosts", a, b, one, one, true},
		{"another host answers", a, other, one, one, false},
		{"another host asks", other, b, one, one, false},
		{"two streams joined", a, b, one, two, false},
	} {
		x, y := net.Pipe()
		got := make(chan error, 1)
		go func() {
			conf, _ := streamTLS(c.asked, a.Public(), c.idB)
			w, err := newWire(y, conf, true, 3*time.Second)
			if err == nil {
				err = w.send(frameOpened, []byte("hello"))
			}
			got <- err
		}()
		conf, err := streamTLS(c.asker, b.Public(), c.idA)
		if err != nil {
			t.Fatal(err)
		}
		w, err := newWire(x, conf, false, 3*time.Second)
		if err == nil {
			_, _, err = w.next() // in TLS 1.3 the client may be told no only now
		}
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.what, err)
		}
		x.Close()
		if err := <-got; (err == nil) != c.ok {
			t.Errorf("%s, the asked side: %v", c.what, err)
		}
	}
}

// The asked host checks for itself that the user asks: a host that lets an
// agent's request through gets a no, and the no is logged.
func TestTerminalForUserOnly(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	for _, op := range []*core.OpInfo{nil, {V: 1, By: "agent", Basis: "user"}, {V: 1, By: "agent:unknown", Basis: "user"}} {
		jb := job{mail: &Mail{ID: "m1", FromHost: "aaaaaaaaaaaaaaaa"}, from: &Pin{Name: "kite"}, op: op}
		if end := serveTerminal(nil, jb, StreamAsk{Target: "%1", Cols: 80, Rows: 24}); end.Reason != "user_only" {
			t.Errorf("a terminal for %+v: %+v", op, end)
		}
		if end := serveFollow(nil, jb, StreamAsk{Target: "%1"}); end.Reason != "user_only" {
			t.Errorf("a live view for %+v: %+v", op, end)
		}
	}
	if l := core.ReadOpLog(time.Time{}); len(l.Lines) != 3 || l.Lines[0].Result != "user_only" || l.Lines[0].Op != "terminal" {
		t.Errorf("the log: %+v", l.Lines)
	}
}

// The other host has no line of a terminal over SSH, and that is no finding.
func TestReviewLeavesSSHOut(t *testing.T) {
	at := "2026-12-01T10:00:00Z"
	lines := func(path string) []core.OpLine {
		l := core.OpLine{At: at, Event: "begin", OpID: "o-" + path, Side: "asked", FromHost: "demo", Host: "kite", Op: "terminal", Path: path}
		e := l
		e.Event, e.Result = "end", "ok"
		return []core.OpLine{l, e}
	}
	mine := &core.Review{Host: "demo", Ops: core.OpLog{Starts: "2026-11-01T10:00:00Z", Lines: append(lines("ssh"), lines("stream")...)}}
	other := &core.Review{Host: "kite", Ops: core.OpLog{Starts: "2026-11-01T10:00:00Z"}}
	compare(mine, other, &ReviewSource{NotComparable: map[string]int{}})
	if len(mine.Findings) != 1 || mine.Findings[0].OpID != "o-stream" {
		t.Errorf("findings: %+v", mine.Findings)
	}
}
