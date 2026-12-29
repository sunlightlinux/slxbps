package main

import (
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// manager is the name of the installed package that is the package
// manager, the one XBPS wants updated before anything else: xbps, or,
// where that is not installed, the package that provides it, as slxbps
// does. It is found as xbps-install finds it. Empty when there is none.
func (e *env) manager() string {
	h, err := e.database()
	if err != nil {
		return ""
	}
	d := h.PkgdbGetPkg("xbps")
	if d == nil {
		if d = h.PkgdbGetVirtualpkg("xbps"); d == nil {
			return ""
		}
	}
	name, _ := d.GetString("pkgname")
	if name == "" {
		pkgver, _ := d.GetString("pkgver")
		name, _ = xbps.PkgName(pkgver)
	}
	return name
}

// managerUpdate says whether the package manager, the package of that
// name, has an update that a run of xbps-install with args would be
// stopped for. The question is asked of a dry run for "xbps", the one
// name XBPS updates it by, whatever the package is called. What else
// that says, "is up to date" or that another package manager would come
// in its place, is no update of it. The status is that of the dry run.
func (e *env) managerUpdate(name string, args []string) (bool, int) {
	var out both
	rv := e.run("xbps-install", append(selfUpdateArgs(e, args), "-n", "xbps"), &out)
	for _, l := range strings.Split(out.String(), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == "update" {
			if n, _ := xbps.PkgName(f[0]); n == name {
				return true, rv
			}
		}
	}
	return false, rv
}

// planUpdates says whether lines, the plan of a dry run, have an update
// of the package of that name.
func planUpdates(lines [][]string, name string) bool {
	return name != "" && slices.ContainsFunc(lines, func(f []string) bool {
		n, _ := xbps.PkgName(f[0])
		return n == name && f[1] == "update"
	})
}

// managerByName is pkgs, the packages an upgrade is asked for, with the
// installed package manager in the place of "xbps" where it has another
// name. Asked to update "xbps", XBPS installs the package of that name
// in the place of a manager that is up to date: that is another package
// manager and no upgrade.
//
// A dry run for the manager alone is the exception: XBPS does not plan
// its update but under the name "xbps".
func (e *env) managerByName(pkgs []string) []string {
	if len(pkgs) == 0 {
		return pkgs
	}
	name := e.manager()
	if name == "" || name == "xbps" {
		return pkgs
	}
	var named []string
	for _, p := range pkgs {
		if p == "xbps" {
			p = name
		}
		if p != name || !slices.Contains(named, p) {
			named = append(named, p)
		}
	}
	if e.opts.has("dry-run") && len(named) == 1 && named[0] == name {
		if has, _ := e.managerUpdate(name, upgradeArgs(e, nil, false)); has {
			return []string{"xbps"}
		}
	}
	return named
}
