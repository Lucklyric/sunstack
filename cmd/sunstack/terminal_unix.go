//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// onResize sends on the returned channel when the terminal changes size.
func onResize() chan os.Signal {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGWINCH)
	return c
}
