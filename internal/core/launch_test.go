package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func launchHome(t *testing.T, c *LaunchConfig) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	if c != nil {
		if err := SaveLaunch(c); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// The launcher comes from the session's ask, then the agent, then the
// project, then the host default, then the plain CLI; a name this host does
// not define, or one for the other tool, is skipped with a note.
func TestResolveLauncher(t *testing.T) {
	launchHome(t, &LaunchConfig{
		Launchers: map[string]Launcher{
			"acct2": {Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}},
			"auto":  {Tool: "claude", Args: []string{"--permission-mode", "auto"}},
			"deep":  {Tool: "codex", Args: []string{"-c", "model_reasoning_effort=high"}},
			"rel":   {Tool: "claude", Cmd: []string{"./wrap"}},
		},
		Default: map[string]string{"claude": "auto"},
	})
	for _, c := range []struct {
		name       string
		tool       string
		asks       LaunchAsks
		want, why  string
		notes      int
		noteSubstr string
	}{
		{"ask wins", "claude", LaunchAsks{Ask: "acct2", Agent: "auto"}, "acct2", "asked", 0, ""},
		{"agent before project", "claude", LaunchAsks{Agent: "acct2", Project: "auto"}, "acct2", "agent", 0, ""},
		{"project", "claude", LaunchAsks{Project: "acct2"}, "acct2", "project", 0, ""},
		{"host default", "claude", LaunchAsks{}, "auto", "host default", 0, ""},
		{"codex has no default here", "codex", LaunchAsks{}, "codex", "built-in", 0, ""},
		{"undefined name falls through", "claude", LaunchAsks{Agent: "work"}, "auto", "host default", 1, "work (agent) is not defined on this host"},
		{"a hand-edited relative command is skipped", "claude", LaunchAsks{Project: "rel"}, "auto", "host default", 1, "runs a relative path"},
		{"other tool's launcher is skipped", "codex", LaunchAsks{Project: "acct2"}, "codex", "built-in", 1, "is for claude, not codex"},
		{"the plain CLI by name", "claude", LaunchAsks{Ask: "claude"}, "claude", "asked", 0, ""},
		{"codex launcher for codex", "codex", LaunchAsks{Agent: "deep"}, "deep", "agent", 0, ""},
	} {
		got, err := ResolveLauncher(c.tool, c.asks)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != c.want || got.Why != c.why || len(got.Notes) != c.notes || (c.noteSubstr != "" && !strings.Contains(strings.Join(got.Notes, "\n"), c.noteSubstr)) {
			t.Errorf("%s: got %s (%s) notes %q", c.name, got.Name, got.Why, got.Notes)
		}
	}
}

func TestLauncherPrefix(t *testing.T) {
	home := launchHome(t, nil)
	for _, c := range []struct {
		l    Launcher
		want string
	}{
		{Launcher{Tool: "claude"}, "claude"},
		{Launcher{Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}, Args: []string{"--model", "opus"}}, "cswap run 2 -- --model opus"},
		{Launcher{Tool: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude alt", "A": "1"}}, "env A=1 'CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude alt") + "' claude"},
		{Launcher{Tool: "codex", Args: []string{"-c", "x='y'; rm -rf /"}}, `codex -c 'x='\''y'\''; rm -rf /'`},
	} {
		if got := c.l.Prefix(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestCheckLauncher(t *testing.T) {
	ok := Launcher{Tool: "claude"}
	for _, c := range []struct {
		name string
		l    Launcher
	}{
		{"Bad_Name", ok},
		{"claude", ok},
		{"codex", ok},
		{"x", Launcher{Tool: "gemini"}},
		{"x", Launcher{Tool: "claude", Env: map[string]string{"A B": "1"}}},
		{"x", Launcher{Tool: "claude", Args: []string{"a\nb"}}},
		{"x", Launcher{Tool: "claude", Cmd: []string{"./wrap", "--"}}},
		{"x", Launcher{Tool: "claude", Cmd: []string{"bin/wrap"}}},
	} {
		if CheckLauncher(c.name, c.l) == nil {
			t.Errorf("%s %+v accepted", c.name, c.l)
		}
	}
	for _, good := range []Launcher{ok, {Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}}, {Tool: "claude", Cmd: []string{"/usr/local/bin/wrap"}}, {Tool: "claude", Cmd: []string{"~/bin/wrap"}}} {
		if err := CheckLauncher("acct2", good); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
}

// A project names its launcher in sunstack.json, kept next to its other
// settings; folders below it find it.
func TestProjectLauncher(t *testing.T) {
	launchHome(t, nil)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sunstack.json"), []byte(`{"data": "docs/sunstack"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SetProjectLauncher(root, "acct2"); err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	b, _ := os.ReadFile(filepath.Join(root, "sunstack.json"))
	if err := json.Unmarshal(b, &m); err != nil || !reflect.DeepEqual(m, map[string]string{"data": "docs/sunstack", "launcher": "acct2"}) {
		t.Fatalf("sunstack.json: %s", b)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProjectLauncher(sub); got != "acct2" {
		t.Fatalf("from a subfolder: %q", got)
	}
	if _, err := SetProjectLauncher(root, "Bad Name"); err == nil {
		t.Fatal("bad name accepted")
	}
}

// A launcher's CLAUDE_CONFIG_DIR is a config folder sessions are looked for in.
func TestLauncherConfigDirs(t *testing.T) {
	home := launchHome(t, nil)
	alt := filepath.Join(home, ".claude-alt")
	if err := os.MkdirAll(alt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveLaunch(&LaunchConfig{Launchers: map[string]Launcher{"alt": {Tool: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "~/.claude-alt"}}}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", filepath.Join(home, "agents.json"))
	if got := ClaudeConfigDirs(); !reflect.DeepEqual(got, []string{alt}) {
		t.Fatalf("got %q", got)
	}
}

// A launcher the user names now must exist on this host.
func TestResolveLauncherExplicitUnknown(t *testing.T) {
	launchHome(t, &LaunchConfig{Default: map[string]string{}})
	if _, err := ResolveLauncher("claude", LaunchAsks{Ask: "work"}); err == nil || !strings.Contains(err.Error(), "not defined on this host") {
		t.Fatalf("err %v", err)
	}
}

// sunstack.json must be a regular file holding a JSON object.
func TestSetProjectLauncherRefuses(t *testing.T) {
	launchHome(t, nil)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sunstack.json"), []byte("null"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SetProjectLauncher(dir, "acct2"); err == nil {
		t.Fatal("a null sunstack.json was accepted")
	}
	link := t.TempDir()
	target := filepath.Join(t.TempDir(), "host.json")
	if err := os.WriteFile(target, []byte(`{"secret": "x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(link, "sunstack.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := SetProjectLauncher(link, "acct2"); err == nil {
		t.Fatal("a symlinked sunstack.json was followed")
	}
}
