package main

import (
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// idxCleanerCb is idx_cleaner_cb(): drop from dict the package whose
// file cannot be read or, with hashcheck, is not the file registered.
func idxCleanerCb(repodir string, hashcheck bool, dict, obj *plist.Dict) int {
	arch, pkgver := cstr(obj, "architecture"), cstr(obj, "pkgver")
	xbps.Dbgf("%s: checking %s [%s] ...\n", repodir, pkgver, arch)

	path := repodir + "/" + pkgver + "." + arch + ".xbps"
	if len(path) >= pathMax {
		xbps.Errorf("package path too long: %s: %s\n", path[:pathMax-1], xbps.Strerror(syscall.ENAMETOOLONG))
		return -int(syscall.ENAMETOOLONG)
	}
	if unix.Access(path, unix.R_OK) == nil {
		if !hashcheck || xbps.FileSHA256Check(path, obj.Str("filename-sha256")) == 0 {
			return 0
		}
	}
	pkgname, ok := xbps.PkgName(pkgver)
	if !ok {
		xbps.Errorf("invalid pkgver: %s\n", pkgver)
		return -int(syscall.EINVAL)
	}
	dict.Remove(pkgname)
	cstdio.Printf("index: removed pkg %s\n", pkgver)
	return 0
}

// cleanupRepo is cleanup_repo(). Upstream checks the packages on
// several threads; here they are checked one after another, in the
// order of the index.
func cleanupRepo(h *xbps.Handle, repodir string, repo *xbps.Repo, hashcheck bool, compression string) int {
	index := repo.Index.Copy()
	stage := repo.Stage.Copy()

	// Both passes look a name up in the index merged with the stage.
	for _, dict := range []*plist.Dict{index, stage} {
		for _, key := range dict.Keys() {
			if idxCleanerCb(repodir, hashcheck, dict, repo.Idx.GetDict(key)) != 0 {
				break
			}
		}
	}

	if plist.Equal(index, repo.Index) && plist.Equal(stage, repo.Stage) {
		return 0
	}
	if r := repodataFlush(repodir, h.Arch(), index, stage, repo.Idxmeta, compression); r < 0 {
		xbps.Errorf("failed to write repodata: %s\n", xbps.Strerror(syscall.Errno(-r)))
		return r
	}
	cstdio.Printf("stage: %d packages registered.\n", stage.Len())
	cstdio.Printf("index: %d packages registered.\n", index.Len())
	return 0
}

// indexClean is index_clean(): remove from the index what has no
// package file in the repository.
func indexClean(h *xbps.Handle, repodir string, hashcheck bool, compression string) int {
	arch := h.Arch()
	lock, e := xbps.RepoLock(repodir, arch)
	if e != 0 {
		xbps.Errorf("cannot lock repository: %s\n", xbps.Strerror(e))
		return 1
	}
	repo, e := h.RepoOpen(repodir)
	if repo == nil {
		xbps.RepoUnlock(repodir, arch, lock)
		if e == syscall.ENOENT {
			return 0
		}
		xbps.Errorf("cannot read repository data: %s\n", xbps.Strerror(e))
		return 1
	}
	cstdio.Printf("Cleaning `%s' index, please wait...\n", repodir)

	r := cleanupRepo(h, repodir, repo, hashcheck, compression)
	xbps.RepoUnlock(repodir, arch, lock)
	if r != 0 {
		return 1
	}
	return 0
}
