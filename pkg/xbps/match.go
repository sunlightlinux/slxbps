package xbps

import "github.com/sunlightlinux/slxbps/pkg/plist"

// Array matching helpers ported from lib/plist_match.c. The early
// "break" on an entry that is not a pkgver is upstream behaviour: the
// scan stops, it does not skip.

// MatchStringInArray reports whether a contains the string s.
func MatchStringInArray(a *plist.Array, s string) bool {
	for _, o := range a.Items() {
		if v, ok := o.(plist.String); ok && string(v) == s {
			return true
		}
	}
	return false
}

// MatchPkgnameInArray reports whether a (of pkgvers) contains a package
// named pkgname.
func MatchPkgnameInArray(a *plist.Array, pkgname string) bool {
	for _, o := range a.Items() {
		v, _ := o.(plist.String)
		n, ok := PkgName(string(v))
		if !ok {
			break
		}
		if n == pkgname {
			return true
		}
	}
	return false
}

// MatchPkgverInArray reports whether a (of pkgnames) contains the name
// of pkgver.
func MatchPkgverInArray(a *plist.Array, pkgver string) bool {
	n, ok := PkgName(pkgver)
	if !ok {
		return false
	}
	for _, o := range a.Items() {
		if v, _ := o.(plist.String); string(v) == n {
			return true
		}
	}
	return false
}

// MatchPkgpatternInArray reports whether any pkgver in a matches pattern.
func MatchPkgpatternInArray(a *plist.Array, pattern string) bool {
	for _, o := range a.Items() {
		v, _ := o.(plist.String)
		if patternMatches(string(v), pattern) {
			return true
		}
	}
	return false
}

// MatchPkgdepInArray reports whether pkgver matches any pattern in a.
func MatchPkgdepInArray(a *plist.Array, pkgver string) bool {
	for _, o := range a.Items() {
		v, _ := o.(plist.String)
		if patternMatches(pkgver, string(v)) {
			return true
		}
	}
	return false
}

// MatchVirtualPkgInArray matches s (pattern, pkgver or pkgname) against
// an array of provided virtual pkgvers.
func MatchVirtualPkgInArray(a *plist.Array, s string) bool {
	switch {
	case IsPattern(s):
		return MatchPkgdepInArray(a, s) || MatchPkgpatternInArray(a, s)
	case IsPkgver(s):
		return MatchStringInArray(a, s)
	default:
		return MatchPkgnameInArray(a, s)
	}
}

// MatchVirtualPkgInDict matches s against the "provides" of a package
// dictionary.
func MatchVirtualPkgInDict(d *plist.Dict, s string) bool {
	if p := d.GetArray("provides"); p != nil {
		return MatchVirtualPkgInArray(p, s)
	}
	return false
}

// MatchAnyVirtualpkgInRundeps reports whether any provided vpkg
// satisfies any of the run-time dependency patterns.
func MatchAnyVirtualpkgInRundeps(rundeps, provides *plist.Array) bool {
	for _, p := range provides.Strings() {
		for _, dep := range rundeps.Strings() {
			if patternMatches(p, dep) {
				return true
			}
		}
	}
	return false
}
