//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	if want := map[bool]string{true: "done", false: "refused"}[code == 0]; got.Result != want && got.Op != "run" || got.Schema != 1 || got.Host == "" || code != 0 && got.Op != "run" && got.Reason == "" {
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
		{"usage", "split " + above + " --left --right"}, {"usage", "swap " + above + " " + above}, {"no_tmux_session", "new-window nowhere"}, {"invalid_name", "new-session _sunstack_hidden"},
	} {
		code := 1
		if c.reason == "usage" || c.reason == "invalid_name" {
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

// A closed pane keeps its program for a time and comes back to its place,
// its layout and its process; at the limit it ends. One that is hidden has no
// limit. Whatever is done with plain tmux meanwhile, nothing is lost.
func TestPaneCloseUndo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, isolatedEnv(t))
	s.tmux(t, "resize-window", "-t", s.pane, "-x", "160", "-y", "50")
	// A server that ends sessions nobody is attached to must not end these.
	s.tmux(t, "set-option", "-t", "tests", "destroy-unattached", "off")
	s.tmux(t, "set-option", "-g", "destroy-unattached", "on")
	split := func(at, how string) string {
		return s.tmux(t, "split-window", "-d", how, "-t", at, "-P", "-F", "#{pane_id}", "/bin/sh")
	}
	b := split(s.pane, "-h")
	c := split(b, "-v")
	d := split(s.pane, "-v")
	state := func() string {
		return s.show(t, s.pane, "#{window_layout}") + " " + s.tmux(t, "list-panes", "-t", s.pane, "-F", "#{pane_id}:#{pane_pid}")
	}
	alive := func(pane string) bool {
		return strings.Contains(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}")+"\n", pane+"\n")
	}
	for _, pane := range []string{b, c, d} {
		before, size := state(), s.show(t, pane, "#{pane_width}x#{pane_height}")
		got := paneCall(t, s, dir, 0, "tmux", "close", pane)
		until, err := time.Parse(time.RFC3339, got.HiddenUntil)
		if err != nil || time.Until(until) < 9*time.Minute || got.Undo != "sunstack tmux undo "+pane {
			t.Errorf("close: %+v", got)
		}
		if now := s.show(t, pane, "#{session_name} #{pane_width}x#{pane_height}"); now != core.HiddenSession+" "+size {
			t.Errorf("hidden as %s, was %s", now, size)
		}
		var l hiddenList
		must(t, json.Unmarshal([]byte(sh(t, dir, s.env, "tmux", "hidden", "--json").out), &l))
		if len(l.Panes) != 1 || l.Panes[0].Pane != pane || l.Panes[0].Kind != "closed" || l.Panes[0].By != "user" || l.Panes[0].Until == "" || !strings.HasPrefix(l.Panes[0].From, "tests:0.") {
			t.Errorf("hidden: %+v", l)
		}
		requireContains(t, sh(t, dir, s.env, "tmux", "tree").out, "Hidden panes", "closed, hidden until")
		if got := paneCall(t, s, dir, 0, "tmux", "undo"); got.Pane != pane || got.Message != "" || !strings.HasPrefix(got.Where, "tests:0.") {
			t.Errorf("undo: %+v", got)
		}
		if after := state(); after != before {
			t.Errorf("pane %s came back to\n%s\nand not to\n%s", pane, after, before)
		}
	}
	if s.tmux(t, "list-sessions", "-F", "#{session_name}") != "tests" {
		t.Error("the hidden session outlives its panes")
	}
	// The window changed meanwhile, then it ended, then its tmux session did.
	paneCall(t, s, dir, 0, "tmux", "close", c)
	s.tmux(t, "kill-pane", "-t", d)
	if got := paneCall(t, s, dir, 0, "tmux", "undo", c); !strings.Contains(got.Message, "changed since") || !strings.HasPrefix(got.Where, "tests:0.") {
		t.Errorf("undo in a changed window: %+v", got)
	}
	w := s.tmux(t, "new-window", "-d", "-t", "tests:5", "-n", "shop", "-P", "-F", "#{pane_id}", "/bin/sh")
	e := split(w, "-h")
	paneCall(t, s, dir, 0, "tmux", "hide", e)
	s.tmux(t, "kill-pane", "-t", w)
	if got := paneCall(t, s, dir, 0, "tmux", "undo", e); got.Where != "tests:5.0" || got.Window != "shop" || !strings.Contains(got.Message, "window has ended") {
		t.Errorf("undo with no window: %+v", got)
	}
	solo := s.tmux(t, "new-session", "-d", "-s", "solo", "-n", "desk", "-x", "90", "-y", "30", "-P", "-F", "#{pane_id}", "/bin/sh", ";", "set-option", "-t", "solo", "destroy-unattached", "off")
	two := split(solo, "-h")
	before := s.show(t, solo, "#{window_layout} #{window_id}")
	if got := paneCall(t, s, dir, 0, "tmux", "close", "solo:desk", "--for", "1h"); got.WindowID == "" {
		t.Errorf("close a window: %+v", got)
	}
	if strings.Contains(s.tmux(t, "list-sessions", "-F", "#{session_name}"), "solo") {
		t.Error("the session did not end with its only window")
	}
	if got := paneCall(t, s, dir, 0, "tmux", "undo", two); !strings.HasPrefix(got.Where, "solo:0.") || got.Window != "desk" || s.show(t, solo, "#{window_layout} #{window_id}") != before || len(strings.Fields(s.tmux(t, "list-panes", "-s", "-t", "solo", "-F", "#{pane_id}"))) != 2 {
		t.Errorf("undo of a window whose session ended: %+v, %s", got, before)
	}
	// The limit. A pane that plain tmux took out of hiding is not touched, and
	// neither is one that was brought back and hidden again.
	taken, again, ends := split(s.pane, "-v"), split(b, "-v"), split(e, "-v")
	for _, pane := range []string{taken, again, ends} {
		paneCall(t, s, dir, 0, "tmux", "close", pane, "--for", "2s")
	}
	s.tmux(t, "move-window", "-d", "-s", taken, "-t", "tests:20")
	paneCall(t, s, dir, 0, "tmux", "undo", again)
	paneCall(t, s, dir, 0, "tmux", "hide", again)
	if !alive(ends) {
		t.Error("closed before its time")
	}
	eventually(t, "the limit", func() bool { return !alive(ends) })
	time.Sleep(700 * time.Millisecond)
	if !alive(taken) || !alive(again) {
		t.Errorf("ended a pane that is not closed: taken %v, hidden again %v", alive(taken), alive(again))
	}
	if got := paneCall(t, s, dir, 1, "tmux", "undo", ends); got.Reason != "no_pane" {
		t.Errorf("undo after the limit: %+v", got)
	}
	// Someone looks into the hidden session with tmux itself, and splits there.
	client := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), "-S", s.socket, "-C", "attach-session", "-t", core.HiddenSession)
	client.Env = append(cleanEnv(), s.env...)
	in, err := client.StdinPipe()
	must(t, err)
	must(t, client.Start())
	t.Cleanup(func() { in.Close(); client.Wait() })
	eventually(t, "a client there", func() bool { return s.tmux(t, "list-clients") != "" })
	extra := split(again, "-h")
	if got := paneCall(t, s, dir, 0, "tmux", "undo", again); !strings.HasPrefix(got.Where, "tests:0.") {
		t.Errorf("undo beside a pane of the user's: %+v", got)
	}
	if !alive(extra) {
		t.Error("the user's own pane ended")
	}
	// A pane with an agent in it can be closed too, with a word on the cost.
	worker := *s
	worker.pane = split(s.pane, "-v")
	worker.start(t, "claude", "idle")
	if got := paneCall(t, s, dir, 0, "tmux", "close", worker.pane); !strings.Contains(got.Message, "Claude Code session in pane "+worker.pane+" goes on working there, unseen") {
		t.Errorf("close with an agent: %+v", got)
	}
	// At once, only when that is confirmed.
	if got := paneCall(t, s, dir, 2, "tmux", "close", again, "--now"); got.Reason != "confirm" || !alive(again) {
		t.Errorf("--now with no yes: %+v", got)
	}
	paneCall(t, s, dir, 0, "tmux", "close", again, "--now", "--yes")
	if alive(again) {
		t.Error("--now left it")
	}
}

