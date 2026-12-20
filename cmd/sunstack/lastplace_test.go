package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReopenPreviousWindow(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	s := privateTmux(t, p, env)
	sid := standInSID(480)
	transcript(t, env, "claude", sid, p)
	pane := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "work", "-c", p)
	as := append(append([]string{}, s.env...), "TMUX_PANE="+pane, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	expect(t, sh(t, p, as, "as", "reviewer"), 0, "claim")
	path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", sid+".json")
	b, err := os.ReadFile(path)
	must(t, err)
	requireContains(t, string(b), "work", "tests")
	s.tmux(t, "kill-pane", "-t", pane)
	r := sh(t, p, s.env, "reopen", sid)
	expect(t, r, 0, "recreate previous window")
	if got := s.tmux(t, "display-message", "-p", "-t", field(paneRe, r.out), "#{window_name}"); got != "work" {
		t.Fatalf("reopened in %q", got)
	}
}

func TestReopenRetriesOnlyClaimTransfer(t *testing.T) {
	t.Parallel()
	p, env := fixture(t), isolatedEnv(t)
	s := privateTmux(t, p, env)
	sid := standInSID(483)
	transcript(t, env, "claude", sid, p)
	r := sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid), "as", "reviewer")
	expect(t, r, 0, "claim")
	lock := filepath.Join(p, "sunstack", "_local", "locks", "reviewer")
	must(t, os.MkdirAll(lock, 0700))
	r = sh(t, p, s.env, "reopen", sid)
	expect(t, r, 1, "claim write blocked")
	requireContains(t, r.stderr, "claim_transfer")
	must(t, os.Remove(lock))
	noKeys := s.noKeys(t)
	r = sh(t, p, s.env, "reopen", sid)
	expect(t, r, 0, "retry transfer")
	noKeys()
	if len(launches(t, env)) != 1 {
		t.Fatal("retry launched a duplicate")
	}
	pane := field(paneRe, r.out)
	at := s.tmux(t, "display-message", "-p", "-t", pane, "#{session_name}:#{window_index}.#{pane_index}")
	requireContains(t, sh(t, p, s.env, "team", "--sessions").out, at, sid)
}

func TestReopenWrongSessionKeepsClaim(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := append(isolatedEnv(t), "SUNSTACK_TEST_RESUMED_ID="+standInSID(482))
	s := privateTmux(t, p, env)
	sid := standInSID(481)
	transcript(t, env, "claude", sid, p)
	r := sh(t, p, append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid), "as", "reviewer")
	expect(t, r, 0, "claim")
	file := filepath.Join(p, "sunstack", "_local", "live", "reviewer", field(tokenRe, r.out)+".json")
	before := readFileOr(file)
	r = sh(t, p, s.env, "reopen", sid)
	expect(t, r, 1, "wrong CLI session")
	if !strings.Contains(r.stderr, "unconfirmed") || before == "" || before != readFileOr(file) {
		t.Fatalf("wrong session moved claim: %s", r.stderr)
	}
}
