package main

// v0.19.13: sunstack clean in a folder outside any team closes that folder's
// free sessions (idle over 24 hours, or whose CLI exited), and nothing else.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCleanOutsideTeam(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	loose := t.TempDir()
	spawn := func(dir string, args ...string) string {
		r := sh(t, dir, s.env, append([]string{"spawn"}, args...)...)
		expect(t, r, 0, "spawn "+strings.Join(args, " "))
		return field(paneRe, r.out)
	}
	scratch := spawn(loose, "--free", "--tool", "claude", "--name", "scratch", "--dir", loose, "--place", "here")
	left := spawn(loose, "--free", "--tool", "claude", "--name", "left", "--dir", loose, "--place", "here")
	inTeam := spawn(p, "--free", "--tool", "claude", "--name", "teamwork", "--place", "here")

	pidOf := map[string]int{}
	ttyOf := map[string]string{}
	for _, pn := range []string{scratch, left, inTeam} {
		ttyOf[pn] = strings.TrimPrefix(s.tmux(t, "display-message", "-p", "-t", pn, "#{pane_tty}"), "/dev/")
	}
	for i := 0; i < 50 && len(launches(t, s.env)) < 3; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	for _, e := range launches(t, s.env) {
		out, _ := exec.Command("/bin/ps", "-o", "tty=", "-p", strconv.Itoa(e.PID)).Output()
		got := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(string(out)), "/dev/"), "tty")
		for pn, tty := range ttyOf {
			if got != "" && strings.TrimPrefix(tty, "tty") == got {
				pidOf[pn] = e.PID
			}
		}
	}
	if len(pidOf) != 3 {
		t.Fatalf("stand-ins by pane: %v (terminals %v)", pidOf, ttyOf)
	}

	// scratch and the team's free session were last active two days ago.
	home := envValue(s.env, "HOME")
	dir := filepath.Join(home, ".claude", "projects", "fixture")
	must(t, os.MkdirAll(dir, 0o755))
	sids := map[string]string{scratch: "00000000-0000-4000-8000-000000000041", inTeam: "00000000-0000-4000-8000-000000000042"}
	cwds := map[string]string{scratch: loose, inTeam: p}
	ttys := map[string]string{}
	var list []map[string]any
	for pn, sid := range sids {
		f := filepath.Join(dir, sid+".jsonl")
		must(t, os.WriteFile(f, []byte("{}\n"), 0o600))
		old := time.Now().Add(-48 * time.Hour)
		must(t, os.Chtimes(f, old, old))
		ttys[strconv.Itoa(pidOf[pn])] = ttyOf[pn]
		list = append(list, map[string]any{"pid": pidOf[pn], "sessionId": sid, "cwd": cwds[pn], "kind": "interactive", "status": "idle"})
	}
	b, _ := json.Marshal(ttys)
	s.env = append(s.env, "SUNSTACK_TEST_PROCESS_TTYS="+string(b))
	claudeList(t, s.env, list...)

	// The CLI in left exits, leaving its pane at the shell.
	proc, err := os.FindProcess(pidOf[left])
	must(t, err)
	must(t, proc.Kill())
	for i := 0; i < 50 && s.tmux(t, "display-message", "-p", "-t", left, "#{pane_current_command}") != "sh"; i++ {
		time.Sleep(100 * time.Millisecond)
	}

	r := sh(t, loose, s.env, "clean")
	expect(t, r, 2, "clean outside a team needs a confirmation")
	requireContains(t, r.stderr, "scratch", "left (free, claude exited)", "--yes --plan")
	if strings.Contains(r.stderr, "teamwork") || strings.Contains(r.stderr, "--root") {
		t.Errorf("clean outside the team lists the team's session or names a root:\n%s", r.stderr)
	}
	expect(t, sh(t, loose, s.env, "clean", "--yes", "--plan", "00000000"), 4, "a stale plan closes nothing")

	r = sh(t, loose, s.env, "clean", "--yes")
	expect(t, r, 0, "clean --yes outside a team")
	requireContains(t, r.out, "closed scratch", "closed left")
	panes := strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))
	has := func(pn string) bool {
		for _, x := range panes {
			if x == pn {
				return true
			}
		}
		return false
	}
	if has(scratch) || has(left) || !has(inTeam) || !has(s.pane) {
		t.Errorf("panes after clean: %v (closed %s %s, kept %s %s)", panes, scratch, left, inTeam, s.pane)
	}
	r = sh(t, loose, s.env, "clean", "--yes")
	expect(t, r, 0, "nothing idle")
	requireContains(t, r.out, "nothing to close here")

	// A --root that is no team is still an error, not a folder clean.
	expect(t, sh(t, loose, s.env, "clean", "--root", loose), 1, "--root names no team")
}

// A free session outside any team hands a task to another free session and
// gets its done reply over their host inboxes.
func TestTaskBetweenFreeSessions(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	env := []string{"SUNSTACK_HOME=" + home}
	work := t.TempDir()
	req, ver := "0f1e2d3c-4b5a-6978-8a9b-0c1d2e3f4a51", "0f1e2d3c-4b5a-6978-8a9b-0c1d2e3f4a52"
	agents := filepath.Join(t.TempDir(), "agents.json")
	must(t, os.WriteFile(agents, []byte(`[{"pid":0,"sessionId":"`+req+`","cwd":"`+filepath.ToSlash(work)+`","kind":"interactive","name":"todo-pm","status":"idle"},`+
		`{"pid":0,"sessionId":"`+ver+`","cwd":"`+filepath.ToSlash(work)+`","kind":"interactive","name":"verifier","status":"idle"}]`), 0o644))
	env = append(env, "SUNSTACK_CLAUDE_AGENTS="+agents)
	as := func(sid string) []string {
		return append([]string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + sid}, env...)
	}

	brief := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(brief, []byte("Goal: Check the todo delivery.\nScope: todo at HEAD, read-only.\nDone when:\n  - every requirement has a verdict\nVerify: Follow references/verifier.md.\nReport: One line per requirement.\n"), 0o644))
	r := sh(t, work, as(req), "send", ver, "--type", "task", "--file", brief)
	expect(t, r, 0, "free session sends a task to a free session")
	m := field(msgRe, r.out)

	r = sh(t, work, as(ver), "check", "--session")
	requireContains(t, r.out, m, "Check the todo delivery", "from_session: "+req)
	expect(t, sh(t, work, as(ver), "take", "--session", m), 0, "take")
	r = sh(t, work, as(ver), "send", req, "R1 met\nverified: 1 met, 0 partly, 0 not met, 0 changed, 0 pending, 0 unverifiable by verifier", "--type", "done", "--reply-to", m)
	expect(t, r, 0, "done reply to the requester session")
	expect(t, sh(t, work, as(ver), "ack", "--session", m), 0, "ack")

	r = sh(t, work, as(req), "check", "--session")
	requireContains(t, r.out, "R1 met", "verified: 1 met")
}
