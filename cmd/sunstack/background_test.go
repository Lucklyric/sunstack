//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// A command that Claude Code started goes on after the turn: the session is
// at its prompt everywhere and takes a prompt, also from a version that
// writes no record of a turn's end. A question in a later turn still waits.
func TestBackgroundCommand(t *testing.T) {
	t.Parallel()
	for _, twist := range []string{"1", "noduration"} {
		t.Run(twist, func(t *testing.T) {
			t.Parallel()
			p := fixture(t)
			s := privateTmux(t, p, isolatedEnv(t))
			must(t, os.WriteFile(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "background"), nil, 0o600))
			w := s.worker(t, "claude", "SUNSTACK_TEST_TURN_MS=200 SUNSTACK_TEST_DRIVE="+twist)
			for _, text := range []string{"build it", "and test it"} {
				r := sh(t, p, s.env, "drive", w, text, "--timeout", "15")
				expect(t, r, 0, text)
				requireContains(t, r.out, "reply: "+text)
			}
			r := sh(t, p, s.env, "drive", w, "--wait", "--timeout", "15")
			expect(t, r, 0, "wait")
			requireContains(t, r.stderr, "no turn is running")
		})
	}
	t.Run("web", func(t *testing.T) {
		t.Parallel()
		a := startAsking(t, "claude", "claude-command-160x50@1")
		must(t, os.WriteFile(filepath.Join(envValue(a.tm.env, "SUNSTACK_TEST_EVENTS"), "background"), nil, 0o600))
		hub, _, _ := newOrgEnv(t, a.env)
		hub.serve(t)
		address := hub.webOn(t)
		p := openPage(t, address)
		a.begin(t)
		one := question(t, address, "hub-host")
		p.until(t, "it waits", func(s web.State) bool { return sessionIn(s, "hub-host", a.sid).State == "pending" })
		if code, reason, message := post(context.Background(), address, "/api/answer", map[string]any{"host": "hub-host", "pane": a.pane, "session": a.sid, "question": one.ID, "kind": "no", "choice": len(one.Choices)}, nil); code != 200 {
			t.Fatalf("the answer: %s %s", reason, message)
		}
		p.until(t, "it is idle, with a command in the background", func(s web.State) bool {
			x := sessionIn(s, "hub-host", a.sid)
			return x.State == "idle" && x.Background
		})
		expect(t, hub.run(t, "wait", a.sid, "--for", "idle", "--timeout", "10"), 0, "wait for idle")
		if code, reason, message := post(context.Background(), address, "/api/do", map[string]any{"host": "hub-host", "op": "prompt", "target": a.pane, "session": a.sid, "text": "sort the invoices"}, nil); code != 200 {
			t.Fatalf("a prompt: %s %s", reason, message)
		}
		soon(t, "the prompt", func() bool { return slices.Contains(submitted(t, a.tm.env), "sort the invoices") })
	})
}

// clean and kill --idle leave a session whose command still runs in the
// background, and say so: an agent's, a free one, and one that released its
// agent. Once the command ended they close them.
func TestCleanLeavesBackgroundCommand(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	home := envValue(s.env, "HOME")
	projects, running := filepath.Join(home, ".claude", "projects", "fixture"), filepath.Join(home, ".claude", "sessions")
	must(t, os.MkdirAll(projects, 0o755))
	must(t, os.MkdirAll(running, 0o755))
	ttys, sids, files := map[string]string{}, map[string]string{}, []string{}
	var list []map[string]any
	old := time.Now().Add(-48 * time.Hour)
	for i, args := range [][]string{{"reviewer", "--task", "build"}, {"--free", "--name", "scratch"}, {"reviewer", "--task", "done"}} {
		r := sh(t, p, s.env, append(append([]string{"spawn"}, args...), "--tool", "claude", "--place", "here")...)
		expect(t, r, 0, "spawn "+strings.Join(args, " "))
		pane := field(paneRe, r.out)
		tty := strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/")
		pid := 0
		eventually(t, "its process", func() bool {
			for _, e := range launches(t, s.env) {
				out, _ := exec.Command("/bin/ps", "-o", "tty=", "-p", strconv.Itoa(e.PID)).Output()
				if got := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(string(out)), "/dev/"), "tty"); got != "" && got == strings.TrimPrefix(tty, "tty") {
					pid = e.PID
				}
			}
			return pid != 0
		})
		sid := "00000000-0000-4000-8000-00000000005" + strconv.Itoa(i)
		transcript := filepath.Join(projects, sid+".jsonl")
		must(t, os.WriteFile(transcript, []byte("{}\n"), 0o600))
		must(t, os.Chtimes(transcript, old, old))
		file := filepath.Join(running, strconv.Itoa(pid)+".json")
		must(t, os.WriteFile(file, []byte(`{"sessionId":"`+sid+`","status":"shell"}`), 0o600))
		files = append(files, file)
		ttys[strconv.Itoa(pid)], sids[args[len(args)-1]] = tty, sid
		list = append(list, map[string]any{"pid": pid, "sessionId": sid, "cwd": p, "kind": "interactive", "status": "busy"})
	}
	b, _ := json.Marshal(ttys)
	s.env = append(s.env, "SUNSTACK_TEST_PROCESS_TTYS="+string(b))
	claudeList(t, s.env, list...)
	claims, _ := filepath.Glob(filepath.Join(p, "sunstack", "_local", "live", "reviewer", "*.json"))
	for _, f := range claims {
		var c core.Live
		must(t, json.Unmarshal([]byte(readText(t, f)), &c))
		if c.Task == "done" {
			env := append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sids["done"])
			expect(t, sh(t, p, env, "release", "reviewer", "--token", c.Token), 0, "release")
			continue
		}
		c.Claimed, c.LastContact = old.UTC().Format("2006-01-02T15:04:05Z"), old.UTC().Format("2006-01-02T15:04:05Z")
		b, _ = json.Marshal(c)
		must(t, os.WriteFile(f, b, 0o600))
	}

	panes := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")
	for _, cmd := range [][]string{{"clean", "--yes"}, {"kill", "--idle", "--yes"}} {
		r := sh(t, p, s.env, cmd...)
		expect(t, r, 0, strings.Join(cmd, " "))
		requireContains(t, r.out, "left alone reviewer_build", "left alone scratch (free)", "(released reviewer, ", "a command still runs in its background", "nothing to close")
	}
	if now := s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"); now != panes {
		t.Fatalf("panes were closed: %q, before %q", now, panes)
	}
	var preview struct {
		Items []string `json:"items"`
		Left  []string `json:"left_alone"`
	}
	must(t, json.Unmarshal([]byte(sh(t, p, s.env, "clean", "--json").out), &preview))
	if len(preview.Items) != 0 || len(preview.Left) != 3 {
		t.Errorf("the preview: %+v", preview)
	}
	if r := sh(t, p, s.env, "next", "--all"); strings.Contains(r.out, "idle over 24h") || strings.Contains(r.out, "released their agent") {
		t.Errorf("next offers to close them:\n%s", r.out)
	}

	for i, f := range files { // the commands ended
		must(t, os.WriteFile(f, []byte(strings.Replace(readText(t, f), "shell", "idle", 1)), 0o600))
		list[i]["status"] = "idle"
	}
	claudeList(t, s.env, list...)
	r := sh(t, p, s.env, "clean", "--yes")
	expect(t, r, 0, "clean afterwards")
	if strings.Count(r.out, "closed ") != 3 || strings.Contains(r.out, "left alone") {
		t.Errorf("clean afterwards: %s", r.out)
	}
}
