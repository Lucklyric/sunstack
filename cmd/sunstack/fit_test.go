package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Lucklyric/sunstack/internal/hub"
)

func TestCodexNudgeState(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"busy", "unknown", "wrapped"} {
		t.Run(state, func(t *testing.T) {
			p := fixture(t)
			s := privateTmux(t, p, append(isolatedEnv(t), "SUNSTACK_TEST_WRAP=16"))
			env := agentPane(t, p, s, "codex", "1")
			paths, _ := filepath.Glob(filepath.Join(envValue(env, "SUNSTACK_TEST_EVENTS"), "rollout-*"))
			if len(paths) != 1 {
				t.Fatal(paths)
			}
			switch state {
			case "busy":
				must(t, os.WriteFile(paths[0], []byte("{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\"}}\n"), 0600))
			case "unknown":
				must(t, os.Remove(paths[0]))
			}
			unchanged := s.noKeys(t)
			r := sh(t, p, env, "send", "reviewer", "please check", "--nudge")
			expect(t, r, 0, "send")
			if state == "wrapped" {
				requireContains(t, r.out, "nudged session reviewer")
			} else {
				unchanged()
				requireContains(t, r.out, "not nudged", "waits")
			}
		})
	}
}

func TestCodexDriveLongTurn(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "the worker", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Test Codex") })
	paths, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "rollout-*"))
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	for _, size := range []int{9, 33} {
		line := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\"}}\n" + strings.Repeat(" ", size<<20) + "{}\n"
		must(t, os.WriteFile(paths[0], []byte(line), 0600))
		unchanged := s.noKeys(t)
		r := sh(t, p, s.env, "drive", w, "hello", "--no-wait")
		unchanged()
		expect(t, r, 4, "hold a long turn")
		requireContains(t, r.stderr, "busy", "is in a turn")
	}
	// Neither a turn nor the beginning: nothing is sent either.
	must(t, os.WriteFile(paths[0], []byte("{}\n"), 0600))
	unchanged := s.noKeys(t)
	r := sh(t, p, s.env, "drive", w, "hello", "--no-wait")
	unchanged()
	expect(t, r, 4, "hold an unknown state")
	requireContains(t, r.stderr, "unknown")
}

