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

func TestTmuxTree(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	// The caller's shell and an entire shell-only window stay out of the view
	// of sessions.
	s.tmux(t, "new-window", "-d", "-n", "unrelated", "/bin/sh")
	s.tmux(t, "rename-window", "-t", s.pane, "reviews today")
	pane := s.tmux(t, "split-window", "-d", "-t", s.pane, "-P", "-F", "#{pane_id}", "/bin/sh")
	tty := strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/")
	sid := standInSID(300)
	mapping, err := json.Marshal(map[string]string{"1234": tty})
	must(t, err)
	env := append(s.env, "SUNSTACK_TEST_PROCESS_TTYS="+string(mapping))
	claudeList(t, env,
		map[string]any{"sessionId": sid, "pid": 1234, "cwd": p, "kind": "interactive", "status": "idle", "name": "work"},
		map[string]any{"sessionId": standInSID(301), "id": "abc12345", "cwd": p, "kind": "background", "state": "blocked", "name": "job"},
	)
	claim := append(append([]string{}, env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
	expect(t, sh(t, p, claim, "as", "reviewer", "--task", "review", "--tool", "claude"), 0, "claim")
	layout := func() string {
		return s.tmux(t, "list-panes", "-a", "-F", "#{session_name} #{window_index} #{window_name} #{pane_id} #{pane_current_command}")
	}
	before := layout()
	run := func(args ...string) string {
		r := sh(t, p, env, append([]string{"tmux", "tree", "--sessions"}, args...)...)
		expect(t, r, 0, "tree")
		if strings.Contains(r.out, "unrelated") {
			t.Fatal(r.out)
		}
		return r.out
	}
	var tree sessionTree
	must(t, json.Unmarshal([]byte(run("--json")), &tree))
	if len(tree.Sessions) != 1 || tree.Sessions[0].Name != "tests" || len(tree.Sessions[0].Windows) != 1 {
		t.Fatalf("sessions: %+v", tree)
	}
	win := tree.Sessions[0].Windows[0]
	if win.Name != "reviews today" || len(win.Panes) != 1 || win.Panes[0].Pane != pane || win.Panes[0].SessionID != sid || win.Panes[0].Agent != "reviewer" || win.Panes[0].Team == "" || win.Panes[0].Project != win.Panes[0].Team {
		t.Fatalf("window: %+v", win)
	}
	if len(tree.NoPane) != 1 || tree.NoPane[0].Resume != "claude attach abc12345" || tree.NoPane[0].Status != "blocked" {
		t.Fatalf("without pane: %+v", tree.NoPane)
	}
	requireContains(t, run(), "reviews today", pane, "reviewer", "Without a pane", "claude attach abc12345")
	// The default view has every pane.
	requireContains(t, sh(t, p, env, "tmux", "tree").out, "unrelated", s.pane, "claude reviewer")
	var projects sessionTree
	must(t, json.Unmarshal([]byte(run("--by", "project", "--json")), &projects))
	if len(projects.Projects) != 1 || len(projects.Projects[0].Sessions) != 1 || projects.Projects[0].Sessions[0] != win.Panes[0] || len(projects.NoPane) != 1 {
		t.Fatalf("projects: %+v", projects)
	}
	requireContains(t, run("--by", "project"), win.Panes[0].Where, win.Name, pane)
	for _, bad := range [][]string{{"--by", "team"}, {"extra"}, {"--yes"}, {"--pane", s.pane}} {
		expect(t, sh(t, p, env, append([]string{"tmux", "tree"}, bad...)...), 2, "invalid tree arguments")
	}
	if after := layout(); after != before {
		t.Fatalf("layout changed: %s -> %s", before, after)
	}
}

func TestTreeHistoryAndLocations(t *testing.T) {
	sid := standInSID(400)
	history := &core.HostSession{Tool: "codex", SessionID: sid, Status: "closed", Pane: "%2", Activity: core.Activity{LastActive: "recent", LastPrompt: "test"}}
	lost := &core.HostSession{Tool: "codex", SessionID: sid, Agent: "reviewer", Status: "closed", Reach: "lost", Launcher: "lab", Doing: "review"}
	other := &core.HostSession{Tool: "claude", SessionID: standInSID(401), Status: "closed", Pane: "%3"}
	a := &core.HostSession{Tool: "codex", Project: "same", Cwd: filepath.Join("a", "same"), Status: "busy", Pane: "%2", Where: "work:10.0", Reach: "nudge", SessionID: standInSID(402)}
	b := &core.HostSession{Tool: "claude", Project: "same", Cwd: filepath.Join("b", "same"), Status: "idle", Pane: "%3", Where: "work:2.0", Reach: "nudge", SessionID: standInSID(403)}
	all := []*core.HostSession{a, history, other, b, lost}
	tree := makeTree(all, false)
	if len(tree.Sessions) != 1 || len(tree.Sessions[0].Windows) != 2 || tree.Sessions[0].Windows[0].Index != 2 {
		t.Fatalf("windows: %+v", tree)
	}
	if len(tree.NoPane) != 2 || tree.NoPane[0].Resume != "sunstack reopen "+other.SessionID || tree.NoPane[0].Pane != "" {
		t.Fatalf("history: %+v", tree.NoPane)
	}
	if r := tree.NoPane[1]; r.Resume != "sunstack reopen "+sid+" --launcher lab" || r.Status != "lost" || r.Doing != "review" || r.LastActive != "recent" {
		t.Fatalf("lost: %+v", r)
	}
	if projects := makeTree(all, true).Projects; len(projects) != 2 || projects[0].Root == projects[1].Root {
		t.Fatalf("same name: %+v", projects)
	}
}

func TestTreeReadsWithoutHousekeeping(t *testing.T) {
	p, env := fixture(t), isolatedEnv(t)
	home := envValue(env, "SUNSTACK_HOME")
	ran := filepath.Join(home, "ran", standInSID(601)+".json")
	must(t, os.MkdirAll(filepath.Dir(ran), 0700))
	must(t, os.WriteFile(ran, []byte("{}"), 0600))
	old := time.Now().Add(-30 * 24 * time.Hour)
	must(t, os.Chtimes(ran, old, old))
	cache := filepath.Join(home, "claude-config-dirs.json")
	must(t, os.WriteFile(cache, []byte(`["missing"]`), 0600))
	claudeList(t, env, map[string]any{"sessionId": standInSID(600), "cwd": p, "kind": "interactive", "status": "busy"})
	r := sh(t, p, env, "tmux", "tree", "--json")
	expect(t, r, 0, "tree without tmux")
	var tree sessionTree
	must(t, json.Unmarshal([]byte(r.out), &tree))
	if len(tree.NoPane) != 1 || tree.NoPane[0].Resume != "" || tree.NoPane[0].Project != filepath.Base(p) {
		t.Fatalf("live without a pane: %+v", tree)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Error("tree pruned history")
	}
	if string(readFileOr(cache)) != `["missing"]` {
		t.Error("tree changed the account cache")
	}
	for _, name := range []string{"teams.json", "host.json"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Errorf("tree created %s", name)
		}
	}
}
