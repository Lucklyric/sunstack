//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

func TestSpawnUnknownCaller(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	other := s.tmux(t, "new-session", "-d", "-s", "kite", "-x", "180", "-y", "50", "-P", "-F", "#{pane_id}", "-c", t.TempDir(), "/bin/sh")
	// The app server inherited a valid pane from an unrelated session.
	env := append(s.env, "TMUX_PANE="+other, "CODEX_THREAD_ID="+standInSID(710))
	r := sh(t, dir, env, "spawn", "--free", "--tool", "claude", "--name", "demo")
	expect(t, r, 0, "free worker")
	pane := field(paneRe, r.out)
	where := s.tmux(t, "display-message", "-p", "-t", pane, "#{session_name}:#{window_index}.#{pane_index}")
	if !strings.HasPrefix(where, "ss-") || strings.Contains(r.out, "beside this one") {
		t.Fatalf("unidentified caller opened at %s: %s", where, r.out)
	}
	requireContains(t, r.out, where, "caller", "sunstack tmux move demo --to <window>")
}

func TestUnknownPlacementPaths(t *testing.T) {
	for _, kind := range []string{"free", "agent", "reopen", "open"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := fixture(t)
			base := isolatedEnv(t)
			s := privateTmux(t, dir, base)
			other := s.tmux(t, "new-session", "-d", "-s", "kite", "-P", "-F", "#{pane_id}", "-c", t.TempDir(), "/bin/sh")
			env := append(base, "SUNSTACK_TMUX_SOCKET="+s.socket)
			args := []string{"spawn", "--free", "--name", "demo", "--tool", "claude"}
			switch kind {
			case "agent":
				args = []string{"spawn", "reviewer", "--tool", "claude"}
			case "reopen":
				sid := standInSID(720)
				transcript(t, env, "claude", sid, dir)
				// The older variable alone names an agent's session too, so it
				// resumes under a grant.
				claudeList(t, env, map[string]any{"pid": os.Getpid(), "sessionId": standInSID(721), "cwd": dir, "kind": "interactive", "status": "idle"})
				r := sh(t, dir, env, "grant", standInSID(721), "--task", "demo", "--to", sid, "--kinds", "resume", "--json")
				expect(t, r, 0, "the user's grant")
				var g struct{ ID string }
				must(t, json.Unmarshal([]byte(r.out), &g))
				args = []string{"reopen", sid, "--grant", g.ID}
			case "open":
				args = []string{"tmux", "open", dir, "--tool", "claude", "--yes"}
			}
			if kind != "open" {
				env = append(env, "CODEX_SESSION_ID="+standInSID(721))
			}
			r := sh(t, dir, env, append(args, "--json")...)
			expect(t, r, 0, kind)
			var got core.LaunchLocation
			must(t, json.Unmarshal([]byte(r.out), &got))
			if got.Reason != "caller_unknown" || !strings.HasPrefix(got.Where, "ss-") || got.Pane == "" || strings.Contains(r.out, "token") {
				t.Fatalf("unexpected placement: %s", r.out)
			}
			if got.Where != s.tmux(t, "display-message", "-p", "-t", got.Pane, "#{session_name}:#{window_index}.#{pane_index}") || s.tmux(t, "list-panes", "-t", other, "-F", "#{pane_id}") != other {
				t.Fatalf("wrong destination: %+v", got)
			}
			requireContains(t, r.out, "sunstack tmux move")
		})
	}
}

func TestSpawnPairedCaller(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	a := startShared(t, s, dir, "billing")
	sharedScan(s, dir, []sharedWorker{a}, []sharedWorker{a})
	other := s.tmux(t, "new-session", "-d", "-s", "kite", "-P", "-F", "#{pane_id}", "-c", t.TempDir(), "/bin/sh")
	// A daemon can leave an old location without a tool. Only the
	// shared writer's live pairing identifies the requesting thread.
	record, err := json.Marshal(map[string]any{"name": "billing", "pane": other, "place": map[string]string{
		"Socket": s.socket, "Server": s.pid, "Session": "kite", "WindowID": s.tmux(t, "display-message", "-p", "-t", other, "#{window_id}"),
	}})
	must(t, err)
	path := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "ran", a.sid+".json")
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, record, 0600))
	var env []string
	for _, e := range s.env {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			env = append(env, e)
		}
	}
	env = append(env, "CODEX_THREAD_ID="+a.sid, "CODEX_SESSION_ID="+a.sid)
	tree := sh(t, dir, env, "tmux", "tree", "--json")
	expect(t, tree, 0, "paired tree")
	requireContains(t, tree.out, a.sid, a.pane, "billing")
	r := sh(t, dir, env, "spawn", "--free", "--tool", "claude", "--name", "demo", "--dir", dir, "--json")
	expect(t, r, 0, "paired caller")
	var got core.LaunchLocation
	must(t, json.Unmarshal([]byte(r.out), &got))
	window := func(pane string) string { return s.tmux(t, "display-message", "-p", "-t", pane, "#{window_id}") }
	if got.Reason != "" || got.Pane == "" || window(got.Pane) != window(a.pane) || window(got.Pane) == window(other) {
		t.Fatalf("wrong caller placement: %+v", got)
	}
}

