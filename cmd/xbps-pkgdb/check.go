package main

import (
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"syscall"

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

// hashed holds the file checks checkAll's workers did ahead of the
// walk, keyed by path and expected hash.
var hashed sync.Map

// sha256Check is xbps_file_sha256_check(), answered from hashed when a
// worker has already read the file.
func sha256Check(file, sha256 string) syscall.Errno {
	if v, ok := hashed.Load(file + "\x00" + sha256); ok {
		return v.(syscall.Errno)
	}
	return xbps.FileSHA256Check(file, sha256)
}

// hashAhead reads and hashes the files of every installed package on
// all processors. It only fills hashed: it prints nothing and decides
// nothing, so a file it did not get to, or looked up under another
// hash, is simply read again by the walk.
func hashAhead(h *xbps.Handle) {
	var names []string
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		if _, ok := pkgd.GetString("metafile-sha256"); ok {
			if name, ok := xbps.PkgName(pkgd.Str("pkgver")); ok {
				names = append(names, name)
			}
		}
		return 0
	})
	work := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range work {
				filesd, err := plist.DictFromFile(fmt.Sprintf("%s/.%s-files.plist", h.Metadir, name))
				if err != nil {
					continue
				}
				for _, o := range filesd.GetArray("files").Items() {
					obj, _ := o.(*plist.Dict)
					sha256, ok := obj.GetString("sha256")
					if !ok {
						continue
					}
					file := h.Rootdir + "/" + obj.Str("file")
					hashed.Store(file+"\x00"+sha256, xbps.FileSHA256Check(file, sha256))
				}
			}
		}()
	}
	for _, name := range names {
		work <- name
	}
	close(work)
	wg.Wait()
}

// checkAll is check_all(). Upstream checks packages on several threads
// and prints from all of them, so its messages come out in the order
// the threads finish, at times one inside another. Here the reading and
// hashing of files, which is where the time goes, is done on all
// processors, and the packages are then checked one after another in
// the database's order.
func checkAll(h *xbps.Handle, checks uint) int {
	if checks&checkFiles != 0 {
		hashAhead(h)
	}
	errors := 0
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		pkgver := pkgd.Str("pkgver")
		xbps.Verbosef("Checking %s ...\n", pkgver)
		pkgname, _ := xbps.PkgName(pkgver)
		if checkPkg(h, pkgd, pkgname, checks) != 0 {
			errors++
		}
		return 0
	})
	if errors != 0 {
		return -1
	}
	return 0
}

// checkPkg is check_pkg().
func checkPkg(h *xbps.Handle, pkgd *plist.Dict, pkgname string, checks uint) int {
	if pkgd == nil {
		if pkgd = h.PkgdbGetPkg(pkgname); pkgd == nil {
			if pkgd = h.PkgdbGetVirtualpkg(pkgname); pkgd == nil {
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
		var err error
		if filesd, err = plist.DictFromFile(buf); err != nil {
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
		if checkPkgFiles(h, pkgname, filesd) != 0 {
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
func checkPkgFiles(h *xbps.Handle, pkgname string, filesd *plist.Dict) int {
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
		switch rv := sha256Check(h.Rootdir+"/"+file, sha256); rv {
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

// cstr is the C string in b: up to the first NUL.
func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// hasPrefixOrIs is upstream's pair of tests
// strncmp(p, pfx+"/", n) == 0 || strncmp(p, pfx, n) == 0: the string
// starts with pfx followed by a slash, or is pfx.
func hasPrefixOrIs(p []byte, pfx string) bool {
	s := cstr(p)
	return strings.HasPrefix(s, pfx+"/") || s == pfx
}

// normpath is normpath(), kept as upstream wrote it and not replaced by
// path.Clean: its result is printed in messages, and it differs from a
// clean path (three slashes become two, for one). The buffer keeps its
// length, with a NUL where the string ends, because upstream's loop
// steps over the terminator it has just written.
func normpath(b []byte) {
restart:
	seg := -1
	for p := 0; p < len(b) && b[p] != 0; p++ {
		switch {
		case hasPrefixOrIs(b[p:], "/.."):
			dst := p
			if seg >= 0 {
				dst = seg
			}
			n := copy(b[dst:], b[p+3:])
			for i := dst + n; i < len(b); i++ {
				b[i] = 0
			}
			goto restart
		case hasPrefixOrIs(b[p:], "/."):
			copy(b[p:], append([]byte(cstr(b[p+2:])), 0))
		case strings.HasPrefix(cstr(b[p:]), "//") || cstr(b[p:]) == "/":
			copy(b[p:], append([]byte(cstr(b[p+1:])), 0))
		}
		if b[p] == '/' {
			seg = p
		}
	}
}

// norm returns s after normpath().
func norm(s string) string {
	b := append([]byte(s), 0)
	normpath(b)
	return cstr(b)
}

// relpath is relpath(): to, relative to the directory of from. Both are
// absolute and already normalized.
func relpath(from, to string) string {
	i, p := 0, 0
	for i < len(from) && i < len(to) && from[i] == to[i] {
		if to[i] == '/' {
			p = i
		}
		i++
	}
	up := -1
	for pos := i - 1; pos >= 0 && pos < len(from); up++ {
		n := strings.IndexByte(from[pos+1:], '/')
		if n < 0 {
			up++
			break
		}
		pos += 1 + n
	}
	if up < 0 {
		up = 0
	}
	rel := strings.Repeat("../", up)
	if p < len(to) {
		rel += to[p+1:]
	}
	return rel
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
			linkpath = h.Rootdir + "/" + path.Dir(target) + "/" + tok1
		} else {
			linkpath = h.Rootdir + "/" + tok1
		}
		if strings.HasPrefix(target, "/") {
			// Upstream normalizes the link's path in place, so
			// it is also what gets read and printed.
			from := norm(linkpath[len(h.Rootdir):])
			linkpath = h.Rootdir + from
			target = relpath(from, norm(target))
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
