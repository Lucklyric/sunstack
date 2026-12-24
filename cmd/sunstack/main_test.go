package main

// End-to-end checks against the built binary, ported from the step 1 spike
// (tests/spike-test.sh): resolution, claims, takeover, snapshot/commit, races,
// guards, leftover locks and release. Separate processes make the races real.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sunstack-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "sunstack")
	// Keep tests away from the real ~/.sunstack (team index, sessions).
	os.Setenv("SUNSTACK_HOME", filepath.Join(dir, "home"))
	// The org tests use a fixture session list, never this machine's sessions.
	os.Setenv("SUNSTACK_CODEX_SCAN", "off")
	os.Setenv("SUNSTACK_AGY_SCAN", "off")
	agents := filepath.Join(dir, "claude-agents.json")
	os.WriteFile(agents, []byte("[]"), 0o644)
	os.Setenv("SUNSTACK_CLAUDE_AGENTS", agents)
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	// Build stand-ins before changing HOME, so Go retains its usual cache.
	installTestTools(dir)
	os.Setenv("HOME", filepath.Join(dir, "user-home"))
	os.MkdirAll(os.Getenv("HOME"), 0o755)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type result struct {
	code        int
	out, stderr string
}

// sh runs the binary in dir with extra environment entries.
func sh(t *testing.T, dir string, env []string, args ...string) result {
	t.Helper()
	return shWith(t, dir, env, nil, args...)
}

func shWith(t *testing.T, dir string, env []string, files []*os.File, args ...string) result {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.ExtraFiles = files
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), env...)
	var so, se strings.Builder
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return result{code, so.String(), se.String()}
}

// cleanEnv drops the caller's agent and tmux variables so tests are hermetic.
func cleanEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "TMUX") || strings.HasPrefix(e, "CLAUDE") || strings.HasPrefix(e, "CODEX") || strings.HasPrefix(e, "ANTIGRAVITY") {
			continue
		}
		env = append(env, e)
	}
	// Spawn's homes live on the default tmux server (§20.1). Point it at a
	// path with no server, so no test reaches the user's; privateTmux
	// points it at its own server.
	return append(env, "SUNSTACK_TMUX_SOCKET="+filepath.Join(os.TempDir(), "sunstack-test-no-default-tmux"))
}

func expect(t *testing.T, r result, code int, label string) {
	t.Helper()
	if r.code != code {
		t.Errorf("%s: exit %d, want %d\nstdout: %s\nstderr: %s", label, r.code, code, r.out, r.stderr)
	}
}

var tokenRe = regexp.MustCompile(`(?m)^token: (\S+)$`)
var sumRe = regexp.MustCompile(`(?m)^checksum: (\S+)$`)

func field(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

func fixture(t *testing.T) string {
	t.Helper()
	p := t.TempDir()
	for _, id := range []string{"builder.alice", "builder.bob", "reviewer"} {
		d := filepath.Join(p, "sunstack", id)
		must(t, os.MkdirAll(d, 0o755))
		title := strings.SplitN(id, ".", 2)[0]
		must(t, os.WriteFile(filepath.Join(d, "AGENT.md"), []byte("---\ntitle: "+title+"\nfrom: custom\n---\n## Role\n"), 0o644))
		must(t, os.WriteFile(filepath.Join(d, "context.md"), []byte("## Current state\n## Decisions\n"), 0o644))
	}
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PILLARS.md"), []byte("- 2026-09-22 every migration must be reversible\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PROTOCOL.md"), []byte("# Sunstack protocol\n"), 0o644))
	return p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestResolution(t *testing.T) {
	p := fixture(t)
	r := sh(t, p, nil, "as")
	expect(t, r, 2, "as with no id")
	if !strings.HasPrefix(r.out, "missing_arguments: id") || !strings.Contains(r.out, "reviewer\tfree") {
		t.Errorf("roster not listed: %q", r.out)
	}
	expect(t, sh(t, p, nil, "as", "builder"), 2, "title with two instances asks which")
	expect(t, sh(t, p, nil, "as", "nobody"), 1, "unknown title")
	expect(t, sh(t, p, nil, "as", "Bad/Name"), 2, "bad name is a usage error")
	expect(t, sh(t, p, nil, "as", "reviewer", "--bogus"), 2, "unknown option")
	expect(t, sh(t, t.TempDir(), nil, "as", "reviewer"), 1, "no sunstack/ found")
	// A subdirectory resolves to the project root.
	sub := filepath.Join(p, "src", "deep")
	must(t, os.MkdirAll(sub, 0o755))
	expect(t, sh(t, sub, nil, "as", "reviewer"), 0, "as from a subdirectory")
}

func TestClaimResumeTakeover(t *testing.T) {
	p := fixture(t)
	r := sh(t, p, []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=s-1"}, "as", "builder.alice")
	expect(t, r, 0, "claim")
	t1 := field(tokenRe, r.out)
	if t1 == "" || !strings.Contains(r.out, "PILLARS.md (team)") || !strings.Contains(r.out, "protocol: 2") {
		t.Fatalf("bundle incomplete: %s", r.out)
	}
	live, _ := os.ReadFile(filepath.Join(p, "sunstack", "_local", "live", "builder.alice", t1+".json"))
	if !strings.Contains(string(live), `"tool": "claude"`) || !strings.Contains(string(live), `"session": "s-1"`) {
		t.Errorf("tool/session not detected: %s", live)
	}

	r = sh(t, p, nil, "as", "builder.alice")
	expect(t, r, 4, "second claim refused")
	if !strings.Contains(r.out, "claim="+t1) {
		t.Errorf("claim line missing: %q", r.out)
	}
	r = sh(t, p, nil, "as", "builder.alice", "--token", t1)
	expect(t, r, 0, "resume with token")
	if field(tokenRe, r.out) != t1 {
		t.Error("resume changed the token")
	}
	expect(t, sh(t, p, nil, "as", "builder.alice", "--token", "deadbeef"), 4, "wrong token")
	r = sh(t, p, nil, "as", "builder.alice", "--takeover", "--expect", "deadbeef")
	expect(t, r, 4, "stale --expect refused")
	if !strings.Contains(r.out, "claim="+t1) {
		t.Errorf("changed-claim refusal must print the current claim line: %q", r.out)
	}
	expect(t, sh(t, p, nil, "as", "builder.alice", "--takeover"), 2, "--takeover without --expect")
	r = sh(t, p, nil, "as", "builder.alice", "--takeover", "--expect", t1)
	expect(t, r, 0, "takeover")
	t2 := field(tokenRe, r.out)
	if t2 == "" || t2 == t1 {
		t.Error("takeover did not rotate the token")
	}
	expect(t, sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", t1), 4, "old token rejected")

	log, _ := os.ReadFile(filepath.Join(p, "sunstack", "_local", "log", "events.log"))
	for _, ev := range []string{"claim", "resume", "takeover"} {
		if !regexp.MustCompile(`(?m)^\S+ ` + ev + ` +builder\.alice`).Match(log) {
			t.Errorf("events.log lacks %s: %s", ev, log)
		}
	}
}

func TestSamePane(t *testing.T) {
	p := fixture(t)
	r := sh(t, p, []string{"TMUX_PANE=%99"}, "as", "reviewer")
	expect(t, r, 0, "claim from pane %99")
	tr := field(tokenRe, r.out)
	r = sh(t, p, []string{"TMUX_PANE=%99"}, "as", "reviewer")
	expect(t, r, 4, "same pane without token")
	if !strings.Contains(r.stderr, "occupied_same_pane") {
		t.Errorf("want occupied_same_pane: %s", r.stderr)
	}
	r = sh(t, p, []string{"TMUX_PANE=%12"}, "as", "reviewer")
	if r.code != 4 || strings.Contains(r.stderr, "same_pane") {
		t.Errorf("another pane must get plain occupied: %d %s", r.code, r.stderr)
	}
	expect(t, sh(t, p, nil, "release", "reviewer", "--token", tr), 0, "release")
}

// race runs n processes at once and returns their exit codes.
func race(t *testing.T, n int, dir string, args func(i int) []string) []int {
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(bin, args(i)...)
			cmd.Dir, cmd.Env = dir, cleanEnv()
			if err := cmd.Run(); err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					codes[i] = ee.ExitCode()
				} else {
					codes[i] = -1
				}
			}
		}(i)
	}
	wg.Wait()
	return codes
}

func count(codes []int, want int) int {
	n := 0
	for _, c := range codes {
		if c == want {
			n++
		}
	}
	return n
}

func TestConcurrentClaims(t *testing.T) {
	p := fixture(t)
	codes := race(t, 8, p, func(int) []string { return []string{"as", "reviewer"} })
	if count(codes, 0) != 1 {
		t.Errorf("8 concurrent claims: want exactly 1 winner, got codes %v", codes)
	}
}

