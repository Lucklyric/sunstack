//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/web"
)

// What the popup shows: the connector keeps the rows of both hosts, the same
// ones as the web app's and in their order, for the user only. The questions
// are read from the screens when it asks, and are in no file. With no
// connector its own look gives this host's.
func TestActivityRows(t *testing.T) {
	t.Parallel()
	here := startAsking(t, "claude", "claude-command-160x50@1")
	far := startAsking(t, "claude", "claude-choice-100x40@5")
	hub, _, _ := newOrgEnv(t, here.env)
	addr := hub.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.env = append(append(laptop.env, far.env...), "SUNSTACK_HOST_NAME=laptop", "SUNSTACK_MACHINE_NAME=laptop")
	laptop.join(t, hub, addr)
	laptop.connector(t)
	address := hub.webOn(t)
	file := hub.file("cache/activity.json")
	kept := func() (k web.Kept) {
		b, _ := os.ReadFile(file)
		_ = json.Unmarshal(b, &k)
		return k
	}
	soon(t, "both sessions at their prompt", func() bool {
		k := kept()
		return len(k.Rows) == 2 && !slices.ContainsFunc(k.Rows, func(r web.Row) bool { return r.State != "idle" || r.Pane == "" })
	})
	far.begin(t)
	soon(t, "the laptop's question", func() bool {
		r := kept().Rows
		return r[0].Host == "laptop" && r[0].State == "pending" && r[0].Since != ""
	})
	time.Sleep(1100 * time.Millisecond) // the times have whole seconds
	here.begin(t)
	soon(t, "both questions", func() bool {
		r := kept().Rows
		return r[0].State == "pending" && r[1].State == "pending" && r[1].Since != ""
	})
	k := kept()
	a, b := k.Rows[0], k.Rows[1]
	if !k.Connector || a.Session != far.sid || a.You || a.Pane != far.pane || b.Session != here.sid || !b.You || b.Pane != here.pane || a.Since >= b.Since {
		t.Errorf("the longest wait is not first: %+v", k)
	}
	if a.Sub != "kite, Claude Code on laptop" || a.Place != "" {
		t.Errorf("the second line: %q %q", a.Sub, a.Place)
	}
	p := openPage(t, address)
	s, _ := p.until(t, "the same rows in the web app", func(s web.State) bool { return len(s.Rows) == 2 && s.Rows[1].Since != "" })
	for i, r := range s.Rows {
		if r.Session != k.Rows[i].Session || r.Name != k.Rows[i].Name || r.Sub != k.Rows[i].Sub || r.Since != k.Rows[i].Since {
			t.Errorf("row %d: the web app has %+v, the popup %+v", i, r, k.Rows[i])
		}
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v %v", fi.Mode(), err)
	}

	asks := func(h *orgHost, host string) (qs []web.Question) {
		r := h.run(t, "tmux", "activity", "--asks", host)
		expect(t, r, 0, "the questions of "+host)
		must(t, json.Unmarshal([]byte(r.out), &qs))
		return qs
	}
	if q := asks(hub, "hub-host"); len(q) != 1 || q[0].Session != here.sid || q[0].About != "mkdir demo-out" || len(q[0].Choices) != 4 {
		t.Errorf("the question here: %+v", q)
	}
	q := asks(hub, "laptop")
	if len(q) != 1 || q[0].Session != far.sid || q[0].Title == "" || len(q[0].Choices) < 2 {
		t.Fatalf("the question there: %+v", q)
	}
	must(t, filepath.Walk(filepath.Join(hub.home, ".sunstack"), func(path string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if text := readText(t, path); strings.Contains(text, "mkdir demo-out") || strings.Contains(text, q[0].Title) {
				t.Errorf("a question is written to %s", path)
			}
		}
		return nil
	}))
	if r := hub.run(t, "tmux", "activity", "--asks", "nowhere"); r.code == 0 || !strings.Contains(r.stderr, "nowhere") {
		t.Errorf("an unknown host: %d %s", r.code, r.stderr)
	}

	// No connector: a look of its own, which says so.
	hub.stop()
	r := hub.run(t, "tmux", "activity")
	expect(t, r, 0, "with no connector")
	var own web.Kept
	must(t, json.Unmarshal([]byte(r.out), &own))
	i := slices.IndexFunc(own.Rows, func(r web.Row) bool { return r.Session == here.sid })
	if own.Connector || i < 0 || own.Rows[i].State != "pending" || own.Rows[i].Pane != here.pane || own.Rows[i].Since != b.Since {
		t.Errorf("with no connector: %s", r.out)
	}
}
