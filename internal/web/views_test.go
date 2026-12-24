package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// counted is a source whose panes count how often they are followed.
type counted struct {
	Here
	began, ended atomic.Int32
	news         chan string
}

func (c *counted) View(stop <-chan struct{}, _, pane string, show func(string) error) error {
	c.began.Add(1)
	defer c.ended.Add(1)
	if pane == "%9" {
		return &core.Error{Reason: "no_pane", Msg: "pane %9 is gone"}
	}
	_ = show("first")
	for {
		select {
		case <-stop:
			return nil
		case s := <-c.news:
			_ = show(s)
		}
	}
}

// Two pages that show one pane share one reader. It goes on for a moment
// after the last has left, and then ends.
func TestOneReader(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	was := viewLinger
	viewLinger = 300 * time.Millisecond
	defer func() { viewLinger = was }()
	c := &counted{news: make(chan string)}
	s := httptest.NewServer(Handler(c))
	defer s.Close()
	open := func(at string) (next func() screen, leave func()) {
		ctx, cancel := context.WithCancel(context.Background())
		q, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/api/view?"+at, nil)
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(res.Body)
		return func() screen {
			t.Helper()
			for lines.Scan() {
				var v screen
				if b, ok := strings.CutPrefix(lines.Text(), "data: {"); ok && json.Unmarshal([]byte("{"+b), &v) == nil {
					return v
				}
			}
			t.Fatal("the stream ended")
			return screen{}
		}, func() { cancel(); res.Body.Close() }
	}
	a, leaveA := open("at=kite:%251&at=kite:%259")
	first, second := a(), a()
	if first.Pane == "%9" {
		first, second = second, first
	}
	if first.Text != "first" || second.Reason != "no_pane" || second.Message == "" {
		t.Errorf("a page's panes: %+v %+v", first, second)
	}
	b, leaveB := open("at=kite:%251")
	if v := b(); v.Text != "first" {
		t.Errorf("a second page has not what is there: %+v", v)
	}
	c.news <- "second"
	if x, y := a(), b(); x.Text != "second" || y.Text != "second" {
		t.Errorf("a change: %+v %+v", x, y)
	}
	if n := c.began.Load(); n != 2 { // %1 once, %9 once
		t.Errorf("%d readers for two panes", n)
	}
	leaveA()
	leaveB()
	time.Sleep(100 * time.Millisecond)
	again, leave := open("at=kite:%251") // it comes back at once
	if v := again(); v.Text != "second" || c.began.Load() != 2 {
		t.Errorf("back within the moment: %+v, %d readers", v, c.began.Load())
	}
	leave()
	for i := 0; c.ended.Load() != 2; i++ {
		if i > 50 {
			t.Fatal("the reader goes on with no page")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, bad := range []string{"", "at=kite", "at=kite:1", "at=kite:%25x", strings.Repeat("&at=kite:%251", 9)} {
		if code, _, _ := ask(t, s.URL+"/api/view?"+bad, "GET"); code != 409 {
			t.Errorf("%q: %d", bad, code)
		}
	}
}
