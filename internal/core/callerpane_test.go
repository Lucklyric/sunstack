package core

import (
	"strings"
	"testing"
)

func TestPaneFor(t *testing.T) {
	const id = "019a0000-0000-7000-8000-000000001917"
	one := []*HostSession{
		{SessionID: "019a0000-0000-7000-8000-000000000001", Pane: "%1", socket: "s"},
		{SessionID: id, Pane: "%2", socket: "s"},
		{SessionID: id}, // the same thread with no pane (a headless run)
	}
	if p, s := paneFor(one, id); p != "%2" || s != "s" {
		t.Errorf("one pane: got %q %q", p, s)
	}
	two := append(one, &HostSession{SessionID: id, Pane: "%3", socket: "s"})
	if p, _ := paneFor(two, id); p != "" {
		t.Errorf("a thread in two panes gave %q, want none", p)
	}
	dup := []*HostSession{{SessionID: id, Pane: "%2", socket: "s", Dup: []string{"%2", "%4"}}}
	if p, _ := paneFor(dup, id); p != "" {
		t.Errorf("a duplicated session gave %q, want none", p)
	}
	if p, _ := paneFor(one, "019a0000-0000-7000-8000-000000000999"); p != "" {
		t.Errorf("an unknown thread gave %q", p)
	}
}

func TestIssueText(t *testing.T) {
	got := IssueText("bad --token 0123abcd for /Users/someone/x/y.md and key deadbeefdeadbeef00\n  unknown option: --message; too many arguments: SECRET-PROMPT (\"hello world\")", []string{"--message", "SECRET-PROMPT", "hello world"})
	for _, bad := range []string{"0123abcd", "/Users", "deadbeef", "\n", "SECRET", "hello", "world"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q kept %q", got, bad)
		}
	}
	if !strings.Contains(got, "unknown option: --message") || !strings.Contains(got, "<path>") {
		t.Errorf("lost the kind of mistake: %q", got)
	}
}

func TestValidEffort(t *testing.T) {
	for _, c := range []struct {
		tool, effort string
		ok           bool
	}{{"codex", "ultra", true}, {"claude", "ultra", false}, {"claude", "max", true}, {"codex", "x; rm", false}, {"codex", "", true}} {
		if validEffort(c.tool, c.effort) != c.ok {
			t.Errorf("validEffort(%q, %q) != %v", c.tool, c.effort, c.ok)
		}
	}
}

func TestCodexLauncherEnvReachesCommands(t *testing.T) {
	l := Launcher{Tool: "codex", Env: map[string]string{"SUNSTACK_HOME": "/srv/h", "PATH": "/a b:/c"}}
	got := l.Prefix()
	for _, want := range []string{`'shell_environment_policy.set.PATH="/a b:/c"'`, `'shell_environment_policy.set.SUNSTACK_HOME="/srv/h"'`, "env "} {
		if !strings.Contains(got, want) {
			t.Errorf("prefix %s lacks %s", got, want)
		}
	}
	if c := (Launcher{Tool: "claude", Env: map[string]string{"A": "1"}}).Prefix(); strings.Contains(c, "shell_environment_policy") {
		t.Errorf("claude prefix %s", c)
	}
}