func TestSnapshotCommit(t *testing.T) {
	p := fixture(t)
	tok := field(tokenRe, sh(t, p, nil, "as", "builder.alice").out)
	tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice", tok)
	ctx := filepath.Join(p, "sunstack", "builder.alice", "context.md")

	r := sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", tok)
	expect(t, r, 0, "snapshot")
	c1 := field(sumRe, r.out)
	must(t, os.WriteFile(filepath.Join(tmp, "a.md"), []byte("## Current state\n- A\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(tmp, "b.md"), []byte("## Current state\n- B\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "context.md", filepath.Join(tmp, "a.md"), c1, "--token", tok), 0, "commit A")
	r = sh(t, p, nil, "commit", "builder.alice", "context.md", filepath.Join(tmp, "b.md"), c1, "--token", tok)
	expect(t, r, 3, "commit B from the old snapshot")
	if !strings.Contains(r.out, "- A") || field(sumRe, r.out) == "" {
		t.Errorf("mismatch must return fresh content and checksum: %q", r.out)
	}
	if b, _ := os.ReadFile(ctx); string(b) != "## Current state\n- A\n" {
		t.Errorf("file should hold A only: %q", b)
	}

	// Concurrent commits from one snapshot: exactly one lands.
	c2 := field(sumRe, sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", tok).out)
	for i := 0; i < 6; i++ {
		must(t, os.WriteFile(filepath.Join(tmp, fmt.Sprintf("r%d.md", i)), []byte(fmt.Sprintf("- race %d\n", i)), 0o644))
	}
	codes := race(t, 6, p, func(i int) []string {
		return []string{"commit", "builder.alice", "context.md", filepath.Join(tmp, fmt.Sprintf("r%d.md", i)), c2, "--token", tok}
	})
	if count(codes, 0) != 1 || count(codes, 3) != 5 {
		t.Errorf("6 concurrent commits: want 1 ok and 5 mismatches, got %v", codes)
	}

	// Threads: create from absent, then delete.
	r = sh(t, p, nil, "snapshot", "builder.alice", "threads/auth-refactor.md", "--token", tok)
	expect(t, r, 0, "snapshot a missing thread")
	if field(sumRe, r.out) != "absent" {
		t.Errorf("missing file checksum should be absent: %q", r.out)
	}
	must(t, os.WriteFile(filepath.Join(tmp, "auth-refactor.md"), []byte("Goal: refactor auth\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "threads/auth-refactor.md", filepath.Join(tmp, "auth-refactor.md"), "absent", "--token", tok), 0, "create thread")
	c3 := field(sumRe, sh(t, p, nil, "snapshot", "builder.alice", "threads/auth-refactor.md", "--token", tok).out)
	expect(t, sh(t, p, nil, "commit", "builder.alice", "threads/auth-refactor.md", "--delete", c3, "--token", tok), 0, "delete thread")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "builder.alice", "threads", "auth-refactor.md")); !os.IsNotExist(err) {
		t.Error("thread still exists")
	}
}

func TestGuards(t *testing.T) {
	p := fixture(t)
	tok := field(tokenRe, sh(t, p, nil, "as", "builder.alice").out)
	tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice", tok)
	sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", tok)

	outside := filepath.Join(p, "outside.md")
	must(t, os.WriteFile(outside, []byte("x\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "context.md", outside, "absent", "--token", tok), 2, "candidate outside tmp")
	must(t, os.MkdirAll(filepath.Join(tmp, "threads"), 0o755))
	nested := filepath.Join(tmp, "threads", "x.md")
	must(t, os.WriteFile(nested, []byte("x\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "context.md", nested, "absent", "--token", tok), 2, "candidate in a subfolder")
	expect(t, sh(t, p, nil, "snapshot", "builder.alice", "notes.md", "--token", tok), 2, "target outside the allowed set")
	expect(t, sh(t, p, nil, "snapshot", "builder.alice", "threads/../x.md", "--token", tok), 2, "traversal in topic")
	conflict := filepath.Join(tmp, "c.md")
	must(t, os.WriteFile(conflict, []byte("<<<<<<< HEAD\nx\n=======\ny\n>>>>>>> b\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "context.md", conflict, "absent", "--token", tok), 1, "conflict markers in candidate")

	// A conflicted context blocks as.
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder.bob", "context.md"), []byte("<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n"), 0o644))
	expect(t, sh(t, p, nil, "as", "builder.bob"), 1, "as refuses a conflicted context")

	// Symlinked thread target.
	tb := field(tokenRe, sh(t, p, nil, "as", "reviewer").out)
	must(t, os.MkdirAll(filepath.Join(p, "sunstack", "reviewer", "threads"), 0o755))
	if err := os.Symlink(outside, filepath.Join(p, "sunstack", "reviewer", "threads", "evil.md")); err == nil {
		expect(t, sh(t, p, nil, "snapshot", "reviewer", "threads/evil.md", "--token", tb), 1, "symlinked target")
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}

	// A leftover lock (kill -9) gives busy, and is not removed.
	lock := filepath.Join(p, "sunstack", "_local", "locks", "reviewer")
	must(t, os.MkdirAll(lock, 0o755))
	r := sh(t, p, nil, "release", "reviewer", "--token", tb)
	expect(t, r, 4, "leftover lock")
	if !strings.Contains(r.stderr, "busy") {
		t.Errorf("want busy: %s", r.stderr)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Error("leftover lock must not be removed automatically")
	}
	os.RemoveAll(lock)

	expect(t, sh(t, p, nil, "release", "builder.alice", "--token", "deadbeef"), 4, "release with a wrong token")
	expect(t, sh(t, p, nil, "release", "builder.alice", "--token", tok), 0, "release")
	expect(t, sh(t, p, nil, "as", "builder.alice"), 0, "free again")
	if entries, _ := os.ReadDir(filepath.Join(p, "sunstack", "_local", "locks")); len(entries) != 0 {
		t.Errorf("locks left behind: %v", entries)
	}
}

func TestMissingArguments(t *testing.T) {
	p := fixture(t)
	for _, args := range [][]string{{"snapshot"}, {"commit", "builder.alice"}, {"release"}} {
		r := sh(t, p, nil, args...)
		expect(t, r, 2, strings.Join(args, " "))
		if !strings.HasPrefix(r.out, "missing_arguments:") {
			t.Errorf("%v: want missing_arguments on stdout, got %q", args, r.out)
		}
	}
	expect(t, sh(t, p, nil, "nope"), 2, "unknown command")
	r := sh(t, p, nil, "version")
	expect(t, r, 0, "version")
	if !strings.Contains(r.out, "protocol: 2") {
		t.Errorf("version output: %q", r.out)
	}
}

func TestAmend(t *testing.T) {
	p := fixture(t)
	tok := field(tokenRe, sh(t, p, nil, "as", "builder.alice").out)
	tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice")
	teamTmp := filepath.Join(p, "sunstack", "_local", "tmp", "_team")

	// Rule files cannot go through commit.
	must(t, os.MkdirAll(tmp, 0o755))
	must(t, os.WriteFile(filepath.Join(tmp, "p.md"), []byte("- rule\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "pillars.md", filepath.Join(tmp, "p.md"), "absent", "--token", tok), 2, "commit refuses pillars.md")

	// Agent pillars: snapshot needs no token; amend needs a summary.
	r := sh(t, p, nil, "snapshot", "builder.alice", "pillars.md")
	expect(t, r, 0, "snapshot agent pillars without token")
	if field(sumRe, r.out) != "absent" {
		t.Errorf("new pillars.md should be absent: %q", r.out)
	}
	expect(t, sh(t, p, nil, "amend", "builder.alice", "pillars.md", filepath.Join(tmp, "p.md"), "absent"), 2, "amend without --summary")
	expect(t, sh(t, p, nil, "amend", "builder.alice", "pillars.md", filepath.Join(tmp, "p.md"), "absent", "--summary", "add rule"), 0, "amend agent pillars")
	if b, _ := os.ReadFile(filepath.Join(p, "sunstack", "builder.alice", "pillars.md")); string(b) != "- rule\n" {
		t.Errorf("pillars.md = %q", b)
	}

	// Team pillars through --team, with a stale checksum first.
	r = sh(t, p, nil, "snapshot", "--team")
	expect(t, r, 0, "snapshot team pillars")
	sum := field(sumRe, r.out)
	must(t, os.WriteFile(filepath.Join(teamTmp, "PILLARS.md"), []byte("- 2026-09-23 new team rule\n"), 0o644))
	r = sh(t, p, nil, "amend", "--team", filepath.Join(teamTmp, "PILLARS.md"), "deadbeef", "--summary", "x")
	expect(t, r, 3, "stale team checksum")
	if !strings.Contains(r.out, "reversible") {
		t.Errorf("mismatch must return the current team pillars: %q", r.out)
	}
	expect(t, sh(t, p, nil, "amend", "--team", filepath.Join(teamTmp, "PILLARS.md"), sum, "--summary", "replace team rules"), 0, "amend team pillars")

	// AGENT.md must keep frontmatter with the right title.
	r = sh(t, p, nil, "snapshot", "builder.alice", "AGENT.md")
	asum := field(sumRe, r.out)
	must(t, os.WriteFile(filepath.Join(tmp, "AGENT.md"), []byte("no frontmatter\n"), 0o644))
	expect(t, sh(t, p, nil, "amend", "builder.alice", "AGENT.md", filepath.Join(tmp, "AGENT.md"), asum, "--summary", "x"), 1, "AGENT.md without frontmatter")
	must(t, os.WriteFile(filepath.Join(tmp, "AGENT.md"), []byte("---\ntitle: builder\nfrom: custom\n---\n## Role\nImproved\n"), 0o644))
	expect(t, sh(t, p, nil, "amend", "builder.alice", "AGENT.md", filepath.Join(tmp, "AGENT.md"), asum, "--summary", "tighten duties"), 0, "amend AGENT.md")

	log, _ := os.ReadFile(filepath.Join(p, "sunstack", "_local", "log", "events.log"))
	for _, want := range []string{`amend    builder.alice  pillars.md  summary="add rule"`, `amend    team  PILLARS.md  summary="replace team rules"`, `summary="tighten duties"`} {
		if !strings.Contains(string(log), want) {
			t.Errorf("events.log lacks %s:\n%s", want, log)
		}
	}
}

func TestTeamCommands(t *testing.T) {
	p := t.TempDir()
	home := []string{"SUNSTACK_HOME=" + filepath.Join(p, ".home")}
	must(t, os.WriteFile(filepath.Join(p, "AGENTS.md"), []byte("# Project\n\nKeep this.\n"), 0o644))
	r := sh(t, p, home, "init")
	expect(t, r, 0, "init")
	agents, _ := os.ReadFile(filepath.Join(p, "AGENTS.md"))
	if !strings.Contains(string(agents), "Keep this.") || strings.Count(string(agents), "<!-- sunstack:begin -->") != 1 {
		t.Errorf("AGENTS.md after init:\n%s", agents)
	}
	if r = sh(t, p, home, "init"); !strings.Contains(r.out, "nothing to change") {
		t.Errorf("second init should be a no-op: %q", r.out)
	}
	gi, _ := os.ReadFile(filepath.Join(p, ".gitignore"))
	if !strings.Contains(string(gi), "sunstack/_local/") {
		t.Error(".gitignore line missing")
	}
	// An old PROTOCOL.md is kept by init and replaced by init --refresh; PILLARS.md never is.
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PROTOCOL.md"), []byte("old\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PILLARS.md"), []byte("- 2026-09-23 keep me\n"), 0o644))
	sh(t, p, home, "init")
	if b, _ := os.ReadFile(filepath.Join(p, "sunstack", "PROTOCOL.md")); string(b) != "old\n" {
		t.Error("plain init must not replace PROTOCOL.md")
	}
	if r := sh(t, p, home, "health"); !strings.Contains(r.out, "PROTOCOL.md differs") || !strings.Contains(r.out, "sunstack next") {
		t.Errorf("health should flag the old protocol and point to next: %q", r.out)
	}
	if r := sh(t, p, home, "next", "--all"); !strings.Contains(r.out, "[user] no agents hired yet") {
		t.Errorf("next should suggest hiring: %q", r.out)
	}
	// Staging files of an unclaimed agent are reported as leftovers.
	must(t, os.MkdirAll(filepath.Join(p, "sunstack", "_local", "tmp", "builder.gone"), 0o755))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "_local", "tmp", "builder.gone", "context.md"), []byte("x"), 0o644))
	if r := sh(t, p, home, "health"); !strings.Contains(r.out, "leftover staging file(s) in tmp/builder.gone") {
		t.Errorf("health should report leftover tmp: %q", r.out)
	}
	must(t, os.RemoveAll(filepath.Join(p, "sunstack", "_local", "tmp", "builder.gone")))
	sh(t, p, home, "init", "--refresh")
	if b, _ := os.ReadFile(filepath.Join(p, "sunstack", "PROTOCOL.md")); !strings.HasPrefix(string(b), "# Sunstack protocol") {
		t.Errorf("init --refresh should replace PROTOCOL.md: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(p, "sunstack", "PILLARS.md")); string(b) != "- 2026-09-23 keep me\n" {
		t.Error("PILLARS.md must never be replaced")
	}

	// A malformed block is refused without writing.
	bad := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bad, "AGENTS.md"), []byte("<!-- sunstack:begin -->\nhalf\n"), 0o644))
	expect(t, sh(t, bad, home, "init"), 1, "malformed block")
	if _, err := os.Stat(filepath.Join(bad, "sunstack")); err == nil {
		t.Error("init must not write anything when the block is malformed")
	}

	r = sh(t, p, home, "hire")
	expect(t, r, 2, "hire without a title")
	if !strings.Contains(r.out, "builder\tbuilt-in") {
		t.Errorf("hire should list templates: %q", r.out)
	}
	expect(t, sh(t, p, home, "hire", "nobody", "xx"), 1, "unknown template")
	expect(t, sh(t, p, home, "hire", "builder"), 2, "every agent needs a name")
	expect(t, sh(t, p, home, "hire", "builder", "alice"), 0, "hire builder.alice")
	expect(t, sh(t, p, home, "hire", "builder", "alice"), 1, "duplicate id")
	doc, _ := os.ReadFile(filepath.Join(p, "sunstack", "builder.alice", "role.md"))
	if !strings.Contains(string(doc), "name: alice") || !strings.Contains(string(doc), "from: builder@2") || !strings.Contains(string(doc), "hired: ") {
		t.Errorf("role.md frontmatter:\n%s", doc)
	}

	// Recruit: an approved draft becomes a custom agent.
	draft := filepath.Join(p, "draft.md")
	must(t, os.WriteFile(draft, []byte("---\ntitle: security-reviewer\n---\n## Role\nReviews security only\n"), 0o644))
	expect(t, sh(t, p, home, "hire", "security-reviewer", "sec", "--file", draft), 0, "hire from a draft")
	doc, _ = os.ReadFile(filepath.Join(p, "sunstack", "security-reviewer.sec", "role.md"))
	if !strings.Contains(string(doc), "from: custom") {
		t.Errorf("draft hire should be from: custom:\n%s", doc)
	}
	if _, err := os.Stat(draft); err != nil {
		t.Error("a draft outside _local/tmp/ belongs to the user and must be kept")
	}
	expect(t, sh(t, p, home, "hire", "other", "xx", "--file", draft), 1, "draft title must match")

	// A staged hire draft is removed once hired; a second analyst copies the
	// role from the first because there is no template.
	staged := filepath.Join(p, "sunstack", "_local", "tmp", "_hire", "analyst-1.md")
	must(t, os.MkdirAll(filepath.Dir(staged), 0o755))
	must(t, os.WriteFile(staged, []byte("---\ntitle: analyst\n---\n## Role\nAnalyzes\n"), 0o644))
	expect(t, sh(t, p, home, "hire", "analyst", "one", "--file", staged), 0, "hire a staged draft")
	if _, err := os.Stat(filepath.Dir(staged)); !os.IsNotExist(err) {
		t.Error("the staged draft and its empty folder should be removed after hire")
	}
	expect(t, sh(t, p, home, "hire", "analyst", "two"), 0, "hire from a colleague")
	doc, _ = os.ReadFile(filepath.Join(p, "sunstack", "analyst.two", "role.md"))
	if !strings.Contains(string(doc), "from: analyst.one") || !strings.Contains(string(doc), "name: two") || !strings.Contains(string(doc), "Analyzes") {
		t.Errorf("colleague hire:\n%s", doc)
	}
	expect(t, sh(t, p, home, "hire", "analyst", "three", "--from", "builder.alice"), 1, "--from must share the title")

	// Personal library round trip.
	expect(t, sh(t, p, home, "library", "save", "security-reviewer.sec"), 0, "library save")
	r = sh(t, p, home, "library")
	if !strings.Contains(r.out, "security-reviewer") || !strings.Contains(r.out, "personal") {
		t.Errorf("library should list the personal template: %q", r.out)
	}
	expect(t, sh(t, p, home, "library", "save", "security-reviewer.sec"), 1, "library save refuses to overwrite")
	expect(t, sh(t, p, home, "hire", "security-reviewer", "bob"), 0, "hire from the personal template")

	// team, pillar, inbox, log.
	tok := field(tokenRe, sh(t, p, append(home, "TMUX_PANE=%0"), "as", "builder.alice").out)
	r = sh(t, p, home, "team")
	if !strings.Contains(r.out, "builder.alice") || !strings.Contains(r.out, "1 session(s)") {
		t.Errorf("team: %q", r.out)
	}
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PILLARS.md"), []byte("<!-- - not a rule -->\n- 2026-09-23 team rule\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder.alice", "pillars.md"), []byte("- 2026-09-23 own rule\n"), 0o644))
	r = sh(t, p, home, "pillar", "builder.alice")
	if !strings.Contains(r.out, "[team] 2026-09-23 team rule") || !strings.Contains(r.out, "[builder.alice] 2026-09-23 own rule") || strings.Contains(r.out, "not a rule") {
		t.Errorf("pillar: %q", r.out)
	}
	// An unnamed agent from an older version still works, health asks to
	// migrate it, and rename gives it a name.
	must(t, os.MkdirAll(filepath.Join(p, "sunstack", "builder"), 0o755))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder", "AGENT.md"), []byte("---\ntitle: builder\nhired: 2026-09-01\n---\n## Role\nOld\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder", "context.md"), []byte("## Current state\n- 2026-09-01 kept\n"), 0o644))
	expect(t, sh(t, p, home, "pillar", "builder"), 0, "pillar on the exact id builder")
	if r := sh(t, p, home, "health"); !strings.Contains(r.out, "migrate  builder has no name") {
		t.Errorf("health should ask to migrate the unnamed agent: %q", r.out)
	}
	expect(t, sh(t, p, home, "rename", "builder", "reviewer.x"), 2, "rename keeps the title")
	expect(t, sh(t, p, home, "rename", "builder", "builder.alice"), 1, "rename onto an existing id")
	expect(t, sh(t, p, home, "rename", "builder", "builder.old"), 0, "rename")
	doc, _ = os.ReadFile(filepath.Join(p, "sunstack", "builder.old", "AGENT.md"))
	ctx, _ := os.ReadFile(filepath.Join(p, "sunstack", "builder.old", "context.md"))
	if !strings.Contains(string(doc), "name: old") || !strings.Contains(string(ctx), "kept") {
		t.Errorf("renamed agent:\n%s\n%s", doc, ctx)
	}
	expect(t, sh(t, p, home, "pillar", "nobody"), 1, "pillar unknown id")
	must(t, os.MkdirAll(filepath.Join(p, "sunstack", "_local", "inbox", "builder.alice"), 0o755))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "_local", "inbox", "builder.alice", "m1.md"), []byte("---\nfrom: pm\ntype: handoff   # q\nat: 2026-09-23T10:00:00Z\n---\nbody\n"), 0o644))
	r = sh(t, p, home, "inbox", "builder.alice")
	if !strings.Contains(r.out, "handoff") || !strings.Contains(r.out, "from pm") {
		t.Errorf("inbox: %q", r.out)
	}
	r = sh(t, p, home, "log", "--id", "builder.alice")
	if !strings.Contains(r.out, "hire     builder.alice") || !strings.Contains(r.out, "claim    builder.alice") || strings.Contains(r.out, "security-reviewer") {
		t.Errorf("log --id: %q", r.out)
	}

	// fire and rename refuse a claimed agent; fire refuses pending messages.
	expect(t, sh(t, p, home, "rename", "builder.alice", "builder.al"), 4, "rename a claimed agent")
	expect(t, sh(t, p, home, "fire", "builder.alice"), 4, "fire a claimed agent")
	sh(t, p, home, "release", "builder.alice", "--token", tok)
	expect(t, sh(t, p, home, "fire", "builder.alice"), 1, "fire with a pending message")
	expect(t, sh(t, p, home, "fire", "builder.alice", "--discard"), 0, "fire --discard")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "builder.alice")); !os.IsNotExist(err) {
		t.Error("agent folder still there")
	}

	r = sh(t, p, home, "health")
	if !strings.Contains(r.out, "AGENTS.md has one current sunstack block") {
		t.Errorf("health: %q", r.out)
	}
	expect(t, sh(t, t.TempDir(), home, "health"), 1, "health outside a project fails")

	// A folder that merely happens to be named sunstack is not a team.
	other := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(other, "sunstack", "notes"), 0o755))
	must(t, os.WriteFile(filepath.Join(other, "sunstack", "README.md"), []byte("my notes\n"), 0o644))
	expect(t, sh(t, filepath.Join(other, "sunstack", "notes"), home, "team"), 1, "a sunstack folder without PROTOCOL.md is not a team")
	expect(t, sh(t, other, home, "init"), 1, "init refuses a non-team sunstack folder")
	if _, err := os.Stat(filepath.Join(other, "sunstack", "PROTOCOL.md")); err == nil {
		t.Error("init wrote into a folder that is not a team")
	}
}

func TestReviewFixes(t *testing.T) {
	p := fixture(t)
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "PROTOCOL.md"), []byte("# protocol\n"), 0o644))

	// A damaged claim is an error, not "free": no fresh claim, no fire.
	must(t, os.MkdirAll(filepath.Join(p, "sunstack", "_local", "live"), 0o755))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "_local", "live", "reviewer.json"), []byte("{broken"), 0o644))
	r := sh(t, p, nil, "as", "reviewer")
	expect(t, r, 1, "as on a damaged claim")
	if !strings.Contains(r.stderr, "bad_claim") {
		t.Errorf("want bad_claim: %s", r.stderr)
	}
	expect(t, sh(t, p, nil, "fire", "reviewer", "--discard"), 1, "fire on a damaged claim")
	if !strings.Contains(sh(t, p, nil, "team").out, "claim file damaged") {
		t.Error("team should flag the damaged claim")
	}
	os.Remove(filepath.Join(p, "sunstack", "_local", "live", "reviewer.json"))

	// A missing PROTOCOL.md stops as before any claim.
	os.Rename(filepath.Join(p, "sunstack", "PROTOCOL.md"), filepath.Join(p, "PROTOCOL.bak"))
	expect(t, sh(t, p, nil, "as", "reviewer"), 1, "as without PROTOCOL.md")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "_local", "live", "reviewer.json")); err == nil {
		t.Error("no claim should be written when identity files are missing")
	}
	os.Rename(filepath.Join(p, "PROTOCOL.bak"), filepath.Join(p, "sunstack", "PROTOCOL.md"))

	// A symlinked agent directory cannot be written through.
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "AGENT.md"), []byte("---\ntitle: evil\n---\n"), 0o644))
	if err := os.Symlink(outside, filepath.Join(p, "sunstack", "evil")); err == nil {
		expect(t, sh(t, p, nil, "snapshot", "evil", "pillars.md"), 1, "snapshot through a symlinked agent dir")
		must(t, os.MkdirAll(filepath.Join(p, "sunstack", "_local", "tmp", "evil"), 0o755))
		must(t, os.WriteFile(filepath.Join(p, "sunstack", "_local", "tmp", "evil", "c.md"), []byte("- x\n"), 0o644))
		expect(t, sh(t, p, nil, "amend", "evil", "pillars.md", filepath.Join(p, "sunstack", "_local", "tmp", "evil", "c.md"), "absent", "--summary", "x"), 1, "amend through a symlinked agent dir")
		if _, err := os.Stat(filepath.Join(outside, "pillars.md")); err == nil {
			t.Error("amend wrote outside the project")
		}
		os.Remove(filepath.Join(p, "sunstack", "evil"))

		// A symlinked candidate file is refused.
		tok := field(tokenRe, sh(t, p, nil, "as", "builder.bob").out)
		tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.bob", tok)
		sh(t, p, nil, "snapshot", "builder.bob", "context.md", "--token", tok)
		secret := filepath.Join(outside, "secret")
		must(t, os.WriteFile(secret, []byte("secret\n"), 0o644))
		must(t, os.Symlink(secret, filepath.Join(tmp, "link.md")))
		expect(t, sh(t, p, nil, "commit", "builder.bob", "context.md", filepath.Join(tmp, "link.md"), "x", "--token", tok), 1, "symlinked candidate")
	}

	// Outside git, fire refuses without --discard.
	r = sh(t, p, nil, "fire", "reviewer")
	expect(t, r, 1, "fire outside git")
	if !strings.Contains(r.stderr, "git cannot confirm") {
		t.Errorf("want the git warning: %s", r.stderr)
	}
	expect(t, sh(t, p, nil, "fire", "reviewer", "--discard"), 0, "fire --discard outside git")

	// Surplus arguments are errors, and pillar does not pretend to write.
	expect(t, sh(t, p, nil, "fire", "builder.bob", "extra"), 2, "fire with an extra argument")
	expect(t, sh(t, p, nil, "pillar", "builder.alice", "always run tests"), 2, "pillar with a requirement")

	// Concurrent hires of one ID: exactly one wins, and nothing is overwritten.
	codes := race(t, 6, p, func(int) []string { return []string{"hire", "builder", "carol"} })
	if count(codes, 0) != 1 {
		t.Errorf("6 concurrent hires: want exactly 1 success, got %v", codes)
	}

	// library show prints a built-in template.
	r = sh(t, p, nil, "library", "show", "builder")
	if r.code != 0 || !strings.Contains(r.out, "## Role") {
		t.Errorf("library show: %d %q", r.code, r.out)
	}
}

