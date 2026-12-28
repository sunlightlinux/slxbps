package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const (
	checkFiles uint = 1 << iota
	checkDependencies
	checkAlternatives
	checkPkgdb
)

// notFound is the errno upstream reports when xbps_pkgdb_get_pkg()
// returns NULL.
func notFound(h *xbps.Handle) syscall.Errno {
	return syscall.ENOENT
}

// checked are the results of xbps_file_sha256_check() for the files of
// one package, by path and expected hash.
type checked map[string]syscall.Errno

// sha256Check is xbps_file_sha256_check(), answered from ahead when a
// worker has already read the file.
func (ahead checked) sha256Check(file, sha256 string) syscall.Errno {
	if rv, ok := ahead[file+"\x00"+sha256]; ok {
		return rv
	}
	return xbps.FileSHA256Check(file, sha256)
}

// checkFilesList checks the files of a package's files list. It prints
// nothing and decides nothing, so a file it did not get to, or looked up
// under another hash, is simply read again by the walk.
func checkFilesList(h *xbps.Handle, pkgname string) checked {
	filesd, err := plist.DictFromFile(fmt.Sprintf("%s/.%s-files.plist", h.Metadir, pkgname))
	if err != nil {
		return nil
	}
	ahead := checked{}
	for _, o := range filesd.GetArray("files").Items() {
		obj, _ := o.(*plist.Dict)
		sha256, ok := obj.GetString("sha256")
		if !ok {
			continue
		}
		file := h.Rootdir + "/" + obj.Str("file")
		ahead[file+"\x00"+sha256] = xbps.FileSHA256Check(file, sha256)
	}
	return ahead
}

// aheadMax is how many packages at most hashAhead is ahead of the walk.
const aheadMax = 64

// hashAhead has check, which is checkFilesList, read and hash the files
// of every installed package on all processors, up to window packages
// ahead of a walk over them, which gets the results of each with the
// function returned: for every package, in the database's order.
func hashAhead(h *xbps.Handle, window int, check func(*xbps.Handle, string) checked) func(key string) checked {
	type job struct {
		pkgname string
		res     chan checked
	}
	var jobs []job
	byKey := map[string]job{}
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		if _, ok := pkgd.GetString("metafile-sha256"); ok {
			if name, ok := xbps.PkgName(pkgd.Str("pkgver")); ok && !strings.Contains(name, "/") {
				j := job{name, make(chan checked, 1)}
				jobs = append(jobs, j)
				byKey[key] = j
			}
		}
		return 0
	})
	work := make(chan job)
	// Results the walk has not come to yet: not those of the whole
	// system at once.
	waiting := make(chan struct{}, window)
	for range min(runtime.NumCPU(), window) {
		go func() {
			for j := range work {
				j.res <- check(h, j.pkgname)
			}
		}()
	}
	go func() {
		for _, j := range jobs {
			waiting <- struct{}{}
			work <- j
		}
		close(work)
	}()
	return func(key string) checked {
		j, ok := byKey[key]
		if !ok {
			return nil
		}
		defer func() { <-waiting }()
		return <-j.res
	}
}

// checkAll is check_all(). Upstream checks packages on several threads
// and prints from all of them, so its messages come out in the order
// the threads finish, at times one inside another. Here the reading and
// hashing of files, which is where the time goes, is done on all
// processors, and the packages are then checked one after another in
// the database's order.
func checkAll(h *xbps.Handle, checks uint) int {
	// Once: each call of a database that cannot be read says so.
	if h.PkgdbInit() != 0 {
		if h.PkgdbErrno() != 0 {
			return -1
		}
		return 0 // there is none
	}
	next := func(string) checked { return nil }
	if checks&checkFiles != 0 {
		next = hashAhead(h, min(8*runtime.NumCPU(), aheadMax), checkFilesList)
	}
	errors := 0
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		pkgver := pkgd.Str("pkgver")
		xbps.Verbosef("Checking %s ...\n", pkgver)
		pkgname, _ := xbps.PkgName(pkgver)
		if checkPkg(h, pkgd, pkgname, checks, next(key)) != 0 {
			errors++
		}
		return 0
	})
	if errors != 0 {
		return -1
	}
	return 0
}

