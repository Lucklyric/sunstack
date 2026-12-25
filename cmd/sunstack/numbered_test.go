//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// An option that the web app read out of a reply is sent the way the page
// sends it, and becomes the prompt of a turn, in every CLI. In its input box
// "1. Release now" looks like the chosen option of a menu.
func TestOptionIsSent(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"claude", "codex", "agy"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			a := startAsking(t, tool)
			hub, _, _ := newOrgEnv(t, a.env)
			hub.serve(t)
			address := hub.webOn(t)
			page := openPage(t, address)
			// replied waits for the end of the turn with this prompt.
			replied := func(prompt string) {
				t.Helper()
				soon(t, "the reply to "+prompt, func() bool {
					return strings.Contains(sh(t, t.TempDir(), a.env, "session", a.sid, "--chat").out, "reply: "+prompt)
				})
				page.until(t, "idle after "+prompt, func(s web.State) bool { return sessionIn(s, "hub-host", a.sid).State == "idle" })
			}
			send := func(text string) {
				t.Helper()
				if code, reason, message := post(context.Background(), address, "/api/do", map[string]any{"host": "hub-host", "op": "prompt", "target": a.pane, "session": a.sid, "text": text}, nil); code != 200 {
					t.Fatalf("%q: %s %s\n%s", text, reason, message, a.tm.tmux(t, "capture-pane", "-p", "-t", a.pane))
				}
			}
			options := func() (got []core.ReplyOption) {
				res, err := http.Get(address + "/api/chat?host=hub-host&turns=1&session=" + a.sid)
				must(t, err)
				defer res.Body.Close()
				b, _ := io.ReadAll(res.Body)
				var v struct{ Options []core.ReplyOption }
				must(t, json.Unmarshal(b, &v))
				return v.Options
			}
			a.begin(t)
			replied("go")
			send("Both tests pass. What should I do next?\n\n1. Release now (recommended)\n2. Not now")
			replied("Both tests pass.")
			soon(t, "the options", func() bool { return len(options()) == 2 })
			option := options()[0].Text
			if option != "1. Release now" {
				t.Fatalf("the option is %q", option)
			}
			send(option)
			soon(t, "the option as a prompt", func() bool { return slices.Contains(submitted(t, a.tm.env), option) })
			replied(option)
			// With the user's own words below it, it goes in as a file.
			send(option + "\nand tell Ana")
			replied(option + "\nand tell Ana")
			if len(submitted(t, a.tm.env)) != 4 || len(heldFiles(t, a.env)) != 0 {
				t.Errorf("sent %q, held %q", submitted(t, a.tm.env), heldFiles(t, a.env))
			}

			// Typed by hand it is a draft: the session does not wait, and
			// nothing is typed over it or entered.
			a.tm.tmux(t, "send-keys", "-t", a.pane, "-l", "2. Not now")
			eventually(t, "the draft", func() bool { return strings.Contains(a.tm.tmux(t, "capture-pane", "-p", "-t", a.pane), "2. Not now") })
			r := sh(t, t.TempDir(), a.env, "drive", a.pane, "something else")
			expect(t, r, 4, "a prompt over the draft")
			requireContains(t, r.stderr, "draft")
			if got := sh(t, t.TempDir(), a.env, "sessions", "--tool", tool, "--json", "--detail").out; !strings.Contains(got, `"state": "idle"`) {
				t.Errorf("with a draft it is not idle: %s", got)
			}
			if len(submitted(t, a.tm.env)) != 4 {
				t.Errorf("the draft was entered: %q", submitted(t, a.tm.env))
			}
		})
	}
}
