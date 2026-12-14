//go:build !windows

package core

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestLayoutSlotsOnlyNewPanes(t *testing.T) {
	socket, _, _ := tmux172(t)
	dir := realPath(t.TempDir())
	script := filepath.Join(dir, "restore.sh")
	must172(t, os.WriteFile(script, []byte(`set -eu
test "$SUNSTACK_LAYOUT_ONLY" = 1
# During startup tmux can still report the parent's folder. Delay both
# the change of directory and the prompt so the first read sees neither.
tmux -S "$TEST_SOCKET" new-session -d -s recovered -c "$PWD" -e "TEST_CWD=$TEST_CWD" 'sleep 0.2; cd "$TEST_CWD" && PS1="$ " exec /bin/sh -i'
`), 0700))
	t.Setenv("TEST_SOCKET", socket)
	t.Setenv("TEST_CWD", dir)
	for k, v := range map[string]string{"@sunstack-layout-first": "on", "@resurrect-dir": dir, "@resurrect-restore-script-path": script, "@resurrect-never-overwrite": "on"} {
		_, err := quickTmux(socket, "set-option", "-g", k, v)
		must172(t, err)
	}
	b, err := json.Marshal([]savedPane{
		{Position: "recovered:0.0", Cwd: dir, Agent: "reviewer", SessionID: "new", Launcher: "work"},
		{Position: "t:0.0", Cwd: dir, Agent: "reviewer", SessionID: "existing", Launcher: "work"},
	})
	must172(t, err)
	last := filepath.Join(dir, "last")
	must172(t, os.WriteFile(last, stamp(nil, b), 0600))
	// A missing pair must not run the layout script.
	if layoutSlots(socket, io.Discard) != nil {
		t.Fatal("accepted a missing sidecar")
	}
	must172(t, os.WriteFile(last+sidecarSuffix, b, 0600))
	if slots := layoutSlots(socket, io.Discard); len(slots) != 1 || slots["new"].pane == "" {
		panes, err := layoutPanes(socket)
		state, _ := quickTmux(socket, "display-message", "-p", "-t", "recovered:0.0", "#{pane_current_command} #{cursor_x} #{cursor_y} #{pane_in_mode}")
		t.Fatalf("bad restore targets: %+v; panes %+v (%v), state %q, ready after read %t", slots, panes, err, state, emptyShellPrompt(socket, panes["recovered:0.0"].id))
	}
}