// checkPkg is check_pkg(). ahead has the checks of its files that were
// done already.
func checkPkg(h *xbps.Handle, pkgd *plist.Dict, pkgname string, checks uint, ahead checked) int {
	if pkgd == nil {
		if pkgd = h.PkgdbGetPkg(pkgname); pkgd == nil {
			if pkgd = h.PkgdbGetVirtualpkg(pkgname); pkgd == nil {
				if rv := h.PkgdbErrno(); rv != 0 {
					// That is not known, and it was said why.
					return -int(rv)
				}
				cstdio.Printf("Package %s is not installed.\n", pkgname)
				return 0
			}
		}
	}
	// The files list is trusted only if it is the one the database
	// recorded the hash of.
	var filesd *plist.Dict
	if sha256, ok := pkgd.GetString("metafile-sha256"); ok {
		buf := fmt.Sprintf("%s/.%s-files.plist", h.Metadir, pkgname)
		// Not through a name with a slash, which leads out of the
		// metadata directory: no files list is written under one.
		err := error(syscall.ENOENT)
		if !strings.Contains(pkgname, "/") {
			filesd, err = plist.DictFromFile(buf)
		}
		if err != nil {
			xbps.Errorf("%s: cannot read %s, ignoring...\n", pkgname, buf)
			return -int(syscall.ENOENT)
		}
		switch xbps.FileSHA256Check(buf, sha256) {
		case syscall.ENOENT:
			pkgd.Remove("metafile-sha256")
			xbps.Errorf("%s: unexistent metafile, updating pkgdb.\n", pkgname)
		case syscall.ERANGE:
			xbps.Errorf("%s: metadata file has been modified!\n", pkgname)
			return -int(syscall.ERANGE)
		}
	}
	errors := 0
	if checks&checkFiles != 0 {
		if checkPkgFiles(h, pkgname, filesd, ahead) != 0 {
			errors++
		}
		if checkPkgSymlinks(h, pkgname, filesd) != 0 {
			errors++
		}
	}
	if checks&checkDependencies != 0 && checkPkgRundeps(h, pkgname, pkgd) != 0 {
		errors++
	}
	if checks&checkAlternatives != 0 && checkPkgAlternatives(h, pkgname, pkgd) != 0 {
		errors++
	}
	if checks&checkPkgdb != 0 && checkPkgUnneeded(pkgname, pkgd) != 0 {
		errors++
	}
	if errors != 0 {
		return 1
	}
	return 0
}

// checkPkgFiles is check_pkg_files(): missing files, hashes of the
// files that are not expected to change, missing configuration files.
func checkPkgFiles(h *xbps.Handle, pkgname string, filesd *plist.Dict, ahead checked) int {
	errors := 0
	broken := false
	sha256 := "" // kept across entries, as upstream's variable is
	for _, o := range filesd.GetArray("files").Items() {
		obj, _ := o.(*plist.Dict)
		file := obj.Str("file")
		if h.Noextract != nil && xbps.PatternsMatch(h.Noextract, file) {
			continue
		}
		if s, ok := obj.GetString("sha256"); ok {
			sha256 = s
		}
		switch rv := ahead.sha256Check(h.Rootdir+"/"+file, sha256); rv {
		case 0:
		case syscall.ENOENT:
			xbps.Errorf("%s: unexistent file %s.\n", pkgname, file)
			broken = true
		case syscall.ERANGE:
			if mutable, _ := obj.GetBool("mutable"); !mutable {
				xbps.Errorf("%s: hash mismatch for %s.\n", pkgname, file)
				broken = true
			}
		default:
			xbps.Errorf("%s: can't check `%s' (%s)\n", pkgname, file, xbps.Strerror(rv))
		}
	}
	if broken {
		xbps.Errorf("%s: files check FAILED.\n", pkgname)
		broken = false
		errors++
	}
	for _, o := range filesd.GetArray("conf_files").Items() {
		obj, _ := o.(*plist.Dict)
		file := obj.Str("file")
		if h.Noextract != nil && xbps.PatternsMatch(h.Noextract, file) {
			continue
		}
		if err := syscall.Access(h.Rootdir+"/"+file, 4 /* R_OK */); err != nil {
			if err == syscall.ENOENT {
				xbps.Errorf("%s: unexistent file %s\n", pkgname, file)
				broken = true
			} else {
				xbps.Errorf("%s: can't check `%s' (%s)\n", pkgname, file, xbps.Strerror(xbps.Errno(err)))
			}
		}
	}
	if broken {
		xbps.Errorf("%s: conf files check FAILED.\n", pkgname)
		errors++
	}
	if errors != 0 {
		return -1
	}
	return 0
}

