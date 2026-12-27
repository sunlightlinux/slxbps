package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// repodataCommit is repodata_commit(): move the staged packages into
// the index, unless that would take away a shared library some package
// of the index still needs; then they stay staged.
func repodataCommit(repodir, repoarch string, index, stage, meta *plist.Dict, compression string) int {
	if stage.Len() == 0 {
		return 0
	}

	// The libraries the packages about to be replaced provide.
	oldshlibs := plist.NewDict()
	usedshlibs := plist.NewDict()
	for _, pkgname := range stage.Keys() {
		pkg := index.GetDict(pkgname)
		for _, shlib := range pkg.GetArray("shlib-provides").Strings() {
			oldshlibs.SetString(shlib, pkgname)
		}
	}

	// Those of them that are used, and by whom.
	for _, pkgname := range index.Keys() {
		pkg := stage.GetDict(pkgname)
		if pkg == nil {
			pkg = index.GetDict(pkgname)
		}
		for _, shlib := range pkg.GetArray("shlib-requires").Strings() {
			if oldshlibs.Get(shlib) == nil {
				continue
			}
			users := usedshlibs.GetArray(shlib)
			if users == nil {
				users = plist.NewArray()
				usedshlibs.Set(shlib, users)
			}
			users.AddString(pkgname)
		}
	}

	// Not a problem if a package that stays, or a staged one, provides it.
	for _, pkgname := range index.Keys() {
		if stage.Get(pkgname) != nil {
			continue
		}
		for _, shlib := range index.GetDict(pkgname).GetArray("shlib-provides").Strings() {
			usedshlibs.Remove(shlib)
		}
	}
	for _, pkgname := range stage.Keys() {
		for _, shlib := range stage.GetDict(pkgname).GetArray("shlib-provides").Strings() {
			usedshlibs.Remove(shlib)
		}
	}

	if usedshlibs.Len() != 0 {
		cstdio.Printf("Inconsistent shlibs:\n")
		for _, shlib := range usedshlibs.Keys() {
			provider, ok := oldshlibs.GetString(shlib)
			if !ok {
				provider = "(null)"
			}
			cstdio.Printf("  %s (provided by: %s; used by: ", shlib, provider)
			pre := ""
			for _, user := range usedshlibs.GetArray(shlib).Strings() {
				cstdio.Printf("%s%s", pre, user)
				pre = ", "
			}
			cstdio.Printf(")\n")
		}
		for _, pkgname := range stage.Keys() {
			pkg := stage.GetDict(pkgname)
			cstdio.Printf("stage: added `%s' (%s)\n", cstr(pkg, "pkgver"), cstr(pkg, "architecture"))
		}
	} else {
		for _, pkgname := range stage.Keys() {
			pkg := stage.GetDict(pkgname)
			cstdio.Printf("index: added `%s' (%s).\n", cstr(pkg, "pkgver"), cstr(pkg, "architecture"))
			index.Set(pkgname, pkg)
		}
		stage = nil
	}

	return repodataFlush(repodir, repoarch, index, stage, meta, compression)
}

// cstr is a string of a dictionary as printf("%s") shows it: a missing
// one is "(null)".
func cstr(d *plist.Dict, key string) string {
	if s, ok := d.GetString(key); ok {
		return s
	}
	return "(null)"
}

// indexAddPkg is index_add_pkg(). The result is 0 or a negative errno.
func indexAddPkg(h *xbps.Handle, index, stage *plist.Dict, file string, force bool) int {
	binpkgd, err := xbps.ArchiveFetchPlist(file, "/props.plist")
	// With an empty data in it no C xbps would read the index any more.
	if err != nil || xbps.HasEmptyData(binpkgd) {
		xbps.Errorf("index: failed to read %s metadata for `%s', skipping!\n", "props.plist", file)
		return 0
	}
	arch := cstr(binpkgd, "architecture")
	pkgver := cstr(binpkgd, "pkgver")
	if !h.PkgArchMatch(arch, "") {
		fmt.Fprintf(os.Stderr, "index: ignoring %s, unmatched arch (%s)\n", pkgver, arch)
		return 0
	}
	pkgname, ok := xbps.PkgName(pkgver)
	if !ok {
		return -int(syscall.EINVAL)
	}

	// A package already known wins unless this one is newer, where a
	// package that reverts the other's version counts as the newer.
	curpkgd := stage.GetDict(pkgname)
	if curpkgd == nil {
		curpkgd = index.GetDict(pkgname)
	}
	if curpkgd != nil && !force {
		opkgver := curpkgd.Str("pkgver")
		cmp := xbps.Cmpver(pkgver, opkgver)
		if cmp < 0 && xbps.PkgReverts(binpkgd, opkgver) {
			cmp = 1
		} else if cmp > 0 && xbps.PkgReverts(curpkgd, pkgver) {
			cmp = -1
		}
		if cmp <= 0 {
			fmt.Fprintf(os.Stderr, "index: skipping `%s' (%s), already registered.\n", pkgver, arch)
			return 0
		}
	}

	sha256, err := xbps.FileSHA256(file)
	if err != nil {
		return -int(xbps.Errno(err))
	}
	binpkgd.SetString("filename-sha256", sha256)
	st, err := os.Stat(file)
	if err != nil {
		return -int(xbps.Errno(err))
	}
	binpkgd.Set("filename-size", plist.Uint(uint64(st.Size())))

	binpkgd.Remove("pkgname")
	binpkgd.Remove("version")
	binpkgd.Remove("packaged-with")

	stage.Set(pkgname, binpkgd)
	return 0
}

// indexAdd is index_add(). The repository is the directory of the
// first package.
func indexAdd(h *xbps.Handle, args []string, force bool, compression string) int {
	repoarch := h.Arch()
	repodir := cpath.Dirname(args[0])

	lock, e := xbps.RepoLock(repodir, repoarch)
	if e != 0 {
		xbps.Errorf("xbps-rindex: cannot lock repository %s: %s\n", repodir, xbps.Strerror(e))
		return 1
	}
	repo, e := h.RepoOpen(repodir)
	if repo == nil && e != syscall.ENOENT {
		return 1
	}

	var index, stage, meta *plist.Dict
	if repo != nil {
		index = repo.Index.Copy()
		stage = repo.Stage.Copy()
		if repo.Idxmeta != nil {
			meta = repo.Idxmeta.Copy()
		}
	} else {
		index = plist.NewDict()
		stage = plist.NewDict()
	}

	for _, file := range args {
		if r := indexAddPkg(h, index, stage, file, force); r < 0 {
			xbps.RepoUnlock(repodir, repoarch, lock)
			return 1
		}
	}
	if r := repodataCommit(repodir, repoarch, index, stage, meta, compression); r < 0 {
		xbps.Errorf("failed to write repodata: %s\n", xbps.Strerror(syscall.Errno(-r)))
		xbps.RepoUnlock(repodir, repoarch, lock)
		return 1
	}
	cstdio.Printf("index: %d packages registered.\n", index.Len())
	xbps.RepoUnlock(repodir, repoarch, lock)
	return 0
}
