package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// sunstack launch defines this host's launchers; projects only name them.
func TestLaunchCommand(t *testing.T) {
	t.Parallel()
	env := isolatedEnv(t)
	p := fixture(t)
	expect(t, sh(t, p, env, "launch", "set", "acct2", "--tool", "claude", "--cmd", "cswap run 2 --", "--args", "--model opus"), 0, "set")
	expect(t, sh(t, p, env, "launch", "set", "claude", "--tool", "claude"), 2, "the plain CLI's name is reserved")
	expect(t, sh(t, p, env, "launch", "set", "x", "--tool", "gemini"), 2, "an unknown tool")
	expect(t, sh(t, p, env, "launch", "set", "x", "--tool", "claude", "--env", "NOEQUALS"), 2, "a bad env word")
	expect(t, sh(t, p, env, "launch", "default", "codex", "acct2"), 2, "a claude launcher as codex's default")
	expect(t, sh(t, p, env, "launch", "default", "claude", "acct2"), 0, "default")
	r := sh(t, p, env, "launch")
	expect(t, r, 0, "list")
	requireContains(t, r.out, "acct2 (claude): cswap run 2 -- --model opus", "default for claude: acct2", "here, claude starts with launcher acct2 (host default)", "here, codex starts with launcher codex (built-in)")

	expect(t, sh(t, p, env, "launch", "set", "other", "--tool", "codex", "--env", "NAME=fixture-private"), 0, "env")
	r = sh(t, p, env, "launch", "list", "--json")
	expect(t, r, 0, "launcher data")
	requireContains(t, r.out, `"schema":1`, `"claude":"acct2"`, `"name":"other"`)
	if strings.Contains(r.out, "fixture-private") {
		t.Fatal("launcher list exposed the environment")
	}
	r = sh(t, p, env, "launch", "use", "work", "--project")
	expect(t, r, 0, "use")
	requireContains(t, r.out, "names launcher work")
	r = sh(t, p, env, "launch", "list")
	requireContains(t, r.out, "not defined on this host (sessions fall back): work (this project's sunstack.json)")
	if !strings.Contains(r.out, "here, claude starts with launcher acct2 (host default)") {
		t.Errorf("an undefined project launcher did not fall back to the host default:\n%s", r.out)
	}
	expect(t, sh(t, p, env, "launch", "unset", "acct2"), 0, "unset")
	r = sh(t, p, env, "launch", "list")
	if strings.Contains(r.out, "default for claude") {
		t.Errorf("the default still names a removed launcher:\n%s", r.out)
	}
	b, err := os.ReadFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "launch.json"))
	must(t, err)
	if strings.Contains(string(b), "acct2") {
		t.Errorf("launch.json still holds acct2:\n%s", b)
	}
	if runtime.GOOS == "windows" {
		return
	} // shell fixtures
	// A second launch list must rediscover changes on disk, probe aliases
	// only once, and never run an account switcher (even for --version).
	d := t.TempDir()
	for name, body := range map[string]string{
		"claude":   "echo probe >> probes; echo 2.1.1",
		"codex":    "exit 3",
		"switcher": "echo side-effect > switched",
		"other":    "echo 'other 7.4'",
	} {
		must(t, os.WriteFile(filepath.Join(d, name), []byte("#!/bin/sh\n"+body+"\n"), 0700))
	}
	cfg := core.LaunchConfig{Launchers: map[string]core.Launcher{
		"alias":   {Tool: "claude"},
		"wrap":    {Tool: "claude", Cmd: []string{"switcher", "run", "2", "--"}},
		"via":     {Tool: "claude", Cmd: []string{"switcher", "--", "claude"}},
		"gone":    {Tool: "claude", Cmd: []string{"absent", "--", "claude"}},
		"custom":  {Tool: "other"},
		"missing": {Tool: "absent"},
	}}
	data, err := json.Marshal(cfg)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(envValue(env, "SUNSTACK_HOME"), "launch.json"), data, 0600))
	r = sh(t, d, append(env, "PATH="+d), "launch", "list", "--json")
	expect(t, r, 0, "probe launcher versions")
	var report struct{ Versions []core.VersionInfo }
	must(t, json.Unmarshal([]byte(r.out), &report))
	seen := map[string]core.VersionInfo{}
	for _, v := range report.Versions {
		seen[v.Name] = v
	}
	if seen["custom"].Version != "7.4" || !strings.Contains(seen["custom"].Warning, "unknown tool") || !strings.Contains(seen["alias"].Warning, "older") || !strings.Contains(seen["missing"].Warning, "missing") || !strings.Contains(seen["codex"].Warning, "failed") || !strings.Contains(seen["gone"].Warning, "missing") {
		t.Fatalf("%+v", seen)
	}
	if v := seen["wrap"]; !v.Wrapper || v.Warning != "" || v.Version != "" || v.PathVersion != "" {
		t.Fatal(v)
	}
	if v := seen["via"]; !v.Wrapper || v.Warning != "" || v.Version != "" || v.PathVersion != "2.1.1" {
		t.Fatal(v)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "probes")); string(b) != "probe\n" {
		t.Fatalf("probe count: %s", b)
	}
	health := sh(t, d, append(env, "PATH="+d), "health")
	requireContains(t, health.out, "ok   version  wrap runs claude through a wrapper, version not probed", "ok   version  via runs claude through a wrapper, version not probed (the CLI on PATH is 2.1.1)", "warn version  gone", "warn version  alias")
	if _, err := os.Stat(filepath.Join(d, "switched")); !os.IsNotExist(err) {
		t.Fatal("switcher ran")
	}
}

