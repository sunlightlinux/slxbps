package fuzz

import (
	"testing"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Package names, versions and patterns come from repository data and
// from the command line.
func FuzzPkgStrings(f *testing.F) {
	for _, s := range [][2]string{
		{"foo-1.0_1", "foo>=1.0<2"}, {"foo-2.0rc2", "foo-[0-9]*"},
		{"perl-PerlIO-utf8_strict-0.007_1", "perl-PerlIO-utf8_strict>0"},
		{"a", "*"}, {"", ""}, {"-_", "[]"}, {"x-1alpha.pl2_1", "x<=1nb3"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, pkg, pat string) {
		xbps.PkgName(pkg)
		xbps.PkgVersion(pkg)
		xbps.PkgRevision(pkg)
		xbps.PkgPatternName(pat)
		xbps.PkgPatternVersion(pat)
		xbps.BinpkgPkgver(pkg)
		xbps.BinpkgArch(pkg)
		xbps.PkgPatternMatch(pkg, pat)
		fnmatch.Match(pat, pkg, fnmatch.Period)
		// No antisymmetry check: components are C ints upstream and
		// wrap, so cmpver(0, 8e28) and its reverse are both -1 there
		// and here (pinned in tests/container/cases/uhelper.cases).
		xbps.Cmpver(pkg, pat)
		if xbps.Cmpver(pkg, pkg) != 0 {
			t.Fatalf("Cmpver(%q) with itself is not 0", pkg)
		}
		xbps.PathClean(pkg)
		xbps.RemoteRepoString(pkg)
	})
}
