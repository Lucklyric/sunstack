//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

func TestSessionLinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	s.tmux(t, "set-option", "-p", "-t", s.pane, "@sunstack_label", "pm")
	s.start(t, "claude", "idle")
	parent := standInSID(launches(t, s.env)[0].PID)
	env := append(s.env, "CLAUDE_CODE_SESSION_ID="+parent)
	expect(t, sh(t, dir, env, "spawn", "--free", "--dir", dir, "--name", "tech-pm", "--tool", "claude"), 0, "start free")
	eventually(t, "child launcher", func() bool { return len(launches(t, env)) == 2 })
	var sid string
	for _, l := range launches(t, env) {
		if id := standInSID(l.PID); id != parent {
			sid = id
		}
	}
	env = withTTYs(t, env)
	record := func() core.Ran {
		data, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", sid+".json"))
		must(t, err)
		if strings.Contains(string(data), "private text") {
			t.Fatal("body in link record")
		}
		var r core.Ran
		must(t, json.Unmarshal(data, &r))
		return r
	}
	check := func(link *core.SessionLink) {
		t.Helper()
		if link == nil || link.Name != "pm" || link.SessionID != parent {
			t.Fatalf("link: %+v", link)
		}
		_, err := time.Parse(time.RFC3339Nano, link.At)
		must(t, err)
	}
	check(record().StartedBy)
	expect(t, sh(t, dir, env, "drive", "tech-pm", "review private text"), 0, "drive child")
	check(record().LastDrivenBy)
	send := func() {
		expect(t, sh(t, dir, env, "send", sid, "private text", "--no-nudge", "--op", "send-once"), 0, "message child")
	}
	send()
	first := record()
	check(first.LastMessagedBy)
	send()
	expect(t, sh(t, dir, env, "drive", "tech-pm", "--reply"), 0, "read again")
	coreRecord := record()
	if *coreRecord.LastDrivenBy != *first.LastDrivenBy || *coreRecord.LastMessagedBy != *first.LastMessagedBy {
		t.Fatal("replay or read changed links")
	}
	run := func(args ...string) string {
		r := sh(t, dir, env, append([]string{"tmux", "tree", "--by", "project"}, args...)...)
		expect(t, r, 0, "tree")
		return r.out
	}
	text := run()
	requireContains(t, text, "started by pm", "last driven by pm", "last messaged by pm")
	if !strings.Contains(text, "\n    "+s.socket) || strings.Index(text, "claude pm ") > strings.Index(text, "claude tech-pm ") {
		t.Fatalf("no child indentation: %s", text)
	}
	var tree sessionTree
	must(t, json.Unmarshal([]byte(run("--json")), &tree))
	if len(tree.Projects) != 1 || len(tree.Projects[0].Sessions) != 2 {
		t.Fatalf("tree: %+v", tree)
	}
	for _, row := range tree.Projects[0].Sessions {
		if row.SessionID == sid {
			check(row.StartedBy)
			check(row.LastDrivenBy)
			check(row.LastMessagedBy)
		}
	}
	// Simulate a closed free session with CLI history, as in TestOrgClosed.
	home := envValue(env, "HOME")
	slug := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(dir, "-")
	folder := filepath.Join(home, ".claude", "projects", slug)
	must(t, os.MkdirAll(folder, 0700))
	must(t, os.Rename(filepath.Join(home, ".claude", "projects", "test", sid+".jsonl"), filepath.Join(folder, sid+".jsonl")))
	history, err := json.Marshal(map[string]any{"sessionId": sid, "project": dir, "timestamp": time.Now().UnixMilli()})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(home, ".claude", "history.jsonl"), history, 0600))
	claudeList(t, env)
	var closed sessionTree
	must(t, json.Unmarshal([]byte(run("--json")), &closed))
	if len(closed.NoPane) != 1 {
		t.Fatalf("closed: %+v", closed)
	}
	row := closed.NoPane[0]
	check(row.StartedBy)
	check(row.LastDrivenBy)
	check(row.LastMessagedBy)
	if !core.SamePath(row.Cwd, dir) || row.Name != "tech-pm" || row.Tool != "claude" || row.LastActive == "" || row.Project == "" || !strings.HasPrefix(row.Resume, "sunstack reopen "+sid) {
		t.Fatalf("closed: %+v", row)
	}
}

