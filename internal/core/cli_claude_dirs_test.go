package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClaudeDirsFromPS(t *testing.T) {
	ps := strings.Join([]string{
		"  101 claude --resume HOME=/h CLAUDE_CONFIG_DIR=/h/profiles/2 TERM=xterm",
		"  102 claude HOME=/h CLAUDE_CONFIG_DIR=/h/my profile",
		"  103 claude HOME=/h TERM=xterm",
		"  104 claude --note CLAUDE_CONFIG_DIR=/args/dir HOME=/h CLAUDE_CONFIG_DIR=/h/env",
		"",
	}, "\n")
	got := claudeDirsFromPS(ps)
	want := []string{"/h/profiles/2", "/h/my profile", "/h/env"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	const at = " ttys001 Sat Oct 24 14:58:22 2026 "
	procs := claudeProcs([]string{"101" + at + "/usr/local/bin/claude", "102" + at + "/bin/zsh", "103" + at + "claude", "104 ?? claude"})
	if want := map[string]string{"101": "101 Sat Oct 24 14:58:22 2026", "103": "103 Sat Oct 24 14:58:22 2026"}; !reflect.DeepEqual(procs, want) {
		t.Fatalf("processes: %q", procs)
	}
}

func TestClaudeEnvSetsOnlyTheFolderAsked(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/caller/profile")
	has := func(env []string, kv string) bool {
		for _, e := range env {
			if e == kv {
				return true
			}
		}
		return false
	}
	for _, e := range claudeEnv("") {
		if strings.HasPrefix(e, "CLAUDE_CONFIG_DIR=") {
			t.Fatalf("default folder carries %s", e)
		}
	}
	if env := claudeEnv("/other"); !has(env, "CLAUDE_CONFIG_DIR=/other") || has(env, "CLAUDE_CONFIG_DIR=/caller/profile") {
		t.Fatalf("other folder env: %v", env)
	}
}

// A session that runs on another config folder (a second account) is listed
// with its folder and its transcript, and a folder that is gone drops out.
func TestClaudeSessionsAcrossConfigDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	defaults := filepath.Join(home, "agents.json")
	must(os.WriteFile(defaults, []byte(`[{"pid":0,"sessionId":"aaaaaaaa-0000-4000-8000-000000000001","cwd":"/w","kind":"interactive","name":"main","status":"idle"}]`), 0o600))
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", defaults)

	profile := filepath.Join(home, "profiles", "2")
	sid := "bbbbbbbb-0000-4000-8000-000000000002"
	must(os.MkdirAll(filepath.Join(profile, "projects", "-w"), 0o755))
	must(os.WriteFile(filepath.Join(profile, "sunstack-agents.json"), []byte(`[{"pid":0,"sessionId":"`+sid+`","cwd":"/w","kind":"interactive","name":"other","status":"busy"}]`), 0o600))
	must(os.WriteFile(filepath.Join(profile, "projects", "-w", sid+".jsonl"), []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o600))
	gone := filepath.Join(home, "profiles", "gone")
	must(os.MkdirAll(filepath.Join(home, ".sunstack"), 0o755))
	b, _ := json.Marshal([]string{gone, profile})
	must(os.WriteFile(filepath.Join(home, ".sunstack", "claude-config-dirs.json"), b, 0o600))

	list, err := claudeSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d sessions, want 2", len(list))
	}
	s := list[1]
	if s.SessionID != sid || s.ConfigDir != profile || s.Status != "busy" {
		t.Fatalf("second account's session: %+v", s)
	}
	if want := filepath.Join(profile, "projects", "-w", sid+".jsonl"); s.Transcript != want {
		t.Fatalf("transcript %q, want %q", s.Transcript, want)
	}
	if list[0].ConfigDir != "" {
		t.Fatalf("default session got folder %q", list[0].ConfigDir)
	}
	if got := readClaudeDirs(); !reflect.DeepEqual(got, []string{profile}) {
		t.Fatalf("remembered folders %q, want only %q", got, profile)
	}
	if got := claudeTranscriptIn("", sid); got != s.Transcript {
		t.Fatalf("lookup by ID alone: %q", got)
	}
}

func TestClaudeHasSunstack(t *testing.T) {
	d := t.TempDir()
	if ClaudeHasSunstack(d) {
		t.Fatal("empty folder has the plugin")
	}
	if err := os.MkdirAll(filepath.Join(d, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "plugins", "installed_plugins.json"), []byte(`{"version":2,"plugins":{"sunstack@sunstack":[{"version":"0.12.12"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ClaudeHasSunstack(d) {
		t.Fatal("folder with the plugin not seen")
	}
}

// A broken listing of ~/.claude does not hide the other folders' sessions.
func TestClaudeSessionsDefaultFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	defaults := filepath.Join(home, "agents.json")
	if err := os.WriteFile(defaults, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", defaults)
	profile := filepath.Join(home, "profiles", "2")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "sunstack-agents.json"), []byte(`[{"pid":0,"sessionId":"bbbbbbbb-0000-4000-8000-000000000003","cwd":"/w","kind":"interactive","status":"idle"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".sunstack"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal([]string{profile})
	if err := os.WriteFile(filepath.Join(home, ".sunstack", "claude-config-dirs.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := claudeSessions()
	if err == nil || len(list) != 1 || list[0].ConfigDir != profile {
		t.Fatalf("got %d session(s), err %v", len(list), err)
	}
}