func TestMultiSession(t *testing.T) {
	p := fixture(t)
	r := sh(t, p, nil, "as", "builder.alice", "--task", "auth")
	expect(t, r, 0, "first session")
	t1 := field(tokenRe, r.out)
	if !strings.Contains(r.out, "session_name: builder.alice_auth") {
		t.Errorf("session name missing: %s", r.out)
	}
	expect(t, sh(t, p, nil, "as", "builder.alice", "--task", "this-task-is-far-too-long"), 2, "task over 20 characters")
	r = sh(t, p, nil, "as", "builder.alice")
	expect(t, r, 4, "second session needs --join")
	if !strings.Contains(r.stderr, "active") || !strings.Contains(r.out, "task=auth") {
		t.Errorf("active refusal: %s %s", r.out, r.stderr)
	}
	r = sh(t, p, nil, "as", "builder.alice", "--join", "--task", "docs")
	expect(t, r, 0, "join")
	t2 := field(tokenRe, r.out)
	if t2 == t1 || !strings.Contains(r.out, "builder.alice_auth") {
		t.Errorf("join must get its own token and list the other session: %s", r.out)
	}
	// Each session stages candidates in its own folder.
	s1 := sh(t, p, nil, "snapshot", "builder.alice", "board.md", "--token", t1).out
	s2 := sh(t, p, nil, "snapshot", "builder.alice", "board.md", "--token", t2).out
	if !strings.Contains(s1, t1) || !strings.Contains(s2, t2) {
		t.Errorf("candidate dirs should be per session:\n%s\n%s", s1, s2)
	}
	expect(t, sh(t, p, nil, "fire", "builder.alice", "--discard"), 4, "fire with active sessions")
	expect(t, sh(t, p, nil, "release", "builder.alice", "--token", t1), 0, "release one session")
	expect(t, sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", t2), 0, "the other session keeps working")
	expect(t, sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", t1), 4, "released token is gone")
	if r := sh(t, p, nil, "team"); !strings.Contains(r.out, "1 session(s)") || !strings.Contains(r.out, "builder.alice_docs") {
		t.Errorf("team after one release: %s", r.out)
	}

	// A claim file from protocol 1 still counts, and resuming moves it.
	legacy := filepath.Join(p, "sunstack", "_local", "live", "reviewer.json")
	must(t, os.MkdirAll(filepath.Dir(legacy), 0o755))
	must(t, os.WriteFile(legacy, []byte(`{"tool":"claude","host":"h","token":"00112233445566aa","claimed":"2026-09-01T00:00:00Z","last_contact":"2026-09-01T00:00:00Z"}`), 0o644))
	expect(t, sh(t, p, nil, "as", "reviewer"), 4, "a legacy claim is honored")
	expect(t, sh(t, p, nil, "as", "reviewer", "--token", "00112233445566aa"), 0, "resume a legacy claim")
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("the legacy claim file should move to the per-session layout")
	}
}

func TestBoards(t *testing.T) {
	p := t.TempDir()
	home := []string{"SUNSTACK_HOME=" + filepath.Join(p, ".home")}
	expect(t, sh(t, p, home, "init"), 0, "init")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "BOARD.md")); err != nil {
		t.Fatal("init should create BOARD.md")
	}
	expect(t, sh(t, p, home, "hire", "builder", "alice"), 0, "hire")
	expect(t, sh(t, p, home, "hire", "reviewer", "bob"), 0, "hire")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "builder.alice", "board.md")); err != nil {
		t.Fatal("hire should create board.md")
	}

	// Objectives change through amend --team BOARD.md.
	r := sh(t, p, home, "snapshot", "--team", "BOARD.md")
	expect(t, r, 0, "snapshot team board")
	sum := field(sumRe, r.out)
	teamTmp := filepath.Join(p, "sunstack", "_local", "tmp", "_team")
	day := "2026-09-24"
	board := "## Objectives\n- " + day + " O1 Ship v1 (due: 2026-12-01)\n## User\n- " + day + " KR1 [O1] Approve the release plan\n## Directives\n"
	must(t, os.WriteFile(filepath.Join(teamTmp, "b.md"), []byte(board), 0o644))
	expect(t, sh(t, p, home, "amend", "--team", "BOARD.md", filepath.Join(teamTmp, "b.md"), sum, "--summary", "set O1"), 0, "amend BOARD.md")

	r = sh(t, p, home, "direct", "Focus on (tests)")
	expect(t, r, 2, "parentheses are refused")
	r = sh(t, p, home, "direct", "Focus on tests first", "--to", "builder")
	expect(t, r, 0, "direct")
	if !strings.Contains(r.out, "D1") {
		t.Errorf("direct: %s", r.out)
	}
	expect(t, sh(t, p, home, "direct", "x", "--to", "nobody"), 1, "unknown addressee")

	// An agent writes its board through snapshot and commit.
	tok := field(tokenRe, sh(t, p, home, "as", "builder.alice", "--task", "tests").out)
	r = sh(t, p, home, "as", "reviewer.bob")
	if !strings.Contains(r.out, "O1 Ship v1") || strings.Contains(r.out, "directives not aligned yet") {
		t.Errorf("reviewer bundle should load BOARD.md and not list D1 (addressed to builder) as unaligned: %s", r.out)
	}
	if r := sh(t, p, home, "as", "builder.alice", "--token", tok); !strings.Contains(r.out, "directives not aligned yet") || !strings.Contains(r.out, "D1 ") {
		t.Errorf("builder bundle should list D1 as unaligned: %s", r.out)
	}
	r = sh(t, p, home, "snapshot", "builder.alice", "board.md", "--token", tok)
	cand := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice", tok, "board.md")
	old := "2026-01-02"
	doc := "aligned: D1\n## Now\n- " + day + " KR1 [O1] Test suite green (needs: reviewer.bob#KR1)\n- " + old + " KR2 [O9] Old work\n## Next\n- no date here\n## Done\n- " + old + " KR0 [O1] Scaffold\n"
	must(t, os.WriteFile(cand, []byte(doc), 0o644))
	expect(t, sh(t, p, home, "commit", "builder.alice", "board.md", cand, field(sumRe, r.out), "--token", tok), 0, "commit board")

	r = sh(t, p, home, "board")
	expect(t, r, 0, "board")
	requireContains(t, r.out, "O1 2026-09-24 Ship v1", "builder.alice#KR1", "user#KR1", "sunstack next")
	r = sh(t, p, home, "next", "--all")
	for _, want := range []string{
		"builder.alice#KR1 needs reviewer.bob#KR1, which does not exist",
		"builder.alice#KR2 serves O9, which is not an objective",
		"builder.alice#KR2 has not been updated since " + old,
		"builder.alice/board.md has 1 undated",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("board output lacks %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "not aligned yet: builder.alice") {
		t.Errorf("builder.alice aligned with D1: %s", r.out)
	}

	// tidy archives old Done entries by month; the board keeps the rest.
	r = sh(t, p, home, "tidy", "builder.alice")
	expect(t, r, 0, "tidy")
	b, _ := os.ReadFile(filepath.Join(p, "sunstack", "builder.alice", "board.md"))
	a, _ := os.ReadFile(filepath.Join(p, "sunstack", "builder.alice", "archive", "2026-01.md"))
	if strings.Contains(string(b), "Scaffold") || !strings.Contains(string(a), "KR0 [O1] Scaffold") || !strings.Contains(string(b), "Old work") {
		t.Errorf("tidy:\nboard:\n%s\narchive:\n%s", b, a)
	}
	if r := sh(t, p, home, "as", "builder.alice", "--token", tok); !strings.Contains(r.out, "archive (not loaded") {
		t.Errorf("bundle should mention the archive: %s", r.out)
	}
	expect(t, sh(t, p, home, "snapshot", "builder.alice", "archive/2026-01.md", "--token", tok), 0, "archive is a commit target")
	expect(t, sh(t, p, home, "snapshot", "builder.alice", "archive/jan.md", "--token", tok), 2, "archive names are months")

	// hr: load, uncovered objectives, gaps, unused templates, project signals.
	r = sh(t, p, home, "hr")
	expect(t, r, 0, "hr")
	for _, want := range []string{"builder.alice", "now 2", "reviewer.bob", "Templates not on the team", "files looked at"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("hr lacks %q:\n%s", want, r.out)
		}
	}

	// health: a missing board is a migration step.
	must(t, os.Remove(filepath.Join(p, "sunstack", "reviewer.bob", "board.md")))
	if r := sh(t, p, home, "health"); !strings.Contains(r.out, "reviewer.bob has no board.md") {
		t.Errorf("health: %s", r.out)
	}
	expect(t, sh(t, p, home, "tidy", "--all"), 0, "tidy --all")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "reviewer.bob", "board.md")); err != nil {
		t.Error("tidy should create a missing board")
	}
}

