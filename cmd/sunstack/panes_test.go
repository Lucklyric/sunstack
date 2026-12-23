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

// paneCall runs an operation with --json and reads its answer.
func paneCall(t *testing.T, s *tmuxFixture, dir string, code int, args ...string) core.PaneResult {
	t.Helper()
	at := slices.Index(args, "--")
	if at < 0 {
		at = len(args)
	}
	r := sh(t, dir, s.env, slices.Insert(slices.Clone(args), at, "--json")...)
	expect(t, r, code, strings.Join(args, " "))
	var got core.PaneResult
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("%v: %v: %s%s", args, err, r.out, r.stderr)
	}
	if want := map[bool]string{true: "done", false: "refused"}[code == 0]; got.Result != want || got.Schema != 1 || got.Host == "" || code != 0 && got.Reason == "" {
		t.Fatalf("%v: %s", args, r.out)
	}
	return got
}

// Every layout operation works on plain shells, says where the pane is now,
// and is a line in the operation log.
func TestPaneLayout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, isolatedEnv(t))
	s.tmux(t, "resize-window", "-t", s.pane, "-x", "160", "-y", "50")
	right := paneCall(t, s, dir, 0, "tmux", "split", s.pane, "--right", "--size", "40%", "--dir", ".")
	if right.Pane == "" || right.OpID == "" || right.Where != "tests:0.1" || right.WindowID == "" || right.Session != "tests" || right.Server == "" {
		t.Fatalf("split: %+v", right)
	}
	if w := s.show(t, right.Pane, "#{pane_width} #{pane_active} #{pane_current_path}"); w != "64 0 "+realDir(t, dir) {
		t.Errorf("the new pane: %s", w)
	}
	above := paneCall(t, s, dir, 0, "tmux", "split", right.Pane, "--above").Pane
	if s.show(t, above, "#{pane_at_top}#{pane_at_right}") != "11" {
		t.Error("above is not above")
	}
	paneCall(t, s, dir, 0, "tmux", "resize", right.Pane, "--width", "50", "--height", "10")
	if got := s.show(t, right.Pane, "#{pane_width}x#{pane_height}"); got != "50x10" {
		t.Errorf("resize: %s", got)
	}
	zoomed := func() string {
		return s.tmux(t, "list-panes", "-t", s.pane, "-f", "#{&&:#{window_zoomed_flag},#{pane_active}}", "-F", "#{pane_id}")
	}
	paneCall(t, s, dir, 0, "tmux", "zoom", above, "--on")
	paneCall(t, s, dir, 0, "tmux", "zoom", above, "--on")
	if zoomed() != above {
		t.Errorf("zoomed: %q", zoomed())
	}
	paneCall(t, s, dir, 0, "tmux", "zoom", right.Pane, "--on")
	if zoomed() != right.Pane {
		t.Errorf("zoomed on another: %q", zoomed())
	}
	paneCall(t, s, dir, 0, "tmux", "zoom", right.Pane)
	paneCall(t, s, dir, 0, "tmux", "zoom", right.Pane, "--off")
	if zoomed() != "" {
		t.Errorf("still zoomed: %q", zoomed())
	}
	was := s.show(t, above, "#{pane_index}")
	if got := paneCall(t, s, dir, 0, "tmux", "swap", above, s.pane); got.OtherPane != s.pane || s.show(t, s.pane, "#{pane_index}") != was {
		t.Errorf("swap: %+v", got)
	}
	win := paneCall(t, s, dir, 0, "tmux", "new-window", "tests", "--name", "logs")
	if win.Window != "logs" || s.show(t, s.pane, "#{window_active}") != "1" {
		t.Errorf("new window: %+v", win)
	}
	moved := paneCall(t, s, dir, 0, "tmux", "move", above, "--to", "tests:logs", "--yes")
	if moved.Window != "logs" || s.show(t, above, "#{window_name}") != "logs" {
		t.Errorf("move: %+v", moved)
	}
	paneCall(t, s, dir, 0, "tmux", "layout", "tests:logs", "--layout", "columns", "--yes")
	if s.show(t, above, "#{pane_at_top}#{pane_at_bottom}") != "11" {
		t.Error("columns are not side by side")
	}
	fresh := paneCall(t, s, dir, 0, "tmux", "new-session", "kite", "--dir", dir)
	paneCall(t, s, dir, 0, "tmux", "rename-session", "kite", "billing")
	if fresh.Session != "kite" || s.show(t, fresh.Pane, "#{session_name}") != "billing" {
		t.Errorf("new session: %+v", fresh)
	}
	for _, c := range []struct{ reason, args string }{
		{"no_pane", "split %99"}, {"session_exists", "new-session tests"}, {"alone", "zoom " + fresh.Pane + " --on"}, {"usage", "resize " + above},
		{"usage", "split " + above + " --left --right"}, {"usage", "swap " + above + " " + above}, {"no_tmux_session", "new-window nowhere"},
	} {
		code := 1
		if c.reason == "usage" {
			code = 2
		}
		if got := paneCall(t, s, dir, code, append([]string{"tmux"}, strings.Fields(c.args)...)...); got.Reason != c.reason {
			t.Errorf("%s: %+v", c.args, got)
		}
	}
	log := readText(t, filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "log", "ops.jsonl"))
	for _, want := range []string{`"op":"split","class":"layout"`, `"side":"here"`, `"op":"new-session"`, `"basis":"user"`, `"result":"ok"`, right.OpID} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %s:\n%s", want, log)
		}
	}
	if out := sh(t, dir, s.env, "review", "--json").out; !strings.Contains(out, `"findings":[]`) {
		t.Errorf("review: %s", out)
	}
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(dir)
	must(t, err)
	return d
}

