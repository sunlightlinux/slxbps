package xbps

import (
	"io"
	"os"
	"testing"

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

// waitSignal is a Stderr that tells of what is written to it.
type waitSignal chan struct{}

func (w waitSignal) Write(p []byte) (int, error) {
	select {
	case w <- struct{}{}:
	default:
	}
	return len(p), nil
}

// Who waited for the lock has the lock everybody else sees, though the
// file it waited for was removed by the one before.
func TestRepoLockAfterWait(t *testing.T) {
	dir := t.TempDir()
	first, e := RepoLock(dir, "x86_64")
	if e != 0 {
		t.Fatal(e)
	}
	waits := make(waitSignal, 1)
	defer func(old io.Writer) { Stderr = old }(Stderr)
	Stderr = waits
	second := make(chan *os.File)
	go func() {
		f, e := RepoLock(dir, "x86_64")
		if e != 0 {
			t.Error(e)
		}
		second <- f
	}()
	// It has the file open when it says that it waits.
	select {
	case <-waits:
	case f := <-second:
		f.Close()
		t.Fatal("RepoLock did not wait")
	}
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