// checkPkgSymlinks is check_pkg_symlinks(): symlinks still point where
// the package put them.
func checkPkgSymlinks(h *xbps.Handle, pkgname string, filesd *plist.Dict) int {
	rv := 0
	for _, o := range filesd.GetArray("links").Items() {
		obj, _ := o.(*plist.Dict)
		file, ok := obj.GetString("file")
		if !ok {
			continue
		}
		if h.Noextract != nil && xbps.PatternsMatch(h.Noextract, file) {
			continue
		}
		tgt, ok := obj.GetString("target")
		if !ok || tgt == "" {
			xbps.Warnf("%s: `%s' symlink with empty target object!\n", pkgname, file)
			continue
		}
		lnk, ok := h.SymlinkTarget(h.Rootdir+"/"+file, tgt)
		if !ok {
			xbps.Errorf("%s: broken symlink %s (target: %s)\n", pkgname, file, tgt)
			rv = -1
			continue
		}
		if lnk != tgt {
			xbps.Warnf("%s: modified symlink %s points to %s (shall be %s)\n", pkgname, file, lnk, tgt)
			rv = -1
		}
	}
	return rv
}

// checkPkgRundeps is check_pkg_rundeps(): every run-time dependency is
// installed, unless ignored by configuration.
func checkPkgRundeps(h *xbps.Handle, pkgname string, pkgd *plist.Dict) int {
	rv := 0
	for _, reqpkg := range pkgd.GetArray("run_depends").Strings() {
		if h.IsIgnored(reqpkg) {
			continue
		}
		if h.PkgIsInstalled(reqpkg) <= 0 {
			xbps.Errorf("%s: dependency not satisfied: %s\n", pkgname, reqpkg)
			rv = -1
		}
	}
	return rv
}

// checkPkgUnneeded is check_pkg_unneeded(): drop properties that belong
// to a transaction, not to an installed package.
func checkPkgUnneeded(pkgname string, pkgd *plist.Dict) int {
	for _, k := range []string{"download", "remove-and-update", "transaction", "skip-obsoletes", "packaged-with"} {
		pkgd.Remove(k)
	}
	if repo, ok := pkgd.GetString("repository-origin"); ok {
		pkgd.SetString("repository", repo)
		pkgd.Remove("repository-origin")
	}
	// A package does not replace itself.
	if replaces := pkgd.GetArray("replaces"); replaces != nil {
		xbps.RemoveStringFromArray(replaces, pkgname+">=0")
		if replaces.Len() == 0 {
			pkgd.Remove("replaces")
		}
	}
	return 0
}

// checkAltSymlinks is check_symlinks(): the links of one alternatives
// group of the package that currently provides it.
func checkAltSymlinks(h *xbps.Handle, pkgname string, a *plist.Array, grname string) int {
	rv := 0
	for _, alternative := range a.Strings() {
		// strtok: empty fields are skipped.
		var toks []string
		for _, t := range strings.Split(alternative, ":") {
			if t != "" {
				toks = append(toks, t)
			}
		}
		if len(toks) < 2 {
			return -1
		}
		tok1, target := toks[0], toks[1]
		var linkpath string
		if !strings.HasPrefix(tok1, "/") {
			// A relative link lives next to its target.
			linkpath = h.Rootdir + "/" + cpath.Dirname(target) + "/" + tok1
		} else {
			linkpath = h.Rootdir + "/" + tok1
		}
		if strings.HasPrefix(target, "/") {
			// Upstream normalizes the link's path in place, so
			// it is also what gets read and printed.
			from := cpath.Norm(linkpath[len(h.Rootdir):])
			linkpath = h.Rootdir + from
			target = cpath.Rel(from, cpath.Norm(target))
		}
		shown := linkpath
		if strings.HasPrefix(linkpath, "//") {
			shown = linkpath[1:]
		}
		got, err := os.Readlink(linkpath)
		if err != nil {
			xbps.Errorf("%s: alternatives group %s symlink %s: %s\n",
				pkgname, grname, shown, xbps.Strerror(xbps.Errno(err)))
			rv = 1
		} else if !strings.HasPrefix(target, got) {
			// Upstream compares only as many bytes as the link has.
			xbps.Errorf("%s: alternatives group %s symlink %s has wrong target.\n", pkgname, grname, shown)
			rv = 1
		}
	}
	return rv
}

// checkPkgAlternatives is check_pkg_alternatives().
func checkPkgAlternatives(h *xbps.Handle, pkgname string, pkgd *plist.Dict) int {
	alternatives := h.Pkgdb().GetDict("_XBPS_ALTERNATIVES_")
	if alternatives == nil {
		return 0
	}
	pkgAlternatives := pkgd.GetDict("alternatives")
	rv := 0
	for _, group := range pkgAlternatives.Keys() {
		array := alternatives.GetArray(group)
		if array == nil {
			continue
		}
		// The first entry of a group is the package that provides it.
		if first, _ := array.GetString(0); first != pkgname {
			continue
		}
		if checkAltSymlinks(h, pkgname, pkgAlternatives.GetArray(group), group) != 0 {
			rv = 1
		}
	}
	return rv
}