// An agent is free on its own ground, needs a grant elsewhere, and closes
// only panes it made.
func TestPaneGround(t *testing.T) {
	t.Parallel()
	own, other := filepath.Join(t.TempDir(), "kite"), filepath.Join(t.TempDir(), "billing")
	must(t, os.MkdirAll(own, 0o755))
	must(t, os.MkdirAll(other, 0o755))
	s := privateTmux(t, own, isolatedEnv(t))
	me := standInSID(700)
	agent := *s
	agent.env = append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+me)
	theirs := s.tmux(t, "new-window", "-d", "-c", other, "-P", "-F", "#{pane_id}", "/bin/sh")
	mine := paneCall(t, &agent, own, 0, "tmux", "split", s.pane, "--right").Pane
	if s.show(t, mine, "#{@sunstack_made_by}") != me {
		t.Error("not marked as its own")
	}
	for _, args := range [][]string{{"tmux", "split", theirs}, {"tmux", "rename-session", "tests", "x"}, {"tmux", "split", mine, "--dir", other}, {"tmux", "swap", mine, theirs}} {
		if got := paneCall(t, &agent, own, 4, args...); got.Reason != "no_grant" {
			t.Errorf("%v: %+v", args, got)
		}
	}
	claudeList(t, s.env, map[string]any{"sessionId": me, "pid": os.Getpid(), "cwd": own, "kind": "interactive", "status": "idle"})
	r := sh(t, own, s.env, "grant", me, "--task", "tidy up", "--to", other, "--kinds", "layout", "--json")
	expect(t, r, 0, "the user gives a grant")
	var g core.Grant
	must(t, json.Unmarshal([]byte(r.out), &g))
	paneCall(t, &agent, own, 0, "tmux", "split", theirs, "--grant", g.ID)
	log := readText(t, filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "log", "ops.jsonl"))
	requireContains(t, log, `"basis":"own"`, `"basis":"grant:`+g.ID)
	if out := sh(t, own, s.env, "review", "--json").out; strings.Contains(out, `"no_grant"`) || strings.Contains(out, "outside_grant") {
		t.Errorf("review: %s", out)
	}
}
