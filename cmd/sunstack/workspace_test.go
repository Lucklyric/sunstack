//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

func workspaceFixture(t *testing.T, dir string) *tmuxFixture {
	t.Helper()
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	s.start(t, "claude", "idle")
	s.tmux(t, "rename-window", "-t", s.pane, "work")
	return s
}

func workspaceCall(t *testing.T, s *tmuxFixture, dir string, code int, args ...string) workReport {
	t.Helper()
	r := sh(t, dir, withTTYs(t, s.env), append(append([]string{"tmux"}, args...), "--json")...)
	expect(t, r, code, strings.Join(args, " "))
	var report workReport
	if err := json.Unmarshal([]byte(r.out), &report); err != nil {
		t.Fatalf("bad JSON: %v: %s %s", err, r.out, r.stderr)
	}
	if code != 0 && report.Reason == "" {
		t.Fatalf("missing reason: %s", r.out)
	}
	return report
}

func workspaceClient(t *testing.T, s *tmuxFixture) {
	t.Helper()
	c := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), "-S", s.socket, "-C", "attach-session", "-t", "tests")
	c.Env = append(cleanEnv(), s.env...)
	input, err := c.StdinPipe()
	must(t, err)
	must(t, c.Start())
	t.Cleanup(func() { input.Close(); c.Wait() })
	eventually(t, "private control client", func() bool { return s.tmux(t, "list-clients") != "" })
}

func TestWorkspaceWindow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := workspaceFixture(t, dir)
	other := workspaceFixture(t, t.TempDir())
	s.env = append(s.env, "SUNSTACK_TMUX_SOCKET="+other.socket)
	w := s.tmux(t, "display-message", "-p", "-t", s.pane, "#{window_id}")
	// Keep the automatic name stable between preview and revalidation.
	// The command must still turn automatic renaming off.
	s.tmux(t, "set-window-option", "-t", w, "automatic-rename-format", "work")
	s.tmux(t, "set-window-option", "-t", w, "automatic-rename", "on")
	before := workspaceCall(t, s, dir, 0, "rename-window", w, "reviews")
	if len(before.Done) != 0 || !before.Plan.Panes[0].Auto || before.Plan.Socket != s.socket {
		t.Fatalf("bad plan: %+v", before)
	}
	report := workspaceCall(t, s, dir, 0, "rename-window", w, "reviews", "--yes")
	if len(report.Done) == 0 || s.tmux(t, "display-message", "-p", "-t", w, "#{window_name} #{automatic-rename}") != "reviews 0" || other.tmux(t, "display-message", "-p", "#{window_name}") != "work" {
		t.Fatal("wrong window or server")
	}
	stray := s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "/bin/sh")
	shell := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "shell-only", "/bin/sh")
	if got := workspaceCall(t, s, dir, 0, "rename-window", shell, "other", "--yes"); got.PaneResult.Result != "done" || got.Window != "other" || s.tmux(t, "display-message", "-p", "-t", shell, "#{window_name}") != "other" {
		t.Fatal(got)
	}
	layout := func() string {
		return s.tmux(t, "display-message", "-p", "-t", stray, "#{pane_pid} #{pane_width} #{pane_height} #{pane_title}")
	}
	original := layout()
	workspaceCall(t, s, dir, 0, "rename-window", w, "mixed", "--yes")
	if layout() != original || s.tmux(t, "display-message", "-p", "-t", stray, "#{window_name}") != "mixed" {
		t.Fatal("rename affected the shell")
	}
	preview := workspaceCall(t, s, dir, 0, "layout", w, "--layout", "tiled")
	if !preview.Plan.UserOnly || len(preview.Plan.OtherPanes) != 1 || preview.Plan.OtherPanes[0] != stray || !strings.Contains(strings.Join(preview.Plan.Steps, " "), stray) {
		t.Fatalf("mixed layout: %+v", preview.Plan)
	}
	if got := workspaceCall(t, s, dir, 2, "layout", w, "--layout", "tiled", "--yes"); got.Reason != "user_only" || layout() != original {
		t.Fatal(got)
	}
	// Confirm from an actual shell on this private server, not a pipe.
	out := filepath.Join(dir, "layout.json")
	command := "SUNSTACK_TEST_PROCESS_TTYS=" + core.ShellQuote(envValue(withTTYs(t, s.env), "SUNSTACK_TEST_PROCESS_TTYS")) + " " + core.ShellQuote(bin) + " tmux layout " + w + " --layout tiled --plan " + preview.Key + " --json > " + core.ShellQuote(out)
	s.tmux(t, "send-keys", "-t", shell, "-l", command)
	s.tmux(t, "send-keys", "-t", shell, "Enter")
	eventually(t, "terminal layout question", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", shell), "Apply this plan?") })
	s.tmux(t, "send-keys", "-t", shell, "y", "Enter")
	eventually(t, "approved layout", func() bool {
		var r workReport
		return json.Unmarshal([]byte(readFileOr(out)), &r) == nil && r.Key == preview.Key && len(r.Done) == len(preview.Plan.Steps)
	})
	second := *s
	second.pane = stray
	second.start(t, "claude", "idle")
	for _, kind := range []string{"tiled", "main-right"} {
		if kind == "main-right" && core.RequireTmux(kind) != nil {
			if r := workspaceCall(t, s, dir, 1, "layout", w, "--layout", kind, "--yes"); r.Reason != "tmux_too_old" {
				t.Fatal(r)
			}
			continue
		}
		r := workspaceCall(t, s, dir, 0, "layout", w, "--layout", kind, "--yes")
		if len(r.Done) != 1 {
			t.Fatal(r)
		}
	}
	guard := workspaceCall(t, s, dir, 0, "rename-window", w, "hold")
	var rows []map[string]any
	path := envValue(s.env, "SUNSTACK_CLAUDE_AGENTS")
	must(t, json.Unmarshal([]byte(readFileOr(path)), &rows))
	rows[0]["sessionId"] = standInSID(999)
	claudeList(t, s.env, rows...)
	if r := workspaceCall(t, s, dir, 2, "rename-window", w, "hold", "--yes", "--plan", guard.Key); r.Reason != "changed" {
		t.Fatalf("changed: %+v", r)
	}
}