// The ask skill sees sessions, not just one result per role or agent.
// Run the same inventory commands from the first team with two more
// sessions of a single builder in a second team.
func TestAskBuilderInventory(t *testing.T) {
	t.Parallel()
	local, other := fixture(t), fixture(t)
	must(t, os.Rename(filepath.Join(other, "sunstack", "builder.alice"), filepath.Join(other, "sunstack", "builder.core")))
	s := privateTmux(t, local, isolatedEnv(t))
	cases := []struct{ root, agent, task string }{
		{local, "builder.alice", "one"}, {local, "builder.bob", "two"},
		{other, "builder.core", "three"}, {other, "builder.core", "four"},
	}
	var sessions []map[string]any
	ttys := map[string]string{}
	for i, c := range cases {
		pane := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-c", c.root, "/bin/sh")
		sid := standInSID(900 + i)
		ttys[strconv.Itoa(900+i)] = strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}"), "/dev/")
		sessions = append(sessions, map[string]any{"sessionId": sid, "pid": 900 + i, "cwd": c.root, "kind": "interactive", "status": "idle"})
		env := append(append([]string{}, s.env...), "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
		expect(t, sh(t, c.root, env, "as", c.agent, "--join", "--task", c.task, "--tool", "claude"), 0, "claim builder")
	}
	claudeList(t, s.env, sessions...)
	b, err := json.Marshal(ttys)
	must(t, err)
	env := append(s.env, "SUNSTACK_TEST_PROCESS_TTYS="+string(b))
	org := readOrg(t, local, env)
	r := sh(t, local, env, "tmux", "tree", "--by", "project", "--json")
	expect(t, r, 0, "builder inventory")
	var tree sessionTree
	must(t, json.Unmarshal([]byte(r.out), &tree))
	if len(tree.Projects) != 2 {
		t.Fatalf("expected both teams: %s", r.out)
	}
	seen := map[string]bool{}
	for _, p := range tree.Projects {
		for _, row := range p.Sessions {
			if strings.HasPrefix(row.Agent, "builder.") {
				seen[row.SessionID] = true
			}
		}
	}
	for i, c := range cases {
		sid := standInSID(900 + i)
		row := orgSession(org, sid)
		if !seen[sid] || row == nil || row.Agent != c.agent || !core.SamePath(row.TeamRoot, c.root) {
			t.Fatalf("missing %s in %s: %s", c.task, c.root, r.out)
		}
	}
}

func TestSendAgentSessionLinks(t *testing.T) {
	p, env := fixture(t), isolatedEnv(t)
	one, two := standInSID(520), standInSID(521)
	as := func(id string) []string { return append(append([]string{}, env...), "CODEX_THREAD_ID="+id) }
	expect(t, sh(t, p, as(one), "as", "reviewer", "--task", "one"), 0, "first session")
	expect(t, sh(t, p, as(two), "as", "reviewer", "--task", "two", "--join"), 0, "second session")
	first, second := standInSID(522), standInSID(523)
	send := func(from, target string) {
		expect(t, sh(t, p, as(from), "send", target, "update", "--no-nudge"), 0, "send")
	}
	read := func(id string) *core.SessionLink {
		var rec core.Ran
		path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", id+".json")
		if b, err := os.ReadFile(path); !os.IsNotExist(err) {
			must(t, err)
			must(t, json.Unmarshal(b, &rec))
		}
		return rec.LastMessagedBy
	}
	send(first, "reviewer")
	if read(one) != nil || read(two) != nil {
		t.Fatal("attributed an ambiguous agent inbox")
	}
	send(first, "reviewer_two")
	if r := read(two); r == nil || r.SessionID != first {
		t.Fatalf("missing first sender: %+v", r)
	}
	send(second, "reviewer_two")
	if r := read(two); r == nil || r.SessionID != second || read(one) != nil {
		t.Fatalf("wrong latest sender: %+v", r)
	}
}

func TestCodexDriverLink(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
	caller := standInSID(710)
	env := append(s.env, "CODEX_THREAD_ID="+caller)
	expect(t, sh(t, p, env, "drive", w, "please check", "--no-wait"), 0, "drive Codex")
	sid := standInSID(launches(t, env)[0].PID)
	path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", sid+".json")
	b, err := os.ReadFile(path)
	must(t, err)
	var rec core.Ran
	must(t, json.Unmarshal(b, &rec))
	if rec.LastDrivenBy == nil || rec.LastDrivenBy.SessionID != caller || rec.StartedBy != nil {
		t.Fatalf("driver: %+v", rec)
	}
}

func TestSpawnAgentLink(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	parent := standInSID(555)
	env := append(s.env, "CLAUDE_CODE_SESSION_ID="+parent)
	expect(t, sh(t, p, env, "as", "builder.alice", "--task", "work"), 0, "claim parent")
	expect(t, sh(t, p, env, "spawn", "reviewer", "--tool", "claude", "--place", "here"), 0, "spawn agent")
	eventually(t, "launched", func() bool { return len(launches(t, env)) == 1 })
	child := standInSID(launches(t, env)[0].PID)
	data, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", child+".json"))
	must(t, err)
	var rec core.Ran
	must(t, json.Unmarshal(data, &rec))
	if rec.StartedBy == nil || rec.StartedBy.SessionID != parent || rec.StartedBy.Name != "builder.alice_work" {
		t.Fatalf("agent starter: %+v", rec.StartedBy)
	}
}

