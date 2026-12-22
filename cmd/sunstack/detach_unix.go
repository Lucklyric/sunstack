//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// detach gives the command its own session, so it outlives the shell call
// of the CLI that started it.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