var msgRe = regexp.MustCompile(`sent (\S+) to`)

func TestMessages(t *testing.T) {
	p := fixture(t)
	env := []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=sess-a"}
	ta := field(tokenRe, sh(t, p, env, "as", "builder.alice", "--task", "api").out)
	tb := field(tokenRe, sh(t, p, nil, "as", "builder.alice", "--join", "--task", "docs").out)
	tr := field(tokenRe, sh(t, p, nil, "as", "reviewer").out)

	r := sh(t, p, nil, "send", "builder.alice", "Please review the API change", "--type", "question", "--from", "reviewer", "--token", tr)
	expect(t, r, 0, "send to an agent")
	m1 := field(msgRe, r.out)
	if !strings.Contains(r.out, "waits in the inbox") && !strings.Contains(r.out, "no session with a live") {
		t.Errorf("no tmux here, so nobody is nudged: %s", r.out)
	}
	expect(t, sh(t, p, nil, "send", "builder.alice", "x", "--from", "reviewer", "--token", "0000000000000000"), 4, "sender token checked")
	expect(t, sh(t, p, nil, "send", "builder.alice", "x", "--type", "order"), 2, "unknown type")
	r = sh(t, p, nil, "send", "builder.alice_docs", "Only for the docs session")
	expect(t, r, 0, "send to a session name")
	m2 := field(msgRe, r.out)
	expect(t, sh(t, p, nil, "send", "builder.alice_nope", "x"), 1, "unknown session")

	// The prompt hook tells session A about what waits for it.
	hook := exec.Command(bin, "hook")
	hook.Env = cleanEnv()
	hook.Stdin = strings.NewReader(`{"session_id":"sess-a","cwd":"` + filepath.ToSlash(p) + `"}`)
	out, _ := hook.Output()
	if !strings.Contains(string(out), "builder.alice_api has 1 new message(s) waiting") || !strings.Contains(string(out), "additionalContext") {
		t.Errorf("hook output: %s", out)
	}

	// Session A sees the agent's message but not the one for session B.
	r = sh(t, p, nil, "check", "builder.alice", "--token", ta)
	if !strings.Contains(r.out, m1) || strings.Contains(r.out, m2) || !strings.Contains(r.out, "Please review") {
		t.Errorf("check for A: %s", r.out)
	}
	expect(t, sh(t, p, nil, "take", "builder.alice", m2, "--token", ta), 4, "A cannot take B's message")
	expect(t, sh(t, p, nil, "take", "builder.alice", m1, "--token", ta), 0, "A takes the message")
	expect(t, sh(t, p, nil, "take", "builder.alice", m1, "--token", tb), 4, "B cannot take it too")
	if r := sh(t, p, nil, "inbox", "builder.alice"); !strings.Contains(r.out, "taken by builder.alice_api") {
		t.Errorf("inbox should show who took it: %s", r.out)
	}

	// Releasing A puts its taken message back for B.
	expect(t, sh(t, p, nil, "release", "builder.alice", "--token", ta), 0, "release A")
	r = sh(t, p, nil, "check", "builder.alice", "--token", tb)
	if !strings.Contains(r.out, m1+" (pending)") || !strings.Contains(r.out, m2) {
		t.Errorf("after A's release, B sees both: %s", r.out)
	}
	expect(t, sh(t, p, nil, "ack", "builder.alice", m1, "--token", tb), 0, "B acks without taking first")
	expect(t, sh(t, p, nil, "ack", "builder.alice", m1, "--token", tb), 1, "already acked")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "_local", "log", "messages", m1+".md")); err != nil {
		t.Error("acked message should be archived")
	}

	// A reply carries reply_to; dismiss leaves a shutdown message for a session.
	expect(t, sh(t, p, nil, "send", "reviewer", "Looks fine", "--type", "done", "--reply-to", m1, "--from", "builder.alice", "--token", tb), 0, "reply")
	if r := sh(t, p, nil, "check", "reviewer", "--token", tr); !strings.Contains(r.out, "reply_to: "+m1) {
		t.Errorf("reply: %s", r.out)
	}
	r = sh(t, p, nil, "dismiss", "builder.alice_docs")
	expect(t, r, 0, "dismiss")
	if r := sh(t, p, nil, "check", "builder.alice", "--token", tb); !strings.Contains(r.out, "type: shutdown") {
		t.Errorf("shutdown message: %s", r.out)
	}
	expect(t, sh(t, p, nil, "kill", "builder.alice_docs"), 1, "kill needs a known tmux pane")
	expect(t, sh(t, p, nil, "kill", "builder.alice"), 1, "kill resolves the one session")
	expect(t, sh(t, p, nil, "dismiss", "builder.alice_docs", "--force"), 2, "dismiss has no --force; kill does that")
	// Outside tmux spawn goes to the team's home (§20.1); here the label is
	// taken before any tmux server is needed.
	expect(t, sh(t, p, nil, "spawn", "reviewer"), 4, "spawn checks the label first")
	if r := sh(t, p, nil, "team", "--sessions"); !strings.Contains(r.out, "builder.alice_docs") || !strings.Contains(r.out, "reviewer") {
		t.Errorf("sessions: %s", r.out)
	}
}

