package xbps

import "strings"

// Version comparison, ported from lib/external/dewey.c (NetBSD pkg_install
// "dewey" numbers with the xbps "_revision" suffix).
//
// A version string becomes a vector of ints plus a revision. Digits are
// a number; "alpha", "beta", "pre"/"rc" and "pl"/"." are the modifiers
// -3, -2, -1 and 0; any other letter is 0 followed by its 1-based
// position in the alphabet; "_N" sets the revision; everything else is
// skipped. Missing trailing components compare as 0.

const (
	deweyLT = iota
	deweyLE
	deweyEQ
	deweyGE
	deweyGT
	deweyNE
)

type deweyTest struct {
	s  string
	op int
}

var deweyTests = []deweyTest{
	{"<=", deweyLE},
	{"<", deweyLT},
	{">=", deweyGE},
	{">", deweyGT},
	{"==", deweyEQ},
	{"!=", deweyNE},
}

var deweyModifiers = []struct {
	s string
	v int32
}{
	{"alpha", -3},
	{"beta", -2},
	{"pre", -1},
	{"rc", -1},
	{"pl", 0},
	{".", 0},
}

// pkgPatternMax is PKG_PATTERN_MAX: the buffer the lower bound of a
// "pkg>=1<2" range is copied into.
const pkgPatternMax = 1024

type deweyVer struct {
	v        []int32
	revision int32
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func isdigit(c byte) bool { return c >= '0' && c <= '9' }
func isalpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// mkversion reads s; the numbers are appended to buf.
func mkversion(s string, buf []int32) deweyVer {
	d := deweyVer{v: buf}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case isdigit(c):
			// int arithmetic as in C: wraps on absurdly long
			// digit runs instead of failing.
			var n int32
			for ; i < len(s) && isdigit(s[i]); i++ {
				n = n*10 + int32(s[i]-'0')
			}
			d.v = append(d.v, n)
			continue
		}
		matched := false
		for _, m := range deweyModifiers {
			if hasPrefixFold(s[i:], m.s) {
				d.v = append(d.v, m.v)
				i += len(m.s)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if c == '_' {
			var n int32
			for i++; i < len(s) && isdigit(s[i]); i++ {
				n = n*10 + int32(s[i]-'0')
			}
			d.revision = n
			continue
		}
		if isalpha(c) {
			d.v = append(d.v, 0, int32(c|0x20-'a')+1)
		}
		i++
	}
	return d
}

func deweyResult(cmp int32, op int) bool {
	switch op {
	case deweyLT:
		return cmp < 0
	case deweyLE:
		return cmp <= 0
	case deweyGT:
		return cmp > 0
	case deweyGE:
		return cmp >= 0
	case deweyEQ:
		return cmp == 0
	case deweyNE:
		return cmp != 0
	}
	return false
}

func deweyCmp(lhs string, op int, rhs string) bool {
	var lbuf, rbuf [16]int32 // enough for most, append makes more
	l, r := mkversion(lhs, lbuf[:0]), mkversion(rhs, rbuf[:0])
	n := len(l.v)
	if len(r.v) > n {
		n = len(r.v)
	}
	for i := 0; i < n; i++ {
		var a, b int32
		if i < len(l.v) {
			a = l.v[i]
		}
		if i < len(r.v) {
			b = r.v[i]
		}
		if cmp := a - b; cmp != 0 {
			return deweyResult(cmp, op)
		}
	}
	return deweyResult(l.revision-r.revision, op)
}

// Cmpver compares two version strings (or two pkgvers: the whole string
// is vectorised, so a common name prefix cancels out). It returns -1, 0
// or 1 as a is older than, equal to or newer than b. This is
// xbps_cmpver().
func Cmpver(a, b string) int {
	if deweyCmp(a, deweyLT, b) {
		return -1
	}
	if deweyCmp(a, deweyGT, b) {
		return 1
	}
	return 0
}

func deweyMkTest(s string) (op, n int) {
	for _, t := range deweyTests {
		if hasPrefixFold(s, t.s) {
			return t.op, len(t.s)
		}
	}
	return 0, -1
}

// indexRelation returns the place of the first "<" or ">", or -1.
func indexRelation(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '<' || s[i] == '>' {
			return i
		}
	}
	return -1
}

// deweyMatch matches pkg ("name-version_rev") against a relational
// pattern ("name>=1.0", "name>=1.0<2.0"). It returns 1 on match, 0 on
// no match and -1 when the pattern has no relational operator.
func deweyMatch(pattern, pkg string) int {
	dash := strings.LastIndexByte(pkg, '-')
	if dash < 0 {
		return 0
	}
	sep := indexRelation(pattern)
	if sep < 0 {
		return -1
	}
	if sep != dash || pkg[:dash] != pattern[:sep] {
		return 0
	}
	version := pkg[dash+1:]

	rest := pattern[sep:]
	op, n := deweyMkTest(rest)
	if n < 0 {
		return 0
	}
	rest = rest[n:]

	if op == deweyGT || op == deweyGE {
		if lt := strings.IndexByte(rest, '<'); lt >= 0 {
			op2, n2 := deweyMkTest(rest[lt:])
			if n2 < 0 {
				return 0
			}
			if !deweyCmp(version, op2, rest[lt+n2:]) {
				return 0
			}
			lower := rest[:lt]
			if len(lower) > pkgPatternMax-1 {
				lower = lower[:pkgPatternMax-1]
			}
			if deweyCmp(version, op, lower) {
				return 1
			}
			return 0
		}
	}
	if deweyCmp(version, op, rest) {
		return 1
	}
	return 0
}
