package main

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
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

// mayWrite is access(2) for writing. The tests of commands that run
// on "/" over tools that do nothing, as a user, replace it.
var mayWrite = func(dir string) error { return unix.Access(dir, unix.W_OK) }

// writable says, before a change to dir, whether this user may make
// it; when not, it says so and why, and returns the status to end
// with. The tools would say it too, with "Permission denied" and the
// path, and slxbps only after its question or halfway through an
// operation of several runs. A directory that does not exist yet is
// asked of the nearest one above it that does.
func (e *env) writable(dir string) int {
	for {
		if _, err := os.Lstat(dir); err == nil || dir == "/" || dir == "." {
			break
		}
		dir = filepath.Dir(dir)
	}
	switch err := mayWrite(dir); err {
	case nil:
		return exitOK
	case unix.EROFS:
		e.errorf("%s cannot change %s: it is on a read-only file system", e.name, dir)
	case unix.EACCES, unix.EPERM:
		e.errorf("%s changes %s, which this user cannot write: run it as root (\"sudo slxbps ...\")", e.name, dir)
	default:
		// Anything else is for the tools to meet and say.
		return exitOK
	}
	return exitFailure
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
