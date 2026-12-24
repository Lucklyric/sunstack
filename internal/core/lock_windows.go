//go:build windows

package core

import "time"

// ownerDead is not checked on Windows: a leftover lock is reported as busy.
func ownerDead(owner []byte) bool { return false }

// ProcStart is not available on Windows.
func ProcStart(pid int) string { return "" }

// procGone: unknown here, so never gone.
func procGone(pid int, start string) bool { return false }

// lockFile is the folder lock here: Windows is not supported, only built.
func lockFile(path string, _ time.Duration) (func(), error) { return LockDir(path, "a file") }

func childEnded(int) {} // there is no tmux
