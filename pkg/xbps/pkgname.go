package xbps

import (
	"strings"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
)

// NameSize is XBPS_NAME_SIZE: the buffer libxbps copies package names
// into. A name of NameSize bytes or more does not fit and is treated as
// invalid everywhere, which is part of the observable behaviour (such a
// pkgver is "not a pkgver"), so the limit is kept.
const NameSize = 64

// isRevision accepts digits and underscores, so that
// "perl-Digest-1.17_01_1" is a valid pkgver.
func isRevision(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isdigit(s[i]) && s[i] != '_' {
			return false
		}
	}
	return true
}

// splitPkgver finds the "-version_revision" tail of a pkgver. It
// returns the index of the last '-' and the index of the first '_'
// after the first digit of the version, or ok=false when pkg is not a
// pkgver. This is the scan shared by xbps_pkg_name(), xbps_pkg_version()
// and xbps_pkg_revision().
func splitPkgver(pkg string) (dash, under int, ok bool) {
	dash = strings.LastIndexByte(pkg, '-')
	if dash < 0 {
		return 0, 0, false
	}
	p := pkg[dash+1:]
	for i := 0; i < len(p); i++ {
		if p[i] == '_' {
			break
		}
		if isdigit(p[i]) {
			if r := strings.IndexByte(p[i+1:], '_'); r >= 0 {
				r += i + 1
				if !isRevision(p[r+1:]) {
					break
				}
				return dash, dash + 1 + r, true
			}
		}
	}
	return 0, 0, false
}

// PkgVersion returns the "version_revision" part of a pkgver, like
// xbps_pkg_version(); ok is false when pkg is not a valid pkgver.
func PkgVersion(pkg string) (string, bool) {
	dash, _, ok := splitPkgver(pkg)
	if !ok {
		return "", false
	}
	return pkg[dash+1:], true
}

// PkgRevision returns the revision of a pkgver, like xbps_pkg_revision().
func PkgRevision(pkg string) (string, bool) {
	_, _, ok := splitPkgver(pkg)
	if !ok {
		return "", false
	}
	return pkg[strings.LastIndexByte(pkg, '_')+1:], true
}

// PkgName returns the name part of a pkgver, like xbps_pkg_name() with
// an XBPS_NAME_SIZE buffer.
func PkgName(pkg string) (string, bool) {
	dash, _, ok := splitPkgver(pkg)
	if !ok || dash+1 > NameSize {
		return "", false
	}
	return pkg[:dash], true
}

// indexPatternChar returns the place of the first character of a
// pattern, ">", "<" or a glob's, or -1. A search asks it of every
// package of an index: strings.IndexAny would make its table each time.
func indexPatternChar(s string) int {
	for i := 0; i < len(s); i++ {
		if patternChar[s[i]] {
			return i
		}
	}
	return -1
}

var patternChar = [256]bool{'>': true, '<': true, '*': true, '?': true, '[': true, ']': true}

// PkgPatternName returns the name part of a package pattern
// ("foo>=1.0", "foo-[0-9]*"), like xbps_pkgpattern_name().
func PkgPatternName(pattern string) (string, bool) {
	i := indexPatternChar(pattern)
	if i <= 0 {
		// No operator, or nothing before it.
		return "", false
	}
	n := i
	if pattern[i-1] == '-' {
		n--
	}
	if n+1 > NameSize {
		return "", false
	}
	return pattern[:n], true
}

// PkgPatternVersion returns the pattern from its first operator or glob
// character on, like xbps_pkgpattern_version().
func PkgPatternVersion(pattern string) (string, bool) {
	i := indexPatternChar(pattern)
	if i < 0 {
		return "", false
	}
	return pattern[i:], true
}

// IsPattern reports whether s contains a pattern character, i.e.
// xbps_pkgpattern_version(s) != NULL.
func IsPattern(s string) bool { return indexPatternChar(s) >= 0 }

// IsPkgver reports whether s is a valid pkgver, i.e.
// xbps_pkg_version(s) != NULL.
func IsPkgver(s string) bool {
	_, _, ok := splitPkgver(s)
	return ok
}

// AnyName returns the package name from a pattern or a pkgver, trying
// the pattern form first, which is the pairing libxbps uses everywhere.
func AnyName(s string) (string, bool) {
	if n, ok := PkgPatternName(s); ok {
		return n, true
	}
	return PkgName(s)
}

func binpkgStem(path string) (stem string, dot int, ok bool) {
	f := path
	if i := strings.LastIndexByte(f, '/'); i >= 0 {
		f = f[i+1:]
	}
	if len(f) < 5 { // ".xbps"
		return "", 0, false
	}
	f = f[:len(f)-5]
	dot = strings.LastIndexByte(f, '.')
	if dot < 0 {
		return "", 0, false
	}
	return f, dot, true
}

// BinpkgPkgver returns the pkgver encoded in a binary package file name
// ("foo-1.0_1.x86_64.xbps"), like xbps_binpkg_pkgver(). The ".xbps"
// suffix itself is not checked, only its length, as upstream.
func BinpkgPkgver(path string) (string, bool) {
	stem, dot, ok := binpkgStem(path)
	if !ok {
		return "", false
	}
	pkgver := stem[:dot]
	if !IsPkgver(pkgver) {
		return "", false
	}
	return pkgver, true
}

// BinpkgArch returns the architecture encoded in a binary package file
// name, like xbps_binpkg_arch().
func BinpkgArch(path string) (string, bool) {
	stem, dot, ok := binpkgStem(path)
	if !ok {
		return "", false
	}
	return stem[dot+1:], true
}

// PkgPatternMatch matches a pkgver against a pattern: exact string,
// relational ("foo>=1.0", "foo>=1<2") or shell glob. It returns 1 on
// match, 0 on no match and -1 on error, like xbps_pkgpattern_match().
func PkgPatternMatch(pkg, pattern string) int {
	if pattern == pkg {
		return 1
	}
	if i := indexRelation(pattern); i >= 0 {
		// Most dependencies are asked about another package than
		// theirs: its name does not end there.
		if i >= len(pkg) || pkg[i] != '-' {
			return 0
		}
		return deweyMatch(pattern, pkg)
	}
	// What is left of the characters of a pattern are a glob's.
	if indexPatternChar(pattern) >= 0 {
		if fnmatch.Match(pattern, pkg, fnmatch.Period) {
			return 1
		}
	}
	return 0
}

// patternMatches is the boolean view C code takes of
// xbps_pkgpattern_match(): any non-zero result, the -1 error included,
// counts as a match.
func patternMatches(pkg, pattern string) bool {
	return PkgPatternMatch(pkg, pattern) != 0
}

// IsRemote reports whether uri names a remote repository, like
// xbps_repository_is_remote().
func IsRemote(uri string) bool {
	return strings.HasPrefix(uri, "http://") ||
		strings.HasPrefix(uri, "https://") ||
		strings.HasPrefix(uri, "ftp://")
}
