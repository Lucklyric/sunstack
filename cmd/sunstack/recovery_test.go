//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

func TestRecoverLostAgents(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	s := privateTmux(t, p, env)
	dir := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran")
	for i, agent := range []string{"builder.alice", "reviewer"} {
		sid := standInSID(i + 700)
		pane := s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-c", p, "/bin/sh")
		transcript(t, env, "claude", sid, p)
		claim := sh(t, p, append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane), "as", agent)
		expect(t, claim, 0, "claim")
		s.tmux(t, "kill-pane", "-t", pane)
		// Emulate a previous server on this same private socket.
		for _, path := range []string{filepath.Join(dir, sid+".json"), filepath.Join(p, "sunstack", "_local", "live", agent, field(tokenRe, claim.out)+".json")} {
			var record map[string]any
			must(t, json.Unmarshal([]byte(readFileOr(path)), &record))
			if place, ok := record["place"].(map[string]any); ok {
				place["Server"] = "99999999"
				place["Session"] = "restored"
				place["Window"] = "project"
				record["launcher"] = "claude"
			} else {
				record["tmux_server"] = "99999999"
			}
			data, err := json.Marshal(record)
			must(t, err)
			must(t, os.WriteFile(path, data, 0600))
		}
	}
	r := sh(t, p, s.env, "reopen", "--lost")
	expect(t, r, 0, "preview")
	requireContains(t, r.out, "builder.alice", "reviewer", "restored")
	if len(launches(t, env)) != 0 {
		t.Fatal("preview launched a session")
	}
	r = sh(t, p, s.env, "org", "--json", "--closed-max", "1")
	expect(t, r, 0, "lost agents")
	if strings.Count(r.out, `"reach": "lost"`) != 2 {
		t.Fatalf("lost agents missing from dashboard: %s", r.out)
	}
	r = sh(t, p, s.env, "tmux", "tree", "--sessions", "--json")
	expect(t, r, 0, "lost sessions in tree")
	var tree sessionTree
	must(t, json.Unmarshal([]byte(r.out), &tree))
	if len(tree.NoPane) != 2 || len(tree.Sessions) != 0 || len(launches(t, env)) != 0 {
		t.Fatalf("lost tree: %+v", tree)
	}
	for _, row := range tree.NoPane {
		if row.Status != "lost" || row.Project == "" || row.Agent == "" || !strings.HasPrefix(row.Resume, "sunstack reopen "+row.SessionID) {
			t.Fatalf("lost row: %+v", row)
		}
	}
	r = sh(t, p, s.env, "tmux", "recover")
	expect(t, r, 0, "first attach")
	requireContains(t, r.out, "2 resumed")
	expect(t, sh(t, p, s.env, "tmux", "recover"), 0, "second attach")
	expect(t, sh(t, p, s.env, "reopen", "--lost", "--yes"), 0, "retry")
	if len(launches(t, env)) != 2 {
		t.Fatal("missing or duplicate launches")
	}
	if got := s.tmux(t, "list-windows", "-t", "=restored", "-F", "#{window_name}"); got != "project" {
		t.Errorf("wrong restored windows %q", got)
	}
}

// show-messages -J needs an attached client on older tmux versions.
// Drain the installed background jobs before detaching the control client.
func recoveryClient(t *testing.T, s *tmuxFixture) func() {
	t.Helper()
	workspaceClient(t, s)
	stop := sync.OnceFunc(func() {
		s.tmux(t, "set-hook", "-gu", "client-attached[1042]",
			";", "set-hook", "-gu", "after-rename-session[1042]",
			";", "set-hook", "-gwu", "window-layout-changed[1042]",
			";", "set-hook", "-gwu", "window-renamed[1042]")
		waitRecoveryJobs(t, s)
	})
	t.Cleanup(stop)
	return stop
}

func waitRecoveryJobs(t *testing.T, s *tmuxFixture) {
	t.Helper()
	eventually(t, "recovery hooks to finish", func() bool {
		return s.tmux(t, "show-messages", "-J") == ""
	})
}

