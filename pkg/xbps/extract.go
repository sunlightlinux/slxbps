package xbps

import (
	"archive/tar"
	"cmp"
	"io"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Writing one member of a binary package to disk. Upstream calls
// archive_read_extract() of libarchive with the flags SECURE_NODOTDOT,
// SECURE_SYMLINKS, SECURE_NOABSOLUTEPATHS, TIME, PERM and UNLINK, and
// OWNER as root; what follows does what libarchive's
// archive_write_disk does under those flags, for the kinds of member a
// package has. Paths are relative to the current directory, which is
// the root directory packages are installed in, and no path component
// that is a symlink is ever followed: one in the way is removed.

// errExtractMisc is libarchive's ARCHIVE_ERRNO_MISC as xbps reads it.
const errExtractMisc = syscall.EINVAL

// idCache maps the user and group names of members to ids, as
// libarchive's standard lookup does, with the system's databases.
type idCache struct{ uids, gids map[string]int }

func (c *idCache) uid(name string, id int) int {
	if name == "" {
		return id
	}
	if v, ok := c.uids[name]; ok {
		return v
	}
	if c.uids == nil {
		c.uids = map[string]int{}
	}
	v := id
	if u, err := user.Lookup(name); err == nil {
		if n, err := strconv.Atoi(u.Uid); err == nil {
			v = n
		}
	}
	c.uids[name] = v
	return v
}

func (c *idCache) gid(name string, id int) int {
	if name == "" {
		return id
	}
	if v, ok := c.gids[name]; ok {
		return v
	}
	if c.gids == nil {
		c.gids = map[string]int{}
	}
	v := id
	if g, err := user.LookupGroup(name); err == nil {
		if n, err := strconv.Atoi(g.Gid); err == nil {
			v = n
		}
	}
	c.gids[name] = v
	return v
}

// cleanMemberPath is cleanup_pathname(): the path without "./" and
// empty components. A ".." component, or nothing left, is refused.
func cleanMemberPath(name string) (string, bool) {
	if strings.HasPrefix(name, "/") {
		return "", false
	}
	var parts []string
	for _, p := range strings.Split(name, "/") {
		switch p {
		case "", ".":
		case "..":
			return "", false
		default:
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "/"), true
}

// cRemove is remove(3).
func cRemove(path string) error {
	err := syscall.Unlink(path)
	if err == syscall.EISDIR {
		err = syscall.Rmdir(path)
	}
	return err
}

// clearSymlinks is check_symlinks(): no component of path is left a
// symlink. With the UNLINK flag libarchive removes one that is.
func clearSymlinks(path string) syscall.Errno {
	for i := 0; i <= len(path); i++ {
		if i != len(path) && path[i] != '/' {
			continue
		}
		var st syscall.Stat_t
		if err := syscall.Lstat(path[:i], &st); err != nil {
			if err == syscall.ENOENT {
				return 0
			}
			return errno(err)
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			if err := syscall.Unlink(path[:i]); err != nil {
				return errno(err)
			}
		}
	}
	return 0
}

// makeParents is create_parent_dir(): the directories above path,
// made with the umask's permissions. Something else in the place of
// one is removed.
func makeParents(path string) syscall.Errno {
	for i := 1; i < len(path); i++ {
		if path[i] != '/' {
			continue
		}
		dir := path[:i]
		var st syscall.Stat_t
		err := syscall.Lstat(dir, &st)
		if err == nil && st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			continue
		}
		if err == nil {
			if err := syscall.Unlink(dir); err != nil {
				return errno(err)
			}
		} else if err != syscall.ENOENT {
			return errno(err)
		}
		if err := syscall.Mkdir(dir, 0o777); err != nil && err != syscall.EEXIST {
			return errno(err)
		}
	}
	return 0
}

// extractEntry is archive_read_extract() for the member hdr, whose
// data is r, written to name. owner says whether ownership is restored,
// which upstream asks for as root only.
func extractEntry(hdr *tar.Header, r io.Reader, name string, owner bool, ids *idCache) syscall.Errno {
	path, ok := cleanMemberPath(name)
	if !ok {
		return errExtractMisc
	}
	if rv := clearSymlinks(path); rv != 0 {
		return rv
	}
	// UNLINK: whatever is there goes first.
	if err := syscall.Unlink(path); err != nil && err != syscall.ENOENT {
		if err := syscall.Rmdir(path); err != nil {
			return errno(err)
		}
	}
	create := func() error { return createObject(hdr, r, path, owner, ids) }
	err := create()
	if err == syscall.ENOENT || err == syscall.ENOTDIR {
		if rv := makeParents(path); rv != 0 {
			return rv
		}
		err = create()
	}
	if err != nil {
		if e := errno(err); e != 0 {
			return e
		}
		return syscall.EIO
	}
	return 0
}

// createObject is create_filesystem_object() and what
// _archive_write_disk_finish_entry() does after it.
func createObject(hdr *tar.Header, r io.Reader, path string, owner bool, ids *idCache) error {
	var dataErr error
	mode := uint32(hdr.Mode) & 0o7777
	switch hdr.Typeflag {
	case tar.TypeLink:
		// A hard link is the file it names: nothing else to restore.
		target, ok := cleanMemberPath(hdr.Linkname)
		if !ok {
			return errExtractMisc
		}
		// The directories on the way to it are checked like the
		// member's own; the target itself may be a symlink, which
		// is then what gets the second name.
		if i := strings.LastIndexByte(target, '/'); i > 0 {
			if rv := clearSymlinks(target[:i]); rv != 0 {
				return rv
			}
		}
		return syscall.Link(target, path)
	case tar.TypeSymlink:
		if err := syscall.Symlink(hdr.Linkname, path); err != nil {
			return err
		}
	case tar.TypeChar, tar.TypeBlock:
		t := uint32(syscall.S_IFCHR)
		if hdr.Typeflag == tar.TypeBlock {
			t = syscall.S_IFBLK
		}
		dev := int(unix.Mkdev(uint32(hdr.Devmajor), uint32(hdr.Devminor)))
		if err := syscall.Mknod(path, t|mode&0o777, dev); err != nil {
			return err
		}
	case tar.TypeFifo:
		if err := syscall.Mkfifo(path, mode&0o777); err != nil {
			return err
		}
	default:
		fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, mode&0o777)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), path)
		// When the data cannot be read or written, the file still
		// gets its size, owner, mode and times from libarchive.
		if _, dataErr = copyData(f, r); dataErr != nil {
			f.Truncate(hdr.Size)
		}
		if err := f.Close(); dataErr == nil {
			dataErr = err
		}
	}
	uid, gid := ids.uid(hdr.Uname, hdr.Uid), ids.gid(hdr.Gname, hdr.Gid)
	if owner {
		if err := syscall.Lchown(path, uid, gid); err != nil {
			return cmp.Or(dataErr, err)
		}
	}
	if hdr.Typeflag != tar.TypeSymlink {
		// The set-id bits are for the owner they were made for:
		// kept when the owner was set, else only if the file came
		// out with that owner anyway.
		if !owner {
			var st syscall.Stat_t
			if mode&syscall.S_ISGID != 0 {
				if err := syscall.Lstat(path, &st); err != nil || int(st.Gid) != gid {
					mode &^= syscall.S_ISGID
				}
			}
			if mode&syscall.S_ISUID != 0 && syscall.Geteuid() != uid {
				mode &^= syscall.S_ISUID
			}
		}
		if err := syscall.Chmod(path, mode); err != nil {
			return cmp.Or(dataErr, err)
		}
	}
	atime := time.Now()
	if !hdr.AccessTime.IsZero() {
		atime = hdr.AccessTime
	}
	ts := []unix.Timespec{unix.NsecToTimespec(atime.UnixNano()), unix.NsecToTimespec(hdr.ModTime.UnixNano())}
	return cmp.Or(dataErr, unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW))
}