func TestStaleSessionsAndVia(t *testing.T) {
	p := fixture(t)
	// A claim whose tmux server is gone is dropped by as and by release --stale.
	dead := func(id, tok, task string) {
		dir := filepath.Join(p, "sunstack", "_local", "live", id)
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, tok+".json"), []byte(`{"tool":"claude","host":"h","token":"`+tok+`","claimed":"2026-09-01T00:00:00Z","last_contact":"2026-09-01T00:00:00Z","tmux_pane":"%9","tmux_socket":"/nonexistent/tmux-sock","task":"`+task+`"}`), 0o644))
	}
	dead("reviewer", "aaaaaaaaaaaaaaaa", "old")
	r := sh(t, p, nil, "as", "reviewer")
	expect(t, r, 0, "as drops a session whose pane is confirmed closed")
	tr := field(tokenRe, r.out)
	dead("builder.bob", "bbbbbbbbbbbbbbbb", "old")
	r = sh(t, p, nil, "release", "builder.bob_old", "--stale")
	expect(t, r, 0, "release --stale")
	if !strings.Contains(r.out, "released builder.bob_old") {
		t.Errorf("release --stale: %s", r.out)
	}
	if r := sh(t, p, nil, "release", "builder.bob", "--stale"); !strings.Contains(r.out, "no session") {
		t.Errorf("nothing left to drop: %s", r.out)
	}

	// Messages and directives created by an agent session in the user's name say so.
	agent := []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=s-9"}
	sh(t, p, agent, "as", "builder.alice", "--task", "ui")
	expect(t, sh(t, p, agent, "send", "reviewer", "please look"), 0, "send without --from from an agent session")
	if r := sh(t, p, nil, "check", "reviewer", "--token", tr); !strings.Contains(r.out, "from: user (via claude session builder.alice_ui)") {
		t.Errorf("via missing: %s", r.out)
	}
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "BOARD.md"), []byte("## Objectives\n## User\n## Directives\n"), 0o644))
	expect(t, sh(t, p, agent, "direct", "Ship on Friday"), 0, "direct from an agent session")
	b, _ := os.ReadFile(filepath.Join(p, "sunstack", "BOARD.md"))
	if !strings.Contains(string(b), "(via: claude session builder.alice_ui)") {
		t.Errorf("directive via missing: %s", b)
	}
}

