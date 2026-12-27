package xbps

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// lockHeld says whether the lock file of the repository is there and
// locked, as another xbps-rindex would find it.
func lockHeld(t *testing.T, dir string) bool {
	t.Helper()
	f, err := os.Open(repoLockPath(dir, "x86_64"))
	if err != nil {
		return false
	}
	defer f.Close()
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == unix.EWOULDBLOCK
}

// Who waited for the lock has the lock everybody else sees, though the
// file it waited for was removed by the one before.
func TestRepoLockAfterWait(t *testing.T) {
	dir := t.TempDir()
	first, e := RepoLock(dir, "x86_64")
	if e != 0 {
		t.Fatal(e)
	}
	second := make(chan *os.File)
	go func() {
		f, e := RepoLock(dir, "x86_64")
		if e != 0 {
			t.Error(e)
		}
		second <- f
	}()
	// Give it the time to open the file and wait; were it later, the
	// test would pass for nothing but not fail.
	time.Sleep(200 * time.Millisecond)
	RepoUnlock(dir, "x86_64", first)
	first.Close()
	f := <-second
	if f == nil {
		return
	}
	defer f.Close()
	if !lockHeld(t, dir) {
		t.Error("the lock was given, and the next one would get it too")
	}
	RepoUnlock(dir, "x86_64", f)
	if _, err := os.Stat(repoLockPath(dir, "x86_64")); !os.IsNotExist(err) {
		t.Errorf("the lock file after unlocking: %v", err)
	}
}

// A lock file that is not the one locked belongs to somebody else.
func TestRepoUnlockLeavesAnothersLock(t *testing.T) {
	dir := t.TempDir()
	f, e := RepoLock(dir, "x86_64")
	if e != 0 {
		t.Fatal(e)
	}
	defer f.Close()
	path := repoLockPath(dir, "x86_64")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	RepoUnlock(dir, "x86_64", f)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the lock file of another: %v", err)
	}
}
