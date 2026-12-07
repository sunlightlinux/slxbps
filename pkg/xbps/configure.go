package xbps

import (
	"strconv"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// cStrerror is strerror() of a value that is an errno, an exit status
// used as one, or -1.
func cStrerror(rv int) string {
	if rv < 0 {
		return "Unknown error " + strconv.Itoa(rv)
	}
	return Strerror(syscall.Errno(rv))
}

// ConfigurePackages is xbps_configure_packages(): configure every
// package in the database, but those in ignpkgs, named by package name
// or by exact version. It stops at the first that fails.
func (h *Handle) ConfigurePackages(ignpkgs *plist.Array) int {
	if rv := h.PkgdbInit(); rv != 0 {
		return int(rv)
	}
	rv := 0
	for _, key := range h.pkgdb.Keys() {
		pkgver, ok := h.pkgdb.GetDict(key).GetString("pkgver")
		if !ok {
			continue
		}
		if ignpkgs.Len() != 0 && (MatchStringInArray(ignpkgs, pkgver) || MatchPkgverInArray(ignpkgs, pkgver)) {
			Dbgf("xbps_configure_packages: ignoring pkg %s\n", pkgver)
			continue
		}
		if rv = h.ConfigurePkg(pkgver, true, false); rv != 0 {
			Dbgf("xbps_configure_packages: failed to configure %s: %s\n", pkgver, cStrerror(rv))
			break
		}
	}
	return rv
}

// ConfigurePkg is xbps_configure_pkg(): run the post action of the
// package's INSTALL script and mark the package installed. With
// checkState, a package that is already installed is left alone unless
// FlagForceConfigure is set, and one that is neither installed nor
// unpacked is refused. It returns 0, an errno, or what the script
// exited with.
func (h *Handle) ConfigurePkg(pkgver string, checkState, update bool) int {
	p := pkgver
	if name, ok := PkgName(pkgver); ok {
		p = name
	}
	pkgd := h.PkgdbGetPkg(p)
	if pkgd == nil {
		Dbgf("[configure] cannot find %s (%s) in pkgdb\n", p, pkgver)
		return int(syscall.ENOENT)
	}
	state := PkgState(pkgd)
	rv := 0
	if state == 0 {
		rv = int(syscall.EINVAL)
	}
	Dbgf("%s: state %d rv %d\n", pkgver, state, rv)
	if rv != 0 {
		Dbgf("%s: [configure] failed to get pkg state: %s\n", pkgver, cStrerror(rv))
		return int(syscall.EINVAL)
	}
	if checkState {
		if state == StateInstalled {
			if h.Flags&FlagForceConfigure == 0 {
				return 0
			}
		} else if state != StateUnpacked {
			return int(syscall.EINVAL)
		}
	}
	old := syscall.Umask(0o22)
	defer syscall.Umask(old)
	h.setCbState(CbStateConfigure, 0, pkgver, "")
	if rv = h.PkgExecScript(pkgd, "install-script", "post", update); rv != 0 {
		h.setCbState(CbStateConfigureFail, rv, pkgver,
			"%s: [configure] INSTALL script failed to execute the post ACTION: %s", pkgver, cStrerror(rv))
		return rv
	}
	if !SetPkgState(pkgd, StateInstalled) {
		h.setCbState(CbStateConfigureFail, int(syscall.EINVAL), pkgver,
			"%s: [configure] failed to set state to installed: %s", pkgver, cStrerror(int(syscall.EINVAL)))
		return int(syscall.EINVAL)
	}
	h.setCbState(CbStateConfigureDone, 0, pkgver, "")
	return 0
}
