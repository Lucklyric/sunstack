package setup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sunstack update also updates the plugin in the other Claude config folders
// that have it (~/.claude and accounts run side by side), never installs into
// one that does not, and does not update the caller's own folder twice.
func TestUpdateClaudeDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the claude CLI")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", filepath.Join(home, "agents.json")) // no scan of real processes
	plugin := func(dir string) {
		must(t, os.MkdirAll(filepath.Join(dir, "plugins"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "plugins", "installed_plugins.json"), []byte(`{"plugins":{"sunstack@sunstack":[{"version":"0.12.12"}]}}`), 0o600))
	}
	def := filepath.Join(home, ".claude")
	withPlugin := filepath.Join(home, "profiles", "2")
	without := filepath.Join(home, "profiles", "3")
	caller := filepath.Join(home, "profiles", "4")
	plugin(def)
	plugin(withPlugin)
	plugin(caller)
	// Folder 2 has its own settings with the user's allow rule and old ask rules.
	must(t, os.WriteFile(filepath.Join(withPlugin, "settings.json"), []byte(`{"permissions":{"allow":["Bash(sunstack *)"],"ask":["Bash(sunstack amend *)"]}}`), 0o600))
	must(t, os.MkdirAll(without, 0o755))
	must(t, os.MkdirAll(filepath.Join(home, ".sunstack"), 0o755))
	b, _ := json.Marshal([]string{withPlugin, without, caller})
	must(t, os.WriteFile(filepath.Join(home, ".sunstack", "claude-config-dirs.json"), b, 0o600))

	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	must(t, os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho \"${CLAUDE_CONFIG_DIR:-default} $*\" >> "+log+"\n"), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CONFIG_DIR", caller) // sunstack update run from a session on folder 4

	var out bytes.Buffer
	if err := UpdateClaude(&out); err != nil {
		t.Fatal(err)
	}
	if failed := UpdateClaudeDirs(&out); len(failed) != 0 {
		t.Fatalf("failed: %v\n%s", failed, out.String())
	}
	got, _ := os.ReadFile(log)
	want := strings.Join([]string{
		caller + " plugin marketplace update sunstack",
		caller + " plugin update sunstack@sunstack",
		def + " plugin marketplace update sunstack",
		def + " plugin update sunstack@sunstack",
		withPlugin + " plugin marketplace update sunstack",
		withPlugin + " plugin update sunstack@sunstack",
	}, "\n") + "\n"
	if string(got) != want {
		t.Fatalf("calls:\n%s\nwant:\n%s", got, want)
	}
	if !hasClaudeRulesAt(filepath.Join(withPlugin, "settings.json")) {
		t.Errorf("folder 2's own settings did not get the newer ask rules")
	}
	if _, err := os.Stat(filepath.Join(def, "settings.json")); err == nil {
		t.Errorf("a folder without a settings file got one")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
