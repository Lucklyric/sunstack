package core

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCodexComposerMarks(t *testing.T) {
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "tmux"), "#!/bin/sh", `printf '%s' "$SCREEN"`)
	if err := os.Chmod(filepath.Join(dir, "tmux"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, mark := range []string{"›", "»"} {
		prev := "›   old\nreply\n"
		footer := "\n\n  model high · project"
		line := prev + mark + " draft" + footer
		t.Setenv("SCREEN", line)
		got, ok := inputText("codex", line)
		if !ok || got != "draft" || !CLIReady("codex", line) || leadingSpace("codex", line) {
			t.Errorf("%s read %q", mark, got)
		}
		if empty, known := boxEmpty("", "%1", "codex"); !known || empty {
			t.Errorf("%s missed draft", mark)
		}
		t.Setenv("SCREEN", prev+mark+" \x1b[2mAsk Codex to do anything\x1b[0m ⠁"+footer)
		if empty, known := boxEmpty("", "%1", "codex"); !known || !empty {
			t.Errorf("%s missed empty composer", mark)
		}
		menu := prev + mark + " 1. Review hooks" + footer
		if ReadyForInput("codex", menu) || !paneWaits("codex", menu) {
			t.Errorf("%s missed menu", mark)
		}
		if !leadingSpace("codex", mark+"  draft"+footer) {
			t.Errorf("%s missed space", mark)
		}
	}
}

func TestCodexShortcutIsNotModel(t *testing.T) {
	if CLIReady("codex", "› \n ← for agents · ? for shortcuts") {
		t.Error("shortcut passed for model")
	}
}

func TestCodexLongTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-test.jsonl")
	for _, c := range []struct {
		size int
		want string
	}{{3, "busy"}, {9, "busy"}, {33, "unknown"}} {
		writeLines(t, path, `{"type":"session_meta","payload":{"id":"fixture"}}`, `{"type":"event_msg","payload":{"type":"task_started"}}`, strings.Repeat(" ", c.size<<20)+`{}`)
		if _, state, _ := codexRollout(path); state != c.want {
			t.Errorf("%d MiB: %s, want %s", c.size, state, c.want)
		}
	}
}

func TestCodexAlternateHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", home)
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	sid := fmt.Sprintf("%08x-0000-4000-8000-%012x", 1, 2)
	day := time.Now().AddDate(0, 0, -20)
	dir := filepath.Join(home, "sessions", day.Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeLines(t, filepath.Join(home, "session_index.jsonl"), `{"id":"`+sid+`","thread_name":"orchard"}`)
	writeLines(t, filepath.Join(dir, "rollout-x-"+sid+".jsonl"), `{"type":"session_meta","payload":{"id":"`+sid+`","cwd":"orchard"}}`)
	if title, ok := SessionTitle("codex", sid); !ok || title != "orchard" {
		t.Error("missing alternate title")
	}
	if tool, cwd, ok := sessionOrigin(sid, codexHome(), false); !ok || tool != "codex" || cwd != "orchard" {
		t.Error("missing alternate origin")
	}
	if codexRolloutFor(sid, time.Now()) == "" {
		t.Error("missed resumed thread")
	}
}

