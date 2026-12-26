package xbps

import (
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Package lookup in dictionaries and arrays, ported from
// lib/plist_find.c.

// TransType is xbps_trans_type_t.
type TransType uint8

const (
	TransUnknown TransType = iota
	TransInstall
	TransReinstall
	TransUpdate
	TransConfigure
	TransRemove
	TransHold
	TransDownload
)

// TransactionPkgType is xbps_transaction_pkg_type().
func TransactionPkgType(pkgd *plist.Dict) TransType {
	n, ok := pkgd.GetNumber("transaction")
	if !ok {
		return TransUnknown
	}
	return TransType(n.Uint64())
}

func getPkgInArray(a *plist.Array, str string, tt TransType, virtual bool) *plist.Dict {
	var obj *plist.Dict
	found := false
	for _, o := range a.Items() {
		obj, _ = o.(*plist.Dict)
		pkgver := obj.Str("pkgver")
		if virtual {
			if found = MatchVirtualPkgInDict(obj, str); found {
				break
			}
		} else if IsPattern(str) {
			if patternMatches(pkgver, str) {
				found = true
				break
			}
		} else if IsPkgver(str) {
			if str == pkgver {
				found = true
				break
			}
		} else {
			if n, _ := PkgName(pkgver); n == str {
				found = true
				break
			}
		}
	}
	if found && tt != 0 && TransactionPkgType(obj) != tt {
		found = false
	}
	if !found {
		return nil
	}
	return obj
}

// FindPkgInArray is xbps_find_pkg_in_array(): find a package dictionary
// by pattern, pkgver or name, optionally restricted to a transaction
// type.
func FindPkgInArray(a *plist.Array, s string, tt TransType) *plist.Dict {
	return getPkgInArray(a, s, tt, false)
}

// FindVirtualpkgInArray is xbps_find_virtualpkg_in_array().
func (h *Handle) FindVirtualpkgInArray(a *plist.Array, s string, tt TransType) *plist.Dict {
	if vpkg := h.vpkgUserConf(s); vpkg != "" {
		if d := getPkgInArray(a, vpkg, tt, true); d != nil {
			return d
		}
	}
	return getPkgInArray(a, s, tt, true)
}

func matchPkgByPkgver(repod *plist.Dict, p string) (*plist.Dict, syscall.Errno) {
	name, ok := PkgName(p)
	if !ok {
		Errorf("invalid pkgver: %s\n", p)
		return nil, syscall.EINVAL
	}
	d := repod.GetDict(name)
	if d == nil {
		return nil, syscall.ENOENT
	}
	pkgver, ok := d.GetString("pkgver")
	if !ok {
		Errorf("missing `pkgver` property\n")
		return nil, syscall.EINVAL
	}
	if pkgver != p {
		return nil, syscall.ENOENT
	}
	return d, 0
}

func matchPkgByPattern(repod *plist.Dict, p string) (*plist.Dict, syscall.Errno) {
	name, ok := PkgPatternName(p)
	if !ok {
		if _, ok := PkgName(p); ok {
			return matchPkgByPkgver(repod, p)
		}
		Errorf("invalid pkgpattern: %s\n", p)
		return nil, syscall.EINVAL
	}
	d := repod.GetDict(name)
	if d == nil {
		return nil, syscall.ENOENT
	}
	pkgver, ok := d.GetString("pkgver")
	if !ok {
		Errorf("missing `pkgver` property`\n")
		return nil, syscall.EINVAL
	}
	if !patternMatches(pkgver, p) {
		return nil, syscall.ENOENT
	}
	return d, 0
}

// VpkgConfigured says whether the virtual-package map has a provider
// of the virtual package name: one that "virtualpkg=NAME:PKG" names,
// or an installed package provides. It is that map that
// FindVirtualpkgInDict looks up first, before the packages' provides.
// Not of upstream: for a caller that skips that search when nothing
// could be found.
func (h *Handle) VpkgConfigured(name string) bool {
	return h.vpkgd.GetDict(name) != nil
}

// vpkgUserConf is vpkg_user_conf(): the package the virtual-package
// map names as provider of vpkg, or "".
func (h *Handle) vpkgUserConf(vpkg string) string {
	const (
		byPattern = iota
		byPkgver
		byName
	)
	var match int
	var pkgname, namebuf string
	if n, ok := PkgPatternName(vpkg); ok {
		match, pkgname, namebuf = byPattern, n, n
	} else if n, ok := PkgName(vpkg); ok {
		match, pkgname, namebuf = byPkgver, n, n
	} else {
		match, pkgname = byName, vpkg
	}
	_ = namebuf

	providers := h.vpkgd.GetDict(pkgname)
	if providers == nil {
		return ""
	}
	for _, vpkgConf := range providers.Keys() {
		pkg := providers.Str(vpkgConf)
		// Upstream reuses one buffer for the name of the entry; the
		// PKGVER case below compares that buffer with the name
		// derived from it, which is always equal when the entry is a
		// pkgver and compares "" with the bare name otherwise.
		buf := ""
		vpkgname := vpkgConf
		if IsPkgver(vpkgConf) {
			n, _ := PkgName(vpkgConf)
			buf, vpkgname = n, n
		}
		switch match {
		case byPattern:
			if IsPkgver(vpkgConf) {
				if !patternMatches(vpkgConf, vpkg) {
					continue
				}
			} else {
				Warnf("invalid: %s\n", vpkgConf)
			}
		case byPkgver:
			if buf != vpkgname {
				continue
			}
		case byName:
			if vpkg != vpkgname {
				continue
			}
		}
		Dbgf("%s: vpkg_conf %s pkg %s vpkgname %s\n", "vpkg_user_conf", vpkgConf, pkg, vpkgname)
		return pkg
	}
	return ""
}

func findByKind(d *plist.Dict, s string) (*plist.Dict, syscall.Errno) {
	switch {
	case IsPattern(s):
		return matchPkgByPattern(d, s)
	case IsPkgver(s):
		return matchPkgByPkgver(d, s)
	}
	if v := d.GetDict(s); v != nil {
		return v, 0
	}
	return nil, syscall.ENOENT
}

// FindVirtualpkgInConf is xbps_find_virtualpkg_in_conf(): resolve pkg
// through the virtualpkg= settings of xbps.d only.
func (h *Handle) FindVirtualpkgInConf(d *plist.Dict, pkg string) (*plist.Dict, syscall.Errno) {
	providers := h.vpkgdConf.GetDict(pkg)
	if providers == nil {
		return nil, 0
	}
	for _, vpkgConf := range providers.Keys() {
		cur := providers.Str(vpkgConf)
		vpkgname := vpkgConf
		if IsPkgver(vpkgConf) {
			vpkgname, _ = PkgName(vpkgConf)
		}
		if IsPattern(pkg) {
			if IsPkgver(vpkgConf) {
				if !patternMatches(vpkgConf, pkg) {
					continue
				}
			} else {
				// Upstream formats "<name>-999999_1" into one
				// buffer and matches another, uninitialised one;
				// the intent is clearly to match the former.
				if !patternMatches(vpkgConf+"-999999_1", pkg) {
					continue
				}
			}
		} else if IsPkgver(pkg) {
			if n, _ := PkgName(pkg); n != vpkgname {
				continue
			}
		} else if pkg != vpkgname {
			continue
		}
		Dbgf("%s: found: %s %s %s\n", "xbps_find_virtualpkg_in_conf", vpkgConf, cur, vpkgname)
		return findByKind(d, cur)
	}
	return nil, 0
}

// FindVirtualpkgInDict is xbps_find_virtualpkg_in_dict(): the
// configured provider first, otherwise the first package (in key order)
// whose "provides" satisfies pkg.
func (h *Handle) FindVirtualpkgInDict(d *plist.Dict, pkg string) *plist.Dict {
	if vpkg := h.vpkgUserConf(pkg); vpkg != "" {
		if pkgd, _ := findByKind(d, vpkg); pkgd != nil {
			return pkgd
		}
	}
	for _, o := range d.All() {
		pkgd, _ := o.(*plist.Dict)
		if pkgd != nil && MatchVirtualPkgInDict(pkgd, pkg) {
			return pkgd
		}
	}
	return nil
}

// FindPkgInDict is xbps_find_pkg_in_dict(): look a real package up by
// pattern, pkgver or name in a name-keyed dictionary.
func FindPkgInDict(d *plist.Dict, pkg string) (*plist.Dict, syscall.Errno) {
	return findByKind(d, pkg)
}
