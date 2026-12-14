package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A window holds several sessions, so a window sunstack opens is named for
// its project; a window that holds a session and is still named after its
// program, named for one task, or whose folder is gone is flagged, and a
// name the user gave is left alone.
func TestWindowNames(t *testing.T) {
	socket, _, first := tmux172(t)
	// The whole-host check also reads the default server: here, the test's own.
	t.Setenv("SUNSTACK_TMUX_SOCKET", socket)
	tm := func(args ...string) string {
		out, err := exec.Command("tmux", append([]string{"-S", socket}, args...)...).Output()
		if err != nil {
			t.Fatalf("tmux %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone")
	must172(t, os.Mkdir(gone, 0o755))

	// openNear names the window it opens.
	pane, win, err := openNear(socket, first, "window", dir, "alpha")
	if err != nil || win != "window" {
		t.Fatalf("openNear: %v %v", win, err)
	}
	if got := tm("display-message", "-p", "-t", pane, "#{window_name} #{automatic-rename}"); got != "alpha 0" {
		t.Errorf("opened window: %q", got)
	}

	// The first window still carries tmux's automatic name.
	if n := windowNote(socket, first, "alpha"); !strings.Contains(n, "named after its program") || !strings.Contains(n, " alpha") {
		t.Errorf("note: %q", n)
	}
	if n := windowNote(socket, pane, "alpha"); n != "" {
		t.Errorf("note on a named window: %q", n)
	}
	task := tm("new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "builder.core_csv", "-c", dir, "/bin/sh")
	mine := tm("new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "notes", "-c", gone, "/bin/sh")
	must172(t, os.Remove(gone))

	s := func(p, label string) *HostSession {
		return &HostSession{Tool: "claude", Pane: p, socket: socket, Label: label, TeamName: "Alpha Team", Cwd: dir}
	}
	// Linux tmux may not report a deleted folder as the pane's; the session's own folder says it.
	moved := s(mine, "")
	moved.Cwd = gone
	got := WindowIssues([]*HostSession{s(first, ""), s(pane, ""), s(task, "builder.core_csv"), moved}, nil)
	var text []string
	for _, is := range got {
		text = append(text, is.Text+" -> "+is.Do)
	}
	all := strings.Join(text, "\n")
	if len(got) != 3 ||
		!strings.Contains(all, "t:0 is named after its program") ||
		!strings.Contains(all, "t:2 is named for one task (builder.core_csv)") ||
		!strings.Contains(all, "t:3 (notes): the folder of claude was deleted or moved") ||
		!strings.Contains(all, "rename-window -t 't:0' alpha-team") {
		t.Errorf("issues:\n%s", all)
	}
	if strings.Contains(all, "t:1 ") {
		t.Errorf("a window named for its project was flagged:\n%s", all)
	}
	if n := len(WindowIssues([]*HostSession{s(first, "")}, func(*HostSession) bool { return false })); n != 0 {
		t.Errorf("keep left out nothing: %d", n)
	}
}

// A Claude Code the scan does not list (claude agents --json leaves it out)
// still counts on the whole host: its pane's foreground names it.
func TestWindowNamesUnlisted(t *testing.T) {
	socket, _, first := tmux172(t)
	t.Setenv("SUNSTACK_TMUX_SOCKET", socket)
	tm := func(args ...string) string {
		out, err := exec.Command("tmux", append([]string{"-S", socket}, args...)...).Output()
		if err != nil {
			t.Fatalf("tmux %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	bin := t.TempDir()
	// A program of our own under each name: a copy of the system's sleep is
	// killed on macOS, and on Linux it may be one binary that goes by its name.
	src := filepath.Join(bin, "main.go")
	must172(t, os.WriteFile(src, []byte("package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(5 * time.Minute) }\n"), 0o644))
	for _, n := range []string{"claude", "2.1.337", "node"} {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, n), src).CombinedOutput(); err != nil {
			t.Fatalf("go build: %v %s", err, out)
		}
	}
	dir := filepath.Join(t.TempDir(), "notes")
	must172(t, os.Mkdir(dir, 0o755))
	run := func(name string) string {
		return tm("new-window", "-d", "-P", "-F", "#{pane_id}", "-c", dir, filepath.Join(bin, name), "300")
	}
	cl, ver, node := run("claude"), run("2.1.337"), run("node")
	named := tm("new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "work", "-c", dir, filepath.Join(bin, "claude"), "300")
	for p, want := range map[string]string{cl: "claude", ver: "2.1.337", node: "node", named: "claude"} {
		got := ""
		for i := 0; i < 100; i++ {
			if got = tm("display-message", "-p", "-t", p, "#{pane_current_command}"); got == want {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if got != want {
			t.Fatalf("pane %s runs %q, want %q", p, got, want)
		}
	}
	listed := &HostSession{Tool: "claude", Pane: cl, socket: socket, Name: "sync", Cwd: dir}
	var text []string
	for _, is := range WindowIssues([]*HostSession{listed}, nil) {
		text = append(text, is.Text+" -> "+is.Do)
	}
	all := strings.Join(text, "\n")
	t.Logf("issues:\n%s", all)
	if !strings.Contains(all, "an unlisted claude (pane "+ver+")") || !strings.Contains(all, "notes") {
		t.Errorf("the version-named Claude was not flagged:\n%s", all)
	}
	if strings.Contains(all, "unlisted claude (pane "+cl+")") {
		t.Errorf("a listed session was counted again:\n%s", all)
	}
	if strings.Contains(all, "pane "+node+")") || strings.Contains(all, "pane "+named+")") || strings.Contains(all, "pane "+first+")") {
		t.Errorf("node, a named window or a shell was flagged:\n%s", all)
	}
	// A team's next looks only at its own sessions.
	if got := WindowIssues([]*HostSession{listed}, func(*HostSession) bool { return true }); len(got) != 1 {
		t.Errorf("team scope: %v", got)
	}
}

func TestClaudePane(t *testing.T) {
	for cmd, want := range map[string]bool{
		"claude": true, "claude.exe": true, "2.1.337": true,
		"node": false, "zsh": false, "nvim": false, "codex": false, "1.2": false, "": false,
	} {
		if got := claudePane(cmd); got != want {
			t.Errorf("claudePane(%q) = %v", cmd, got)
		}
	}
}
