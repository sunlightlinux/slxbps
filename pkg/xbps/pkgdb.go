package xbps

import (
	"os"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Package database, ported from lib/pkgdb.c. The database is one plist
// dictionary, <metadir>/pkgdb-0.38.plist, keyed by package name; keys
// starting with "_XBPS_" are internal objects (alternatives), not
// packages.

// PkgdbLock is xbps_pkgdb_lock(): take the exclusive lock every tool
// that modifies the system holds for its whole run.
func (h *Handle) PkgdbLock() error {
	if err := syscall.Access(h.Rootdir, 2 /* W_OK */); err != nil && err != syscall.ENOENT {
		Errorf("failed to check whether the root directory is writable: %s: %s\n", h.Rootdir, Strerror(errno(err)))
		return errno(err)
	}
	path := PathJoin(h.Metadir, "lock")
	old := syscall.Umask(0o22)
	if err := syscall.Access(h.Metadir, 5 /* R_OK|X_OK */); err != nil {
		if err != syscall.ENOENT {
			syscall.Umask(old)
			// As upstream, which prints the text of another,
			// unset, error here.
			Errorf("failed to check access to metadir: %s: Success\n", h.Metadir)
			return errno(err)
		}
		if err := os.MkdirAll(h.Metadir, 0o755); err != nil {
			syscall.Umask(old)
			Errorf("failed to create metadir: %s: %s\n", h.Metadir, Strerror(errno(err)))
			return errno(err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o664)
	if err != nil {
		// Upstream leaves its umask in place on this path too; the
		// tools exit.
		syscall.Umask(old)
		Errorf("failed to create lock file: %s: %s\n", path, Strerror(errno(err)))
		return errno(err)
	}
	syscall.Umask(old)
	fd := int(f.Fd())
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err != syscall.EWOULDBLOCK {
			f.Close()
			Errorf("failed to lock file: %s: %s\n", path, Strerror(errno(err)))
			return errno(err)
		}
		Warnf("package database locked, waiting...\n")
		for {
			err = syscall.Flock(fd, syscall.LOCK_EX)
			if err != syscall.EINTR {
				break
			}
		}
		if err != nil {
			f.Close()
			Errorf("failed to lock file: %s: %s\n", path, Strerror(errno(err)))
			return errno(err)
		}
	}
	h.lockFile = f
	removeLeftPlists(h.Metadir)
	return nil
}

// removeLeftPlists removes from the metadir the temporary files that a
// tool, C or Go, was killed over while it wrote the package database or
// a files list, and that nobody else removes. Everybody who writes there
// holds the lock, so with it taken nothing of the kind is in use.
func removeLeftPlists(metadir string) {
	ents, _ := os.ReadDir(metadir)
	for _, de := range ents {
		if de.Type().IsRegular() && leftPlist(de.Name()) {
			os.Remove(PathJoin(metadir, de.Name()))
		}
	}
}

// leftPlist says whether name is one of plist.WriteFile (".plist." and a
// number) or of proplib (".plist" and the six characters of mkstemp).
// The files list of a package has "-files.plist" at its end and is
// neither, whatever the package is called.
func leftPlist(name string) bool {
	rest, ok := strings.CutPrefix(name, ".plist")
	if num, dot := strings.CutPrefix(rest, "."); ok && dot {
		return num != "" && strings.Trim(num, "0123456789") == ""
	}
	return ok && len(rest) == 6 && !strings.ContainsFunc(rest, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	})
}

// PkgdbUnlock is xbps_pkgdb_unlock().
func (h *Handle) PkgdbUnlock() {
	if h.lockFile != nil {
		h.lockFile.Close()
		h.lockFile = nil
	}
}

// pkgdbMapNames gives every package entry its "pkgname" property, which
// is derived, never stored.
func (h *Handle) pkgdbMapNames() syscall.Errno {
	for _, k := range h.pkgdb.Keys() {
		pkgd := h.pkgdb.GetDict(k)
		pkgver, ok := pkgd.GetString("pkgver")
		if !ok {
			continue
		}
		name, ok := PkgName(pkgver)
		if !ok {
			return syscall.EINVAL
		}
		pkgd.SetString("pkgname", name)
	}
	return 0
}

// pkgdbMapVpkgs records every installed package that provides a
// virtual package as a provider of it.
func (h *Handle) pkgdbMapVpkgs() {
	for _, k := range h.pkgdb.Keys() {
		pkgd := h.pkgdb.GetDict(k)
		provides := pkgd.GetArray("provides")
		if provides.Len() == 0 {
			continue
		}
		pkgver := pkgd.Str("pkgver")
		pkgname := pkgd.Str("pkgname")
		for _, vpkg := range provides.Strings() {
			vpkgname, ok := PkgName(vpkg)
			if !ok {
				Warnf("%s: invalid provides: %s\n", pkgver, vpkg)
				continue
			}
			vpkgMapAdd(h.vpkgd, vpkgname, vpkg, pkgname)
			Dbgf("[pkgdb] added vpkg %s for %s\n", vpkg, pkgname)
		}
	}
}

// PkgdbInit is xbps_pkgdb_init(): load the database on first use.
//
// A missing database makes the first call return ENOENT and leaves an
// empty database in memory, so every later call succeeds. That
// asymmetry is upstream's and is visible: a tool whose first database
// access is a lookup or a walk fails with ENOENT on an empty root,
// while one that touched the database before does not.
func (h *Handle) PkgdbInit() syscall.Errno {
	if h.pkgdb != nil {
		return 0
	}
	if h.pkgdbRv != 0 {
		// Every call says so again, as upstream's.
		Errorf("failed to initialize pkgdb: %s\n", Strerror(h.pkgdbRv))
		return h.pkgdbRv
	}
	if h.pkgdbPlist == "" {
		h.pkgdbPlist = h.Metadir + "/" + PkgdbFile
	}
	if rv := h.pkgdbLoad(); rv != 0 {
		if rv != syscall.ENOENT {
			Errorf("failed to initialize pkgdb: %s\n", Strerror(rv))
		}
		return rv
	}
	if rv := h.pkgdbMapNames(); rv != 0 {
		Dbgf("[pkgdb] pkgdb_map_names %s\n", Strerror(rv))
		return rv
	}
	h.pkgdbMapVpkgs()
	Dbgf("[pkgdb] initialized ok.\n")
	return 0
}

// PkgdbErrno is why the database could not be loaded, 0 when it was, or
// when that was not tried: the errno that a failed lookup leaves then in
// place of ENOENT.
func (h *Handle) PkgdbErrno() syscall.Errno {
	if h.pkgdb != nil {
		return 0
	}
	return h.pkgdbRv
}

func (h *Handle) pkgdbLoad() syscall.Errno {
	b, err := os.ReadFile(h.pkgdbPlist)
	if err == nil {
		var d *plist.Dict
		if d, err = plist.InternalizeDict(b); err == nil {
			h.pkgdb = d
			return 0
		}
	}
	rv := errno(err)
	if rv == syscall.ENOENT {
		h.pkgdb = plist.NewDict()
	} else {
		Errorf("cannot access to pkgdb: %s\n", Strerror(rv))
	}
	h.pkgdbRv = rv
	return rv
}

// Pkgdb returns the in-memory database, loading it if needed. It is nil
// only when the database exists and cannot be read.
func (h *Handle) Pkgdb() *plist.Dict {
	h.PkgdbInit()
	return h.pkgdb
}

// PkgdbWrite is xbps_pkgdb_update(xhp, true, false): write the database
// if it differs from what is on disk, and drop the copy in memory. It
// is what a tool does last.
func (h *Handle) PkgdbWrite() syscall.Errno {
	if h.pkgdb == nil {
		return 0
	}
	onDisk, _ := plist.DictFromFile(h.pkgdbPlist)
	if onDisk == nil || !plist.Equal(h.pkgdb, onDisk) {
		old := syscall.Umask(0o22)
		err := plist.WriteFile(h.pkgdbPlist, h.pkgdb)
		syscall.Umask(old)
		if err != nil {
			return errno(err)
		}
	}
	h.pkgdb = nil
	h.pkgdbRv = 0
	h.pkgdbRevdeps = nil
	return 0
}

// PkgdbFlush is xbps_pkgdb_update(xhp, true, true): write the database
// if it differs from what is on disk, then read it back. As upstream,
// what is read back is the file as it is: the entries do not get the
// derived "pkgname" property that PkgdbInit gives them, and so a
// database written after this does not carry it either.
func (h *Handle) PkgdbFlush() syscall.Errno {
	if rv := h.PkgdbWrite(); rv != 0 {
		return rv
	}
	return h.pkgdbLoad()
}

// PkgCallback is the callback of the foreach helpers. Returning a
// non-zero errno or setting *done stops the walk.
type PkgCallback func(pkgd *plist.Dict, key string, done *bool) int

// DictForeach is xbps_array_foreach_cb() over all keys of a dictionary:
// call fn for every entry in key order, skipping internal "_XBPS_"
// objects.
func DictForeach(d *plist.Dict, fn PkgCallback) int {
	done := false
	for _, k := range d.Keys() {
		if len(k) >= 6 && k[:6] == "_XBPS_" {
			continue
		}
		pkgd := d.GetDict(k)
		if r := fn(pkgd, k, &done); r != 0 || done {
			return r
		}
	}
	return 0
}

// PkgdbForeach is xbps_pkgdb_foreach_cb(). When the database cannot be
// loaded it returns the negated errno, as upstream does.
func (h *Handle) PkgdbForeach(fn PkgCallback) int {
	if rv := h.PkgdbInit(); rv != 0 {
		return -int(rv)
	}
	return DictForeach(h.pkgdb, fn)
}

// PkgdbGetPkg is xbps_pkgdb_get_pkg(): an installed real package by
// name, pkgver or pattern, or nil.
func (h *Handle) PkgdbGetPkg(pkg string) *plist.Dict {
	if h.PkgdbInit() != 0 {
		return nil
	}
	d, _ := FindPkgInDict(h.pkgdb, pkg)
	return d
}

// PkgdbGetVirtualpkg is xbps_pkgdb_get_virtualpkg().
func (h *Handle) PkgdbGetVirtualpkg(vpkg string) *plist.Dict {
	if h.PkgdbInit() != 0 {
		return nil
	}
	return h.FindVirtualpkgInDict(h.pkgdb, vpkg)
}

func (h *Handle) generateFullRevdepsTree() {
	if h.pkgdbRevdeps != nil {
		return
	}
	h.pkgdbRevdeps = plist.NewDict()
	cache := map[string]string{}
	for _, k := range h.pkgdb.Keys() {
		pkgd := h.pkgdb.GetDict(k)
		rundeps := pkgd.GetArray("run_depends")
		if rundeps.Len() == 0 {
			continue
		}
		pkgver := pkgd.Str("pkgver")
		for _, dep := range rundeps.Strings() {
			cur, ok := AnyName(dep)
			if !ok {
				// Upstream aborts on a dependency it cannot
				// name; skipping it loses nothing useful.
				continue
			}
			v, ok := cache[cur]
			if !ok {
				if v = h.vpkgUserConf(cur); v == "" {
					v = cur
				}
				cache[cur] = v
			}
			a := h.pkgdbRevdeps.GetArray(v)
			if a == nil {
				a = plist.NewArray()
			}
			if !MatchStringInArray(a, pkgver) {
				a.AddString(pkgver)
				h.pkgdbRevdeps.Set(v, a)
			}
		}
	}
}

// PkgdbGetPkgRevdeps is xbps_pkgdb_get_pkg_revdeps(): the pkgvers of
// the installed packages that depend on pkg, or nil.
func (h *Handle) PkgdbGetPkgRevdeps(pkg string) *plist.Array {
	revdeps, _ := h.PkgdbGetPkgRevdepsFound(pkg)
	return revdeps
}

// PkgdbGetPkgRevdepsFound is PkgdbGetPkgRevdeps, and whether pkg is
// installed: what upstream's callers read from errno when there is no
// array. The package is looked up once, so that a pattern that is none
// is reported once.
func (h *Handle) PkgdbGetPkgRevdepsFound(pkg string) (*plist.Array, bool) {
	pkgd := h.PkgdbGetPkg(pkg)
	if pkgd == nil {
		return nil, false
	}
	h.generateFullRevdepsTree()
	name, ok := PkgName(pkgd.Str("pkgver"))
	if !ok {
		return nil, true
	}
	return h.pkgdbRevdeps.GetArray(name), true
}

// PkgdbGetPkgFiles is xbps_pkgdb_get_pkg_files(): the files dictionary
// of an installed package (<metadir>/.<pkgname>-files.plist), or nil.
func (h *Handle) PkgdbGetPkgFiles(pkg string) *plist.Dict {
	pkgd := h.PkgdbGetPkg(pkg)
	if pkgd == nil {
		return nil
	}
	name, ok := PkgName(pkgd.Str("pkgver"))
	// A name with a slash leads out of the metadata directory: no
	// files list is written under one (see unpackArchive).
	if !ok || strings.Contains(name, "/") {
		return nil
	}
	path := h.Metadir + "/." + name + "-files.plist"
	d, err := plist.DictFromFile(path)
	if err != nil {
		Dbgf("xbps: failed to internalize dict from %s\n", path)
		return nil
	}
	return d
}

// PkgIsInstalled is xbps_pkg_is_installed(): 1 when installed or
// unpacked, 0 when not, -1 on a broken state.
func (h *Handle) PkgIsInstalled(pkg string) int {
	d := h.PkgdbGetVirtualpkg(pkg)
	if d == nil {
		if d = h.PkgdbGetPkg(pkg); d == nil {
			return 0
		}
	}
	st := PkgState(d)
	if st == 0 {
		return -1
	}
	if st == StateInstalled || st == StateUnpacked {
		return 1
	}
	return 0
}

// State is pkg_state_t.
type State int

const (
	StateUnpacked State = iota + 1
	StateInstalled
	StateBroken
	StateHalfRemoved
	StateNotInstalled
)

var stateNames = []struct {
	s  string
	st State
}{
	{"unpacked", StateUnpacked},
	{"installed", StateInstalled},
	{"broken", StateBroken},
	{"half-removed", StateHalfRemoved},
	{"not-installed", StateNotInstalled},
}

// PkgState is xbps_pkg_state_dictionary(): the state recorded in a
// package dictionary, or 0 when missing or unknown.
func PkgState(d *plist.Dict) State {
	s, ok := d.GetString("state")
	if !ok {
		return 0
	}
	for _, e := range stateNames {
		if e.s == s {
			return e.st
		}
	}
	return 0
}

// SetPkgState is xbps_set_pkg_state_dictionary().
func SetPkgState(d *plist.Dict, st State) bool {
	for _, e := range stateNames {
		if e.st == st {
			return d.SetString("state", e.s)
		}
	}
	return false
}
