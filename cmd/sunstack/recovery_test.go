package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoverLostAgents(t *testing.T) {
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
	r = sh(t, p, s.env, "tmux", "tree", "--json")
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

func TestRecoveryHooks(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	s := privateTmux(t, p, env)
	// Generate and source only the isolated fixture's hook file.
	r := sh(t, p, s.env, "tmux", "install", "--recover", "--yes")
	expect(t, r, 0, "install fixture")
	requireContains(t, s.tmux(t, "show-hooks", "-g"), "client-attached[1042]", "tmux recover")
	requireContains(t, s.tmux(t, "show-hooks", "-gw"), "window-layout-changed[1042]", "window-renamed[1042]", "tmux remember")
	// A real control-mode client exercises run-shell's server environment.
	client := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), "-S", s.socket, "-C", "attach-session", "-t", "tests")
	client.Env = append(cleanEnv(), env...)
	input, err := client.StdinPipe()
	must(t, err)
	must(t, client.Start())
	defer func() { input.Close(); client.Wait() }()
	eventually(t, "first-attach recovery marker", func() bool {
		return s.tmux(t, "show-options", "-gqv", "@sunstack_recovered") == s.pid
	})
}
