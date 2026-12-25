//go:build !windows

package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/creack/pty"
)

// One question about many processes says what the real ps and lsof say of
// each: its terminal, its folder and its open files. One that is gone is an
// error, and changes nothing for the others.
func TestProcessesAtOnce(t *testing.T) {
	var pids []int
	dirs := map[int]string{}
	for range 2 {
		dir := realPath(t.TempDir())
		cmd := exec.Command("sleep", "60")
		cmd.Dir = dir
		f, err := os.Create(filepath.Join(dir, "held"))
		if err != nil {
			t.Fatal(err)
		}
		cmd.ExtraFiles = []*os.File{f}
		tty, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); tty.Close(); f.Close() })
		pids, dirs[cmd.Process.Pid] = append(pids, cmd.Process.Pid), dir
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	ttys := processTTYs([]*HostSession{{PID: pids[0]}, {PID: pids[1]}, {PID: gone.Process.Pid}})
	for _, ask := range [][]int{pids, append([]int{gone.Process.Pid}, pids...)} {
		open := openFilesOf(ask)
		for _, pid := range pids {
			out, err := exec.Command("ps", "-o", "tty=", "-p", strconv.Itoa(pid)).Output()
			if want := strings.TrimSpace(string(out)); err != nil || want == "" || strings.HasPrefix(want, "?") || ttys[pid] != want {
				t.Errorf("terminal %q, ps says %q (%v)", ttys[pid], want, err)
			}
			files, cwd, err := open(pid)
			if err != nil || cwd != dirs[pid] || !slices.Contains(files, filepath.Join(dirs[pid], "held")) {
				t.Errorf("open: %v in %s (%v), not in %s", files, cwd, err, dirs[pid])
			}
		}
	}
	if _, _, err := openFilesOf([]int{gone.Process.Pid, pids[0]})(gone.Process.Pid); err == nil || ttys[gone.Process.Pid] != "" {
		t.Errorf("a process that is gone: %v, terminal %q", err, ttys[gone.Process.Pid])
	}
}
