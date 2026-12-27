package xbps

import (
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Dependency resolution for the packages of a transaction, ported from
// lib/transaction_pkg_deps.c.

// maxDepth is MAX_DEPTH: how deep dependencies may nest.
const maxDepth = 512

// addMissingReqdep is add_missing_reqdep(): record a dependency that
// cannot be satisfied in the transaction's "missing_deps". EEXIST means
// the same dependency, or a stricter one, is recorded already.
func (h *Handle) addMissingReqdep(reqpkg string) int {
	mdeps := h.transd.GetArray("missing_deps")
	idx := 0
	update := false
	for _, curdep := range mdeps.Strings() {
		curver, ok1 := PkgPatternVersion(curdep)
		pkgver, ok2 := PkgPatternVersion(reqpkg)
		if !ok1 || !ok2 {
			return 0
		}
		curname, ok := PkgPatternName(curdep)
		if !ok {
			return 0
		}
		name, ok := PkgPatternName(reqpkg)
		if !ok {
			return 0
		}
		if name == curname {
			if curver == pkgver {
				return int(syscall.EEXIST)
			}
			Dbgf("Missing pkgdep name matched, curver: %s newver: %s\n", curver, pkgver)
			if Cmpver(curver, pkgver) <= 0 {
				return int(syscall.EEXIST)
			}
			update = true
			break
		}
		idx++
	}
	if update {
		mdeps.Remove(idx)
	}
	mdeps.AddString("MISSING: " + reqpkg)
	return 0
}

// repoDeps is repo_deps(): walk the run-time dependencies of pkgRepod
// and store in pkgs, dependencies first, every package that has to be
// installed, updated or configured for them. queued holds the packages
// whose dependencies are being walked, which is what ends a cycle.
func (h *Handle) repoDeps(pkgs, queued *plist.Array, pkgRepod *plist.Dict, depth *int) (rv int) {
	if *depth >= maxDepth {
		return int(syscall.ELOOP)
	}
	defer func() { *depth-- }()

	curpkg := pkgRepod.Str("pkgver")
	pkgProvides := pkgRepod.GetArray("provides")
	orig := pkgRepod.GetArray("run_depends")
	// As upstream, this variable moves on to the dependencies of the
	// last package looked at, and the "depends on itself" removal acts
	// on whatever it points at.
	pkgRdeps := orig
	debug := h.Flags&FlagDebug != 0
	indent := func() string { return strings.Repeat(" ", *depth) }

	// missing records reqpkg as missing; it reports whether the walk
	// goes on.
	missing := func(reqpkg string) bool {
		rv = h.addMissingReqdep(reqpkg)
		switch {
		case rv != 0 && rv != int(syscall.EEXIST):
			Dbgf("`%s': add_missing_reqdep failed\n", reqpkg)
			return false
		case rv == int(syscall.EEXIST):
			Dbgf("`%s' missing dep already added.\n", reqpkg)
			rv = 0
		default:
			Dbgf("`%s' added into the missing deps array.\n", reqpkg)
		}
		return true
	}

	for _, reqpkg := range orig.Strings() {
		var ttype TransType
		var state State
		foundvpkg := false
		autoinst := true

		if debug {
			Dbgf("%s%s: requires dependency '%s': ", indent(), curpkg, reqpkg)
		}
		pkgname, ok := PkgPatternName(reqpkg)
		if !ok {
			if pkgname, ok = PkgName(reqpkg); !ok {
				Dbgf("%s: can't guess pkgname for dependency: %s\n", curpkg, reqpkg)
				h.setCbState(CbStateInvalidDep, int(syscall.ENXIO), "",
					"%s: can't guess pkgname for dependency '%s'", curpkg, reqpkg)
				return int(syscall.ENXIO)
			}
		}
		// Pass 0: ignored by configuration.
		if h.IsIgnored(pkgname) {
			dbgAppendf("%s ignored.\n", pkgname)
			continue
		}
		// Pass 1: provided by the package itself.
		if pkgProvides != nil && MatchVirtualPkgInArray(pkgProvides, reqpkg) {
			dbgAppendf("%s is a vpkg provided by %s, ignored.\n", pkgname, curpkg)
			continue
		}
		// Pass 2: being walked right now.
		curpkgd := FindPkgInArray(queued, reqpkg, 0)
		if curpkgd == nil {
			curpkgd = h.FindVirtualpkgInArray(queued, reqpkg, 0)
		}
		if curpkgd != nil {
			dbgAppendf(" (%s queued %d)\n", curpkgd.Str("pkgver"), TransactionPkgType(curpkgd))
			continue
		}
		// Pass 3: already in the transaction.
		curpkgd = FindPkgInArray(pkgs, reqpkg, 0)
		if curpkgd == nil {
			curpkgd = h.FindVirtualpkgInArray(pkgs, reqpkg, 0)
		}
		if curpkgd != nil {
			if tq := TransactionPkgType(curpkgd); tq != TransRemove && tq != TransHold {
				dbgAppendf(" (%s queued %d)\n", curpkgd.Str("pkgver"), tq)
				continue
			}
		}
		// Pass 4: installed, in a version that satisfies it.
		if curpkgd = h.PkgdbGetPkg(pkgname); curpkgd == nil {
			if curpkgd = h.PkgdbGetVirtualpkg(pkgname); curpkgd != nil {
				foundvpkg = true
			}
		}
		if h.Flags&FlagDownloadOnly != 0 {
			// Everything is fetched, as for an installation elsewhere.
			curpkgd = nil
		}
		if curpkgd == nil {
			dbgAppendf("not installed.\n")
			ttype = TransInstall
			state = StateNotInstalled
		} else {
			pkgverQ := curpkgd.Str("pkgver")
			if state = PkgState(curpkgd); state == 0 {
				return int(syscall.EINVAL)
			}
			if foundvpkg && MatchVirtualPkgInDict(curpkgd, reqpkg) {
				dbgAppendf("[virtual] satisfied by `%s'.\n", pkgverQ)
				continue
			}
			switch PkgPatternMatch(pkgverQ, reqpkg) {
			case 0:
				// Installed, in a version that does not do.
				hold := curpkgd.Get("hold") != nil
				if curpkgname, _ := PkgName(pkgverQ); pkgname != curpkgname {
					dbgAppendf("not installed `%s (vpkg)'", pkgverQ)
					ttype = TransInstall
				} else {
					dbgAppendf("installed `%s', must be updated", pkgverQ)
					ttype = TransUpdate
				}
				if hold {
					dbgAppendf(" on hold state! ignoring package.\n")
					if !missing(reqpkg) {
						return rv
					}
					continue
				}
				dbgAppendf("\n")
			case 1:
				if state == StateUnpacked {
					dbgAppendf("installed `%s', must be configured.\n", pkgverQ)
					ttype = TransConfigure
				} else if state == StateInstalled {
					dbgAppendf("installed `%s'.\n", pkgverQ)
					continue
				}
			default:
				Dbgf("failed to match pattern %s with %s\n", reqpkg, pkgverQ)
				return -1
			}
		}
		if ttype == TransUpdate || ttype == TransConfigure {
			// An installed package keeps its installation mode.
			autoinst, _ = curpkgd.GetBool("automatic-install")
		}
		if ttype == TransConfigure {
			if !TransactionPkgTypeSet(curpkgd, ttype) {
				Dbgf("xbps_transaction_pkg_type_set failed for `%s': %s\n", reqpkg, Strerror(syscall.EINVAL))
				return int(syscall.EINVAL)
			}
			if !h.transactionStore(pkgs, curpkgd, autoinst) {
				Dbgf("xbps_transaction_store failed for `%s': %s\n", reqpkg, Strerror(syscall.EINVAL))
				return int(syscall.EINVAL)
			}
			continue
		}
		// Pass 5: in the repositories.
		var repopkgd *plist.Dict
		if curpkgd.Get("repolock") != nil {
			Dbgf("`%s' is repolocked, looking at single repository.\n", reqpkg)
			if repourl, ok := curpkgd.GetString("repository"); ok {
				if repo := h.rpoolReggetRepo(repourl); repo != nil {
					repopkgd, _ = repo.GetPkg(reqpkg)
				}
			}
		} else {
			if repopkgd, _ = h.RpoolGetPkg(reqpkg); repopkgd == nil {
				repopkgd, _ = h.RpoolGetVirtualpkg(reqpkg)
			}
		}
		if repopkgd == nil {
			if !missing(reqpkg) {
				return rv
			}
			continue
		}
		pkgverQ := repopkgd.Str("pkgver")
		reqpkgname, ok := PkgName(pkgverQ)
		if !ok {
			return int(syscall.EINVAL)
		}
		if pkgname, ok = PkgName(curpkg); !ok {
			return int(syscall.EINVAL)
		}
		if pkgname == reqpkgname {
			dbgAppendf("[ignoring wrong dependency %s (depends on itself)]\n", reqpkg)
			// The array as the index had it is kept for when it
			// is compared with the package's own.
			if pkgRdeps != nil && h.selfDeps[pkgRdeps] == nil {
				whole := plist.NewArray()
				for _, o := range pkgRdeps.Items() {
					whole.Add(o)
				}
				if h.selfDeps == nil {
					h.selfDeps = map[*plist.Array]*plist.Array{}
				}
				h.selfDeps[pkgRdeps] = whole
			}
			RemoveStringFromArray(pkgRdeps, reqpkg)
			if pkgRdeps == orig {
				// The array being walked changed under upstream's
				// iterator, which then stops.
				break
			}
			continue
		}
		if ttype == TransUpdate {
			switch PkgPatternMatch(pkgverQ, reqpkg) {
			case 0:
			case 1:
				// An update of it is in the transaction already
				// and the pattern did not match that one.
				name, _ := PkgName(pkgverQ)
				if FindPkgInArray(pkgs, name, TransUpdate) != nil {
					return int(syscall.ENODEV)
				}
			default:
				return int(syscall.EINVAL)
			}
		}
		if ttype == TransUpdate && h.PkgdbGetPkg(reqpkgname) == nil {
			// What is installed is another package, in a version
			// the dependency does not take, and the repositories
			// have it only as a virtual package of this one. It
			// is not installed, so there is nothing to update and
			// no installation mode to keep: upstream queues an
			// update all the same, and fails an assertion or the
			// transaction for want of the installed package.
			ttype = TransInstall
			autoinst = true
		}
		queued.Add(repopkgd)
		pkgRdeps = repopkgd.GetArray("run_depends")
		if pkgRdeps.Len() != 0 {
			if debug {
				Dbgf("%s%s: finding dependencies:\n", indent(), pkgverQ)
			}
			*depth++
			if rv = h.repoDeps(pkgs, queued, repopkgd, depth); rv != 0 {
				Dbgf("Error checking %s for rundeps: %s\n", reqpkg, cStrerror(rv))
				return rv
			}
		}
		if h.Flags&FlagDownloadOnly != 0 {
			ttype = TransDownload
		} else if curpkgd.Get("hold") != nil {
			ttype = TransHold
		}
		queued.Remove(queued.Len() - 1)
		// Its dependencies are stored: now the package itself.
		if !TransactionPkgTypeSet(repopkgd, ttype) {
			Dbgf("xbps_transaction_pkg_type_set failed for `%s': %s\n", reqpkg, Strerror(syscall.EINVAL))
			return int(syscall.EINVAL)
		}
		if !h.transactionStore(pkgs, repopkgd, autoinst) {
			Dbgf("xbps_transaction_store failed for `%s': %s\n", reqpkg, Strerror(syscall.EINVAL))
			return int(syscall.EINVAL)
		}
	}
	return rv
}

// transactionPkgDeps is xbps_transaction_pkg_deps().
func (h *Handle) transactionPkgDeps(pkgs *plist.Array, pkgRepod *plist.Dict) int {
	pkgver, ok := pkgRepod.GetString("pkgver")
	if !ok {
		return int(syscall.EINVAL)
	}
	Dbgf("Finding required dependencies for '%s':\n", pkgver)
	depth := 0
	return h.repoDeps(pkgs, plist.NewArray(), pkgRepod, &depth)
}
