//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// call runs an operation on this host with --json and reads its answer.
func (h *orgHost) call(t *testing.T, env []string, code int, args ...string) core.PaneResult {
	t.Helper()
	at := slices.Index(args, "--")
	if at < 0 {
		at = len(args)
	}
	r := sh(t, h.home, append(slices.Clone(h.env), env...), slices.Insert(slices.Clone(args), at, "--json")...)
	expect(t, r, code, strings.Join(args, " "))
	var got core.PaneResult
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("%v: %v: %s%s", args, err, r.out, r.stderr)
	}
	return got
}

// Every operation works on another host that gave control, each in one call
// with --json --yes. Without control nothing changes there, and a read is
// still the user's. An agent needs a grant for that host, and closes and
// reads only panes it made. Both logs have each operation, none its command.
func TestPanesOnAnotherHost(t *testing.T) {
	t.Parallel()
	hub, laptop, far, _ := terminalHosts(t)
	far.tmux(t, "resize-window", "-t", far.pane, "-x", "160", "-y", "50")
	at := func(pane string) string { return "laptop:" + pane }
	do := func(args ...string) core.PaneResult {
		t.Helper()
		got := hub.call(t, nil, 0, append(args, "--yes")...)
		if got.Result != "done" || got.Host != "laptop" || got.OpID == "" || got.Where == "" && got.Op != "close" {
			t.Errorf("%v: %+v", args, got)
		}
		return got
	}
	b := do("tmux", "split", at(far.pane), "--right", "--size", "40%")
	if b.Where != "tests:0.1" || far.show(t, b.Pane, "#{pane_width}") != "64" {
		t.Errorf("split: %+v", b)
	}
	c := do("tmux", "split", at(b.Pane)).Pane
	do("tmux", "resize", at(b.Pane), "--width", "50")
	if far.show(t, b.Pane, "#{pane_width}") != "50" {
		t.Error("not resized")
	}
	do("tmux", "zoom", at(c), "--on")
	do("tmux", "zoom", at(c), "--off")
	if got := do("tmux", "swap", at(b.Pane), at(c)); got.OtherPane != c || far.show(t, c, "#{pane_index}") != "1" {
		t.Errorf("swap: %+v", got)
	}
	logs := do("tmux", "new-window", "laptop:tests", "--name", "logs")
	do("tmux", "move", at(c), "--to", "laptop:tests:logs")
	if far.show(t, c, "#{window_name}") != "logs" {
		t.Error("not moved")
	}
	do("tmux", "layout", "laptop:tests:logs", "--layout", "columns")
	do("tmux", "rename-window", at(logs.Pane), "notes")
	do("tmux", "goto", at(logs.Pane))
	if got := far.show(t, logs.Pane, "#{window_name} #{window_active}#{pane_active} #{pane_at_top}#{pane_at_bottom}"); got != "notes 11 11" {
		t.Errorf("layout, rename, goto: %s", got)
	}
	do("tmux", "new-session", "laptop:kite")
	do("tmux", "rename-session", "laptop:kite", "billing")
	requireContains(t, far.tmux(t, "list-sessions", "-F", "#{session_name}"), "billing")
	// Without --yes a plan command shows its plan and changes nothing.
	before := far.show(t, c, "#{window_id}")
	r := hub.run(t, "tmux", "move", at(c), "--new-window", "--json")
	expect(t, r, 0, "preview")
	if requireContains(t, r.out, `"result":"preview"`, `"plan_id"`); far.show(t, c, "#{window_id}") != before {
		t.Error("a preview moved it")
	}

	// Close, the list, and undo.
	layout := far.show(t, far.pane, "#{window_layout}")
	if got := do("tmux", "close", at(b.Pane)); got.HiddenUntil == "" || got.Undo != "sunstack tmux undo "+at(b.Pane) {
		t.Errorf("close: %+v", got)
	}
	r = hub.run(t, "tmux", "hidden", "--host", "laptop")
	expect(t, r, 0, "hidden there")
	requireContains(t, r.out, b.Pane, "closed", "by user", "was tests:0.1")
	do("tmux", "undo", at(b.Pane))
	if got := far.show(t, far.pane, "#{window_layout}"); got != layout {
		t.Errorf("back to %s, was %s", got, layout)
	}

	// Look: every pane, and what scrolled off a screen.
	r = hub.run(t, "tmux", "tree", "--host", "laptop")
	expect(t, r, 0, "tree")
	requireContains(t, r.out, "tests (", "notes", far.pane, b.Pane)
	got := hub.call(t, nil, 3, "run", "--on", at(far.pane), "--new-window", "--wait", "--lines", "5", "--", "echo secret-word; seq 1 3000; exit 3")
	if got.ExitCode == nil || *got.ExitCode != 3 || got.Host != "laptop" || !got.Cut || !slices.Equal(got.Lines, []string{"2996", "2997", "2998", "2999", "3000"}) {
		t.Errorf("run there: %+v", got)
	}
	r = hub.run(t, "peek", at(got.Pane), "--lines", "1500")
	expect(t, r, 0, "peek")
	if lines := strings.Split(strings.TrimSpace(r.out), "\n"); len(lines) != 1501 || lines[1] != "1501" {
		t.Errorf("%d lines, from %q", len(lines), lines[min(1, len(lines)-1)])
	}
	expect(t, hub.run(t, "run", "--result", at(got.Pane)), 3, "read it again")
	for _, no := range []struct{ reason, args string }{{"no_pane", "tmux split laptop:%99"}, {"no_folder", "tmux new-session laptop:demo --dir /no/such/folder"}} {
		code := map[string]int{"no_pane": 1, "no_folder": 2}[no.reason]
		if got := hub.call(t, nil, code, strings.Fields(no.args)...); got.Reason != no.reason || got.Host != "laptop" || got.Result != "refused" {
			t.Errorf("%s: %+v", no.args, got)
		}
	}

	// An agent on the asking host.
	me := standInSID(710)
	agent := []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + me}
	if got := hub.call(t, agent, 4, "tmux", "split", at(far.pane)); got.Reason != "no_grant" {
		t.Errorf("no grant: %+v", got)
	}
	for _, args := range [][]string{{"tmux", "tree", "--host", "laptop"}, {"tmux", "hidden", "--host", "laptop"}, {"peek", at(far.pane)}} {
		r := sh(t, hub.home, append(slices.Clone(hub.env), agent...), args...)
		if r.code == 0 || !strings.Contains(r.stderr, "user_only") {
			t.Errorf("an agent read %v: %d %s", args, r.code, r.out)
		}
	}
	claudeList(t, hub.env, map[string]any{"sessionId": me, "pid": os.Getpid(), "cwd": hub.home, "kind": "interactive", "status": "idle"})
	grant := func(kinds string) string {
		r := hub.run(t, "grant", me, "--task", "test there", "--to", "host:laptop", "--kinds", kinds, "--json")
		expect(t, r, 0, "grant")
		var g core.Grant
		must(t, json.Unmarshal([]byte(r.out), &g))
		return g.ID
	}
	layoutGrant, runGrant := grant("layout"), grant("run")
	mine := hub.call(t, agent, 0, "tmux", "split", at(far.pane), "--grant", layoutGrant)
	if far.show(t, mine.Pane, "#{@sunstack_made_by}") != me {
		t.Error("not marked as the agent's")
	}
	if got := hub.call(t, agent, 1, "tmux", "close", at(far.pane), "--grant", layoutGrant); got.Reason != "not_yours" {
		t.Errorf("an agent closed a pane it did not make: %+v", got)
	}
	hub.call(t, agent, 0, "tmux", "close", at(mine.Pane), "--grant", layoutGrant)
	if got := hub.call(t, agent, 4, "run", "--on", at(far.pane), "--grant", layoutGrant, "--", "true"); got.Reason != "out_of_scope" {
		t.Errorf("a command under a layout grant: %+v", got)
	}
	if got := hub.call(t, agent, 0, "run", "--on", at(far.pane), "--wait", "--close", "--grant", runGrant, "--", "echo ok"); !slices.Equal(got.Lines, []string{"ok"}) || got.Pane != "" {
		t.Errorf("an agent's command: %+v", got)
	}
	if got := hub.call(t, agent, 1, "run", "--result", at(got.Pane)); got.Reason != "not_yours" {
		t.Errorf("an agent read a pane it did not make: %+v", got)
	}

	// Without control: no change, and the user still reads.
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--no-control"), 0, "no control")
	panes := far.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")
	if got := hub.call(t, nil, 1, "tmux", "split", at(far.pane)); got.Reason != "no_control" || !strings.Contains(got.Message, "sunstack org trust hub-host --control") {
		t.Errorf("without control: %+v", got)
	}
	if far.tmux(t, "list-panes", "-a", "-F", "#{pane_id}") != panes {
		t.Error("changed without control")
	}
	expect(t, hub.run(t, "tmux", "tree", "--host", "laptop"), 0, "peek is enough to look")
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	expect(t, laptop.run(t, "org", "deny", "hub-host", "peek"), 0, "no peek")
	expect(t, hub.run(t, "tmux", "tree", "--host", "laptop"), 0, "control is enough to look")

	asked, ran := readText(t, hub.file("log/ops.jsonl")), readText(t, laptop.file("log/ops.jsonl"))
	requireContains(t, asked, `"op":"split","class":"layout","host":"laptop","target":"`+far.pane, `"side":"asked"`, `"basis":"grant:`+runGrant, `"result":"no_control"`)
	requireContains(t, ran, `"side":"ran","from_host":"hub-host"`, `"op":"run","class":"starts"`, `"session":"`+me, `"result":"no_control"`)
	for _, h := range []*orgHost{hub, laptop} {
		must(t, filepath.WalkDir(h.home, func(path string, e os.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if b, _ := os.ReadFile(path); strings.Contains(string(b), "secret-word") {
					t.Errorf("%s has the command's text", path)
				}
			}
			return nil
		}))
	}
	expect(t, laptop.run(t, "org", "allow", "hub-host", "peek"), 0, "peek again")
	out := hub.run(t, "review", "--host", "all", "--json").out
	for _, rule := range []string{"one_sided", "no_grant", "outside_grant", "result_differs"} {
		if strings.Contains(out, `"rule":"`+rule) {
			t.Errorf("review has %s: %s", rule, out)
		}
	}
}
