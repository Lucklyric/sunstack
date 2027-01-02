//go:build !windows

package core

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// lockFile takes an exclusive lock on the file at path, waiting up to limit.
// The system drops it when the process ends, however it ends.
func lockFile(path string, limit time.Duration) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for until := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return func() { f.Close() }, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR || time.Now().After(until) {
			f.Close()
			return nil, fmt.Errorf("locked: %v", err)
		}
	}
}

// ownerDead reports whether the owner line ("<time> pid <n> [start <s>]")
// names a process that no longer exists, or whose pid now belongs to a
// process started at another time.
func ownerDead(owner []byte) bool {
	f := strings.Fields(string(owner))
	pid, start := 0, ""
	for i := 0; i+1 < len(f); i++ {
		switch f[i] {
		case "pid":
			pid, _ = strconv.Atoi(f[i+1])
		case "start":
			start = f[i+1]
		}
	}
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return true
	}
	if start == "" {
		return false
	}
	now := ProcStart(pid)
	// Locks written by v0.8.0 to v0.8.2 used the local time and locale.
	if now == "" || now == start {
		return false
	}
	local := procStartLocal(pid)
	return local != "" && local != start // unknown is not dead
}

// processRuns reports whether a process has that pid.
func processRuns(pid int) bool { return syscall.Kill(pid, 0) != syscall.ESRCH }

func procStartLocal(pid int) string {
	cmd, done := quick("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	defer done()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(string(out)), "_")
}

// ProcStart is a process's start time as one token, or "" if unknown. With
// the pid it tells a live process from a later one that reused its pid.
func ProcStart(pid int) string {
	if lines, ok := kernelPS("lstart=", strconv.Itoa(pid)); ok {
		return strings.ReplaceAll(strings.Join(lines, ""), " ", "_")
	}
	// ps prints the start time in local time and the locale's words; fix
	// both, so every caller writes and compares the same text.
	cmd, done := quick("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	defer done()
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(string(out)), "_")
}

// procGone reports whether the process pid, started at start (ProcStart),
// no longer runs: it is gone, or its pid now belongs to a later process.
// Unknown is not gone.
func procGone(pid int, start string) bool {
	if pid <= 0 {
		return false
	}
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return true
	}
	if start == "" {
		return false
	}
	if pid == os.Getpid() {
		now := ownStart() // the connector reads its own look many times
		return now != "" && now != start
	}
	now := ProcStart(pid)
	return start != "" && now != "" && now != start
}

// childEnded sends a process the signal that a child of it ended.
func childEnded(pid int) { _ = syscall.Kill(pid, syscall.SIGCHLD) }