// A claim made on an earlier tmux server is gone even if its pane ID exists
// again on the new server.
func TestRestartedTmuxServer(t *testing.T) {
	env := isolatedEnv(t)
	s := privateTmux(t, t.TempDir(), env)
	p := fixture(t)
	dir := filepath.Join(p, "sunstack", "_local", "live", "reviewer")
	must(t, os.MkdirAll(dir, 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "cccccccccccccccc.json"), []byte(`{"tool":"claude","host":"h","token":"cccccccccccccccc","claimed":"2026-09-01T00:00:00Z","last_contact":"2026-09-01T00:00:00Z","tmux_pane":"`+s.pane+`","tmux_socket":"`+s.socket+`","tmux_server":"1","task":"old"}`), 0o644))
	expect(t, sh(t, p, env, "kill", "reviewer_old", "--yes"), 1, "kill refuses a pane ID from an earlier server")
	if r := sh(t, p, env, "release", "reviewer_old", "--stale"); !strings.Contains(r.out, "released reviewer_old") {
		t.Errorf("a claim from an earlier server is stale: %s", r.out)
	}
}

func TestReview073(t *testing.T) {
	p := fixture(t)
	ta := field(tokenRe, sh(t, p, nil, "as", "builder.alice", "--task", "api").out)
	r := sh(t, p, nil, "as", "builder.alice", "--join", "--task", "api")
	expect(t, r, 4, "a second session with the same name is refused")
	if !strings.Contains(r.stderr, "task_taken") {
		t.Errorf("task_taken reason: %s", r.stderr)
	}
	tb := field(tokenRe, sh(t, p, nil, "as", "builder.alice", "--join", "--task", "docs").out)

	// A message for a session that has ended is open to the others.
	m := field(msgRe, sh(t, p, nil, "send", "builder.alice_docs", "for docs").out)
	expect(t, sh(t, p, nil, "release", "builder.alice", "--token", tb), 0, "docs session ends")
	if r := sh(t, p, nil, "check", "builder.alice", "--token", ta); !strings.Contains(r.out, m) {
		t.Errorf("orphaned message should reach the api session: %s", r.out)
	}
	expect(t, sh(t, p, nil, "take", "builder.alice", m, "--token", ta), 0, "take the orphaned message")

	// A lock left by a dead process is reclaimed; a live owner still blocks.
	lock := filepath.Join(p, "sunstack", "_local", "locks", "builder.alice")
	must(t, os.MkdirAll(lock, 0o755))
	gone := exec.Command("true")
	must(t, gone.Run())
	must(t, os.WriteFile(filepath.Join(lock, "owner"), []byte(fmt.Sprintf("2026-09-27T00:00:00Z pid %d\n", gone.Process.Pid)), 0o644))
	expect(t, sh(t, p, nil, "check", "builder.alice", "--token", ta), 0, "dead owner's lock is reclaimed")
	must(t, os.MkdirAll(lock, 0o755))
	must(t, os.WriteFile(filepath.Join(lock, "owner"), []byte(fmt.Sprintf("2026-09-27T00:00:00Z pid %d\n", os.Getpid())), 0o644))
	expect(t, sh(t, p, nil, "check", "builder.alice", "--token", ta), 4, "live owner's lock blocks")
	os.RemoveAll(lock)

	// A committed file keeps its mode (CreateTemp would make it 0600); claims stay private.
	ctx := filepath.Join(p, "sunstack", "builder.alice", "context.md")
	sum := field(sumRe, sh(t, p, nil, "snapshot", "builder.alice", "context.md", "--token", ta).out)
	tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice", ta, "c.md")
	must(t, os.WriteFile(tmp, []byte("## Decisions\n- x\n"), 0o644))
	expect(t, sh(t, p, nil, "commit", "builder.alice", "context.md", tmp, sum, "--token", ta), 0, "commit context")
	if st, err := os.Stat(ctx); err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("context.md should stay 0644 after commit (%v)", err)
	}
	if st, err := os.Stat(filepath.Join(p, "sunstack", "_local", "live", "builder.alice", ta+".json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("claim mode: %v", err)
	}
}

