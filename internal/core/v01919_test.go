package core

import (
	"reflect"
	"strings"
	"testing"
)

// A launcher either runs its own model (no --model added) or takes --model,
// listed or any; a model its own command cannot run is refused.
func TestLauncherModelArg(t *testing.T) {
	fixed := Launcher{Tool: "claude", Cmd: []string{"cc-mux", "kimi-k3.1-pro", "--"}, Model: "kimi-k3.1-pro"}
	listed := Launcher{Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}, Models: []string{"opus", "sonnet"}}
	anyModel := Launcher{Tool: "claude"}
	for _, c := range []struct {
		name         string
		l            Launcher
		model, arg   string
		note, failed bool
	}{
		{"fixed, none asked", fixed, "", "", false, false},
		{"fixed, its own", fixed, "KIMI-K3.1-PRO", "", false, false},
		{"fixed, another", fixed, "opus", "", false, true},
		{"listed", listed, "opus", "opus", false, false},
		{"not listed", listed, "haiku", "haiku", true, false},
		{"any", anyModel, "gpt-5", "gpt-5", false, false},
	} {
		arg, note, err := c.l.ModelArg("l", c.model)
		if (err != nil) != c.failed || arg != c.arg || (note != "") != c.note {
			t.Errorf("%s: got %q %q %v", c.name, arg, note, err)
		}
	}
	if err := CheckLauncher("x", Launcher{Tool: "claude", Model: "a", Models: []string{"b"}}); err == nil {
		t.Error("model and models together were accepted")
	}
	if err := CheckLauncher("x", Launcher{Tool: "claude", Models: []string{"bad model"}}); err == nil {
		t.Error("an invalid model was accepted")
	}
}

func TestParseNames(t *testing.T) {
	for in, want := range map[string][]string{
		"":                 nil,
		"[a, b]":           {"a", "b"},
		"a b":              {"a", "b"},
		`["acct2","kimi"]`: {"acct2", "kimi"},
	} {
		if got := ParseNames(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v", in, got)
		}
	}
}

// An agent's launchers: list limits the launchers its sessions start with:
// an asked one outside it is refused, others are skipped, and with nothing
// else it starts on the first of its list this host defines.
func TestResolveLauncherAllowed(t *testing.T) {
	launchHome(t, &LaunchConfig{
		Launchers: map[string]Launcher{
			"acct2": {Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}},
			"kimi":  {Tool: "claude", Cmd: []string{"cc-mux", "kimi-k3.1-pro", "--"}, Model: "kimi-k3.1-pro"},
		},
		Default: map[string]string{"claude": "kimi"},
	})
	only := LaunchAsks{Allowed: []string{"acct2"}, Who: "builder.core"}

	ask := only
	ask.Ask = "kimi"
	if _, err := ResolveLauncher("claude", ask); err == nil || !strings.Contains(err.Error(), "not in builder.core's launchers") {
		t.Fatalf("asked launcher outside the list: %v", err)
	}
	ch, err := ResolveLauncher("claude", only)
	if err != nil || ch.Name != "acct2" || ch.Why != "agent's launchers" {
		t.Fatalf("restricted default: %+v %v", ch, err)
	}
	if len(ch.Notes) != 1 || !strings.Contains(ch.Notes[0], "kimi (host default) is not in") {
		t.Errorf("notes: %v", ch.Notes)
	}
	if _, err := ResolveLauncher("codex", only); err == nil {
		t.Error("codex started though no listed launcher starts codex")
	}
	plain := LaunchAsks{Allowed: []string{"claude", "acct2"}, Who: "builder.core"}
	if ch, err := ResolveLauncher("claude", plain); err != nil || ch.Name != "claude" {
		t.Errorf("plain CLI in the list: %+v %v", ch, err)
	}
	if ch, err := ResolveLauncher("claude", LaunchAsks{}); err != nil || ch.Name != "kimi" {
		t.Errorf("no list: %+v %v", ch, err)
	}
}

// An agent name that repeats a launcher name or a model of this host is
// caught; a name for the work is not.
func TestLauncherWord(t *testing.T) {
	launchHome(t, &LaunchConfig{Launchers: map[string]Launcher{
		"kimi":     {Tool: "claude", Cmd: []string{"cc-mux", "kimi-k3.1-pro", "--"}, Model: "kimi-k3.1-pro"},
		"account2": {Tool: "claude", Cmd: []string{"cswap", "run", "2", "--"}, Models: []string{"opus", "sonnet"}},
	}})
	for name, want := range map[string]string{"kimi": "kimi", "opus": "opus", "opus-2": "opus", "account2": "account2", "core": "", "schema": "", "k3": ""} {
		if got := LauncherWord(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