func fitCommand(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestCodexPairingIncomplete(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("lsof fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("SUNSTACK_HOME", dir)
	t.Setenv("SUNSTACK_CODEX_SCAN", "on")
	t.Setenv("DIR", dir)
	fitCommand(t, dir, "ps", `printf '11 tty1 Mon Dec  7 11:01:01 2026 codex\n12 tty2 Mon Dec  7 11:01:01 2026 codex\n13 ?? Mon Dec  7 11:01:01 2026 codex\n'`)
	fitCommand(t, dir, "lsof", `printf 'fcwd\nn%s\n' "$DIR"
if [ "$2" = 13 ]; then printf 'f3\nn%s/rollout-x.jsonl\n' "$DIR"; fi`)
	writeLines(t, filepath.Join(dir, "rollout-x.jsonl"), `{"type":"session_meta","payload":{"cwd":"`+dir+`","source":"cli"}}`)
	if rows, err := codexSessions(); err == nil || len(rows) != 0 {
		t.Errorf("ambiguous scan: %v %v", rows, err)
	}
	fitCommand(t, dir, "lsof", `printf 'fcwd\nn%s\n' "$DIR"`)
	if _, err := codexSessions(); err == nil {
		t.Error("two indistinguishable windows with no visible files reported complete")
	}
	fitCommand(t, dir, "ps", `printf '13 ?? Mon Dec  7 11:01:01 2026 codex\n'`)
	fitCommand(t, dir, "lsof", "exit 1")
	if _, err := codexSessions(); err == nil {
		t.Error("unreadable shared process reported complete")
	}
}

func TestCodexChangedBinding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("lsof fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("SUNSTACK_HOME", dir)
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("DIR", dir)
	old := filepath.Join(dir, "rollout-old.jsonl")
	next := filepath.Join(dir, "rollout-new.jsonl")
	writeLines(t, old, "{}")
	writeLines(t, next, "{}")
	bindThread("socket", "%1", 11, old)
	fitCommand(t, dir, "tmux", "echo tty1")
	fitCommand(t, dir, "ps", "echo 'S+ 11 Mon Dec 7 11:01:01 2026 codex'")
	fitCommand(t, dir, "lsof", `printf 'f3\nn%s/rollout-new.jsonl\n' "$DIR"`)
	if got := paneTranscript("socket", "%1", "codex"); got != next {
		t.Fatalf("observed %q", got)
	}
	if got := boundThread("socket", "%1", 11); got != "" {
		t.Errorf("old binding survived: %q", got)
	}
}

func TestCodexHookReviewStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("SUNSTACK_HOME", dir)
	t.Setenv("KEYS", filepath.Join(dir, "keys"))
	fitCommand(t, dir, "ps", "echo 'S+ codex'")
	fitCommand(t, dir, "tmux", `case "$*" in *display-message*) echo tty1;; *capture-pane*) printf '%s' "$SCREEN";; *send-keys*) echo key >> "$KEYS";; esac`)
	if err := SavePrompts(Prompts{CodexHooks: "on"}); err != nil {
		t.Fatal(err)
	}
	narrow := screen(t, "codex-hooks-narrow")
	t.Setenv("SCREEN", narrow)
	old := trustWatch
	trustWatch = 400 * time.Millisecond
	defer func() { trustWatch = old }()
	got := AnswerTrust("socket", "%1", "codex", false, true)
	if !strings.Contains(got, "needs the user, the screen is too narrow to check") {
		t.Errorf("narrow: %q", got)
	}
	if _, err := os.Stat(os.Getenv("KEYS")); !os.IsNotExist(err) {
		t.Error("pressed a key on a narrow screen")
	}
	wide := strings.Replace(narrow, "(hooks\n     won't", "(hooks won't", 1)
	wide = strings.Replace(strings.Replace(wide, "› 1.", "  1.", 1), "  2. Trust", "› 2. Trust", 1)
	t.Setenv("SCREEN", wide)
	if got = AnswerTrust("socket", "%1", "codex", false, true); !strings.Contains(got, "selection sent") {
		t.Errorf("still on screen: %q", got)
	}
	// Reproduce a stale first capture after Enter. The next read sees
	// the fresh input box, without sending the approval a second time.
	t.Setenv("KEYS", filepath.Join(dir, "delayed"))
	fitCommand(t, dir, "tmux", `case "$*" in
		*display-message*) echo tty1;;
		*capture-pane*)
			if [ -e "$KEYS.seen" ]; then echo "Ready"; else
				printf '%s' "$SCREEN"
				if [ -e "$KEYS" ]; then : > "$KEYS.seen"; fi
			fi;;
		*send-keys*) echo key >> "$KEYS";;
	esac`)
	if got = AnswerTrust("socket", "%1", "codex", false, true); !strings.Contains(got, "answered Codex's hook review") {
		t.Errorf("delayed repaint: %q", got)
	}
	if keys, err := os.ReadFile(os.Getenv("KEYS")); err != nil || string(keys) != "key\n" {
		t.Fatalf("expected exactly one key, got %q (%v)", keys, err)
	}
}

func TestCodexInstructionWarnings(t *testing.T) {
	p := secTeam(t)
	warning := func(what string) bool {
		for _, c := range p.Health() {
			if c.Level == "warn" && strings.Contains(c.Msg, what) {
				return true
			}
		}
		return false
	}
	writeLines(t, filepath.Join(p.Root, "AGENTS.override.md"), "override")
	if !warning("AGENTS.override.md") {
		t.Error("no shadow warning")
	}
	writeLines(t, filepath.Join(p.Root, "AGENTS.override.md"), "")
	if warning("AGENTS.override.md") {
		t.Error("empty override shadows guidance")
	}
	writeLines(t, filepath.Join(p.Root, "AGENTS.md"), strings.Repeat("x", 32768))
	if !warning("32 KiB") {
		t.Error("no size warning")
	}
}
