//go:build !windows

package core

import (
	"os"
	"path/filepath"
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
