package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/reponews"
)

// statePath is, under the root directory, where slxbps keeps what is
// its own: the history, the files kept, the lock and the notes.
const statePath = "var/db/slxbps"

// tempRepoPrefix begins the names of the repositories a run makes in
// statePath, as runName has them: cacheRepository makes them, and
// removeLeftRepos removes those of a run that is gone.
const tempRepoPrefix = "tmp-repo-"

// lockPath is, under the root directory, the file one slxbps holds a
// lock on while it changes the packages. The tools lock the package
// database for one run each; an operation of slxbps is several runs,
// a takeback above all, and its record is made from the state before
// and after: two at once would each record the other's change as
// their own.
const lockPath = statePath + "/lock"

// lock takes the lock for rootdir, waiting when another slxbps has
// it, and returns what releases it, and the status to end with when
// the command is not to go on. Where the file cannot be made by
// somebody who is not root, or on a read-only file system, there is
// no lock and the command goes on: see noLock.
func (e *env) lock(rootdir string) (unlock func(), rv int) {
	// A command that took it and then runs a recorded operation has
	// it already; asked for again through another descriptor, flock
	// would have it wait for itself.
	if e.locked {
		return func() {}, exitOK
	}
	e.changing = true
	path := filepath.Join(rootdir, lockPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return func() {}, e.noLock(path, err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return func() {}, e.noLock(path, err)
	}
	closeToOthers(f)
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
	e.locked, e.lockHeld = true, err == nil
	return func() { e.locked, e.lockHeld = false, false; f.Close() }, exitOK
}

// closeToOthers leaves the lock file to its owner alone. flock asks for
// no more than a descriptor: any user who may read the file could take
// the lock and have root's slxbps wait for as long as they like, and
// it was made readable by all once. Only its owner and root can, and
// they are who opens it for writing; another name of the file (a hard
// link) says that it is not slxbps's own, and its mode is left. Whoever
// has it open already keeps what they have.
func closeToOthers(f *os.File) {
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Nlink == 1 {
		f.Chmod(fi.Mode().Perm() & 0o700)
	}
}

// noLock decides what a command does whose lock file, path, could not
// be made or opened. Somebody who is not root and may not write there
// goes on without: the tools refuse what such a user may not do, and
// what they may (a download into a cache of their own, a package made
// of an installed one) changes nothing the lock is for. So does
// anybody under a read-only file system, where nobody changes the
// packages. Otherwise the command stops and says why: it would run
// beside another slxbps as if there were no lock, each recording the
// other's change as its own. The file as a symbolic link is such a
// case; it is opened with O_NOFOLLOW, whoever made the link.
func (e *env) noLock(path string, err error) int {
	switch {
	case errors.Is(err, syscall.EROFS):
		return exitOK
	case !asRoot() && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)):
		return exitOK
	}
	if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		e.errorf("%s is a symbolic link, and slxbps takes its lock through none: remove it. Without its lock slxbps does not go on", path)
		return exitFailure
	}
	e.errorf("cannot take the lock of the root directory: %v. Without its lock slxbps does not go on", err)
	return exitFailure
}

// lockInRoot is lock for a command that writes none of slxbps's state,
// and nothing through a link out of the root directory: when the place
// of the lock is out of it through such a link (DIR/var, the host's),
// it makes no directory and no file there, and goes on without the
// lock. What changes the packages writes its record there, by root's
// choice of that link, and takes the lock that is with it.
func (e *env) lockInRoot(rootdir string) (unlock func(), rv int) {
	// A root directory that is not there yet is made by the command,
	// and the lock in it as in any other.
	root, err := realWay(rootdir)
	if err != nil {
		return func() {}, exitOK
	}
	if real, err := realWay(filepath.Join(rootdir, filepath.Dir(lockPath))); err != nil || !(root == "/" || real == root || strings.HasPrefix(real, root+"/")) {
		return func() {}, exitOK
	}
	return e.lock(rootdir)
}