func TestWhoami(t *testing.T) {
	p := fixture(t)
	env := []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=sess-w"}
	expect(t, sh(t, p, env, "whoami"), 1, "no identity yet")
	tok := field(tokenRe, sh(t, p, env, "as", "builder.alice", "--task", "api").out)
	r := sh(t, p, env, "whoami")
	expect(t, r, 0, "whoami")
	if !strings.Contains(r.out, "token: "+tok) || !strings.Contains(r.out, "session_name: builder.alice_api") {
		t.Errorf("whoami: %s", r.out)
	}
	expect(t, sh(t, p, []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=other"}, "whoami"), 1, "another session holds nothing")

	hook := exec.Command(bin, "hook")
	hook.Env = cleanEnv()
	hook.Stdin = strings.NewReader(`{"session_id":"sess-w","cwd":"` + filepath.ToSlash(p) + `","hook_event_name":"SessionStart","source":"compact"}`)
	out, _ := hook.Output()
	if !strings.Contains(string(out), tok) || !strings.Contains(string(out), `"hookEventName":"SessionStart"`) {
		t.Errorf("SessionStart hook: %s", out)
	}
}

func TestOrg(t *testing.T) {
	p := fixture(t)
	home := filepath.Join(t.TempDir(), "home")
	expect(t, sh(t, p, []string{"SUNSTACK_HOME=" + home}, "init"), 0, "init adds TEAM")
	team, err := os.ReadFile(filepath.Join(p, "sunstack", "TEAM"))
	if err != nil || !strings.Contains(string(team), "id: ") {
		t.Fatalf("TEAM: %s %v", team, err)
	}
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "BOARD.md"), []byte("## Objectives\n- 2026-09-01 O1 Ship the API\n## User\n## Directives\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder.alice", "board.md"), []byte("aligned: D0\n## Now\n- 2026-09-30 KR1 [O1] auth endpoints (by: builder.alice_api@h) (needs: user approval)\n## Next\n## Done\n"), 0o644))

	env := []string{"SUNSTACK_HOME=" + home, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=sess-org"}
	tok := field(tokenRe, sh(t, p, env, "as", "builder.alice", "--task", "api").out)
	expect(t, sh(t, p, env, "doing", "builder.alice", "wiring the auth routes", "--token", tok), 0, "doing")
	expect(t, sh(t, p, env, "doing", "builder.alice", "two\nlines", "--token", tok), 2, "doing is one line")

	other := t.TempDir()
	agents := filepath.Join(t.TempDir(), "agents.json")
	must(t, os.WriteFile(agents, []byte(`[
  {"pid":0,"sessionId":"sess-org","cwd":"`+filepath.ToSlash(p)+`","kind":"interactive","name":"a","status":"busy"},
  {"pid":0,"sessionId":"sess-free","cwd":"`+filepath.ToSlash(filepath.Join(p, "src"))+`","kind":"interactive","name":"helper","status":"waiting"},
  {"id":"bg","sessionId":"sess-bg","cwd":"`+filepath.ToSlash(other)+`","kind":"background","name":"bg job","state":"blocked"}
]`), 0o644))
	env = append(env, "SUNSTACK_CLAUDE_AGENTS="+agents)

	r := sh(t, p, env, "teams")
	if !strings.Contains(r.out, p) && !strings.Contains(r.out, filepath.Base(p)) {
		t.Errorf("as registers the team: %s", r.out)
	}
	r = sh(t, p, env, "org")
	expect(t, r, 0, "org")
	requireContains(t, sh(t, p, env, "org", "--attention", "--all").out, "builder.alice#KR1 is waiting on the user", "claude helper is waiting for you",
		"bg job is blocked for you", "background sessions (claude agents)")
	for _, want := range []string{"Needs you", "O1 Ship the API", "builder.alice#KR1 auth endpoints", "session builder.alice_api@",
		"doing: wiring the auth routes", "free claude helper", "Sessions outside teams"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("org missing %q:\n%s", want, r.out)
		}
	}
	if r := sh(t, p, env, "org", "--by", "agent"); !strings.Contains(r.out, "now: KR1 auth endpoints (by builder.alice_api@h)") {
		t.Errorf("people view: %s", r.out)
	}
	if r := sh(t, p, env, "org", "--by", "host"); !strings.Contains(r.out, "[free in ") {
		t.Errorf("host view: %s", r.out)
	}
	r = sh(t, p, env, "org", "--json")
	if !strings.Contains(r.out, `"schema": 1`) || strings.Contains(r.out, "null") {
		t.Errorf("json: %s", r.out)
	}
	expect(t, sh(t, p, env, "org", "--by", "nope"), 2, "bad view")

	// send --op delivers once.
	m1 := field(msgRe, sh(t, p, env, "send", "reviewer", "please look", "--op", "op-1").out)
	r = sh(t, p, env, "send", "reviewer", "please look", "--op", "op-1")
	if field(msgRe, r.out) != m1 || !strings.Contains(r.out, "already sent") {
		t.Errorf("op dedupe: %s", r.out)
	}
	if m3 := field(msgRe, sh(t, p, env, "send", "reviewer", "something else", "--op", "op-1").out); m3 == m1 {
		t.Error("a different text with the same op is a new message")
	}

	// whoami picks up the Codex thread ID too.
	cx := []string{"SUNSTACK_HOME=" + home, "CODEX_THREAD_ID=thread-9"}
	ct := field(tokenRe, sh(t, p, cx, "as", "reviewer").out)
	if r := sh(t, p, cx, "whoami"); !strings.Contains(r.out, "token: "+ct) {
		t.Errorf("codex whoami by thread ID: %s", r.out)
	}
}

func gitRepo(t *testing.T, dir, remote string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
}

func TestMigrateIndexFailure(t *testing.T) {
	p, env := fixture(t), isolatedEnv(t)
	must(t, os.MkdirAll(filepath.Join(envValue(env, "SUNSTACK_HOME"), "teams.json"), 0o700))
	r := sh(t, p, env, "migrate", "--apply", "safe")
	expect(t, r, 1, "team index unavailable")
	requireContains(t, r.stderr, "already done:", "team index")
}

func TestMigrate(t *testing.T) {
	home := []string{"SUNSTACK_HOME=" + filepath.Join(t.TempDir(), "home")}
	// The same team cloned at two paths gets the same ID without syncing.
	var ids []string
	for _, remote := range []string{"git@github.com:me/repo.git", "https://github.com/me/repo"} {
		repo := t.TempDir()
		gitRepo(t, repo, remote)
		team := filepath.Join(repo, "work")
		must(t, os.MkdirAll(team, 0o755))
		p := fixture(t)
		must(t, os.Rename(filepath.Join(p, "sunstack"), filepath.Join(team, "sunstack")))
		r := sh(t, team, home, "migrate")
		if !strings.Contains(r.out, "[auto] add sunstack/TEAM") || !strings.Contains(r.out, "[ask ] refresh sunstack/PROTOCOL.md") {
			t.Errorf("plan: %s", r.out)
		}
		expect(t, sh(t, team, home, "migrate", "--apply", "safe"), 0, "safe")
		proto, _ := os.ReadFile(filepath.Join(team, "sunstack", "PROTOCOL.md"))
		if string(proto) != "# Sunstack protocol\n" {
			t.Error("safe migration must not rewrite PROTOCOL.md")
		}
		b, _ := os.ReadFile(filepath.Join(team, "sunstack", "TEAM"))
		ids = append(ids, field(regexp.MustCompile(`(?m)^id: (\S+)$`), string(b)))
		expect(t, sh(t, team, home, "migrate", "--apply", "all"), 0, "all")
		if r := sh(t, team, home, "migrate"); !strings.Contains(r.out, "up to date") {
			t.Errorf("after all: %s", r.out)
		}
	}
	if ids[0] == "" || ids[0] != ids[1] {
		t.Errorf("team IDs differ across clones: %v", ids)
	}

	// as runs the safe steps and names the ones that wait for the user.
	p := fixture(t)
	r := sh(t, p, home, "as", "reviewer")
	if !strings.Contains(r.out, "===== migration") || !strings.Contains(r.out, "done: created sunstack/TEAM") || !strings.Contains(r.out, "needs the user's OK: refresh sunstack/PROTOCOL.md") {
		t.Errorf("as migration note: %s", r.out)
	}
}