func TestTreeProjectsWithinOneRepo(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	d := t.TempDir()
	s := privateTmux(t, d, env)
	must(t, exec.Command("git", "init", "-q", d).Run())
	must(t, exec.Command("git", "-C", d, "remote", "add", "origin", "https://example.test/acme/review.git").Run())
	dirs := []string{filepath.Join(d, "client"), filepath.Join(d, "worker")}
	panes := []string{s.pane, s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "/bin/sh")}
	var entries []map[string]any
	mapping := map[string]string{}
	for i, dir := range dirs {
		must(t, os.MkdirAll(dir, 0700))
		entries = append(entries, map[string]any{"sessionId": standInSID(610 + i), "pid": 610 + i, "cwd": dir, "status": "idle"})
		mapping[strconv.Itoa(610+i)] = strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", panes[i], "#{pane_tty}"), "/dev/")
	}
	claudeList(t, env, entries...)
	b, err := json.Marshal(mapping)
	must(t, err)
	env = append(s.env, "SUNSTACK_TEST_PROCESS_TTYS="+string(b))
	read := func(flags ...string) sessionTree {
		r := sh(t, d, env, append([]string{"tmux", "tree", "--json"}, flags...)...)
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		return tree
	}
	org := readOrg(t, d, env)
	projects := read("--by", "project").Projects
	windows := read().Sessions
	if len(projects) != 2 || len(windows) != 1 || len(windows[0].Windows) != 1 || len(windows[0].Windows[0].Panes) != 2 {
		t.Fatalf("projects=%+v windows=%+v", projects, windows)
	}
	for i, dir := range dirs {
		g := projects[i]
		sid := standInSID(610 + i)
		want := filepath.Base(dir)
		row := orgSession(org, sid)
		if g.Name != want || !core.SamePath(g.Root, dir) || g.Remote != "example.test/acme/review" || len(g.Sessions) != 1 || g.Sessions[0].SessionID != sid || g.Sessions[0].Project != want || row == nil || row.Project != want || row.Group == "" {
			t.Fatalf("project=%+v org=%+v", g, row)
		}
	}
	for _, r := range windows[0].Windows[0].Panes {
		if r.Project != filepath.Base(r.Cwd) || r.Remote != "example.test/acme/review" {
			t.Fatalf("window row: %+v", r)
		}
	}
	// A child in a nested folder follows its starter, independent of
	// scan order. A sibling with the same path prefix must stay separate.
	parentID, childID := standInSID(611), standInSID(610)
	entries[0]["name"] = "worker"
	entries[1]["name"] = "pm"
	record, err := json.Marshal(core.Ran{StartedBy: &core.SessionLink{SessionID: parentID, Name: "pm"}})
	must(t, err)
	ran := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran")
	must(t, os.MkdirAll(ran, 0700))
	must(t, os.WriteFile(filepath.Join(ran, childID+".json"), record, 0600))
	childDir := filepath.Join(dirs[1], "sub")
	must(t, os.MkdirAll(childDir, 0700))
	entries[0]["cwd"] = childDir
	claudeList(t, env, entries...)
	nested := read("--by", "project").Projects
	if len(nested) != 1 || !core.SamePath(nested[0].Root, dirs[1]) || len(nested[0].Sessions) != 2 {
		t.Fatalf("child lost its parent: %+v", nested)
	}
	seen := false
	for _, row := range nested[0].Sessions {
		if row.SessionID == childID {
			seen = row.Project == "sub" && row.StartedBy != nil && row.StartedBy.SessionID == parentID
		}
	}
	if !seen {
		t.Fatalf("missing child project or link: %+v", nested)
	}
	text := sh(t, d, env, "tmux", "tree", "--by", "project")
	expect(t, text, 0, "nested tree")
	lines := strings.Split(strings.TrimSpace(text.out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "  "+s.socket) || !strings.Contains(lines[1], "claude pm ") || !strings.HasPrefix(lines[2], "    "+s.socket) || !strings.Contains(lines[2], "claude worker ") {
		t.Fatalf("expected child under pm: %s", text.out)
	}
	entries[0]["cwd"] = dirs[1] + "-other"
	must(t, os.MkdirAll(dirs[1]+"-other", 0700))
	claudeList(t, env, entries...)
	if got := read("--by", "project"); len(got.Projects) != 2 {
		t.Fatalf("unrelated folder joined: %+v", got)
	}
}
