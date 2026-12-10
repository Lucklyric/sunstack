package main

import (
	"errors"
	"os"
	"os/exec"

	"github.com/Lucklyric/sunstack/internal/core"
)

// execDashboard runs the dashboard and ends with its exit code: Windows
// cannot replace a running process.
func execDashboard(path string, args []string) error {
	cmd := exec.Command(path, args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		os.Exit(ee.ExitCode())
	}
	if err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "no_dashboard", Msg: "could not start " + path + ": " + err.Error()}
	}
	return nil
}