func TestHostInbox(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	a := fixture(t)
	b := fixture(t)
	env := []string{"SUNSTACK_HOME=" + home}
	expect(t, sh(t, a, env, "init"), 0, "init a")
	expect(t, sh(t, b, env, "init"), 0, "init b")
	free := t.TempDir()
	sid := "0f1e2d3c-4b5a-6978-8a9b-0c1d2e3f4a5b"
	agents := filepath.Join(t.TempDir(), "agents.json")
	must(t, os.WriteFile(agents, []byte(`[{"pid":0,"sessionId":"`+sid+`","cwd":"`+filepath.ToSlash(free)+`","kind":"interactive","name":"helper","status":"idle"}]`), 0o644))
	env = append(env, "SUNSTACK_CLAUDE_AGENTS="+agents)

	// An agent in team a writes to the free session, by its session ID.
	tok := field(tokenRe, sh(t, a, env, "as", "builder.alice").out)
	r := sh(t, a, env, "send", sid, "can you check the logs?", "--type", "question", "--from", "builder.alice", "--token", tok)
	expect(t, r, 0, "send to a free session")
	m := field(msgRe, r.out)

	// The free session sees it through the hook and reads it by its own ID.
	hook := exec.Command(bin, "hook")
	hook.Env = append(cleanEnv(), env...)
	hook.Stdin = strings.NewReader(`{"session_id":"` + sid + `","cwd":"` + filepath.ToSlash(free) + `"}`)
	out, _ := hook.Output()
	if !strings.Contains(string(out), "1 new message(s) are waiting for this session") {
		t.Errorf("hook outside a team: %s", out)
	}
	me := append([]string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + sid}, env...)
	r = sh(t, free, me, "check", "--session")
	if !strings.Contains(r.out, m) || !strings.Contains(r.out, "from: "+filepath.Base(a)+"/builder.alice") || !strings.Contains(r.out, "check the logs") {
		t.Errorf("check --session: %s", r.out)
	}
	expect(t, sh(t, free, me, "take", "--session", m), 0, "take")
	expect(t, sh(t, free, me, "ack", "--session", m), 0, "ack")
	expect(t, sh(t, free, me, "ack", "--session", m), 1, "acked twice")
	expect(t, sh(t, free, []string{"SUNSTACK_HOME=" + home}, "check", "--session"), 2, "no session ID")

	// The free session replies to a team agent in another team, by team name.
	r = sh(t, free, me, "send", filepath.Base(a)+"/builder.alice", "logs look fine", "--type", "done", "--reply-to", m)
	expect(t, r, 0, "send to team/agent")
	if r := sh(t, a, env, "check", "builder.alice", "--token", tok); !strings.Contains(r.out, "logs look fine") || !strings.Contains(r.out, "from_session: "+sid) {
		t.Errorf("reply in team a: %s", r.out)
	}
	expect(t, sh(t, a, env, "send", "nosuchteam/reviewer", "x"), 1, "unknown team")
	expect(t, sh(t, a, env, "send", "%999", "x"), 1, "unknown pane")
}

func TestReachAndReopen(t *testing.T) {
	home := t.TempDir()
	env := []string{"SUNSTACK_HOME=" + filepath.Join(home, ".sunstack"), "HOME=" + home, "USERPROFILE=" + home}
	free := t.TempDir()
	sid := "1a2b3c4d-0000-4000-8000-00000000abcd"
	must(t, os.MkdirAll(filepath.Join(home, ".claude", "projects", "x"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, ".claude", "projects", "x", sid+".jsonl"), []byte(`{"type":"user","cwd":"`+filepath.ToSlash(free)+`","message":{"role":"user","content":"hi"}}`+"\n"), 0o644))
	agents := filepath.Join(t.TempDir(), "agents.json")
	must(t, os.WriteFile(agents, []byte(`[{"pid":0,"sessionId":"`+sid+`","cwd":"`+filepath.ToSlash(free)+`","kind":"interactive","name":"helper","status":"idle"}]`), 0o644))
	running := append([]string{"SUNSTACK_CLAUDE_AGENTS=" + agents}, env...)

	// A session outside tmux still gets the message, and org says how it will see it.
	expect(t, sh(t, free, running, "send", sid, "ping"), 0, "send")
	r := sh(t, free, running, "org")
	if !strings.Contains(r.out, "outside tmux (messages wait for its next prompt)") {
		t.Errorf("org reach: %s", r.out)
	}
	r = sh(t, free, running, "org", "--attention", "--all")
	if !strings.Contains(r.out, "1 message(s) wait for claude helper, which is outside tmux") || !strings.Contains(r.out, "sunstack reopen "+sid) {
		t.Errorf("next reach: %s", r.out)
	}
	r = sh(t, free, running, "reopen", sid)
	expect(t, r, 1, "reopen refuses a session that is still open")
	if !strings.Contains(r.stderr, "still open") {
		t.Errorf("running: %s", r.stderr)
	}
	// Once closed, reopen needs tmux, and says what to run without it.
	r = sh(t, free, env, "reopen", sid)
	expect(t, r, 1, "reopen outside tmux")
	if !strings.Contains(r.stderr, "claude --resume "+sid) {
		t.Errorf("no tmux: %s", r.stderr)
	}
	expect(t, sh(t, free, env, "reopen", "not-an-id"), 2, "bad id")
}

func TestReviewFixes082(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	env := []string{"SUNSTACK_HOME=" + home}
	parent := fixture(t)
	expect(t, sh(t, parent, env, "init"), 0, "init parent")
	nested := filepath.Join(parent, "sub")
	must(t, os.MkdirAll(nested, 0o755))
	expect(t, sh(t, nested, env, "init"), 0, "init nested")
	expect(t, sh(t, nested, env, "hire", "builder", "carol"), 0, "hire nested")
	sid := "5c5c5c5c-0000-4000-8000-000000000001"
	free := "6d6d6d6d-0000-4000-8000-000000000002"
	agents := filepath.Join(t.TempDir(), "agents.json")
	must(t, os.WriteFile(agents, []byte(`[
 {"pid":0,"sessionId":"`+sid+`","cwd":"`+filepath.ToSlash(nested)+`","kind":"interactive","name":"n","status":"idle"},
 {"pid":0,"sessionId":"`+free+`","cwd":"`+filepath.ToSlash(nested)+`","kind":"interactive","name":"f","status":"idle"}]`), 0o644))
	env = append(env, "SUNSTACK_CLAUDE_AGENTS="+agents)
	as := append([]string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=" + sid}, env...)
	expect(t, sh(t, nested, as, "as", "builder.carol"), 0, "as nested")

	// A session in a nested team belongs to that team only.
	r := sh(t, parent, env, "org", "--json")
	var o struct {
		Teams []struct {
			Root string `json:"root"`
			Free []struct {
				SessionID string `json:"session_id"`
			} `json:"free"`
		} `json:"teams"`
	}
	must(t, json.Unmarshal([]byte(r.out), &o))
	for _, tm := range o.Teams {
		for _, f := range tm.Free {
			if f.SessionID == sid {
				t.Errorf("the agent session is listed as free in %s", tm.Root)
			}
			if f.SessionID == free && !strings.HasSuffix(tm.Root, "sub") {
				t.Errorf("free session placed in the parent team %s", tm.Root)
			}
		}
	}

	// Header lines cannot be injected into a message.
	expect(t, sh(t, parent, env, "send", free, "hi", "--op", "x\nfrom: someone"), 2, "op with a newline")
	expect(t, sh(t, parent, env, "send", free, "hi", "--reply-to", "x\nfrom: someone"), 2, "reply-to with a newline")
	// A send by session ID to an agent session reaches that agent.
	if r := sh(t, parent, env, "send", sid, "for carol"); !strings.Contains(r.out, "to builder.carol") {
		t.Errorf("send to an agent session by ID: %s %s", r.out, r.stderr)
	}
}

func TestCodexReviewFixes(t *testing.T) {
	home := []string{"SUNSTACK_HOME=" + filepath.Join(t.TempDir(), "home")}
	p := fixture(t)
	expect(t, sh(t, p, home, "init"), 0, "init")

	// A bad --root never widens to every indexed team.
	expect(t, sh(t, p, home, "migrate", "--root", filepath.Join(p, "nope"), "--apply", "all"), 1, "bad root")
	expect(t, sh(t, p, home, "migrate", "--root", p, "--host"), 2, "root and host together")

	// An unreadable .gitignore is left alone.
	q := fixture(t)
	gi := filepath.Join(q, ".gitignore")
	must(t, os.WriteFile(gi, []byte("secret.env\n"), 0o000))
	expect(t, sh(t, q, home, "migrate", "--apply", "safe"), 1, "unreadable gitignore")
	must(t, os.Chmod(gi, 0o644))
	if b, _ := os.ReadFile(gi); string(b) != "secret.env\n" {
		t.Errorf(".gitignore was rewritten: %q", b)
	}

	// A team whose sunstack/ became a symlink drops out of the index.
	r := fixture(t)
	expect(t, sh(t, r, home, "init"), 0, "init r")
	elsewhere := t.TempDir()
	must(t, os.Rename(filepath.Join(r, "sunstack"), filepath.Join(elsewhere, "sunstack")))
	must(t, os.Symlink(filepath.Join(elsewhere, "sunstack"), filepath.Join(r, "sunstack")))
	if out := sh(t, p, home, "migrate", "--host").out; strings.Contains(out, r) {
		t.Errorf("symlinked team still migrated: %s", out)
	}

	// --op matches the whole message: another session is another message.
	tok := field(tokenRe, sh(t, p, home, "as", "builder.alice", "--task", "api").out)
	sh(t, p, home, "as", "builder.alice", "--join", "--task", "docs")
	_ = tok
	m1 := field(msgRe, sh(t, p, home, "send", "builder.alice_api", "same", "--op", "o1").out)
	m2 := field(msgRe, sh(t, p, home, "send", "builder.alice_docs", "same", "--op", "o1").out)
	if m1 == "" || m1 == m2 {
		t.Errorf("different sessions with one --op: %q %q", m1, m2)
	}

	// Concurrent sends with one --op deliver once.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); sh(t, p, home, "send", "reviewer", "race", "--op", "race-1", "--no-nudge") }()
	}
	wg.Wait()
	n := 0
	for _, f := range listMD(t, filepath.Join(p, "sunstack", "_local", "inbox", "reviewer")) {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "op: race-1") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("concurrent --op sends delivered %d messages", n)
	}
}

func listMD(t *testing.T, dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	return m
}
