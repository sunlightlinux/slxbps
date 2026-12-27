package xbps

import (
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Full dependency tree and orphans, ported from
// lib/package_fulldeptree.c and lib/package_orphans.c.
//
// The tree walk is a literal port. Its bookkeeping looks odd (an item's
// list holds its dependents, and items are looked up by dependency name
// but stored by package name), yet the order of the resulting list is
// what `xbps-query --fulldeptree -x` prints and what `xbps-remove -R`
// removes in, so it is reproduced rather than tidied.

type depItem struct {
	pkgver string
	dbase  []*depItem // most recently added first
}

type depWalk struct {
	h      *Handle
	rpool  bool
	items  map[string]*depItem
	result *plist.Array
}

func (w *depWalk) addDepsRecursive(item *depItem, first bool) {
	if MatchStringInArray(w.result, item.pkgver) {
		return
	}
	for _, d := range item.dbase {
		w.addDepsRecursive(d, false)
	}
	if first {
		return
	}
	w.result.AddFirst(plist.String(item.pkgver))
}

func (w *depWalk) lookup(dep string) (*plist.Dict, syscall.Errno) {
	if w.rpool {
		if d, _ := w.h.RpoolGetPkg(dep); d != nil {
			return d, 0
		}
		return w.h.RpoolGetVirtualpkg(dep)
	}
	if d := w.h.PkgdbGetPkg(dep); d != nil {
		return d, 0
	}
	if d := w.h.PkgdbGetVirtualpkg(dep); d != nil {
		return d, 0
	}
	return nil, syscall.ENOENT
}

func (w *depWalk) orderedDepends(pkgd *plist.Dict, depth int) (*depItem, syscall.Errno) {
	rdeps := pkgd.GetArray("run_depends")
	provides := pkgd.GetArray("provides")
	pkgname := pkgd.Str("pkgname")

	if item := w.items[pkgname]; item != nil {
		w.addDepsRecursive(item, depth == 0)
		return item, 0
	}
	pkgver := pkgd.Str("pkgver")
	item := &depItem{pkgver: pkgver}
	w.items[pkgname] = item

	for _, curdep := range rdeps.Strings() {
		curpkgd, _ := w.lookup(curdep)
		if curpkgd == nil {
			if !w.rpool {
				// A missing local dependency is tolerated: it
				// may be satisfied by an ignorepkg.
				continue
			}
			Dbgf("%s: missing dependency '%s'\n", pkgver, curdep)
			return nil, syscall.ENODEV
		}
		curdepname, ok := AnyName(curdep)
		if !ok {
			return nil, syscall.EINVAL
		}
		if provides != nil && MatchPkgnameInArray(provides, curdepname) {
			Dbgf("%s: ignoring dependency %s already in provides\n", pkgver, curdep)
			continue
		}
		if x := w.items[curdepname]; x != nil {
			w.addDepsRecursive(x, false)
			continue
		}
		x, rv := w.orderedDepends(curpkgd, depth+1)
		if x == nil {
			return nil, rv
		}
		x.dbase = append([]*depItem{item}, x.dbase...)
	}
	if depth > 0 && !MatchStringInArray(w.result, item.pkgver) {
		w.result.AddFirst(plist.String(item.pkgver))
	}
	return item, 0
}

// GetPkgFulldeptree is xbps_get_pkg_fulldeptree(): the pkgvers of every
// direct and indirect run-time dependency of pkg, resolved against the
// repositories (rpool) or the installed packages.
func (h *Handle) GetPkgFulldeptree(pkg string, rpool bool) (*plist.Array, syscall.Errno) {
	w := &depWalk{h: h, rpool: rpool, items: map[string]*depItem{}, result: plist.NewArray()}
	var pkgd *plist.Dict
	var rv syscall.Errno
	if rpool {
		if pkgd, _ = h.RpoolGetPkg(pkg); pkgd == nil {
			pkgd, rv = h.RpoolGetVirtualpkg(pkg)
		}
	} else {
		if pkgd = h.PkgdbGetPkg(pkg); pkgd == nil {
			if pkgd = h.PkgdbGetVirtualpkg(pkg); pkgd == nil {
				rv = syscall.ENOENT
			}
		}
	}
	if pkgd == nil {
		return nil, rv
	}
	if _, rv := w.orderedDepends(pkgd, 0); rv != 0 {
		return nil, rv
	}
	return w.result, 0
}

// FindPkgOrphans is xbps_find_pkg_orphans().
//
// With user == nil it returns the package dictionaries of every
// orphan: installed automatically and required by nothing but other
// orphans. Otherwise user lists pkgvers about to be removed and the
// result is those plus the dependencies that removal would orphan
// (xbps-remove -R).
func (h *Handle) FindPkgOrphans(user *plist.Array) *plist.Array {
	if h.PkgdbInit() != 0 {
		return nil
	}
	array := plist.NewArray()
	isAuto := func(d *plist.Dict) bool {
		a, _ := d.GetBool("automatic-install")
		return a
	}

	// What is in array already. Upstream knows only by looking for
	// its pkgver, which finds nothing for one that is not a pkgver
	// (a damaged database): the package is added again at every turn
	// and it never ends. See doc/divergences.md.
	queued := map[*plist.Dict]bool{}
	add := func(d *plist.Dict) {
		queued[d] = true
		array.Add(d)
	}

	if user == nil {
		for {
			added := false
			for _, k := range h.pkgdb.Keys() {
				pkgd := h.pkgdb.GetDict(k)
				pkgver, ok := pkgd.GetString("pkgver")
				if !ok {
					continue // _XBPS_ALTERNATIVES_
				}
				Dbgf(" %s checking %s\n", "xbps_find_pkg_orphans", pkgver)
				if !isAuto(pkgd) {
					Dbgf(" %s skipped (!automatic)\n", pkgver)
					continue
				}
				if queued[pkgd] || FindPkgInArray(array, pkgver, 0) != nil {
					Dbgf(" %s orphan (queued)\n", pkgver)
					continue
				}
				revdeps := h.PkgdbGetPkgRevdeps(pkgver)
				if revdeps.Len() == 0 {
					added = true
					add(pkgd)
					Dbgf(" %s orphan (automatic and !revdeps)\n", pkgver)
					continue
				}
				cnt := 0
				for _, rd := range revdeps.Strings() {
					if FindPkgInArray(array, rd, 0) != nil {
						cnt++
					}
				}
				if cnt == revdeps.Len() {
					added = true
					add(pkgd)
					Dbgf(" %s orphan (automatic and all revdeps)\n", pkgver)
				}
			}
			Dbgf("orphans pkgdb iter: added %v\n", added)
			if !added {
				break
			}
		}
		return array
	}

	for _, pkgver := range user.Strings() {
		if pkgd := h.PkgdbGetPkg(pkgver); pkgd != nil {
			add(pkgd)
		}
	}
	for i := 0; i < array.Len(); i++ {
		pkgd, _ := array.Get(i).(*plist.Dict)
		pkgver := pkgd.Str("pkgver")
		rdeps, _ := h.GetPkgFulldeptree(pkgver, false)
		if rdeps.Len() == 0 {
			continue
		}
		Dbgf(" processing rdeps for %s\n", pkgver)
		for _, dep := range rdeps.Strings() {
			if FindPkgInArray(array, dep, 0) != nil {
				Dbgf(" rdep %s already queued\n", dep)
				continue
			}
			deppkgd := h.PkgdbGetPkg(dep)
			if queued[deppkgd] {
				continue
			}
			if !isAuto(deppkgd) {
				Dbgf(" rdep %s skipped (!automatic)\n", dep)
				continue
			}
			reqby := h.PkgdbGetPkgRevdeps(dep)
			cnt := 0
			for _, r := range reqby.Strings() {
				Dbgf(" %s processing revdep %s\n", pkgver, r)
				if FindPkgInArray(array, r, 0) != nil {
					cnt++
				}
			}
			if cnt == reqby.Len() {
				add(deppkgd)
				Dbgf(" added %s orphan\n", dep)
			}
		}
	}
	return array
}