func TestDriveLastCapture(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	dir := t.TempDir()
	// The first read sees the line. The second sees the user's addition.
	script := `#!/bin/sh
case "$*" in
 *capture-pane*)
   text=$("$REAL" "$@") || exit 1
   case "$text" in
    *"› hello"*) if test -e "$FIRST"; then printf '› %s\n  model · project\n' "$CHANGED"; exit; fi
    touch "$FIRST";;
   esac
   printf '%s\n' "$text";;
 *) exec "$REAL" "$@";;
esac
`
	must(t, os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0700))
	for _, changed := range []string{"hello extra", " hello", "he llo"} {
		// Each edit must reach the last capture with no prior recovery record.
		w := s.worker(t, "codex", "SUNSTACK_TEST_DRIVE=1")
		eventually(t, "worker", func() bool { return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", w), "Test Codex") })
		env := append(append([]string{}, s.env...), "PATH="+dir+":"+os.Getenv("PATH"), "REAL="+filepath.Join(testTools, "tmux"), "FIRST="+filepath.Join(dir, changed), "CHANGED="+changed)
		r := sh(t, p, env, "drive", w, "hello", "--no-wait")
		expect(t, r, 4, "line changed before Enter")
		requireContains(t, r.stderr, "draft")
		s.tmux(t, "kill-pane", "-t", w)
		if got := submitted(t, s.env); len(got) > 0 {
			t.Fatalf("pressed Enter: %q", got)
		}
	}
}

func TestReopenCodexLauncherHome(t *testing.T) {
	p := t.TempDir()
	env := isolatedEnv(t)
	alt := t.TempDir()
	sid := standInSID(13)
	transcript(t, []string{"HOME=" + alt}, "codex", sid, p)
	s := privateTmux(t, p, env)
	expect(t, sh(t, p, env, "launch", "set", "other", "--tool", "codex", "--env", "CODEX_HOME="+filepath.Join(alt, ".codex")), 0, "set")
	expect(t, sh(t, p, s.env, "reopen", sid, "--launcher", "other", "--place", "here"), 0, "reopen in launcher home")
	expect(t, sh(t, p, s.env, "reopen", sid, "--launcher", "codex", "--place", "here"), 1, "no account fallback")
}

func TestCodexHomeRulesHealth(t *testing.T) {
	p := fixture(t)
	env := isolatedEnv(t)
	alt := t.TempDir()
	expect(t, sh(t, p, env, "launch", "set", "other", "--tool", "codex", "--env", "CODEX_HOME="+alt), 0, "set")
	requireContains(t, sh(t, p, env, "health").out, "Codex launcher other: rules missing")
	must(t, os.MkdirAll(filepath.Join(alt, "rules"), 0700))
	must(t, os.WriteFile(filepath.Join(alt, "rules", "sunstack.rules"), []byte("# Managed by sunstack install.\n"), 0600))
	requireContains(t, sh(t, p, env, "health").out, "Codex launcher other: rules outdated")
}

func TestCodexFitText(t *testing.T) {
	for path, wants := range map[string][]string{
		"help":                          {"-s read-only", "-s workspace-write", "sandbox_workspace_write.network_access=true", "approval policy", "best effort", "depends on the model"},
		"spawn/SKILL.md":                {"-s read-only", "-s workspace-write", "network_access=true", "approval policy", "best effort", "depends on the model", "automatic review"},
		"drive/SKILL.md":                {"-s read-only", "-s workspace-write", "network_access=true", "approval policy", "best effort", "depends on the model"},
		"clean/SKILL.md":                {"automatic review"},
		"hire/SKILL.md":                 {"first session (`/sunstack:as <id>` in Claude Code, `$sunstack:as <id>` in Codex"},
		"verify/references/verifier.md": {"read-only input", "propose the move"},
	} {
		text := usage
		if path != "help" {
			text = readText(t, filepath.Join("../../plugins/sunstack/skills", path))
		}
		for _, want := range wants {
			if !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
	}
}

func TestForkContext(t *testing.T) {
	cfg := readText(t, "../../plugins/sunstack/hooks/hooks.json")
	requireContains(t, cfg, "compact|clear|resume|fork")
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	r := sh(t, p, append(s.env, "CLAUDE_CODE_SESSION_ID="+standInSID(10)), "as", "reviewer")
	expect(t, r, 0, "parent")
	ctx := hookContextText(t, runHook(t, s.env, "SessionStart", "fork", standInSID(11), p), "SessionStart")
	requireContains(t, ctx, "fork", "no inherited claim")
	if strings.Contains(ctx, field(tokenRe, r.out)) || strings.Contains(ctx, "This session holds") {
		t.Error("fork inherited parent identity")
	}
}

func TestHookSize(t *testing.T) {
	p, env := fixture(t), isolatedEnv(t)
	sid := standInSID(12)
	put := func(rel, body string) {
		path := filepath.Join(p, "sunstack", rel)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte(body), 0600))
	}
	for i := 0; i < 220; i++ {
		id := fmt.Sprintf("builder.worker%d", i)
		token := fmt.Sprintf("%016x", i+1)
		put(id+"/role.md", "---\ntitle: builder\n---\n")
		put("_local/live/"+id+"/"+token+".json", fmt.Sprintf(`{"session":%q,"token":%q,"task":"check-progress"}`, sid, token))
		put("_local/inbox/"+id+"/.taken/"+token+"/work.md", "waiting")
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		out := runHook(t, env, event, "resume", sid, p)
		ctx := hookContextText(t, out, event)
		t.Logf("%s raw=%d context=%d", event, utf8.RuneCountInString(out), utf8.RuneCountInString(ctx))
		if utf8.RuneCountInString(out) > 10000 || !strings.Contains(ctx, "sunstack whoami") || !strings.Contains(ctx, "more") {
			t.Errorf("%s needs a bounded recovery hint", event)
		}
	}
}

func TestBackgroundConfigLocalOnly(t *testing.T) {
	p := t.TempDir()
	env := isolatedEnv(t)
	for _, pair := range env {
		k, v, _ := strings.Cut(pair, "=")
		t.Setenv(k, v)
	}
	alt := t.TempDir()
	path := filepath.Join(alt, "secondary profile")
	must(t, os.MkdirAll(path, 0700))
	sid := standInSID(15)
	b, _ := json.Marshal([]map[string]string{{"kind": "background", "state": "idle", "id": "example", "sessionId": sid, "cwd": p}, {"kind": "interactive", "sessionId": standInSID(16), "cwd": p}})
	must(t, os.WriteFile(filepath.Join(path, "sunstack-agents.json"), b, 0600))
	expect(t, sh(t, p, env, "launch", "set", "other", "--tool", "claude", "--env", "CLAUDE_CONFIG_DIR='"+path+"'"), 0, "set")
	r := sh(t, p, env, "org", "--json")
	expect(t, r, 0, "read local org")
	var local struct {
		Configs map[string]string `json:"background_configs"`
	}
	must(t, json.Unmarshal([]byte(r.out), &local))
	if len(local.Configs) != 1 || local.Configs[sid] != path {
		t.Error("local background config unavailable")
	}
	wire, err := hub.Snapshot()
	must(t, err)
	if !strings.Contains(string(wire), sid) || strings.Contains(string(wire), "background_configs") || strings.Contains(string(wire), "secondary profile") {
		t.Error("background job missing or account leaked to snapshot")
	}
}
