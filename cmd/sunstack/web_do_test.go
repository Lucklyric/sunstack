//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// The user writes to sessions, stops a turn and changes windows from the
// app, here and on another host, as the commands do it: never over a draft,
// only in the session that was looked at, and with no text in a log.
func TestWebDo(t *testing.T) {
	t.Parallel()
	here, far := startAsking(t, "claude"), startAsking(t, "claude")
	hub, _, _ := newOrgEnv(t, here.env)
	addr := hub.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.env = append(append(laptop.env, far.env...), "SUNSTACK_HOST_NAME=laptop", "SUNSTACK_MACHINE_NAME=laptop")
	laptop.join(t, hub, addr)
	laptop.connector(t)
	address, _ := hub.webOn(t)
	p := openPage(t, address)
	p.until(t, "both sessions", func(s web.State) bool {
		return sessionIn(s, "hub-host", here.sid).Pane != "" && sessionIn(s, "laptop", far.sid).Pane != ""
	})
	do := func(host string, r core.PaneRequest) (int, string, string) {
		b, _ := json.Marshal(r)
		body := map[string]any{}
		_ = json.Unmarshal(b, &body)
		body["host"] = host
		return post(context.Background(), address, "/api/do", body, nil)
	}
	ok := func(host string, r core.PaneRequest) {
		t.Helper()
		if code, reason, message := do(host, r); code != 200 {
			t.Errorf("%s on %s: %s %s", r.Op, host, reason, message)
		}
	}
	no := func(host string, r core.PaneRequest, want string) {
		t.Helper()
		if code, reason, message := do(host, r); code != 409 || reason != want {
			t.Errorf("%s on %s: %d %s %s, want %s", r.Op, host, code, reason, message, want)
		}
	}
	say := func(a *askingCLI, text string) core.PaneRequest {
		return core.PaneRequest{Op: "prompt", Target: a.pane, Session: a.sid, Text: text}
	}
	ok("hub-host", say(here, "sort the invoices"))
	soon(t, "the prompt", func() bool { return slices.Contains(submitted(t, here.tm.env), "sort the invoices") })
	ok("hub-host", core.PaneRequest{Op: "stop", Target: here.pane, Session: here.sid})
	soon(t, "the turn stopped", func() bool {
		_, body := webGet(t, address+"/api/chat?host=hub-host&turns=5&session="+here.sid)
		return strings.Contains(body, "sort the invoices") && !strings.Contains(body, "reply:")
	})

	// What the user has typed in the pane stays there.
	here.tm.tmux(t, "send-keys", "-t", here.pane, "-l", "my draft")
	eventually(t, "the draft", func() bool {
		return strings.Contains(here.tm.tmux(t, "capture-pane", "-p", "-t", here.pane), "my draft")
	})
	if code, reason, _ := do("hub-host", say(here, "over the draft")); code != 409 {
		t.Errorf("a prompt over a draft: %d %s", code, reason)
	} else {
		t.Logf("over a draft: %s", reason)
	}
	if s := here.tm.tmux(t, "capture-pane", "-p", "-t", here.pane); !strings.Contains(s, "my draft") || strings.Contains(s, "over the") {
		t.Errorf("the draft: %s", s)
	}
	other := say(far, "to another session")
	other.Target = here.pane
	other.Session = strings.Replace(here.sid, "4000", "4001", 1)
	no("hub-host", other, "not_proven")

	no("laptop", say(far, "write the report"), "untrusted")
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	ok("laptop", say(far, "write the report"))
	soon(t, "the prompt there", func() bool { return slices.Contains(submitted(t, far.tm.env), "write the report") })

	// Windows, with the way back.
	ok("laptop", core.PaneRequest{Op: "new-window", Target: "tests", Name: "scratch"})
	windows := func() string {
		return far.tm.tmux(t, "list-windows", "-a", "-F", "#{session_name}:#{window_name} #{pane_id}")
	}
	_, pane, _ := strings.Cut(windows()[strings.Index(windows(), "tests:scratch"):], " ")
	pane, _, _ = strings.Cut(pane, "\n")
	ok("laptop", core.PaneRequest{Op: "close", Target: pane})
	if strings.Contains(windows(), "tests:scratch") {
		t.Errorf("not closed: %s", windows())
	}
	ok("laptop", core.PaneRequest{Op: "undo", Target: pane})
	if !strings.Contains(windows(), "tests:scratch") {
		t.Errorf("not back: %s", windows())
	}
	no("laptop", core.PaneRequest{Op: "goto", Target: pane}, "usage")   // it would move the user there
	no("laptop", core.PaneRequest{Op: "answer", Target: pane}, "usage") // it has a request of its own
	ok("laptop", core.PaneRequest{Op: "end", Session: far.sid})
	if strings.Contains(far.tm.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"), far.pane) {
		t.Error("the session's pane is still there")
	}
	claudeList(t, far.env) // a stand-in that ends does not leave the list itself
	ok("laptop", core.PaneRequest{Op: "resume", Session: far.sid})
	soon(t, "it is resumed", func() bool {
		return slices.ContainsFunc(launches(t, far.tm.env), func(l launchEvent) bool { return slices.Contains(l.Args, far.sid) })
	})
	n := len(launches(t, far.tm.env))
	ok("laptop", core.PaneRequest{Op: "start", Tool: "claude", Dir: filepath.Dir(laptop.home)})
	soon(t, "one started", func() bool { return len(launches(t, far.tm.env)) == n+1 })
	no("laptop", core.PaneRequest{Op: "start", Tool: "agy", Dir: laptop.home}, "not_supported")
	no("laptop", core.PaneRequest{Op: "start", Tool: "claude", Dir: "kite"}, "usage")
	for _, h := range []*orgHost{hub, laptop} {
		log := readText(t, h.file("log/ops.jsonl"))
		requireContains(t, log, `"op":"prompt"`, `"op":"close"`, `"op":"end"`, `"by":"web:ana@example.com"`)
		for _, text := range []string{"invoices", "report", "my draft"} {
			if strings.Contains(log, text) {
				t.Errorf("text in a log: %s", log)
			}
		}
	}

	// For reading only.
	expect(t, hub.run(t, "web", "on", "--login", "ana@example.com", "--read-only"), 0, "read only")
	soon(t, "it holds", func() bool {
		_, body := webGet(t, address+"/api/me")
		return strings.Contains(body, `"read_only":true`)
	})
	no("hub-host", core.PaneRequest{Op: "split", Target: here.pane}, "read_only")
	if code, _, _ := post(context.Background(), address, "/api/do", map[string]any{"host": "hub-host", "op": "split"}, func(h http.Header) { h.Del("Origin") }); code != 403 {
		t.Errorf("not from the app: %d", code)
	}
}