func TestWorkspaceMixedJoin(t *testing.T) {
	for _, action := range []string{"move", "gather"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s := workspaceFixture(t, dir)
			shell := s.tmux(t, "split-window", "-h", "-d", "-t", s.pane, "-l", "40", "-P", "-F", "#{pane_id}", "printf 'keep-me\\n'; exec /bin/sh")
			state := func() string {
				return s.tmux(t, "display-message", "-p", "-t", shell, "#{pane_pid} #{window_id}") + " " + s.tmux(t, "capture-pane", "-p", "-t", shell)
			}
			eventually(t, "shell prompt", func() bool { return strings.Contains(state(), "keep-me") })
			worker := s.tmux(t, "split-window", "-d", "-t", s.pane, "-c", dir, "-P", "-F", "#{pane_id}", "/bin/sh")
			second := *s
			second.pane = worker
			second.start(t, "claude", "idle")
			s.tmux(t, "resize-pane", "-t", worker, "-y", "17")
			size := func() string {
				return s.tmux(t, "list-panes", "-t", shell, "-F", "#{pane_id} #{pane_width} #{pane_height}")
			}
			original := size()
			before := state()
			win := s.tmux(t, "display-message", "-p", "-t", shell, "#{window_id}")
			workspaceCall(t, s, dir, 0, "move", worker, "--new-window", "--yes")
			args := []string{"move", worker, "--to", win}
			if action == "gather" {
				s.tmux(t, "split-window", "-d", "-t", worker, "/bin/sh")
				args = []string{"gather", dir, "--into", "window"}
			}
			if action == "move" {
				extra := s.tmux(t, "split-window", "-d", "-t", s.pane, "-P", "-F", "#{pane_id}", "/bin/sh")
				changed := workspaceCall(t, s, dir, 0, args...)
				if changed.Plan.Moves[0].Restore != nil || !strings.Contains(changed.Plan.Steps[0], "default tmux layout") {
					t.Fatalf("changed pane set: %+v", changed.Plan)
				}
				s.tmux(t, "kill-pane", "-t", extra)
			}
			plan := workspaceCall(t, s, dir, 0, args...)
			if len(plan.Plan.Moves) != 1 || plan.Plan.Moves[0].Restore == nil {
				t.Fatalf("missing layout: %+v", plan.Plan)
			}
			if !plan.Plan.UserOnly || len(plan.Plan.OtherPanes) != 1 || plan.Plan.OtherPanes[0] != shell || !strings.Contains(plan.Plan.Steps[0], shell) {
				t.Fatalf("unexpected mixed plan: %+v", plan.Plan)
			}
			if got := workspaceCall(t, s, dir, 2, append(args, "--yes")...); got.Reason != "user_only" {
				t.Fatal(got)
			}
			// Confirm in a separate terminal. The shell in the destination receives no keys.
			control := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "/bin/sh")
			out := filepath.Join(dir, "join.json")
			line := "SUNSTACK_TEST_PROCESS_TTYS=" + core.ShellQuote(envValue(withTTYs(t, s.env), "SUNSTACK_TEST_PROCESS_TTYS")) + " " + core.ShellQuote(bin) + " tmux"
			for _, arg := range args {
				line += " " + core.ShellQuote(arg)
			}
			line += " --plan " + plan.Key + " --json > " + core.ShellQuote(out)
			s.tmux(t, "send-keys", "-t", control, "-l", line)
			s.tmux(t, "send-keys", "-t", control, "Enter")
			eventually(t, "join approval", func() bool {
				return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", control), "Apply this plan?")
			})
			s.tmux(t, "send-keys", "-t", control, "y", "Enter")
			var got workReport
			eventually(t, "join report", func() bool { return json.Unmarshal([]byte(readFileOr(out)), &got) == nil })
			if size() != original {
				t.Fatalf("sizes before %q after %q, result %+v", original, size(), got)
			}
			if len(got.Done) != 1 || s.tmux(t, "display-message", "-p", "-t", worker, "#{window_id}") != win || state() != before {
				t.Fatalf("join: %+v, shell before %q after %q", got, before, state())
			}
		})
	}
}

