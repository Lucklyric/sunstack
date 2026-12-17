//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Before TestMain replaces HOME. Only copy the plugin's scripts, never its state.
var resurrectSource = filepath.Join(os.Getenv("HOME"), ".tmux", "plugins", "tmux-resurrect")

const resurrectHooks = `set -g @resurrect-hook-post-save-layout 'sunstack tmux save'
set -g @resurrect-hook-post-restore-all 'sunstack tmux restore "$(last_resurrect_file)"'
`

func TestTmuxResurrectHelp(t *testing.T) {
	r := sh(t, t.TempDir(), isolatedEnv(t), "tmux", "--help")
	requireContains(t, r.out, strings.Split(strings.TrimSpace(resurrectHooks), "\n")...)
}

func startResurrectCLI(t *testing.T, s *tmuxFixture, pane, line string) int {
	t.Helper()
	before := map[int]bool{}
	for _, e := range launches(t, s.env) {
		before[e.PID] = true
	}
	s.tmux(t, "send-keys", "-t", pane, "-l", line)
	s.tmux(t, "send-keys", "-t", pane, "Enter")
	var pid int
	eventually(t, "stand-in launch", func() bool {
		for _, e := range launches(t, s.env) {
			if !before[e.PID] {
				pid = e.PID
				return true
			}
		}
		return false
	})
	return pid
}

func resurrectAgents(t *testing.T, env []string, ids map[int]string) {
	t.Helper()
	var agents []map[string]any
	for pid, id := range ids {
		agents = append(agents, map[string]any{"pid": pid, "sessionId": id, "kind": "interactive"})
	}
	b, err := json.Marshal(agents)
	must(t, err)
	must(t, os.WriteFile(envValue(env, "SUNSTACK_CLAUDE_AGENTS"), b, 0o600))
}

