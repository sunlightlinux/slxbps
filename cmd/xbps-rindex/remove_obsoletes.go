package main

import (
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// remove is remove(3): unlink(2), or rmdir(2) for a directory.
func remove(path string) error {
	err := unix.Unlink(path)
	if err == unix.EISDIR {
		err = unix.Rmdir(path)
	}
	return err
}

func removeFile(what, path string) {
	var e syscall.Errno
	if len(path) >= pathMax {
		path, e = path[:pathMax-1], syscall.ENAMETOOLONG
	} else if err := remove(path); err != nil && err != unix.ENOENT {
		e = xbps.Errno(err)
	}
	if e != 0 {
		xbps.Errorf("failed to remove %s file: %s: %s\n", what, path, xbps.Strerror(e))
	}
}

func indexMatchPkgver(index *plist.Dict, pkgname, pkgver string) bool {
	pkgd := index.GetDict(pkgname)
	return pkgd != nil && pkgd.Str("pkgver") == pkgver
}

// cleanerCb is cleaner_cb(): remove a package file, and its signatures,
// that neither the index nor the stage has.
func cleanerCb(repo *xbps.Repo, binpkg string) {
	pkgver, ok := xbps.BinpkgPkgver(binpkg)
	pkgname := ""
	if ok {
		pkgname, ok = xbps.PkgName(pkgver)
	}
	if !ok {
		xbps.Warnf("%s: invalid pkgver in xbps filename\n", binpkg)
		return
	}
	xbps.Verbosef("checking %s (%s)\n", pkgver, binpkg)

	if indexMatchPkgver(repo.Stage, pkgname, pkgver) || indexMatchPkgver(repo.Index, pkgname, pkgver) {
		return
	}
	removeFile("package", repo.URI+"/"+binpkg)
	removeFile("signature", repo.URI+"/"+binpkg+".sig")
	removeFile("signature", repo.URI+"/"+binpkg+".sig2")
	cstdio.Printf("Removed obsolete package `%s'.\n", binpkg)
}

// removeObsoletes is remove_obsoletes(). Upstream handles the files on
// several threads; here one after another, in the order the directory
// gives them.
//
// The files are listed before the index is read. Upstream reads the
// index first: a package that is put in the repository and added to the
// index while it does is in the list and not in the index it has, and
// is removed.
func removeObsoletes(h *xbps.Handle, repodir string) int {
	d, err := os.OpenFile(repodir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	var names []string
	if err == nil {
		names, err = d.Readdirnames(-1)
		d.Close()
	}
	repo, e := h.RepoOpen(repodir)
	if repo == nil {
		if e != syscall.ENOENT {
			return 1
		}
		return 0
	}
	if err != nil {
		xbps.Errorf("xbps-rindex: failed to open %s: %s\n", repodir, xbps.Strerror(xbps.Errno(err)))
		return 1
	}
	suffix := "." + h.Arch() + ".xbps"
	if len(suffix) >= 255 {
		xbps.Errorf("failed to create package suffix: %s", xbps.Strerror(syscall.ENAMETOOLONG))
		return 1
	}
	for _, name := range names {
		if name[0] == '.' {
			continue
		}
		if !strings.HasSuffix(name, suffix) && !strings.HasSuffix(name, ".noarch.xbps") {
			continue
		}
		cleanerCb(repo, name)
	}
	return 0
}