func TestWorkspaceRestoreOlderClaims(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	s := privateTmux(t, t.TempDir(), env)
	projects := map[string]string{}
	panes := []string{}
	for i, name := range []string{"orchard", "harbor"} {
		dir := fixture(t)
		must(t, os.WriteFile(filepath.Join(dir, "sunstack", "TEAM"), []byte("id: test-"+name+"\nname: "+name+"\n"), 0600))
		sid := standInSID(930 + i)
		projects[sid] = name
		pane := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-c", dir, "/bin/sh")
		panes = append(panes, pane)
		transcript(t, env, "claude", sid, dir)
		caller := append(append([]string{}, s.env...), "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
		expect(t, sh(t, dir, caller, "as", "reviewer", "--tool", "claude"), 0, "claim")
		// Older claims have a session ID but no recorded tmux location.
		must(t, os.Remove(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", sid+".json")))
	}
	for _, pane := range panes {
		s.tmux(t, "kill-pane", "-t", pane)
	}
	dir := t.TempDir()
	r := workspaceCall(t, s, dir, 2, "restore-session", "reviewer")
	if r.Reason != "ambiguous" || len(r.Matches) != 2 {
		t.Fatalf("missing choices: %+v", r)
	}
	text := sh(t, dir, s.env, "tmux", "restore-session", "reviewer")
	expect(t, text, 2, "choose a session")
	for _, m := range r.Matches {
		if projects[m.SessionID] != m.Project || m.Project == "" || m.LastActive == "" || m.LastActive == "unknown" {
			t.Fatalf("bad choice: %+v", m)
		}
		requireContains(t, text.stderr, m.SessionID, m.Project, m.LastActive)
		delete(projects, m.SessionID)
		next := workspaceCall(t, s, dir, 1, "restore-session", m.SessionID, "--yes")
		want := "sunstack reopen " + m.SessionID
		if next.Reason != "no_location" || next.NextCommand != want {
			t.Fatalf("missing alternative: %+v", next)
		}
		requireContains(t, next.Message, "no window was recorded", want)
		fallback := sh(t, dir, s.env, "tmux", "restore-session", m.SessionID)
		expect(t, fallback, 1, "lost before window tracking")
		requireContains(t, fallback.stderr, want)
	}
	if len(launches(t, env)) != 0 {
		t.Fatal("recovery advice launched a session")
	}
}

func TestWorkspaceProjectNameBeforeLocalFolder(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	project := filepath.Join(base, "active", "sunstack")
	caller := filepath.Join(base, "caller")
	shadow := filepath.Join(caller, "sunstack")
	fallback := filepath.Join(caller, "local")
	for _, d := range []string{project, shadow, fallback} {
		must(t, os.MkdirAll(d, 0700))
	}
	s := workspaceFixture(t, project)
	for _, args := range [][]string{{"gather", "sunstack", "--into", "window"}, {"open", "sunstack"}} {
		r := workspaceCall(t, s, caller, 0, args...)
		if !core.SamePath(r.Plan.Target, project) || len(r.Plan.Panes) != 1 || r.Plan.Panes[0].Pane != s.pane || r.Plan.Launch != nil {
			t.Fatalf("local folder shadowed live project: %+v", r.Plan)
		}
	}
	for ref, want := range map[string]string{"./sunstack": shadow, shadow: shadow, ".": caller, "..": base, "local": fallback} {
		got := workspaceCall(t, s, caller, 0, "open", ref)
		if !core.SamePath(got.Plan.Target, want) || got.Plan.Launch == nil {
			t.Fatalf("folder %q resolved to %+v", ref, got.Plan)
		}
	}
	newWorkerWindow(t, s, "another", shadow)
	if got := workspaceCall(t, s, caller, 2, "open", "sunstack"); got.Reason != "ambiguous" {
		t.Fatal(got)
	}
	if got := workspaceCall(t, s, caller, 0, "gather", "./sunstack", "--into", "window"); !core.SamePath(got.Plan.Target, shadow) {
		t.Fatal(got.Plan)
	}
}

func TestWorkspaceVersionGate(t *testing.T) {
	d := t.TempDir()
	s := workspaceFixture(t, d)
	s.env = append(s.env, "SUNSTACK_TEST_TMUX_VERSION=3.4")
	got := workspaceCall(t, s, d, 1, "layout", "work", "--layout", "main-right", "--yes")
	if got.Reason != "tmux_too_old" || len(got.Done) != 0 {
		t.Fatal(got)
	}
	health := sh(t, d, s.env, "health")
	requireContains(t, health.out, "3.4", "main-right", "9.9.9")
	r := sh(t, d, s.env, "launch", "list", "--json")
	requireContains(t, r.out, `"versions"`, `"version":"9.9.9"`)
}

func TestWorkspaceOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	preview := workspaceCall(t, s, dir, 0, "open", dir)
	if !preview.Plan.UserOnly || preview.Plan.Launch.Operation != "spawn" || len(launches(t, s.env)) != 0 {
		t.Fatal(preview)
	}
	agent := *s
	agent.env = append(s.env, "CODEX_THREAD_ID="+standInSID(910))
	if got := workspaceCall(t, &agent, dir, 2, "open", dir, "--yes"); got.Reason != "user_only" || len(launches(t, s.env)) != 0 {
		t.Fatal(got)
	}
	result := workspaceCall(t, s, dir, 0, "open", dir, "--plan", preview.Key, "--yes")
	if len(result.Done) != 1 || len(launches(t, s.env)) != 1 {
		t.Fatal(result)
	}
	if got := workspaceCall(t, s, dir, 0, "open", dir); got.Plan.Launch != nil {
		t.Fatal("would duplicate workspace")
	}
}

func TestWorkspaceRestore(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	sid := standInSID(816)
	transcript(t, s.env, "claude", sid, dir)
	pane := s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "original", "-c", dir, "/bin/sh")
	env := append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid, "TMUX_PANE="+pane)
	claim := sh(t, dir, env, "as", "reviewer", "--tool", "claude")
	expect(t, claim, 0, "claim")
	path := filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", sid+".json")
	var record map[string]any
	must(t, json.Unmarshal([]byte(readFileOr(path)), &record))
	record["launcher"] = "claude"
	b, err := json.Marshal(record)
	must(t, err)
	must(t, os.WriteFile(path, b, 0600))
	s.tmux(t, "kill-pane", "-t", pane)
	r := workspaceCall(t, s, dir, 0, "restore-session", "reviewer")
	if r.Plan.Launch.Target != sid || len(launches(t, env)) != 0 {
		t.Fatal(r)
	}
	got := workspaceCall(t, s, dir, 0, "restore-session", sid, "--yes")
	if len(got.Done) != 1 || len(launches(t, env)) != 1 {
		t.Fatal(got)
	}
	requireContains(t, s.tmux(t, "list-windows", "-F", "#{window_name}"), "original")
}

