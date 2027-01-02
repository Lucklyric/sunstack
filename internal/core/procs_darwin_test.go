package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestKernelStandsBy is the process that TestKernelSaysWhatPSSays asks about:
// of macOS's own programs nobody is told the environment.
func TestKernelStandsBy(t *testing.T) {
	if os.Getenv("SUNSTACK_TEST_STANDS_BY") != "" {
		time.Sleep(time.Minute)
	}
}

// What the kernel says of a process is what ps and lsof say of it, column by
// column, and another ps or lsof on PATH is asked instead.
func TestKernelSaysWhatPSSays(t *testing.T) {
	dir := realPath(t.TempDir())
	held, err := os.Create(filepath.Join(dir, "held file"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestKernelStandsBy$", "two  words", "é")
	cmd.Dir, cmd.ExtraFiles = dir, []*os.File{held}
	cmd.Env = append(os.Environ(), "SUNSTACK_TEST_STANDS_BY=1", "CLAUDE_CONFIG_DIR=/a folder/of it")
	tty, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := strconv.Itoa(cmd.Process.Pid)

	ps := func(args ...string) string {
		c := exec.Command("/bin/ps", args...)
		c.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=en_US.UTF-8")
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(out)), " ")
	}
	for _, format := range []string{"pid=,tty=,lstart=,comm=", "tty=,pid=,ppid=,pgid=,tpgid=,command="} {
		want := ps("-ww", "-o", format, "-p", pid)
		one, ok := kernelPS(format, pid)
		if !ok || len(one) != 1 || one[0] != want {
			t.Errorf("%s: %q (%v), ps says %q", format, one, ok, want)
		}
		if all, ok := kernelPS(format); !ok || !slices.Contains(all, want) {
			t.Errorf("%s: not among all processes", format)
		}
		if on, ok := kernelPSTerminals(format); !ok || !slices.Contains(on, want) || slices.ContainsFunc(on, func(l string) bool { return slices.Contains(strings.Fields(l)[:2], "??") }) {
			t.Errorf("%s: wrong among those with a terminal", format)
		}
		if on, ok := kernelPSOn(ps("-o", "tty=", "-p", pid), format); !ok || !slices.Contains(on, want) {
			t.Errorf("%s: %q on its terminal", format, on)
		}
	}
	if stat, _ := kernelPS("stat=", pid); len(stat) != 1 || !strings.Contains(stat[0], "+") || !strings.Contains(ps("-o", "stat=", "-p", pid), "+") {
		t.Errorf("state %q of a process in the foreground", stat)
	}
	if d := processClaudeDir(cmd.Process.Pid); d != "/a folder/of it" {
		t.Errorf("config folder %q", d)
	}
	files, cwd, ok := kernelOpenFiles(cmd.Process.Pid)
	if !ok || cwd != dir || !slices.Contains(files, filepath.Join(dir, "held file")) {
		t.Errorf("open: %v in %q (%v)", files, cwd, ok)
	}

	bin := t.TempDir()
	for _, n := range []string{"ps", "lsof"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if _, ok := kernelPS("pid=", pid); ok {
		t.Error("the kernel was asked in place of the ps on PATH")
	}
	if _, _, ok := kernelOpenFiles(cmd.Process.Pid); ok {
		t.Error("the kernel was asked in place of the lsof on PATH")
	}
}
