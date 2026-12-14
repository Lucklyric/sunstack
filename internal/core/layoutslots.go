package core

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// layoutSlots optionally restores the layout before native recovery. Only
// newly created panes from this run may receive an unattended resume.
func layoutSlots(socket string, out io.Writer) map[string]savedPane {
	option := func(key string) string {
		b, _ := quickTmux(socket, "show-options", "-gqv", key)
		return strings.TrimSpace(string(b))
	}
	if option("@sunstack-layout-first") != "on" {
		return nil
	}
	dir, script := expandHome(option("@resurrect-dir")), option("@resurrect-restore-script-path")
	if !filepath.IsAbs(dir) || !filepath.IsAbs(script) || filepath.Base(script) != "restore.sh" || option("@resurrect-never-overwrite") != "on" || option("@resurrect-processes") != "" && option("@resurrect-processes") != "false" {
		fmt.Fprintln(out, "layout skipped: need an explicit resurrect directory, restore script, never-overwrite and no custom process replay")
		return nil
	}
	last := filepath.Join(dir, "last")
	saved, err := readLayout(last)
	if err != nil {
		fmt.Fprintln(out, "layout skipped:", err)
		return nil
	}
	before, err := layoutPanes(socket)
	if err != nil {
		return nil
	}
	existed := map[string]bool{}
	for _, p := range before {
		existed[p.id] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script, "quiet")
	cmd.Env = append(os.Environ(), "SUNSTACK_LAYOUT_ONLY=1")
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(out, "layout could not be restored:", err)
		return nil
	}
	after, err := layoutPanes(socket)
	if err != nil {
		return nil
	}
	slots := map[string]savedPane{}
	// The fork can return before the new shells enter their folders
	// and draw their prompts. Both must be ready in the same pane.
	// Share one short wait across the layout and never follow a replacement.
	deadline := time.Now().Add(2 * time.Second)
	for _, s := range saved {
		p := after[s.Position]
		if s.Agent == "" || s.Launcher == "" || p.id == "" || existed[p.id] {
			continue
		}
		first := p.id
		for p.id == first {
			if SamePath(s.Cwd, p.cwd) && isShell(p.command) && emptyShellPrompt(socket, p.id) {
				s.pane = p.id
				slots[s.SessionID] = s
				break
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
			current, err := layoutPanes(socket)
			if err != nil {
				return nil
			}
			p = current[s.Position]
		}
	}
	return slots
}