// Exercise the installed hook, not a direct recover invocation or a fabricated
// former server PID. Only the fixture's named private server is restarted.
func TestRecoveryRealRestart(t *testing.T) {
	t.Parallel()
	dir, env := fixture(t), isolatedEnv(t)
	s := privateTmux(t, dir, append(env, "SUNSTACK_TEST_DRIVE=1"))
	name := filepath.Base(s.socket)
	if !strings.HasPrefix(name, "sunstack-test-") {
		t.Fatal("not a private server")
	}
	type saved struct{ sid, window, claim string }
	var before []saved
	for i, agent := range []string{"builder.alice", "reviewer"} {
		r := sh(t, dir, s.env, "spawn", agent, "--tool", "claude", "--place", "window", "--yes")
		expect(t, r, 0, "spawn")
		pane := field(paneRe, r.out)
		win := "work-" + strconv.Itoa(i)
		s.tmux(t, "rename-window", "-t", pane, win)
		mark := strings.Fields(s.tmux(t, "show-options", "-pqv", "-t", pane, "@sunstack_launcher"))
		if len(mark) != 2 {
			t.Fatal("missing launcher")
		}
		pid, err := strconv.Atoi(mark[1])
		must(t, err)
		sid := standInSID(pid)
		transcript(t, env, "claude", sid, dir)
		cs := append(withTTYs(t, s.env), "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
		p, err := core.FindProject(dir)
		must(t, err)
		claims, err := p.Claims(agent)
		must(t, err)
		if len(claims) != 1 {
			t.Fatal("missing spawned claim")
		}
		tok := claims[0].Token
		expect(t, sh(t, dir, cs, "as", agent, "--token", tok, "--tool", "claude"), 0, "bind session")
		before = append(before, saved{sid, win, filepath.Join(dir, "sunstack", "_local", "live", agent, tok+".json")})
	}
	expect(t, sh(t, dir, withTTYs(t, s.env), "tmux", "install", "--recover", "--yes"), 0, "install isolated hooks")
	requireContains(t, s.tmux(t, "show-hooks", "-g"), "client-attached[1042]", "tmux recover")
	requireContains(t, s.tmux(t, "show-hooks", "-gw"), "window-layout-changed[1042]", "window-renamed[1042]", "tmux remember")
	// The initial attach has no lost sessions and must not launch anything.
	stopHooks := recoveryClient(t, s)
	eventually(t, "first attach marker", func() bool { return s.tmux(t, "show-options", "-gqv", "@sunstack_recovered") == s.pid })
	stopHooks()
	if n := len(launches(t, env)); n != 2 {
		t.Fatalf("initial attach duplicated a worker: %d", n)
	}
	for _, prev := range before {
		requireContains(t, readFileOr(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", prev.sid+".json")), prev.window, s.pid)
	}
	old := s.pid
	s.stop(t, name)
	claudeList(t, env)
	restart := exec.Command("tmux", "-L", name, "-f", filepath.Join(envValue(env, "HOME"), ".tmux.conf"), "new-session", "-d", "-s", "tests", "-x", "200", "-y", "60", "-c", dir, "/bin/sh")
	restart.Env = append(cleanEnv(), env...)
	if out, err := restart.CombinedOutput(); err != nil {
		t.Fatalf("restart: %v %s", err, out)
	}
	s.pid = s.tmux(t, "display-message", "-p", "#{pid}")
	if s.pid == old || s.tmux(t, "display-message", "-p", "#{socket_path}") != s.socket {
		t.Fatal("server did not restart on original socket")
	}
	s.tmux(t, "set-option", "-g", "default-shell", "/bin/sh")
	s.tmux(t, "set-option", "-g", "default-command", "/bin/sh")
	requireContains(t, s.tmux(t, "show-hooks", "-g"), "client-attached[1042]", "tmux recover")
	if n := len(launches(t, env)); n != 2 {
		t.Fatalf("before attach: %d", n)
	}
	stopHooks = recoveryClient(t, s)
	eventually(t, "hook restored both claims", func() bool {
		for _, prev := range before {
			var c core.Live
			if json.Unmarshal([]byte(readFileOr(prev.claim)), &c) != nil || c.TmuxServer != s.pid || c.Session != prev.sid || c.CLIPID == 0 {
				return false
			}
		}
		return true
	})
	for _, prev := range before {
		var c core.Live
		must(t, json.Unmarshal([]byte(readFileOr(prev.claim)), &c))
		got := s.tmux(t, "display-message", "-p", "-t", c.TmuxPane, "#{session_name}:#{window_name}")
		if got != "tests:"+prev.window {
			t.Fatalf("wanted %s, got %s", prev.window, got)
		}
		requireContains(t, s.tmux(t, "show-options", "-pqv", "-t", c.TmuxPane, "@sunstack_resume"), prev.sid+" "+strconv.Itoa(c.CLIPID))
	}
	waitRecoveryJobs(t, s)
	workspaceClient(t, s)
	eventually(t, "second client", func() bool { return strings.Count(s.tmux(t, "list-clients"), "\n") >= 1 })
	stopHooks()
	if n := len(launches(t, env)); n != 4 {
		t.Fatalf("wanted two original and two resumed launches, got %d", n)
	}
}