// spawn starts the CLI through the launcher it resolves: the launcher's
// command, env and options, then spawn's own flags; a name this host does not
// define falls back with a note.
func TestSpawnThroughLauncher(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper is a shell script")
	}
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	bin := t.TempDir()
	record := filepath.Join(bin, "wrapped")
	wrap := filepath.Join(bin, "wrap")
	// A stand-in for an account switcher: it records what it was given and
	// replaces itself with claude, as cswap run does.
	must(t, os.WriteFile(wrap, []byte("#!/bin/sh\necho \"$1 ${CLAUDE_CONFIG_DIR:-none}\" >> "+record+"\nshift; shift\nexec claude \"$@\"\n"), 0o755))
	expect(t, sh(t, p, s.env, "launch", "set", "acct2", "--tool", "claude", "--cmd", wrap+" 2 --", "--args", "--model opus", "--env", "CLAUDE_CONFIG_DIR="+filepath.Join(bin, "profile")), 0, "set acct2")

	r := sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "asked", "--launcher", "acct2", "--effort", "low")
	expect(t, r, 0, "spawn with --launcher")
	requireContains(t, r.out, "launcher acct2 (asked)")
	eventually(t, "the wrapped launch", func() bool { return len(launches(t, s.env)) == 1 })
	if got := strings.Join(launches(t, s.env)[0].Args, " "); got != "--model opus --effort low" {
		t.Errorf("launch arguments %q, want the launcher's options, then spawn's", got)
	}
	b, _ := os.ReadFile(record)
	if got := strings.TrimSpace(string(b)); got != "2 "+filepath.Join(bin, "profile") {
		t.Errorf("the wrapper got %q", got)
	}

	// The project names an undefined launcher: the plain CLI, with a note.
	must(t, os.WriteFile(filepath.Join(p, "sunstack.json"), []byte(`{"launcher": "work"}`), 0o644))
	r = sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "fallback")
	expect(t, r, 0, "spawn with an undefined project launcher")
	requireContains(t, r.out, "launcher work (project) is not defined on this host; skipped", "launcher claude (built-in)")
	eventually(t, "the fallback launch", func() bool { return len(launches(t, s.env)) == 2 })

	// The project names a defined one: it is used.
	must(t, os.WriteFile(filepath.Join(p, "sunstack.json"), []byte(`{"launcher": "acct2"}`), 0o644))
	r = sh(t, p, s.env, "spawn", "--place", "here", "--free", "--tool", "claude", "--name", "project")
	expect(t, r, 0, "spawn with the project's launcher")
	requireContains(t, r.out, "launcher acct2 (project)")
	eventually(t, "the project launch", func() bool { return len(launches(t, s.env)) == 3 })
	var args []string
	for _, e := range launches(t, s.env) {
		args = append(args, strings.Join(e.Args, " "))
	}
	sort.Strings(args)
	if want := []string{"", "--model opus", "--model opus --effort low"}; strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("launch arguments %q, want %q", args, want)
	}
	expect(t, sh(t, p, s.env, "spawn", "--free", "--launcher", "Bad Name"), 2, "a bad launcher name")

	// An agent names its launcher in AGENT.md; it comes before the project's.
	must(t, os.WriteFile(filepath.Join(p, "sunstack.json"), []byte(`{"launcher": "work"}`), 0o644))
	agent := filepath.Join(p, "sunstack", "reviewer", "AGENT.md")
	b, err := os.ReadFile(agent)
	must(t, err)
	must(t, os.WriteFile(agent, []byte(strings.Replace(string(b), "from: custom\n", "from: custom\nlauncher: acct2\n", 1)), 0o644))
	r = sh(t, p, s.env, "spawn", "reviewer", "--task", "launch", "--tool", "claude")
	expect(t, r, 0, "spawn an agent with its launcher")
	requireContains(t, r.out, "launcher acct2 (agent)")
	eventually(t, "the agent launch", func() bool { return len(launches(t, s.env)) == 4 })
}
