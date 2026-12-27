package xbps

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// FileSHA256Check is xbps_file_sha256_check(): 0 when the file's
// SHA-256 is sha256 (64 lowercase hex digits), ERANGE when it is not,
// and the errno of reading the file otherwise (ENOENT when missing).
func FileSHA256Check(file, sha256 string) syscall.Errno {
	sum, err := FileSHA256(file)
	if err != nil {
		return errno(err)
	}
	if sum != sha256 {
		return syscall.ERANGE
	}
	return 0
}

// SymlinkTarget is xbps_symlink_target(): where the symlink at path
// points, in the form a package's file list records targets, so the two
// can be compared. tgt is the recorded target; when it is relative the
// link is returned as it is. ok is false when path cannot be read as a
// symlink.
func (h *Handle) SymlinkTarget(path, tgt string) (string, bool) {
	lnk, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	if !strings.HasPrefix(tgt, "/") {
		// Relative target that xbps-create did not make absolute.
		return lnk, true
	}
	rootdir, err := filepath.EvalSymlinks(h.Rootdir)
	if err != nil {
		return "", false
	}
	switch {
	case strings.Contains(lnk, "./"):
		// References to relative paths: resolve the link.
		p, err := filepath.EvalSymlinks(path)
		if err != nil {
			// Dangling symlink, use the target.
			return tgt, true
		}
		if rootdir == "/" {
			return p, true
		}
		// Cut by the length of the root, whatever the path begins
		// with; upstream reads past the end of a shorter one.
		return SanitizePath(p[min(len(rootdir), len(p)):]), true
	case !strings.HasPrefix(lnk, "/"):
		dname := cpath.Dirname(path)
		if rootdir == "/" {
			return SanitizePath(dname + "/" + lnk), true
		}
		// As upstream: the directory is cut by the length of the
		// resolved root.
		if len(dname) >= len(rootdir) {
			dname = dname[len(rootdir):]
		} else {
			dname = ""
		}
		return SanitizePath(dname + "/" + lnk), true
	}
	return lnk, true
}

// RemoveStringFromArray is xbps_remove_string_from_array(): remove the
// first element equal to s.
func RemoveStringFromArray(a *plist.Array, s string) bool {
	for i, o := range a.Items() {
		if v, ok := o.(plist.String); ok && string(v) == s {
			return a.Remove(i)
		}
	}
	return false
}
