package xbps

import (
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// A transaction is a dictionary: "packages" is the ordered array of
// package dictionaries, each with a "transaction" type saying what
// happens to it; the other keys are what preparing it found (missing
// dependencies, conflicts, files to remove) and its totals. Ported from
// lib/transaction_ops.c and lib/transaction_store.c.

// Transd returns the transaction dictionary, or nil before the first
// package is added.
func (h *Handle) Transd() *plist.Dict { return h.transd }

// TransactionPkgTypeSet is xbps_transaction_pkg_type_set().
func TransactionPkgTypeSet(pkgd *plist.Dict, tt TransType) bool {
	if pkgd == nil || tt < TransInstall || tt > TransDownload {
		return false
	}
	return pkgd.Set("transaction", plist.Uint(uint64(tt)))
}

// transactionInit is xbps_transaction_init().
func (h *Handle) transactionInit() {
	if h.transd != nil {
		return
	}
	h.transd = plist.NewDict()
	for _, k := range []string{"packages", "missing_deps", "missing_shlibs", "conflicts"} {
		h.transd.Set(k, plist.NewArray())
	}
	for _, k := range []string{"obsolete_files", "remove_files"} {
		h.transd.Set(k, plist.NewDict())
	}
}

// removePkgFromArrayByPkgver is xbps_remove_pkg_from_array_by_pkgver().
func removePkgFromArrayByPkgver(a *plist.Array, pkgver string) bool {
	for i, o := range a.Items() {
		if d, _ := o.(*plist.Dict); d.Str("pkgver") == pkgver {
			return a.Remove(i)
		}
	}
	return false
}

// transactionStore is xbps_transaction_store(): add a copy of pkgrd to
// the transaction's packages, unless the same or a newer version of the
// package is there already; an older one is replaced.
func (h *Handle) transactionStore(pkgs *plist.Array, pkgrd *plist.Dict, autoinst bool) bool {
	pkgver, ok := pkgrd.GetString("pkgver")
	if !ok {
		return false
	}
	pkgname, ok := pkgrd.GetString("pkgname")
	if !ok {
		return false
	}
	if d := FindPkgInArray(pkgs, pkgname, 0); d != nil {
		curpkgver, ok := d.GetString("pkgver")
		if !ok {
			return false
		}
		if rv := Cmpver(pkgver, curpkgver); rv == 0 || rv == -1 {
			return true
		}
		if !removePkgFromArrayByPkgver(pkgs, curpkgver) {
			return false
		}
		// A package asked for that has had its turn in
		// TransactionPrepare is in the array a second time, behind
		// its dependencies. That entry goes too: left there, the
		// next lookup by name finds it and not the version that
		// replaced it, and a still newer one replaces the leftover.
		for removePkgFromArrayByPkgver(pkgs, curpkgver) {
		}
		Dbgf("[trans] replaced %s with %s\n", curpkgver, pkgver)
	}
	pkgd := pkgrd.Copy()
	if autoinst {
		pkgd.SetBool("automatic-install", true)
	}
	// A package replaces itself, so that virtual packages are always
	// replaced. The array is the one of pkgrd, as upstream: the copy
	// is shallow.
	replaces := pkgd.GetArray("replaces")
	if replaces == nil {
		replaces = plist.NewArray()
	}
	replaces.AddString(pkgname + ">=0")
	pkgd.Set("replaces", replaces)
	pkgs.Add(pkgd)

	repo := pkgd.Str("repository")
	h.setCbState(CbStateTransAddpkg, 0, pkgver, "Found %s in repository %s", pkgver, repo)
	auto := ""
	if autoinst {
		auto = " as automatic install"
	}
	Dbgf("[trans] `%s' stored%s (%s)\n", pkgver, auto, repo)
	return true
}

// pkgStateInstalled is xbps_pkg_state_installed().
func (h *Handle) pkgStateInstalled(pkg string) (State, syscall.Errno) {
	pkgd := h.PkgdbGetPkg(pkg)
	if pkgd == nil {
		return 0, syscall.ENOENT
	}
	st := PkgState(pkgd)
	if st == 0 {
		return 0, syscall.EINVAL
	}
	return st, 0
}

// transFindPkg is trans_find_pkg(): find the package to install,
// update or reinstall for pkg and store it in the transaction. EEXIST
// means there is nothing newer, ENOENT that no repository has it.
func (h *Handle) transFindPkg(pkg string, force bool) int {
	var pkgPkgdb, pkgRepod, vpkgPkgdb *plist.Dict
	var ttype TransType

	// Is it installed?
	key := pkg
	if name, ok := PkgName(pkg); ok {
		key = name
	}
	if pkgPkgdb = h.PkgdbGetPkg(key); pkgPkgdb == nil {
		vpkgPkgdb = h.PkgdbGetVirtualpkg(key)
	}
	if h.Flags&FlagDownloadOnly != 0 {
		pkgPkgdb = nil
		ttype = TransDownload
	}
	if vpkgPkgdb != nil {
		// A virtual package is installed: it is kept unless the pool
		// has a real package of that name.
		pkgRepod, _ = h.RpoolGetPkg(pkg)
		if pkgRepod == nil {
			pkgPkgdb = vpkgPkgdb
			name, ok := pkgPkgdb.GetString("pkgname")
			if !ok {
				Errorf("missing `pkgname` property\n")
				return int(syscall.EINVAL)
			}
			pkg = name
		}
	}
	if pkgPkgdb != nil {
		if force {
			ttype = TransReinstall
		} else {
			ttype = TransUpdate
		}
		if pkgPkgdb.Get("repolock") != nil {
			// The update comes from the repository it was installed
			// from, or not at all.
			repo := h.rpoolReggetRepo(pkgPkgdb.Str("repository"))
			if repo == nil {
				return int(syscall.ENOENT)
			}
			pkgRepod, _ = repo.GetPkg(pkg)
		} else {
			pkgRepod, _ = h.RpoolGetPkg(pkg)
		}
	} else {
		ttype = TransInstall
		if pkgRepod, _ = h.RpoolGetPkg(pkg); pkgRepod == nil {
			pkgRepod, _ = h.RpoolGetVirtualpkg(pkg)
		}
	}
	if pkgRepod == nil {
		return int(syscall.ENOENT)
	}
	repopkgver := pkgRepod.Str("pkgver")
	switch ttype {
	case TransUpdate:
		instpkgver := pkgPkgdb.Str("pkgver")
		if Cmpver(repopkgver, instpkgver) <= 0 && !PkgReverts(pkgRepod, instpkgver) {
			Dbgf("[rpool] Skipping `%s' (installed: %s) from repository `%s'\n",
				repopkgver, instpkgver, pkgRepod.Str("repository"))
			return int(syscall.EEXIST)
		}
	case TransReinstall:
		// A reinstall of something the repositories have newer is an
		// update.
		if Cmpver(repopkgver, pkgPkgdb.Str("pkgver")) == 1 {
			ttype = TransUpdate
		}
	}
	if pkgPkgdb != nil {
		// What the user decided about the installed package stays.
		for _, k := range []string{"automatic-install", "hold", "repolock"} {
			if obj := pkgPkgdb.Get(k); obj != nil {
				pkgRepod.Set(k, obj)
			}
		}
	}
	h.transactionInit()
	pkgs := h.transd.GetArray("packages")
	if ttype == TransUpdate && FindPkgInArray(pkgs, repopkgver, 0) != nil {
		Dbgf("[update] `%s' already queued in transaction.\n", repopkgver)
		return int(syscall.EEXIST)
	}
	pkgname, ok := pkgRepod.GetString("pkgname")
	if !ok {
		Errorf("missing `pkgname` property\n")
		return int(syscall.EINVAL)
	}
	// The package enters the transaction in the state it is in.
	state, rv := h.pkgStateInstalled(pkgname)
	if rv != 0 {
		if rv != syscall.ENOENT {
			return int(rv)
		}
		state = StateNotInstalled
	}
	if !SetPkgState(pkgRepod, state) {
		return int(syscall.EINVAL)
	}
	if state == StateNotInstalled {
		ttype = TransInstall
	}
	if !force && pkgRepod.Get("hold") != nil {
		ttype = TransHold
	}
	if !TransactionPkgTypeSet(pkgRepod, ttype) {
		return int(syscall.EINVAL)
	}
	autoinst := ttype == TransInstall && h.Flags&FlagInstallAuto != 0
	if !h.transactionStore(pkgs, pkgRepod, autoinst) {
		return int(syscall.EINVAL)
	}
	return 0
}

// noUpdate reports whether rv of transFindPkg means "nothing to do for
// this one", which is not an error when looking for updates.
func noUpdate(rv int) bool {
	return rv == int(syscall.ENOENT) || rv == int(syscall.EEXIST) || rv == int(syscall.ENODEV)
}

// autoupdate is xbps_autoupdate(): 1 when the xbps package itself has
// an update, which then goes first and alone, with the packages that
// depend on it; 0 when not; -1 on error.
func (h *Handle) autoupdate() int {
	pkgd := h.PkgdbGetPkg("xbps")
	if pkgd == nil {
		if pkgd = h.PkgdbGetVirtualpkg("xbps"); pkgd == nil {
			return 0
		}
	}
	if _, ok := pkgd.GetString("pkgver"); !ok {
		return int(syscall.EINVAL)
	}
	pkgname, ok := pkgd.GetString("pkgname")
	if !ok {
		return int(syscall.EINVAL)
	}
	rv := h.transFindPkg(pkgname, false)
	Dbgf("xbps_autoupdate: trans_find_pkg xbps: %d\n", rv)
	if rv == 0 {
		if h.Flags&FlagDownloadOnly != 0 {
			return 0
		}
		for _, curpkgver := range h.PkgdbGetPkgRevdeps("xbps").Strings() {
			Dbgf("xbps_autoupdate: processing revdep %s\n", curpkgver)
			curpkgn, _ := PkgName(curpkgver)
			rv = h.transFindPkg(curpkgn, false)
			Dbgf("xbps_autoupdate: trans_find_pkg revdep %s: %d\n", curpkgver, rv)
			if rv != 0 && !noUpdate(rv) {
				return -1
			}
		}
		// Other packages of the root may be broken by this update;
		// the full update that follows repairs them.
		h.Flags |= FlagForceRemoveRevdeps
		return 1
	}
	if noUpdate(rv) {
		return 0
	}
	return -1
}

// TransactionUpdatePackages is xbps_transaction_update_packages(): put
// every installed package that has an update in the transaction. EBUSY
// means xbps itself must be updated first, EEXIST that there is nothing
// to update.
func (h *Handle) TransactionUpdatePackages() int {
	switch h.autoupdate() {
	case 1:
		return int(syscall.EBUSY)
	case -1:
		return int(syscall.EINVAL)
	}
	if h.pkgdb == nil {
		// It cannot be read: that is not "everything is up to date".
		return int(h.pkgdbRv)
	}
	newpkgFound := false
	rv := 0
	for _, key := range h.pkgdb.Keys() {
		pkgver, ok := h.pkgdb.GetDict(key).GetString("pkgver")
		if !ok {
			continue
		}
		pkgname, ok := PkgName(pkgver)
		if !ok {
			rv = int(syscall.EINVAL)
			break
		}
		rv = h.transFindPkg(pkgname, false)
		Dbgf("xbps_transaction_update_packages: trans_find_pkg %s: %d\n", pkgver, rv)
		if rv == 0 {
			newpkgFound = true
		} else if noUpdate(rv) {
			rv = 0
		}
	}
	if !newpkgFound {
		return int(syscall.EEXIST)
	}
	return rv
}

// transUpdateOrInstall is the common body of
// xbps_transaction_update_pkg() and xbps_transaction_install_pkg().
func (h *Handle) transUpdateOrInstall(fn, pkg string, force bool) int {
	rv := h.autoupdate()
	if fn == "xbps_transaction_update_pkg" {
		Dbgf("%s: xbps_autoupdate %d\n", fn, rv)
	}
	switch rv {
	case 1:
		// Only xbps itself may be updated now.
		if pkg != "xbps" {
			return int(syscall.EBUSY)
		}
		return 0
	case -1:
		return int(syscall.EINVAL)
	}
	// The packages that depend on it are updated with it.
	rdeps := h.PkgdbGetPkgRevdeps(pkg)
	if h.Flags&FlagDownloadOnly != 0 {
		rdeps = nil
	}
	for _, pkgver := range rdeps.Strings() {
		pkgname, _ := PkgName(pkgver)
		rv = h.transFindPkg(pkgname, false)
		Dbgf("%s: trans_find_pkg %s: %d\n", fn, pkgver, rv)
		if rv != 0 && !noUpdate(rv) {
			return rv
		}
	}
	rv = h.transFindPkg(pkg, force)
	Dbgf("%s: trans_find_pkg %s: %d\n", fn, pkg, rv)
	return rv
}

// TransactionUpdatePkg is xbps_transaction_update_pkg().
func (h *Handle) TransactionUpdatePkg(pkg string, force bool) int {
	return h.transUpdateOrInstall("xbps_transaction_update_pkg", pkg, force)
}

// TransactionInstallPkg is xbps_transaction_install_pkg().
func (h *Handle) TransactionInstallPkg(pkg string, force bool) int {
	return h.transUpdateOrInstall("xbps_transaction_install_pkg", pkg, force)
}

// TransactionRemovePkg is xbps_transaction_remove_pkg(): put the
// removal of an installed package in the transaction and, with
// recursive, of the packages nothing would need any more.
func (h *Handle) TransactionRemovePkg(pkgname string, recursive bool) int {
	pkgd := h.PkgdbGetPkg(pkgname)
	if pkgd == nil {
		return int(syscall.ENOENT)
	}
	h.transactionInit()
	pkgs := h.transd.GetArray("packages")
	if !recursive {
		TransactionPkgTypeSet(pkgd, TransRemove)
		if !h.transactionStore(pkgs, pkgd, false) {
			return int(syscall.EINVAL)
		}
		return 0
	}
	user := plist.NewArray()
	user.AddString(pkgname)
	orphans := h.FindPkgOrphans(user)
	if orphans == nil {
		return int(syscall.EINVAL)
	}
	for _, o := range orphans.Items() {
		obj, _ := o.(*plist.Dict)
		TransactionPkgTypeSet(obj, TransRemove)
		if !h.transactionStore(pkgs, obj, false) {
			return int(syscall.EINVAL)
		}
	}
	return 0
}

// TransactionAutoremovePkgs is xbps_transaction_autoremove_pkgs(): put
// the removal of every orphan in the transaction. Without orphans there
// is no transaction.
func (h *Handle) TransactionAutoremovePkgs() int {
	orphans := h.FindPkgOrphans(nil)
	if h.pkgdb == nil {
		// It cannot be read: that is not "there are none".
		return int(h.pkgdbRv)
	}
	if orphans.Len() == 0 {
		return 0
	}
	h.transactionInit()
	pkgs := h.transd.GetArray("packages")
	for _, o := range orphans.Items() {
		obj, _ := o.(*plist.Dict)
		TransactionPkgTypeSet(obj, TransRemove)
		if !h.transactionStore(pkgs, obj, false) {
			return int(syscall.EINVAL)
		}
	}
	return 0
}
