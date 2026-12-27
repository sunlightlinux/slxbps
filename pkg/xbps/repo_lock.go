package xbps

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Locking of a local repository, from lib/repo.c: an exclusive flock(2)
// on "<repodir>/<arch>-repodata.lock", which is what xbps-rindex of the
// C implementation takes too, so the two exclude each other.

func repoLockPath(repodir, arch string) string {
	return repodir + "/" + arch + "-repodata.lock"
}

func flock(fd int, how int) error {
	for {
		err := unix.Flock(fd, how)
		if err != unix.EINTR {
			return err
		}
	}
}

// RepoLock is xbps_repo_lock(): wait for the lock of the repository,
// saying so if somebody holds it. The errno is what upstream returns
// negated.
//
// Who has the lock removes its file at the end, so that the file waited
// for may be gone by the time it is locked. Upstream goes on with it,
// while the next one makes a new file and locks that: two at work on
// one index, of which the last to finish undoes what the other did.
// Here only the file that is in the repository counts.
func RepoLock(repodir, arch string) (*os.File, syscall.Errno) {
	if IsRemote(repodir) {
		return nil, syscall.EINVAL
	}
	path := repoLockPath(repodir, arch)
	waited := false
	for {
		fd, err := unix.Open(path, unix.O_WRONLY|unix.O_CREAT|unix.O_CLOEXEC, 0660)
		if err != nil {
			return nil, errno(err)
		}
		f := os.NewFile(uintptr(fd), path)
		err = flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == unix.EWOULDBLOCK {
			if !waited {
				Warnf("repository locked: %s: waiting...", repodir)
				waited = true
			}
			err = flock(fd, unix.LOCK_EX)
		}
		if err != nil {
			f.Close()
			return nil, errno(err)
		}
		if isFileAt(f, path) {
			return f, 0
		}
		f.Close()
	}
}

// isFileAt says whether path still names the open file f.
func isFileAt(f *os.File, path string) bool {
	var open, there unix.Stat_t
	return unix.Fstat(int(f.Fd()), &open) == nil && unix.Stat(path, &there) == nil &&
		open.Dev == there.Dev && open.Ino == there.Ino
}

// RepoUnlock is xbps_repo_unlock(): remove the lock file. Upstream
// closes descriptor 0 here instead of the lock, which stays held until
// the program ends; so it does here, the caller keeps the file. A lock
// file somebody else made in the meantime is theirs and stays.
func RepoUnlock(repodir, arch string, f *os.File) {
	if path := repoLockPath(repodir, arch); isFileAt(f, path) {
		unix.Unlink(path)
	}
}