// run starts a command in a new pane and can wait for its exit code, also of
// one that ends at once. Its text is in no log.
func TestRunInPane(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, isolatedEnv(t))
	got := paneCall(t, s, dir, 7, "run", "--wait", "--name", "tests", "--", "echo secret-word; seq 1 40; exit 7")
	if got.ExitCode == nil || *got.ExitCode != 7 || *got.Running || !got.Cut || len(got.Lines) != core.RunLines || got.Lines[len(got.Lines)-1] != "40" {
		t.Fatalf("run: %+v", got)
	}
	r := sh(t, dir, s.env, "run", "--result", got.Pane, "--lines", "60")
	expect(t, r, 7, "read it later")
	if lines := strings.Split(strings.TrimSpace(r.out), "\n"); len(lines) != 41 || lines[0] != "secret-word" {
		t.Errorf("all its lines: %q", lines)
	}
	requireContains(t, sh(t, dir, s.env, "tmux", "tree").out, "tests  ended with 7")
	requireContains(t, sh(t, dir, s.env, "peek", got.Pane, "--lines", "60").out, "secret-word\n1\n2\n")
	// Each word as it was typed.
	r = sh(t, dir, s.env, "run", "--wait", "--close", "--", "printf", "%s|", "a b", "$HOME", "it's")
	expect(t, r, 0, "words")
	requireContains(t, r.out, "a b|$HOME|it's|")
	if n := len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))); n != 2 {
		t.Errorf("%d panes: --close left one", n)
	}
	r = sh(t, dir, s.env, "run", "--wait", "--", "kill -9 $$")
	expect(t, r, 137, "ended by a signal, as a shell reports it")
	long := paneCall(t, s, dir, 0, "run", "--new-window", "--", "sleep 30")
	if !*long.Running || long.Where == "" || s.show(t, long.Pane, "#{window_index}") == "0" {
		t.Errorf("not waited for: %+v", long)
	}
	r = sh(t, dir, s.env, "run", "--wait", "--timeout", "1", "--", "sleep 30")
	expect(t, r, core.ExitWait, "longer than the timeout")
	expect(t, sh(t, dir, s.env, "run", "--wait"), 2, "no command")
	home := envValue(s.env, "SUNSTACK_HOME")
	must(t, filepath.WalkDir(home, func(path string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "secret-word") {
				t.Errorf("%s has the command's text", path)
			}
		}
		return err
	}))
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
	paneCall(t, &agent, own, 0, "run", "--", "true")
	for _, args := range [][]string{{"tmux", "split", theirs}, {"tmux", "rename-session", "tests", "x"}, {"tmux", "hide", theirs}, {"tmux", "split", mine, "--dir", other}, {"run", "--on", theirs, "--", "true"}, {"tmux", "swap", mine, theirs}} {
		if got := paneCall(t, &agent, own, 4, args...); got.Reason != "no_grant" {
			t.Errorf("%v: %+v", args, got)
		}
	}
	if got := paneCall(t, &agent, own, 4, "tmux", "close", theirs); got.Reason != "not_yours" {
		t.Errorf("close a pane of others: %+v", got)
	}
	if got := paneCall(t, &agent, own, 2, "tmux", "close", s.pane); got.Reason != "self" {
		t.Errorf("close a pane it did not make: %+v", got)
	}
	paneCall(t, &agent, own, 0, "tmux", "close", mine)
	paneCall(t, &agent, own, 0, "tmux", "undo", mine)
	claudeList(t, s.env, map[string]any{"sessionId": me, "pid": os.Getpid(), "cwd": own, "kind": "interactive", "status": "idle"})
	r := sh(t, own, s.env, "grant", me, "--task", "tidy up", "--to", other, "--kinds", "layout", "--json")
	expect(t, r, 0, "the user gives a grant")
	var g core.Grant
	must(t, json.Unmarshal([]byte(r.out), &g))
	paneCall(t, &agent, own, 0, "tmux", "split", theirs, "--grant", g.ID)
	if got := paneCall(t, &agent, own, 4, "run", "--on", theirs, "--grant", g.ID, "--", "true"); got.Reason != "out_of_scope" {
		t.Errorf("run under a layout grant: %+v", got)
	}
	log := readText(t, filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "log", "ops.jsonl"))
	requireContains(t, log, `"basis":"own"`, `"basis":"grant:`+g.ID, `"basis":"started"`)
	if out := sh(t, own, s.env, "review", "--json").out; strings.Contains(out, `"no_grant"`) || strings.Contains(out, "outside_grant") {
		t.Errorf("review: %s", out)
	}
}
