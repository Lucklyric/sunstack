package main

import "golang.org/x/sys/unix"

// dropInput forgets what was typed and not read yet: the terminal's late
// answers to the other host's tmux must not reach the shell.
func dropInput(fd int) { _ = unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, unix.TCIFLUSH) }
