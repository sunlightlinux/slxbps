package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// lockPath is, under the root directory, the file one slxbps holds a
// lock on while it changes the packages. The tools lock the package
// database for one run each; an operation of slxbps is several runs,
// a takeback above all, and its record is made from the state before
// and after: two at once would each record the other's change as
// their own.
const lockPath = "var/db/slxbps/lock"

// lock takes the lock for rootdir, waiting when another slxbps has
// it, and returns what releases it. Where the file cannot be made,
// by somebody who is not root say, there is no lock: the tools refuse
// what such a user may not do.
func (e *env) lock(rootdir string) func() {
	// A command that took it and then runs a recorded operation has
	// it already; asked for again through another descriptor, flock
	// would have it wait for itself.
	if e.locked {
		return func() {}
	}
	path := filepath.Join(rootdir, lockPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return func() {}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return func() {}
	}
	fd := int(f.Fd())
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err == syscall.EWOULDBLOCK {
		e.errorf("another slxbps is changing the packages; waiting for it (%s)", path)
		for {
			if err = syscall.Flock(fd, syscall.LOCK_EX); err != syscall.EINTR {
				break
			}
		}
	}
	// With any other error the operation goes on unlocked, as it
	// would where the file system has no locks.
	e.locked = true
	return func() { e.locked = false; f.Close() }
}

// lockForChange takes the lock of the root directory this command
// works on, and returns what releases it. Whoever changes the
// packages or their record takes it before reading the state the
// change starts from: read earlier, that state may be one that
// another slxbps, waited for, has since replaced. With the lock newly
// taken, what an interrupted "upgrade --exclude" left on hold is
// released.
func (e *env) lockForChange() func() {
	h, err := e.handle()
	if err != nil {
		return func() {}
	}
	had := e.locked
	unlock := e.lock(h.Rootdir)
	if !had {
		e.releaseLeftHeld(h.Rootdir)
	}
	return unlock
}