func TestSpawnCallerTerminal(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	s.tmux(t, "new-session", "-d", "-s", "kite", "-c", t.TempDir(), "/bin/sh")
	// The shell dropped the tmux variables, but its parent still has the
	// caller's terminal. A recently created session must not win.
	out := filepath.Join(dir, "place.json")
	line := "env -u TMUX -u TMUX_PANE CODEX_SESSION_ID=" + standInSID(730) + " SUNSTACK_TMUX_SOCKET=" + core.ShellQuote(s.socket) + " " + core.ShellQuote(bin) + " spawn --free --tool claude --name demo --json > " + core.ShellQuote(out)
	s.tmux(t, "send-keys", "-t", s.pane, "-l", line)
	s.tmux(t, "send-keys", "-t", s.pane, "Enter")
	var got core.LaunchLocation
	eventually(t, "placement from a terminal", func() bool { return json.Unmarshal([]byte(readFileOr(out)), &got) == nil })
	if got.Reason != "" || !strings.HasPrefix(got.Where, "tests:") || got.Pane == s.pane || s.tmux(t, "display-message", "-p", "-t", got.Pane, "#{window_id}") != s.tmux(t, "display-message", "-p", "-t", s.pane, "#{window_id}") {
		t.Fatalf("wrong terminal: %+v", got)
	}
}

func TestSpawnRecordedCaller(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	base := isolatedEnv(t)
	s := privateTmux(t, dir, base)
	a := startShared(t, s, dir, "billing")
	b := startShared(t, s, dir, "demo")
	s.tmux(t, "break-pane", "-d", "-s", b.pane, "-t", "=tests:")
	sharedScan(s, dir, []sharedWorker{a, b}, []sharedWorker{a, b})
	other := s.tmux(t, "new-session", "-d", "-s", "kite", "-P", "-F", "#{pane_id}", "-c", t.TempDir(), "/bin/sh")
	// No tmux environment reaches the app server's child command.
	var env []string
	for _, e := range s.env {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			env = append(env, e)
		}
	}
	env = append(env, "CODEX_THREAD_ID="+a.sid)
	window := func(pane string) string { return s.tmux(t, "display-message", "-p", "-t", pane, "#{window_id}") }
	original := window(a.pane)
	record := map[string]any{"name": "billing", "pane": a.pane, "place": map[string]any{
		"Socket": s.socket, "Server": s.pid, "Session": "tests", "WindowID": original, "Dir": dir, "Tool": "codex",
		"Seen": time.Now().UTC().Format(time.RFC3339Nano),
	}}
	save := func() {
		data, err := json.Marshal(record)
		must(t, err)
		path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", a.sid+".json")
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, data, 0600))
	}
	spawn := func(name string) core.LaunchLocation {
		r := sh(t, dir, env, "spawn", "--free", "--tool", "claude", "--name", name, "--json")
		expect(t, r, 0, "spawn")
		var got core.LaunchLocation
		must(t, json.Unmarshal([]byte(r.out), &got))
		if got.Where != s.tmux(t, "display-message", "-p", "-t", got.Pane, "#{session_name}:#{window_index}.#{pane_index}") {
			t.Fatal(got)
		}
		return got
	}
	save()
	if got := spawn("review"); got.Reason != "" || window(got.Pane) != original {
		t.Fatalf("recorded caller: %+v", got)
	}
	// Two process-bound claims for the same ID must never choose a winner.
	s.tmux(t, "set-option", "-p", "-t", b.pane, "@sunstack_resume", a.sid+" "+b.pid)
	if got := spawn("conflict"); got.Reason != "caller_unknown" || !strings.HasPrefix(got.Where, "ss-") {
		t.Fatalf("conflicting records: %+v", got)
	}
	s.tmux(t, "set-option", "-pu", "-t", b.pane, "@sunstack_resume")
	record["pane"] = "%99999"
	save()
	if got := spawn("audit"); got.Reason != "caller_unknown" || !strings.HasPrefix(got.Where, "tests:") || window(got.Pane) == original {
		t.Fatalf("session only: %+v", got)
	}
	if s.tmux(t, "list-panes", "-t", other, "-F", "#{pane_id}") != other {
		t.Fatal("unrelated session changed")
	}
}
