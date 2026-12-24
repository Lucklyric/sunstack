//go:build !windows

package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOwnerDead(t *testing.T) {
	if ownerDead([]byte("2026-10-01T00:00:00Z pid 1 start Mon_Jan_1_00:00:00_1990\n")) != true {
		t.Error("a live pid with another start time is a reused pid")
	}
	if ownerDead([]byte("2026-10-01T00:00:00Z pid 1\n")) {
		t.Error("an old-style owner line with a live pid is not dead")
	}
}

// A lock left with no owner, as a process killed while it took or gave back
// a lock could leave one, is taken after a while. A fresh one may still get
// its owner from an older version, so it is waited for.
func TestOwnerlessLock(t *testing.T) {
	defer SetLockWait(2, time.Millisecond)()
	dir := filepath.Join(t.TempDir(), "lock")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LockDir(dir, "it"); err == nil {
		t.Fatal("a fresh lock with no owner was taken")
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockDir(dir, "it")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := LockDir(dir, "it"); err == nil {
		t.Fatal("a held lock was taken by its age")
	}
	if _, err := LockDirOnce(dir); err == nil {
		t.Fatal("a held lock was taken by its age, once")
	}
	unlock()
	if left, _ := os.ReadDir(filepath.Dir(dir)); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A lock always has its owner in it, also while it is released: a process
// killed at that moment would else leave a lock that others wait for.
func TestUnlockLeavesNoOwnerlessLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys.lock")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if unlock, err := LockDirOnce(dir); err == nil {
				unlock()
			}
		}
	}()
	defer func() { close(stop); <-done }()
	seen := 0
	for end := time.Now().Add(700 * time.Millisecond); time.Now().Before(end); {
		f, err := os.Open(dir)
		if err != nil {
			continue
		}
		was, _ := f.Stat()
		in, err := f.Readdirnames(-1)
		f.Close()
		// Only a folder that is still in the lock's place counts.
		if now, serr := os.Lstat(dir); err == nil && serr == nil && os.SameFile(was, now) {
			if seen++; len(in) == 0 {
				t.Fatal("the lock is there without its owner")
			}
		}
	}
	if seen == 0 {
		t.Fatal("the lock was never seen")
	}
}

// A lock that is let go between the last try and the look at its owner is
// free, and not held by someone unknown.
func TestLockLetGoAtTheLastTry(t *testing.T) {
	defer SetLockWait(1, time.Millisecond)()
	dir := filepath.Join(t.TempDir(), "keys.lock")
	stop, ended := make(chan bool), make(chan bool)
	go func() {
		defer close(ended)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if unlock, err := LockDirOnce(dir); err == nil {
				unlock()
			}
		}
	}()
	refused := map[string]int{}
	for i := 0; i < 1500; i++ {
		for _, take := range []func() (func(), error){func() (func(), error) { return LockDir(dir, "the keys") }, func() (func(), error) { return LockDirOnce(dir) }} {
			unlock, err := take()
			if err == nil {
				unlock()
			} else if s := err.Error(); strings.Contains(s, "(unknown)") || strings.Contains(s, "()") {
				refused[s]++
			}
		}
	}
	close(stop)
	<-ended
	if len(refused) > 0 {
		t.Errorf("a free lock was refused: %v", refused)
	}
}

// Two wait for a lock whose owner was killed. The one that is second to take
// it over has not used up its wait on the dead owner.
func TestLockWaitAfterADeadOwner(t *testing.T) {
	// Each step is half a second away from the end of a wait, for a slow disk.
	defer SetLockWait(6, 200*time.Millisecond)()
	dir := filepath.Join(t.TempDir(), "keys.lock")
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	owner := func(pid int) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "owner"), fmt.Appendf(nil, "now pid %d\n", pid), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	owner(cmd.Process.Pid)
	got := make(chan error, 1)
	go func() {
		unlock, err := LockDir(dir, "the keys")
		if err == nil {
			unlock()
		}
		got <- err
	}()
	time.Sleep(500 * time.Millisecond)
	owner(os.Getppid()) // the faster one, alive, past the end of the first wait
	time.Sleep(time.Second)
	dropLock(dir, dir+".away") // as its holder ends it
	if err := <-got; err != nil {
		t.Fatalf("gave up on a lock that was held for a moment: %v", err)
	}
}
