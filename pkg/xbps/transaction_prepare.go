package xbps

import (
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Preparing a transaction: dependencies, then the checks that can
// refuse it, then its totals. Ported from lib/transaction_prepare.c and
// lib/transaction_check_*.c.

// binpkgExists is xbps_binpkg_exists(): the binary package is in the
// cache, or in its local repository.
func (h *Handle) binpkgExists(pkgd *plist.Dict) bool {
	pkgver, ok1 := pkgd.GetString("pkgver")
	arch, ok2 := pkgd.GetString("architecture")
	repoloc, ok3 := pkgd.GetString("repository")
	if !ok1 || !ok2 || !ok3 {
		return false
	}
	dir := repoloc
	if IsRemote(repoloc) {
		dir = h.Cachedir
	}
	return syscall.Access(dir+"/"+pkgver+"."+arch+".xbps", 4 /* R_OK */) == nil
}

// computeTransactionStats is compute_transaction_stats(): how many
// packages of each kind, how much to download, how much space is
// needed or freed, how much there is. ENOSPC when it does not fit.
func (h *Handle) computeTransactionStats() int {
	var instCnt, upCnt, cfCnt, rmCnt, dlCnt, holdCnt uint64
	var tsize, dlsize, instsize, rmsize uint64 // tsize keeps its value from one package to the next, as upstream's
	for _, o := range h.transd.GetArray("packages").Items() {
		obj, _ := o.(*plist.Dict)
		pkgver := obj.Str("pkgver")
		repo := obj.Str("repository")
		preserve, _ := obj.GetBool("preserve")
		ttype := TransactionPkgType(obj)
		switch ttype {
		case TransRemove:
			rmCnt++
		case TransConfigure:
			cfCnt++
		case TransInstall, TransReinstall:
			instCnt++
		case TransUpdate:
			upCnt++
		case TransHold:
			holdCnt++
		}
		if ttype != TransConfigure && ttype != TransRemove && ttype != TransHold &&
			IsRemote(repo) && !h.binpkgExists(obj) {
			if n, ok := obj.GetNumber("filename-size"); ok {
				tsize = n.Uint64()
			}
			tsize += 512
			dlsize += tsize
			dlCnt++
			obj.SetBool("download", true)
		}
		if h.Flags&FlagDownloadOnly != 0 {
			continue
		}
		if ttype != TransRemove && ttype != TransHold && ttype != TransConfigure {
			if n, ok := obj.GetNumber("installed_size"); ok {
				tsize = n.Uint64()
			}
			instsize += tsize
		}
		// What goes away is measured by what is installed. Upstream
		// looks the package up by the version in the transaction, so
		// an update, whose version is not the installed one, frees
		// nothing here.
		if ttype == TransRemove || (ttype == TransUpdate && !preserve) {
			metad := h.PkgdbGetPkg(pkgver)
			if metad == nil {
				continue
			}
			if n, ok := metad.GetNumber("installed_size"); ok {
				tsize = n.Uint64()
			}
			rmsize += tsize
		}
	}
	switch {
	case instsize > rmsize:
		instsize -= rmsize
		rmsize = 0
	case rmsize > instsize:
		rmsize -= instsize
		instsize = 0
	default:
		instsize, rmsize = 0, 0
	}
	for _, e := range []struct {
		key string
		v   uint64
	}{
		{"total-install-pkgs", instCnt},
		{"total-update-pkgs", upCnt},
		{"total-configure-pkgs", cfCnt},
		{"total-remove-pkgs", rmCnt},
		{"total-download-pkgs", dlCnt},
		{"total-hold-pkgs", holdCnt},
		{"total-installed-size", instsize},
		{"total-download-size", dlsize},
		{"total-removed-size", rmsize},
	} {
		h.transd.Set(e.key, plist.Uint(e.v))
	}
	var svfs syscall.Statfs_t
	if err := syscall.Statfs(h.Rootdir, &svfs); err != nil {
		Dbgf("compute_transaction_stats: statvfs failed: %s\n", Strerror(errno(err)))
		return 0
	}
	free := svfs.Bfree * uint64(svfs.Bsize)
	h.transd.Set("disk-free-size", plist.Uint(free))
	if instsize > free {
		return int(syscall.ENOSPC)
	}
	return 0
}

// arrayHasDict reports whether d itself, not a copy or another entry of
// the same package, is in a.
func arrayHasDict(a *plist.Array, d *plist.Dict) bool {
	for _, o := range a.Items() {
		if e, _ := o.(*plist.Dict); e == d {
			return true
		}
	}
	return false
}

// supersededKeepsMode gives the entry that took the place of asked, a
// package the user named, what naming it means: it is not an automatic
// installation unless asked was one (xbps-install -A, or the installed
// package's mode).
func supersededKeepsMode(pkgs *plist.Array, asked *plist.Dict) {
	if asked.Get("automatic-install") != nil || arrayHasDict(pkgs, asked) {
		return
	}
	if d := FindPkgInArray(pkgs, asked.Str("pkgname"), 0); d != nil {
		d.Remove("automatic-install")
	}
}

// TransactionPrepare is xbps_transaction_prepare(): complete the
// transaction with the dependencies of its packages, in the order they
// have to be installed, and check it. It returns 0 or
//
//	ENODEV   unresolved dependencies, listed in "missing_deps"
//	ENOEXEC  unresolved shared libraries, in "missing_shlibs"
//	EAGAIN   conflicting packages, in "conflicts"
//	ENOSPC   not enough room in the root directory
//
// or another errno.
func (h *Handle) TransactionPrepare() int {
	h.transactionInit()
	Dbgf("xbps_transaction_prepare: processing deps\n")
	pkgs := h.transd.GetArray("packages")
	cnt := pkgs.Len()
	// Each package asked for is appended again after its dependencies,
	// and its first entry, at the head, removed afterwards.
	//
	// A dependency that needs a newer version of a package asked for
	// than the one that was found for it takes that entry out of the
	// array (transactionStore). Upstream goes on with the entry it
	// released and with the indexes of the array as it was; here the
	// packages asked for are the ones there were before the walk, one
	// that was superseded is not put back, and what took its place is
	// as much asked for as it was.
	asked := make([]*plist.Dict, cnt)
	for i := range asked {
		asked[i], _ = pkgs.Get(i).(*plist.Dict)
	}
	var edges []string
	for _, pkgd := range asked {
		if tt := TransactionPkgType(pkgd); tt == TransRemove || tt == TransHold {
			continue
		}
		if !arrayHasDict(pkgs, pkgd) {
			continue
		}
		if rv := h.transactionPkgDeps(pkgs, pkgd); rv != 0 {
			return rv
		}
		if !arrayHasDict(pkgs, pkgd) {
			continue
		}
		edges = append(edges, pkgd.Str("pkgver"))
		pkgs.Add(pkgd)
	}
	for _, pkgver := range edges {
		removePkgFromArrayByPkgver(pkgs, pkgver)
	}
	for _, pkgd := range asked {
		if tt := TransactionPkgType(pkgd); tt == TransRemove || tt == TransHold {
			continue
		}
		supersededKeepsMode(pkgs, pkgd)
	}
	if h.Flags&FlagDownloadOnly == 0 {
		Dbgf("xbps_transaction_prepare: checking on hold pkgs\n")
		// Upstream counts with the number of packages there were
		// before dependencies were added.
		allOnHold := true
		for i := 0; i < cnt; i++ {
			tpkgd, _ := pkgs.Get(i).(*plist.Dict)
			if TransactionPkgType(tpkgd) != TransHold {
				allOnHold = false
				break
			}
		}
		if !allOnHold {
			if rv := h.transactionChecks(pkgs); rv != 0 {
				return rv
			}
		}
	}
	Dbgf("xbps_transaction_prepare: computing stats\n")
	return h.computeTransactionStats()
}

// TransactionNeedsPkgdb returns the errno of a package database that
// exists and cannot be read, or 0: a transaction that is to change the
// system is not run over one, as nothing would record what it unpacked.
// xbps_transaction_prepare() ends with that errno where it looks for
// conflicts; TransactionPrepare does not, a dry run shows its plan. As
// there, a transaction that only downloads, or has no packages, is not
// concerned.
func (h *Handle) TransactionNeedsPkgdb() int {
	if h.Flags&FlagDownloadOnly != 0 || h.transd.GetArray("packages").Len() == 0 || h.Pkgdb() != nil {
		return 0
	}
	return int(h.pkgdbRv)
}

// transactionChecks runs the checks of xbps_transaction_prepare().
func (h *Handle) transactionChecks(pkgs *plist.Array) int {
	Dbgf("xbps_transaction_prepare: checking replaces\n")
	if !h.transactionCheckReplaces(pkgs) {
		h.transd = nil
		return int(syscall.EINVAL)
	}
	Dbgf("xbps_transaction_prepare: checking revdeps\n")
	if !h.transactionCheckRevdeps(pkgs) {
		h.transd = nil
		return int(syscall.EINVAL)
	}
	if h.transd.Get("missing_deps") != nil {
		if h.Flags&FlagForceRemoveRevdeps == 0 {
			return int(syscall.ENODEV)
		}
		Dbgf("[trans] continuing with broken reverse dependencies!")
	}
	Dbgf("xbps_transaction_prepare: checking conflicts\n")
	h.transactionCheckConflicts(pkgs)
	if h.transd.Get("conflicts") != nil {
		return int(syscall.EAGAIN)
	}
	Dbgf("xbps_transaction_prepare: checking shlibs\n")
	if !h.transactionCheckShlibs(pkgs) {
		h.transd = nil
		return int(syscall.EINVAL)
	}
	if h.transd.Get("missing_shlibs") != nil {
		if h.Flags&FlagForceRemoveRevdeps == 0 {
			return int(syscall.ENOEXEC)
		}
		Dbgf("[trans] continuing with unresolved shared libraries!")
	}
	return 0
}

// transactionCheckReplaces is xbps_transaction_check_replaces(): a
// package that replaces an installed one, or one being installed with
// it, has that one removed by the transaction.
func (h *Handle) transactionCheckReplaces(pkgs *plist.Array) bool {
	for i := 0; i < pkgs.Len(); i++ {
		obj, _ := pkgs.Get(i).(*plist.Dict)
		replaces := obj.GetArray("replaces")
		if replaces.Len() == 0 {
			continue
		}
		pkgver, ok := obj.GetString("pkgver")
		if !ok {
			return false
		}
		pkgname, ok := PkgName(pkgver)
		if !ok {
			return false
		}
		for j := 0; j < replaces.Len(); j++ {
			pattern, _ := replaces.GetString(j)
			instd := h.PkgdbGetPkg(pattern)
			if instd == nil {
				if instd = h.PkgdbGetVirtualpkg(pattern); instd == nil {
					if instd = FindPkgInArray(pkgs, pattern, TransInstall); instd == nil {
						continue
					}
				}
			}
			curpkgver, ok := instd.GetString("pkgver")
			if !ok {
				return false
			}
			if hold, _ := instd.GetBool("hold"); hold {
				continue
			}
			curpkgname, ok := PkgName(curpkgver)
			if !ok {
				return false
			}
			// Not itself, which virtual packages make possible.
			if pkgname == curpkgname {
				continue
			}
			instdAuto, _ := instd.GetBool("automatic-install")
			if reppkgd := FindPkgInArray(pkgs, curpkgname, 0); reppkgd != nil {
				if tt := TransactionPkgType(reppkgd); tt == TransRemove || tt == TransHold {
					continue
				}
				if curpkgver, ok = reppkgd.GetString("pkgver"); !ok {
					return false
				}
				if !MatchVirtualPkgInDict(reppkgd, pattern) && PkgPatternMatch(curpkgver, pattern) == 0 {
					continue
				}
				// The package to replace is in the transaction too,
				// to be updated: it is removed instead.
				if !instdAuto {
					obj.Remove("automatic-install")
				}
				reppkgd.SetBool("replaced", true)
				TransactionPkgTypeSet(reppkgd, TransRemove)
				Verbosef("Package `%s' will be replaced by `%s'\n", curpkgver, pkgver)
				Dbgf("Package `%s' in transaction will be replaced by `%s', matched with `%s'\n",
					curpkgver, pkgver, pattern)
				continue
			}
			// Taking over a virtual package of a package installed by
			// hand makes this one installed by hand.
			if MatchVirtualPkgInDict(obj, pattern) && !instdAuto {
				obj.Remove("automatic-install")
			}
			TransactionPkgTypeSet(instd, TransRemove)
			instd.SetBool("replaced", true)
			pkgs.AddFirst(instd)
			i++ // obj moved one place down
			Verbosef("Package `%s' will be replaced by `%s'\n", curpkgver, pkgver)
			Dbgf("Package `%s' will be replaced by `%s', matched with `%s'\n", curpkgver, pkgver, pattern)
		}
	}
	return true
}

// checkVirtualPkgs is check_virtual_pkgs(): revPkgd depends on a
// virtual package that transPkgd provides in another version.
func checkVirtualPkgs(mdeps *plist.Array, transPkgd, revPkgd *plist.Dict) bool {
	matched := false
	revpkgver := revPkgd.Str("pkgver")
	for _, vpkgver := range transPkgd.GetArray("provides").Strings() {
		vpkgname, ok := PkgName(vpkgver)
		if !ok {
			break
		}
		for _, pattern := range revPkgd.GetArray("run_depends").Strings() {
			pkgname, ok := PkgPatternName(pattern)
			if !ok {
				if pkgname, ok = PkgName(pattern); !ok {
					continue
				}
			}
			if vpkgname != pkgname {
				continue
			}
			if vpkgver == pattern || PkgPatternMatch(vpkgver, pattern) != 0 {
				continue
			}
			mdeps.AddString(revpkgver + " broken, needs '" + pattern + "' virtual pkg (got `" + vpkgver + "')")
			matched = true
		}
	}
	return matched
}

// transactionCheckRevdeps is xbps_transaction_check_revdeps(): an
// installed package that depends on one the transaction updates or
// removes must still be satisfied afterwards.
func (h *Handle) transactionCheckRevdeps(pkgs *plist.Array) bool {
	mdeps := h.transd.GetArray("missing_deps")
	broken := func(dep, pkg string) {
		mdeps.AddString(pkg + " in transaction breaks installed pkg `" + dep + "'")
	}
	for i := 0; i < pkgs.Len(); i++ {
		obj, _ := pkgs.Get(i).(*plist.Dict)
		ttype := TransactionPkgType(obj)
		if ttype == TransHold {
			continue
		}
		pkgver, ok := obj.GetString("pkgver")
		if !ok {
			return false
		}
		pkgname, ok := PkgName(pkgver)
		if !ok {
			return false
		}
		if ttype == TransInstall {
			continue
		}
		pkgrdeps := h.PkgdbGetPkgRevdeps(pkgname)
		if pkgrdeps.Len() == 0 || h.IsIgnored(pkgver) {
			continue
		}
		curpkgname := pkgname
		for _, curpkgver := range pkgrdeps.Strings() {
			// From here on pkgname is the reverse dependency's.
			if pkgname, ok = PkgName(curpkgver); !ok {
				return false
			}
			revpkgd := FindPkgInArray(pkgs, pkgname, 0)
			if revpkgd != nil && TransactionPkgType(revpkgd) == TransRemove {
				continue
			}
			if revpkgd == nil {
				revpkgd = h.PkgdbGetPkg(curpkgver)
			}
			if ttype == TransRemove {
				// Removing a package breaks whatever depends on it,
				// unless that goes too.
				if obj.Get("replaced") != nil || FindPkgInArray(pkgs, pkgname, TransRemove) != nil {
					continue
				}
				broken(curpkgver, pkgver)
				continue
			}
			if checkVirtualPkgs(mdeps, obj, revpkgd) {
				continue
			}
			rundeps := revpkgd.GetArray("run_depends")
			found := false
			for _, curdep := range rundeps.Strings() {
				curdepname, ok := PkgPatternName(curdep)
				if !ok {
					if curdepname, ok = PkgName(curdep); !ok {
						return false
					}
				}
				if curdepname == curpkgname {
					found = true
					break
				}
			}
			if !found || MatchPkgdepInArray(rundeps, pkgver) {
				continue
			}
			// Not satisfied by the new version, unless the reverse
			// dependency is updated in the same transaction.
			if FindPkgInArray(pkgs, pkgname, TransUpdate) != nil {
				continue
			}
			broken(curpkgver, pkgver)
		}
	}
	if mdeps.Len() == 0 {
		h.transd.Remove("missing_deps")
	}
	return true
}

// pkgConflictsTrans is pkg_conflicts_trans(): what a package of the
// transaction conflicts with, installed or in the transaction.
func (h *Handle) pkgConflictsTrans(array *plist.Array, pkgRepod *plist.Dict) {
	cflicts := pkgRepod.GetArray("conflicts")
	if cflicts.Len() == 0 {
		return
	}
	if tt := TransactionPkgType(pkgRepod); tt == TransHold || tt == TransRemove {
		return
	}
	transCflicts := h.transd.GetArray("conflicts")
	repopkgver, repopkgname := pkgRepod.Str("pkgver"), pkgRepod.Str("pkgname")
	for _, cfpkg := range cflicts.Strings() {
		pkgd := h.PkgdbGetPkg(cfpkg)
		if pkgd == nil {
			pkgd = h.PkgdbGetVirtualpkg(cfpkg)
		}
		if pkgd != nil {
			pkgname := pkgd.Str("pkgname")
			if pkgd.Get("hold") != nil || pkgname == repopkgname {
				continue
			}
			pkgver := pkgd.Str("pkgver")
			// The transaction deals with the installed one.
			if tpkgd := FindPkgInArray(array, pkgname, 0); tpkgd != nil {
				switch TransactionPkgType(tpkgd) {
				case TransInstall, TransUpdate, TransRemove, TransHold:
					continue
				}
			}
			Dbgf("found conflicting installed pkg %s with pkg in transaction %s (matched by %s [trans])\n",
				pkgver, repopkgver, cfpkg)
			transCflicts.AddString("CONFLICT: " + repopkgver + " with installed pkg " + pkgver + " (matched by " + cfpkg + ")")
			continue
		}
		pkgd = FindPkgInArray(array, cfpkg, 0)
		if pkgd == nil {
			pkgd = h.FindVirtualpkgInArray(array, cfpkg, 0)
		}
		if pkgd != nil {
			if tt := TransactionPkgType(pkgd); tt == TransRemove || tt == TransHold {
				continue
			}
			if pkgd.Str("pkgname") == repopkgname {
				continue
			}
			pkgver, ok := pkgd.GetString("pkgver")
			if !ok {
				break
			}
			Dbgf("found conflicting pkgs in transaction %s <-> %s (matched by %s [trans])\n",
				pkgver, repopkgver, cfpkg)
			transCflicts.AddString("CONFLICT: " + repopkgver + " with " + pkgver + " in transaction (matched by " + cfpkg + ")")
		}
	}
}

// transactionCheckConflicts is xbps_transaction_check_conflicts().
// Upstream walks the installed packages on several threads, so the
// order of the conflicts they report is not fixed there; here it is the
// order of the package database.
func (h *Handle) transactionCheckConflicts(pkgs *plist.Array) {
	for i := 0; i < pkgs.Len(); i++ {
		obj, _ := pkgs.Get(i).(*plist.Dict)
		h.pkgConflictsTrans(pkgs, obj)
	}
	transCflicts := h.transd.GetArray("conflicts")
	h.PkgdbForeach(func(obj *plist.Dict, key string, done *bool) int {
		cflicts := obj.GetArray("conflicts")
		if cflicts.Len() == 0 {
			return 0
		}
		repopkgver, repopkgname := obj.Str("pkgver"), obj.Str("pkgname")
		// The transaction's version of a package is the one that
		// counts.
		if FindPkgInArray(pkgs, repopkgname, 0) != nil {
			return 0
		}
		for _, cfpkg := range cflicts.Strings() {
			pkgd := FindPkgInArray(pkgs, cfpkg, 0)
			if pkgd == nil {
				if pkgd = h.FindVirtualpkgInArray(pkgs, cfpkg, 0); pkgd == nil {
					continue
				}
			}
			if tt := TransactionPkgType(pkgd); tt == TransRemove || tt == TransHold {
				continue
			}
			if pkgd.Str("pkgname") == repopkgname {
				continue
			}
			pkgver := pkgd.Str("pkgver")
			Dbgf("found conflicting pkgs in transaction %s <-> %s (matched by %s [pkgdb])\n",
				pkgver, repopkgver, cfpkg)
			transCflicts.AddString("CONFLICT: " + repopkgver + " with " + pkgver + " in transaction (matched by " + cfpkg + ")")
		}
		return 0
	})
	if transCflicts.Len() == 0 {
		h.transd.Remove("conflicts")
	}
}

// transactionCheckShlibs is xbps_transaction_check_shlibs(): every
// shared library that a package needs, in the transaction or installed
// and left alone, is provided by one that will be there afterwards.
func (h *Handle) transactionCheckShlibs(pkgs *plist.Array) bool {
	missing := h.transd.GetArray("missing_shlibs")
	provided := map[string]bool{}
	seen := map[string]bool{}
	collect := func(pkgd *plist.Dict) {
		for _, shlib := range pkgd.GetArray("shlib-provides").Strings() {
			provided[shlib] = true
		}
	}
	for _, o := range pkgs.Items() {
		pkgd, _ := o.(*plist.Dict)
		tt := TransactionPkgType(pkgd)
		if tt == TransHold {
			continue
		}
		pkgname, ok := pkgd.GetString("pkgname")
		if !ok {
			Errorf("invalid package: missing `pkgname` property\n")
			return false
		}
		seen[pkgname] = true
		if tt != TransRemove {
			collect(pkgd)
		}
	}
	// Installed packages the transaction does not touch.
	untouched := func(fn func(pkgd *plist.Dict)) {
		for _, key := range h.pkgdb.Keys() {
			if strings.HasPrefix(key, "_XBPS_") || seen[key] {
				continue
			}
			fn(h.pkgdb.GetDict(key))
		}
	}
	untouched(collect)

	check := func(pkgd *plist.Dict) {
		for _, shlib := range pkgd.GetArray("shlib-requires").Strings() {
			if !provided[shlib] {
				missing.AddString(pkgd.Str("pkgver") + ": broken, unresolvable shlib `" + shlib + "'")
			}
		}
	}
	for _, o := range pkgs.Items() {
		pkgd, _ := o.(*plist.Dict)
		if tt := TransactionPkgType(pkgd); tt == TransHold || tt == TransRemove {
			continue
		}
		check(pkgd)
	}
	untouched(check)
	if missing.Len() == 0 {
		h.transd.Remove("missing_shlibs")
	}
	return true
}
