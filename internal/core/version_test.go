package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVersionParsing(t *testing.T) {
	for _, v := range []string{"3.8", "3.5a", "next-3.6", "3.10"} {
		if !meetsVersion(v, MinTmux) {
			t.Error(v)
		}
	}
	for _, v := range []string{"master", "3.4", "3.bad", ""} {
		if meetsVersion(v, MinTmux) {
			t.Error(v)
		}
	}
	if meetsVersion("0.99.1", "0.155.0") || !meetsVersion("2.1.169", "2.1.169") {
		t.Fatal("CLI comparison")
	}
}

func TestVersionProbes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixtures")
	}
	d := t.TempDir()
	t.Setenv("PATH", d)
	for n, s := range map[string]string{"claude": "echo probe >> probes; echo 2.1.1", "codex": "exit 3", "switcher": "echo side-effect > switched", "other": "echo 'other 7.4'"} {
		if err := os.WriteFile(filepath.Join(d, n), []byte("#!/bin/sh\n"+s+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(d)
	cfg := LaunchConfig{Launchers: map[string]Launcher{"alias": {Tool: "claude"}, "wrap": {Tool: "claude", Cmd: []string{"switcher", "run", "2", "--"}}, "custom": {Tool: "other"}, "missing": {Tool: "absent"}}}
	seen := map[string]VersionInfo{}
	for _, v := range cfg.LauncherVersions() {
		seen[v.Name] = v
	}
	if seen["custom"].Version != "7.4" || !strings.Contains(seen["custom"].Warning, "unknown tool") || !strings.Contains(seen["alias"].Warning, "older") || !strings.Contains(seen["missing"].Warning, "missing") || !strings.Contains(seen["codex"].Warning, "failed") || !strings.Contains(seen["wrap"].Warning, "not run") {
		t.Fatalf("%+v", seen)
	}
	if _, err := os.Stat("switched"); !os.IsNotExist(err) {
		t.Fatal("switcher ran")
	}
	if b, _ := os.ReadFile("probes"); string(b) != "probe\n" {
		t.Fatalf("probe count: %s", b)
	}
}
