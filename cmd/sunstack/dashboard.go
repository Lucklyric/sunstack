package main

// The dashboard is a program of its own, sunstack-dashboard (dashboard/ in
// the source tree), installed beside sunstack. sunstack tui, a bare sunstack
// in a terminal and sunstack tmux popup start it.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/Lucklyric/sunstack/internal/core"
)

func dashboardName() string {
	if runtime.GOOS == "windows" {
		return "sunstack-dashboard.exe"
	}
	return "sunstack-dashboard"
}

// dashboardPath finds sunstack-dashboard: $SUNSTACK_DASHBOARD, else beside
// this executable (symlinks resolved), else on PATH.
func dashboardPath() (string, error) {
	if p := os.Getenv("SUNSTACK_DASHBOARD"); p != "" {
		if isFile(p) {
			return p, nil
		}
		return "", &core.Error{Code: core.ExitFail, Reason: "no_dashboard", Msg: "SUNSTACK_DASHBOARD names " + p + ", which is not there: build it with scripts/build-dashboard.sh"}
	}
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			if p := filepath.Join(filepath.Dir(exe), dashboardName()); isFile(p) {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(dashboardName()); err == nil {
		return p, nil
	}
	return "", &core.Error{Code: core.ExitFail, Reason: "no_dashboard", Msg: "sunstack-dashboard is not installed: run sunstack update, or scripts/build-dashboard.sh in a source checkout"}
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// dashboard runs sunstack-dashboard in place of this process, with the pane
// it was opened from when inside tmux; popup makes going to a pane end it.
func dashboard(popup bool) error {
	path, err := dashboardPath()
	if err != nil {
		return err
	}
	args := []string{path}
	if pane := os.Getenv("TMUX_PANE"); pane != "" && os.Getenv("TMUX") != "" {
		args = append(args, "--pane", pane)
	}
	if popup {
		args = append(args, "--popup")
	}
	return execDashboard(path, args)
}
