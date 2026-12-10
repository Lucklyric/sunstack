//go:build !windows

package main

import (
	"os"
	"syscall"

	"github.com/Lucklyric/sunstack/internal/core"
)

// execDashboard replaces this process with the dashboard.
func execDashboard(path string, args []string) error {
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "no_dashboard", Msg: "could not start " + path + ": " + err.Error()}
	}
	return nil
}
