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
func RepoLock(repodir, arch string) (*os.File, syscall.Errno) {
	if IsRemote(repodir) {
		return nil, syscall.EINVAL
	}
	fd, err := unix.Open(repoLockPath(repodir, arch), unix.O_WRONLY|unix.O_CREAT|unix.O_CLOEXEC, 0660)
	if err != nil {
		return nil, errno(err)
	}
	f := os.NewFile(uintptr(fd), repoLockPath(repodir, arch))
	err = flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		return f, 0
	}
	if err != unix.EWOULDBLOCK {
		f.Close()
		return nil, errno(err)
	}
	Warnf("repository locked: %s: waiting...", repodir)
	if err := flock(fd, unix.LOCK_EX); err != nil {
		f.Close()
		return nil, errno(err)
	}
	return f, 0
}

// RepoUnlock is xbps_repo_unlock(): remove the lock file. Upstream
// closes descriptor 0 here instead of the lock, which stays held until
// the program ends; so it does here, the caller keeps the file.
func RepoUnlock(repodir, arch string, f *os.File) {
	unix.Unlink(repoLockPath(repodir, arch))
}