// realWay is where path leads, its links followed as far as it exists:
// what of it is not there yet has no links, and is put after the rest
// as it is written.
func realWay(path string) (string, error) {
	path = filepath.Clean(path)
	rest := ""
	for {
		if _, err := os.Lstat(path); err == nil || path == filepath.Dir(path) {
			break
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = filepath.Dir(path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, rest), nil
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

// asRoot says whether slxbps runs as root; the tests replace it.
var asRoot = func() bool { return os.Geteuid() == 0 }

// stateLinks are the paths of slxbps's own state under a root
// directory, from the directories down: none may be a symbolic link
// that another user than root could have put there.
var stateLinks = []string{
	"var", "var/db", statePath,
	history.Path, keptPath, lockPath, heldNotePath, pkgdbCopyPath, pkgdbBrokenPath, reponews.StatePath, reponews.NewsPath,
	liftedNotes[0].path, liftedNotes[1].path, marksNotePath,
}

// stateIsSafe refuses, to root, a root directory where a path of
// slxbps's state is a symbolic link that another user may have made:
// one that user owns, or one in a directory that user may write. Root
// writes there: a link would have it create or truncate files
// wherever it points. A link of root's own, /var to another disk say,
// is root's choice and taken. The tools have that exposure too; what
// slxbps writes itself does not add to it. (A user who may write
// there can still swap a directory between this look and the write: a
// root directory is root's to keep.)
func (e *env) stateIsSafe() int {
	if !asRoot() {
		return exitOK
	}
	h, err := e.handle()
	if err != nil {
		return exitOK
	}
	for _, p := range stateLinks {
		if path := filepath.Join(h.Rootdir, p); !linkIsOurs(path) {
			e.errorf("%s is a symbolic link that another user than root may have made: slxbps does not write its state through one; nothing was done", path)
			return exitFailure
		}
	}
	return exitOK
}

// linkIsOurs says whether what is read through path, when that is a
// symbolic link, is what this user chose: to root, a link of root's own
// where nobody else could have put one. To another user any is: what it
// leads to is read with no more rights than theirs.
func linkIsOurs(path string) bool {
	if !asRoot() {
		return true
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return true
	}
	dir, err := os.Stat(filepath.Dir(path))
	return err == nil && rootsOnly(fi) && rootsOnly(dir)
}

// lockForChange takes the lock of the root directory this command
// works on, and returns what releases it. Whoever changes the
// packages or their record takes it before reading the state the
// change starts from: read earlier, that state may be one that
// another slxbps, waited for, has since replaced. With the lock newly
// taken, what an interrupted "upgrade --exclude" left on hold is
// released, and the marks an interrupted way back had taken off are
// put back, and those it had not come to set are set.
func (e *env) lockForChange() (unlock func(), rv int) {
	h, err := e.handle()
	if err != nil {
		return func() {}, exitOK
	}
	had := e.locked
	unlock, rv = e.lock(h.Rootdir)
	if rv != exitOK {
		return unlock, rv
	}
	// Without the lock, somebody who may not take it, what is in the
	// notes may be the doing of a slxbps that runs.
	if !had && e.locked {
		e.noteUnsettled(h.Rootdir)
		e.releaseLeftHeld(h.Rootdir)
		e.dropLifted(h.Rootdir)
		e.putBackLifted(h.Rootdir)
		e.setNotedMarks(h.Rootdir)
		// Only under the lock: a root directory shared with another
		// host, without locks, may have its repository in use.
		if e.lockHeld {
			removeLeftRepos(h.Rootdir)
			// And the files that were being written: a note, and what
			// the repositories had (the index of one can be large).
			state := filepath.Join(h.Rootdir, statePath)
			clearStale(state, noteTemp)
			clearStale(state, reponews.TempPrefix)
		}
	}
	return unlock, exitOK
}

// removeLeftRepos removes the repositories of cached files that a
// takeback made under var/db/slxbps and, killed, never removed: those
// of a run that is over. A copy of a package can be large. As with
// removeLeft, only directories of this user go; how old one is does not
// matter here, as whoever uses one holds the lock that this run has.
func removeLeftRepos(rootdir string) {
	// The directory is read, not matched as a pattern: a root
	// directory with "*", "?" or "[" in its name is a pattern of
	// other directories, or of none.
	state := filepath.Join(rootdir, statePath)
	ents, _ := os.ReadDir(state)
	for _, de := range ents {
		if !de.IsDir() || !runGone(de.Name(), tempRepoPrefix) {
			continue
		}
		if fi, err := de.Info(); err == nil && isOurs(fi) {
			os.RemoveAll(filepath.Join(state, de.Name()))
		}
	}
}