func TestTmuxResurrectHooks(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat(filepath.Join(resurrectSource, "scripts", "save.sh")); os.IsNotExist(err) {
		t.Skip("requires tmux-resurrect")
	}
	dir, root, env := t.TempDir(), fixture(t), isolatedEnv(t)
	for _, sub := range []string{"scripts", "strategies", "save_command_strategies"} {
		must(t, os.CopyFS(filepath.Join(dir, sub), os.DirFS(filepath.Join(resurrectSource, sub))))
	}
	conf := writeFile(t, dir, "hooks.conf", resurrectHooks)
	// Restrict the fork's process list and Codex scan to our own stand-ins.
	ps := writeFile(t, dir, "ps", `#!/bin/sh
case "$1 $2" in
  '-ao ppid,args') exec "$SUNSTACK_TEST_REAL_PS" -ww -o ppid=,args= -p "$TEST_PIDS" ;;
  '-axo pid=,tty=,lstart=,comm=') exec "$SUNSTACK_TEST_REAL_PS" -o "$2" -p "$TEST_CODEX" ;;
  '-ww -o') printf '%s 2 claude -c\n2 1 wrap run 2 -- claude -c\n' "$TEST_WRAPPED"; exit ;;
esac
exec "$TEST_PS" "$@"
`)
	must(t, os.Chmod(ps, 0o755))
	lsof := writeFile(t, dir, "lsof", `#!/bin/sh
[ "$2" = "$TEST_CODEX" ] || exit 1
printf "fcwd\nn%s\nf3\nn%s\n" "$PWD" "$TEST_ROLLOUT"
`)
	must(t, os.Chmod(lsof, 0o755))
	run := func(t *testing.T, s *tmuxFixture, script string, extra ...string) string {
		t.Helper()
		s.tmux(t, "source-file", conf)
		s.tmux(t, "set-option", "-g", "@resurrect-dir", dir)
		cmd := exec.Command("bash", filepath.Join(dir, "scripts", script+".sh"), "quiet")
		cmd.Dir = root
		cmd.Env = append(cleanEnv(), withTTYs(t, s.env)...)
		cmd.Env = append(cmd.Env, "SUNSTACK_TEST_DEFAULT_SOCKET="+s.socket, "TEST_PS="+filepath.Join(testTools, "ps"),
			"PATH="+dir+":"+filepath.Dir(bin)+":"+os.Getenv("PATH"))
		cmd.Env = append(cmd.Env, extra...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
		return string(out)
	}

	sub := filepath.Join(root, "second folder")
	must(t, os.Mkdir(sub, 0o755))
	a, b, c := standInSID(1), standInSID(2), standInSID(3)
	transcript(t, env, "claude", a, root)
	rollout := transcript(t, env, "codex", b, sub)
	transcript(t, env, "claude", c, root)
	home := envValue(env, "SUNSTACK_HOME")
	must(t, os.MkdirAll(filepath.Join(home, "ran"), 0o700))
	writeFile(t, home, "launch.json", `{"launchers":{
		"work":{"tool":"claude","args":["--work"]},
		"wrapped":{"tool":"claude","cmd":["wrap","run","2","--","claude"]},
		"lab":{"tool":"codex","args":["-s","read-only"]}
	}}`)
	writeFile(t, filepath.Join(home, "ran"), a+".json", `{"launcher":"work"}`)
	var token string
	if !t.Run("save", func(t *testing.T) {
		s := privateTmux(t, root, env)
		r := sh(t, root, append(s.env, "CLAUDE_CODE_SESSION_ID="+a, "CLAUDECODE=1"), "as", "reviewer", "--tool", "claude")
		expect(t, r, 0, "claim")
		token = field(tokenRe, r.out)
		ap := startResurrectCLI(t, s, s.pane, "claude --name review '/sunstack:as reviewer --token "+token+" --task check'")
		split := func(cwd string) string {
			return s.tmux(t, "split-window", "-P", "-F", "#{pane_id}", "-c", cwd)
		}
		pane := split(sub)
		bp := startResurrectCLI(t, s, pane, "codex -s read-only 'first prompt' 3<"+core.ShellQuote(rollout))
		s.tmux(t, "set-option", "-p", "-t", pane, "@sunstack_launcher", "lab "+strconv.Itoa(bp))
		cp := startResurrectCLI(t, s, split(root), "claude -c")
		dp := startResurrectCLI(t, s, split(root), "claude -c")
		resurrectAgents(t, env, map[int]string{ap: a, cp: c})
		out := run(t, s, "save", fmt.Sprintf("TEST_PIDS=%d,%d,%d,%d", ap, bp, cp, dp),
			"TEST_CODEX="+strconv.Itoa(bp), "SUNSTACK_CODEX_SCAN=on", "TEST_ROLLOUT="+rollout, "TEST_WRAPPED="+strconv.Itoa(cp))
		requireContains(t, out, "tests:0.3 skipped", "redacted", "launcher wrapped")
		last, err := filepath.EvalSymlinks(filepath.Join(dir, "last"))
		must(t, err)
		layout, err := os.ReadFile(last)
		must(t, err)
		if token == "" || strings.Contains(string(layout), token) || !strings.Contains(string(layout), "--token ****") {
			t.Fatal("claim token was not redacted in the plugin save")
		}
		side := last + ".sunstack.json"
		info, err := os.Stat(side)
		must(t, err)
		data, err := os.ReadFile(side)
		must(t, err)
		if info.Mode().Perm() != 0o600 || strings.Contains(string(data), token) || strings.Contains(string(data), "first prompt") {
			t.Fatal("unsafe sidecar")
		}
		requireContains(t, string(data), a, b, c, "work", "lab", "reviewer")
	}) {
		return
	} // privateTmux cleanup kills the entire first server here.
	s := privateTmux(t, root, env)
	s.tmux(t, "rename-session", "other")
	other := startResurrectCLI(t, s, s.pane, "claude --resume "+c)
	resurrectAgents(t, env, map[int]string{other: c})
	out := run(t, s, "restore")
	requireContains(t, out, "tests:0.0 resumed", "tests:0.1 resumed", "tests:0.2 skipped", "already")
	if len(launches(t, env)) != 7 {
		t.Fatalf("expected only two new launches: %s", out)
	}
	for i, want := range []string{"--work --resume " + a, "-s read-only resume " + b} {
		target := fmt.Sprintf("tests:0.%d", i)
		where := s.tmux(t, "display-message", "-p", "-t", target, "#{pane_id} #{@sunstack_launcher}")
		fields := strings.Fields(where)
		if len(fields) != 3 || fields[1] != []string{"work", "lab"}[i] {
			t.Fatalf("%s: launcher mark %q", target, where)
		}
		var got launchEvent
		for _, e := range launches(t, env) {
			if strconv.Itoa(e.PID) == fields[2] {
				got = e
			}
		}
		if strings.Join(got.Args, " ") != want || !core.SamePath(got.Cwd, []string{root, sub}[i]) {
			t.Fatalf("%s: wrong launch %+v", target, got)
		}
		if i == 0 {
			data, err := os.ReadFile(filepath.Join(root, "sunstack", "_local", "live", "reviewer", token+".json"))
			must(t, err)
			var claim core.Live
			must(t, json.Unmarshal(data, &claim))
			if claim.Session != a || claim.Token != token || claim.CLIPID != got.PID || claim.TmuxPane != fields[0] || claim.TmuxSocket != s.socket || claim.TmuxServer != s.pid {
				t.Fatal("claim did not follow the resumed session")
			}
			as := append(s.env, "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+a, "TMUX_PANE="+fields[0])
			requireContains(t, sh(t, root, as, "whoami").out, "This session holds reviewer.")
		}
	}
	defer s.noKeys(t)()
	must(t, os.WriteFile(envValue(env, "SUNSTACK_CLAUDE_AGENTS"), []byte("{"), 0o600))
	r := sh(t, root, s.env, "tmux", "restore", filepath.Join(dir, "last"))
	expect(t, r, 1, "failed host scan")
	requireContains(t, r.out, "scan_failed", "tests:0.1 skipped: restore stopped", "tests:0.2 skipped: restore stopped")
}

func TestTmuxResurrectGuards(t *testing.T) {
	t.Parallel()
	root, env := fixture(t), isolatedEnv(t)
	path := writeFile(t, t.TempDir(), "save.txt", fmt.Sprintf("pane\ttests\t0\t1\t:*\t0\treview\t:%s\t1\tclaude\t:claude -c\n", root))
	sid := standInSID(9)
	if !t.Run("save", func(t *testing.T) {
		s := privateTmux(t, root, env)
		pid := startResurrectCLI(t, s, s.pane, "claude -c")
		save := func(id string) string {
			resurrectAgents(t, env, map[int]string{pid: id})
			r := sh(t, root, withTTYs(t, s.env), "tmux", "save", path)
			if r.code != 0 {
				t.Fatalf("save failed: %s", r.stderr)
			}
			requireContains(t, r.out, "host default")
			data, err := os.ReadFile(path)
			must(t, err)
			return string(data)
		}
		first := save(standInSID(8))
		second := save(sid)
		if first == second || second != save(sid) {
			t.Error("resurrect's layout comparison must track changes of ID")
		}
		resurrectAgents(t, env, nil)
	}) {
		return
	}
	s := privateTmux(t, root, env)
	restore := func(s *tmuxFixture) result {
		return sh(t, root, s.env, "tmux", "restore", path)
	}
	r := restore(s)
	requireContains(t, r.out, "skipped", "no Claude Code or Codex transcript")
	transcript(t, env, "claude", sid, root)
	wrong := privateTmux(t, t.TempDir(), env)
	requireContains(t, restore(wrong).out, "skipped", "folder")
	if len(launches(t, env)) != 1 {
		t.Fatal("unexpected launch")
	}
	home := envValue(env, "SUNSTACK_HOME")
	must(t, os.MkdirAll(home, 0o700))
	writeFile(t, home, "launch.json", `{"default":{"claude":"main"},"launchers":{"main":{"tool":"claude","args":["--main"]},"other":{"tool":"claude"}}}`)
	writeFile(t, root, "sunstack.json", `{"launcher":"other"}`)
	r = restore(s)
	requireContains(t, r.out, "resumed", "host default", "main")
	defer s.noKeys(t)()
	requireContains(t, restore(s).out, "skipped", "shell")
	info, err := os.ReadFile(path + ".sunstack.json")
	must(t, err)
	must(t, os.WriteFile(path+".sunstack.json", append(info, ' '), 0o600))
	if restore(s).code == 0 {
		t.Fatal("accepted a mismatched sidecar")
	}
}
