package main

import (
	"crypto/rand"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const pathMax = 4096

// mkstemp is mkstemp(3): the last six X of the template are replaced.
func mkstemp(template string) (*os.File, string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	prefix := template[:len(template)-6]
	for try := 0; ; try++ {
		var r [6]byte
		if _, err := rand.Read(r[:]); err != nil {
			return nil, "", err
		}
		for i := range r {
			r[i] = letters[int(r[i])%len(letters)]
		}
		name := prefix + string(r[:])
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			return f, name, nil
		}
		if !os.IsExist(err) || try > 10000 {
			return nil, name, err
		}
	}
}

// archiveDict is archive_dict(): a dictionary as a member of the
// repository data; an empty or absent one is an empty member.
func archiveDict(ar *xbps.ArchiveWriter, filename string, dict *plist.Dict) int {
	if dict.Len() == 0 {
		if r := xbps.ArchiveAppendBuf(ar, nil, filename, 0644, "root", "root"); r < 0 {
			return r
		}
		return 0
	}
	r := xbps.ArchiveAppendBuf(ar, plist.Externalize(dict), filename, 0644, "root", "root")
	if r < 0 {
		xbps.Errorf("failed to write archive entry: %s: %s\n", filename, xbps.Strerror(syscall.Errno(-r)))
	}
	return r
}

// repodataFlush is repodata_flush(): write "<arch>-repodata" in repodir
// through a temporary file beside it, mode 0664 whatever the umask. The
// result is 0 or a negative errno.
func repodataFlush(repodir, arch string, index, stage, meta *plist.Dict, compression string) int {
	path := repodir + "/" + arch + "-repodata"
	if len(path) >= pathMax {
		xbps.Errorf("repodata path too long: %s: %s\n", path, xbps.Strerror(syscall.ENAMETOOLONG))
		return -int(syscall.ENAMETOOLONG)
	}
	tmp := path + ".XXXXXXX"
	if len(tmp) >= pathMax {
		xbps.Errorf("repodata tmp path too long: %s: %s\n", path, xbps.Strerror(syscall.ENAMETOOLONG))
		return -int(syscall.ENAMETOOLONG)
	}
	f, tmp, err := mkstemp(tmp)
	if err != nil {
		r := -int(xbps.Errno(err))
		xbps.Errorf("failed to open temp file: %s: %s", path+".XXXXXXX", xbps.Strerror(xbps.Errno(err)))
		return r
	}
	fail := func(r int) int {
		f.Close()
		unix.Unlink(tmp)
		return r
	}

	ar, err := xbps.NewArchiveWriter(f, compression)
	if err != nil {
		return fail(-int(xbps.Errno(err)))
	}
	if r := archiveDict(ar, xbps.RepodataIndex, index); r < 0 {
		return fail(r)
	}
	if r := archiveDict(ar, xbps.RepodataMeta, meta); r < 0 {
		return fail(r)
	}
	if r := archiveDict(ar, xbps.RepodataStage, stage); r < 0 {
		return fail(r)
	}
	if ar.Close() == xbps.ArchiveFatal {
		r := -ar.Errno()
		if r == 1 {
			r = -int(syscall.EINVAL)
		}
		s, _ := ar.ErrorString()
		xbps.Errorf("failed to close archive: %s\n", s)
		return fail(r)
	}

	unix.Fdatasync(int(f.Fd()))
	if err := unix.Fchmod(int(f.Fd()), 0664); err != nil {
		// Upstream reports this with the status of the step before,
		// which is 0: "Success", and success is what it returns.
		xbps.Errorf("failed to set mode: %s: %s\n", tmp, xbps.Strerror(0))
		return fail(0)
	}
	f.Close()

	if err := unix.Rename(tmp, path); err != nil {
		e := xbps.Errno(err)
		xbps.Errorf("failed to rename repodata: %s: %s: %s\n", tmp, path, xbps.Strerror(e))
		unix.Unlink(tmp)
		return -int(e)
	}
	return 0
}