func TestWorkspaceGoto(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := workspaceFixture(t, dir)
	workspaceClient(t, s)
	w := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "second CLI", func() bool { return len(launches(t, s.env)) == 2 })
	s.tmux(t, "select-pane", "-t", s.pane)
	// The free session keeps its identity and remains drivable after a move.
	moved := workspaceCall(t, s, dir, 0, "move", w, "--new-window", "--yes")
	if len(moved.Done) != 1 {
		t.Fatal(moved)
	}
	sid := moved.Plan.Panes[0].ID
	plan := workspaceCall(t, s, dir, 0, "goto", w)
	if s.tmux(t, "display-message", "-p", "#{pane_id}") != s.pane {
		t.Fatal("preview changed pane")
	}
	got := workspaceCall(t, s, dir, 0, "goto", w, "--yes", "--plan", plan.Key)
	if len(got.Done) != 1 || s.tmux(t, "display-message", "-p", "#{pane_id}") != w {
		t.Fatalf("goto: %+v", got)
	}
	reply := sh(t, dir, withTTYs(t, s.env), "drive", sid, "verify the moved pane")
	expect(t, reply, 0, "drive moved session by ID")
	requireContains(t, reply.out, "reply: verify the moved pane")
}

func newWorkerWindow(t *testing.T, s *tmuxFixture, name, dir string) string {
	t.Helper()
	x := *s
	x.pane = s.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-n", name, "-c", dir, "/bin/sh")
	x.start(t, "claude", "idle")
	return x.pane
}
func TestWorkspaceMove(t *testing.T) {
	t.Parallel()
	d := fixture(t)
	s := workspaceFixture(t, d)
	sid := standInSID(launches(t, s.env)[0].PID)
	env := append(withTTYs(t, s.env), "CLAUDE_CODE_SESSION_ID="+sid)
	claim := sh(t, d, env, "as", "reviewer", "--tool", "claude")
	expect(t, claim, 0, "claim")
	token := field(tokenRe, claim.out)
	other := newWorkerWindow(t, s, "dest", d)
	s.tmux(t, "select-pane", "-t", s.pane, "-T", "same-title")
	plan := workspaceCall(t, s, d, 0, "move", sid, "--to", other)
	if !plan.Plan.UserOnly || len(plan.Done) > 0 {
		t.Fatal(plan)
	}
	a := *s
	a.env = env
	if got := workspaceCall(t, &a, d, 2, "move", sid, "--to", other, "--yes"); got.Reason != "user_only" {
		t.Fatal(got)
	}
	got := workspaceCall(t, s, d, 0, "move", sid, "--to", other, "--plan", plan.Key, "--yes")
	if len(got.Done) != 1 {
		t.Fatal(got)
	}
	where := s.tmux(t, "display-message", "-p", "-t", s.pane, "#{window_name} #{pane_title}")
	if where != "dest same-title" {
		t.Fatal(where)
	}
	claimPath := filepath.Join(d, "sunstack", "_local", "live", "reviewer", token+".json")
	requireContains(t, readFileOr(claimPath), sid, s.pane)
	requireContains(t, readFileOr(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "ran", sid+".json")), "dest", s.pane)
	env = withTTYs(t, s.env)
	if x := orgSession(readOrg(t, d, env), sid); x == nil || x.Pane != s.pane || x.WindowName != "dest" || x.Agent != "reviewer" {
		t.Fatalf("moved session: %+v", x)
	}
	expect(t, sh(t, d, env, "peek", "reviewer"), 0, "peek after move")
	workspaceClient(t, s)
	s.tmux(t, "select-pane", "-t", other)
	expect(t, sh(t, d, env, "attach", "reviewer"), 0, "attach after move")
	if got := s.tmux(t, "display-message", "-p", "#{pane_id}"); got != s.pane {
		t.Fatalf("attached to %s instead of %s", got, s.pane)
	}
	refused := sh(t, d, append(env, "TMUX_PANE="+other), "drive", sid, "must stay in the inbox")
	expect(t, refused, 2, "move preserves agent drive guard")
	requireContains(t, refused.stderr, "agent_session")
	workspaceCall(t, s, d, 0, "move", sid, "--new-window", "--yes")
	if s.tmux(t, "display-message", "-p", "-t", s.pane, "#{window_id}") == s.tmux(t, "display-message", "-p", "-t", other, "#{window_id}") {
		t.Fatal("still joined")
	}
}
func TestWorkspaceGather(t *testing.T) {
	t.Parallel()
	for _, into := range []string{"window", "session"} {
		t.Run(into, func(t *testing.T) {
			dir := t.TempDir()
			s := workspaceFixture(t, dir)
			pane := newWorkerWindow(t, s, "also", dir)
			other := newWorkerWindow(t, s, "elsewhere", t.TempDir())
			args := []string{"gather", dir, "--into", into}
			plan := workspaceCall(t, s, dir, 0, args...)
			if len(plan.Done) != 0 || len(plan.Plan.Panes) != 2 || len(plan.Plan.Moves) == 0 {
				t.Fatal(plan)
			}
			got := workspaceCall(t, s, dir, 0, append(args, "--yes", "--plan", plan.Key)...)
			if strings.Join(got.Done, "/") != strings.Join(plan.Plan.Steps, "/") {
				t.Fatal(got)
			}
			location := func(id string) string {
				return s.tmux(t, "display-message", "-p", "-t", id, "#{session_name} #{window_id}")
			}
			if into == "window" && location(s.pane) != location(pane) {
				t.Fatal("not gathered")
			}
			if into == "window" {
				shared := location(pane)
				shell := s.tmux(t, "split-window", "-d", "-t", s.pane, "-P", "-F", "#{pane_id}", "/bin/sh")
				together := workspaceCall(t, s, dir, 0, append(args, "--yes")...)
				if len(together.Done) != 0 || len(together.Plan.Moves) != 0 || location(shell) != shared || location(pane) != shared || location(s.pane) != shared {
					t.Fatalf("unnecessary moves: %+v", together)
				}
				requireContains(t, strings.Join(together.Plan.Steps, " "), "already gathered", "non-agent", shell)
				extract := append(args, "--new-window")
				preview := workspaceCall(t, s, dir, 0, extract...)
				if len(preview.Plan.Moves) != 2 || location(s.pane) != shared {
					t.Fatal(preview)
				}
				for _, m := range preview.Plan.Moves {
					if m.Source == shell || m.Destination == shell {
						t.Fatal("shell selected for extraction")
					}
				}
				applied := workspaceCall(t, s, dir, 0, append(extract, "--yes", "--plan", preview.Key)...)
				if len(applied.Done) != 2 || location(s.pane) != location(pane) || location(shell) != shared || location(pane) == shared {
					t.Fatalf("extraction: %+v", applied)
				}
				if again := workspaceCall(t, s, dir, 0, args...); len(again.Plan.Moves) != 0 {
					t.Fatal("not idempotent")
				}
			}
			if into == "session" && (strings.Fields(location(s.pane))[0] != strings.Fields(location(pane))[0] || strings.HasPrefix(location(pane), "tests ")) {
				t.Fatalf("%s vs %s", location(s.pane), location(pane))
			}
			if !strings.HasPrefix(location(other), "tests ") {
				t.Fatal("unrelated pane changed")
			}
		})
	}
}
