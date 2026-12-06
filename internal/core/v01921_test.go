package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A window holds several sessions, so a window sunstack opens is named for
// its project; a window that holds a session and is still named after its
// program, named for one task, or whose folder is gone is flagged, and a
// name the user gave is left alone.
func TestWindowNames(t *testing.T) {
	socket, _, first := tmux172(t)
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
	if err != nil || !win {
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
