package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Lock attempts, spaced by lockWait. A leftover lock whose owner process is
// gone (interrupt, kill -9) is removed once and retried; _local is per host,
// so the recorded pid is on this machine and a dead process cannot be
// mid-rename. A lock is made with its owner in it (prepareLock); one with no
// owner for ownerless is a leftover too.
var (
	lockTries = 10
	lockWait  = 200 * time.Millisecond
)

// SetLockWait sets the lock budget and returns a function that restores it.
// Only tests call it, for runners slow enough to outlast the real budget.
func SetLockWait(tries int, wait time.Duration) func() {
	t, w := lockTries, lockWait
	lockTries, lockWait = tries, wait
	return func() { lockTries, lockWait = t, w }
}

// lock takes the per-ID mkdir lock and returns its release function.
func (p *Project) lock(id string) (func(), error) {
	root := p.local("locks")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	dir := filepath.Join(root, id)
	if err := p.noSymlink(dir); err != nil {
		return nil, err
	}
	return lockDir(dir, id)
}

// LockDir takes the mkdir lock at dir for code outside a project (the org
// hub); name is used in the busy message.
func LockDir(dir, name string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	return lockDir(dir, name)
}

// lockDir takes the mkdir lock at dir; name is used in the busy message.
func lockDir(dir, id string) (func(), error) {
	mine, err := prepareLock(dir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(mine) // gone when it became the lock
	again, freed := false, 0
	var waited []byte // the owner when the wait began
	for i := 0; ; i++ {
		got, err := takeLock(mine, dir)
		if err != nil {
			// Windows refuses a folder still being deleted (the last
			// holder's unlock) with access denied: wait and retry.
			if runtime.GOOS != "windows" || !os.IsPermission(err) || i+1 >= lockTries {
				return nil, fail(ExitFail, "fs", "%v", err)
			}
		}
		if got {
			return func() { dropLock(dir, mine) }, nil
		}
		if i == 0 {
			waited, _ = os.ReadFile(filepath.Join(dir, "owner"))
		}
		if i+1 >= lockTries {
			owner, _ := os.ReadFile(filepath.Join(dir, "owner"))
			// A wait for a dead owner was for nothing: it begins again, also
			// when another process was faster to take the lock over.
			dead := owner
			if !ownerDead(dead) {
				dead = waited
			}
			if !again && ownerDead(dead) {
				reclaimDead(dir, dead)
				again, i = true, -1
				continue
			}
			if len(owner) == 0 && freed < freeTries {
				freed++
				i-- // it was let go since the last try, so that was not the last
				continue
			}
			if len(owner) == 0 {
				owner = []byte("unknown")
			}
			return nil, fail(ExitClaim, "busy", "%s is locked by another operation (%s); retry, or run sunstack health", id, trimNL(owner))
		}
		time.Sleep(lockWait)
	}
}

// freeTries is how often a lock that was let go right after a try is tried
// again, beyond the wait: others can be faster each time.
const freeTries = 50

// ownStart is when this process started, for its locks.
var ownStart = sync.OnceValue(func() string { return ProcStart(os.Getpid()) })

// prepareLock makes the folder that becomes the lock at dir, with its owner
// in it. So a lock never exists without its owner, however its holder ends.
func prepareLock(dir string) (string, error) {
	mine, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+".new.")
	if err == nil {
		err = os.Chmod(mine, 0o755)
	}
	owner := fmt.Sprintf("%s pid %d", now(), os.Getpid())
	if st := ownStart(); st != "" {
		owner += " start " + st
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(mine, "owner"), []byte(owner+"\n"), 0o644)
	}
	if err != nil {
		os.RemoveAll(mine)
		return "", fail(ExitFail, "fs", "could not record lock owner: %v", err)
	}
	return mine, nil
}

// dropLock ends the lock at dir. It is moved to the free path away first, in
// one step: a process killed while it removes the files leaves no lock
// without its owner, which others would wait for.
func dropLock(dir, away string) {
	if os.Rename(dir, away) == nil {
		dir = away
	}
	os.RemoveAll(dir)
}

// ownerless is how long a lock may be without its owner: an older sunstack
// writes it a moment after the lock, and its unlock removes it a moment
// before. After that nobody holds it.
const ownerless = 10 * time.Second

// takeLock puts the prepared folder in the lock's place, unless it is taken.
func takeLock(mine, dir string) (bool, error) {
	st, err := os.Lstat(dir)
	switch {
	case err == nil:
		in, err := os.ReadDir(dir)
		if err != nil || len(in) > 0 || time.Since(st.ModTime()) < ownerless {
			return false, nil
		}
		_ = os.Remove(dir) // only while it is empty
	case !os.IsNotExist(err):
		return false, err
	}
	if err := os.Rename(mine, dir); err != nil {
		if os.IsExist(err) { // someone was faster
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// reclaimDead removes the lock at dir if its owner is still the dead one
// read before. Two processes can find the same dead owner; the guard lets
// one remove it, and the other then finds a new owner or no lock, never
// removing a lock a live process has just taken.
func reclaimDead(dir string, dead []byte) {
	guard := dir + ".reclaim"
	// Never expire a guard by age. A paused reclaimer might already
	// have checked the owner and still be about to remove the lock.
	if os.Mkdir(guard, 0o755) != nil {
		return
	}
	defer os.Remove(guard)
	if owner, err := os.ReadFile(filepath.Join(dir, "owner")); err == nil && bytes.Equal(owner, dead) {
		_ = os.RemoveAll(dir + ".dead") // of a reclaim that was cut short
		dropLock(dir, dir+".dead")
	}
}

func trimNL(b []byte) string {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return string(b)
}

// LockHeld reports whether a live process holds the lock at dir. It takes
// nothing: who takes a lock to find out keeps its real user from it.
func LockHeld(dir string) bool {
	owner, err := os.ReadFile(filepath.Join(dir, "owner"))
	if err == nil && len(bytes.TrimSpace(owner)) > 0 {
		return !ownerDead(owner)
	}
	st, err := os.Stat(dir)
	return err == nil && time.Since(st.ModTime()) < ownerless
}

// LockDirOnce takes the mkdir lock at dir without waiting: a lock held by a
// live process is reported as busy at once, one left by a dead process is
// taken over. The org connector uses it to run once per host.
func LockDirOnce(dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	mine, err := prepareLock(dir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(mine)
	got, err := takeLock(mine, dir)
	var owner []byte
	for freed := 0; err == nil && !got; freed++ {
		if owner, _ = os.ReadFile(filepath.Join(dir, "owner")); len(owner) > 0 || freed == freeTries {
			break
		}
		got, err = takeLock(mine, dir) // it was let go since the last try
	}
	if err == nil && !got {
		if !ownerDead(owner) {
			return nil, fail(ExitClaim, "busy", "%s is held (%s)", filepath.Base(dir), trimNL(owner))
		}
		reclaimDead(dir, owner)
		got, err = takeLock(mine, dir)
	}
	if err != nil || !got {
		return nil, fail(ExitClaim, "busy", "%s is held: %v", filepath.Base(dir), err)
	}
	return func() { dropLock(dir, mine) }, nil
}
