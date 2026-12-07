package xbps

// Tests ported from upstream's ATF suite (tests/xbps/libxbps): the same
// inputs and the same expected results, so that passing here means the
// same thing as passing there. The pkgdb fixtures under testdata are
// upstream's, unmodified.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

func TestCmpver(t *testing.T) { // cmpver/main.c
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"foo-1.0", "foo-1.0", 0},
		{"foo-1.0", "foo-1.0_1", -1},
		{"foo-1.0_1", "foo-1.0", 1},
		{"foo-2.0rc2", "foo-2.0rc3", -1},
		{"foo-2.0rc3", "foo-2.0rc2", 1},
		{"foo-129", "foo-129_1", -1},
		{"foo-blah-100dpi-21", "foo-blah-100dpi-21_0", 0},
		{"foo-blah-100dpi-21", "foo-blah-100dpi-2.1", 1},
		{"foo-1.0.1", "foo-1.0_1", 1},
	} {
		if got := Cmpver(c.a, c.b); got != c.want {
			t.Errorf("Cmpver(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPkgPatternMatch(t *testing.T) { // pkgpattern_match/main.c
	for _, c := range []struct {
		pkg, pat string
		want     int
	}{
		{"foo-1.0", "foo>=0", 1},
		{"foo-1.0", "foo>=1.0", 1},
		{"foo-1.0", "foo>=1.0<1.0_1", 1},
		{"foo-1.0", "foo>1.0_1", 0},
		{"foo-1.0", "foo<1.0", 0},
		{"foo-1.0", "foo-1.0", 1},
		{"foo-1.0", "foo-[0-1].[0-9]*", 1},
		{"foo-1.0", "foo-[1-2].[1-9]*", 0},
		{"foo-1.01", "foo-1.[0-9]?", 1},
		{"foo-1.01", "foo-1.[1-9]?", 0},
		{"foo-1.01", "foo-1.[0-2][2-4]?", 0},
		{"foo-1.02", "foo>=1.[0-2][2-4]?", 1},
		{"foo-1.12", "foo>=1.[0-2][2-4]?", 1},
		{"foo-1.22", "foo>=1.[0-2][2-4]?", 1},
		{"foo-1.23", "foo>=1.[0-2][2-4]?", 1},
		{"foo-1.24", "foo>=1.[0-2][2-4]?", 1},
		{"foo-1.11", "foo-1.[0-2][2-4]?", 0},
	} {
		if got := PkgPatternMatch(c.pkg, c.pat); got != c.want {
			t.Errorf("PkgPatternMatch(%q, %q) = %d, want %d", c.pkg, c.pat, got, c.want)
		}
	}
}

func TestPkgNameParsing(t *testing.T) { // util/main.c
	for _, s := range []string{
		"font-adobe-a", "font-adobe-1", "font-adobe-100dpi",
		"font-adobe-100dpi-7.8", "python-e_dbus", "fs-utils-v1",
		"fs-utils-v_1", "font-adobe-100dpi-1.8_blah", "perl-PerlIO-utf8_strict",
	} {
		if n, ok := PkgName(s); ok {
			t.Errorf("PkgName(%q) = %q, want failure", s, n)
		}
	}
	for _, s := range []string{
		"perl-PerlIO-utf8_strict", "font-adobe-100dpi", "font-adobe-100dpi-7.8",
		"python-e_dbus", "python-e_dbus-1", "font-adobe-100dpi-1.8_blah",
	} {
		if v, ok := PkgVersion(s); ok {
			t.Errorf("PkgVersion(%q) = %q, want failure", s, v)
		}
	}
	check := func(what string, f func(string) (string, bool), in, want string) {
		t.Helper()
		if got, ok := f(in); !ok || got != want {
			t.Errorf("%s(%q) = %q, %v; want %q", what, in, got, ok, want)
		}
	}
	check("PkgVersion", PkgVersion, "font-adobe-100dpi-7.8_2", "7.8_2")
	check("PkgVersion", PkgVersion, "python-e_dbus-1_1", "1_1")
	check("PkgVersion", PkgVersion, "fs-utils-v1_1", "v1_1")
	check("PkgVersion", PkgVersion, "perl-Digest-1.17_01_1", "1.17_01_1")
	check("PkgVersion", PkgVersion, "perl-PerlIO-utf8_strict-0.007_1", "0.007_1")
	check("PkgRevision", PkgRevision, "systemd_21-43_0", "0")
	check("PkgRevision", PkgRevision, "systemd-43_1_0", "0")
	check("PkgRevision", PkgRevision, "perl-Module-CoreList-5.20170715_24_1", "1")
	for _, p := range []string{
		"systemd>=43", "systemd>43", "systemd<43", "systemd<=43",
		"systemd>4[3-9]?", "systemd<4_1?", "systemd-[0-9]*",
	} {
		check("PkgPatternName", PkgPatternName, p, "systemd")
	}
	if n, ok := PkgPatternName("*nslookup"); ok {
		t.Errorf("PkgPatternName(*nslookup) = %q, want failure", n)
	}
	check("BinpkgArch", BinpkgArch, "/path/to/foo-1.0_1.x86_64.xbps", "x86_64")
	check("BinpkgArch", BinpkgArch, "/path/to/foo-1.0_1.x86_64-musl.xbps", "x86_64-musl")
	check("BinpkgArch", BinpkgArch, "foo-1.0_1.x86_64-musl.xbps", "x86_64-musl")
	check("BinpkgArch", BinpkgArch, "foo-1.0_1.x86_64.xbps", "x86_64")
	check("BinpkgPkgver", BinpkgPkgver, "foo-1.0_1.x86_64.xbps", "foo-1.0_1")
	check("BinpkgPkgver", BinpkgPkgver, "foo-1.0_1.x86_64-musl.xbps", "foo-1.0_1")
	check("BinpkgPkgver", BinpkgPkgver, "/path/to/foo-1.0_1.x86_64.xbps", "foo-1.0_1")
	check("BinpkgPkgver", BinpkgPkgver, "/path/to/foo-1.0_1.x86_64-musl.xbps", "foo-1.0_1")
	for _, s := range []string{"foo-1.0.x86_64.xbps", "foo-1.0.x86_64"} {
		if v, ok := BinpkgPkgver(s); ok {
			t.Errorf("BinpkgPkgver(%q) = %q, want failure", s, v)
		}
	}
}

func TestPathClean(t *testing.T) { // util_path/main.c
	for _, c := range [][2]string{
		{"abc", "abc"}, {"abc/def", "abc/def"}, {"a/b/c", "a/b/c"}, {".", "."},
		{"..", ".."}, {"../..", "../.."}, {"../../abc", "../../abc"},
		{"/abc", "/abc"}, {"/", "/"}, {"", "."},
		{"abc/", "abc"}, {"abc/def/", "abc/def"}, {"a/b/c/", "a/b/c"},
		{"./", "."}, {"../", ".."}, {"../../", "../.."}, {"/abc/", "/abc"},
		{"abc//def//ghi", "abc/def/ghi"}, {"//abc", "/abc"}, {"///abc", "/abc"},
		{"//abc//", "/abc"}, {"abc//", "abc"},
		{"abc/./def", "abc/def"}, {"/./abc/def", "/abc/def"}, {"abc/.", "abc"},
		{"abc/def/ghi/../jkl", "abc/def/jkl"}, {"abc/def/../ghi/../jkl", "abc/jkl"},
		{"abc/def/..", "abc"}, {"abc/def/../..", "."}, {"/abc/def/../..", "/"},
		{"abc/def/../../..", ".."}, {"/abc/def/../../..", "/"},
		{"abc/def/../../../ghi/jkl/../../../mno", "../../mno"}, {"/../abc", "/abc"},
		{"abc/./../def", "def"}, {"abc//./../def", "def"},
		{"abc/../../././../def", "../../def"},
		{"foo//bar/.fizz/buzz", "foo/bar/.fizz/buzz"}, {".fizz/buzz", ".fizz/buzz"},
		{".fizz", ".fizz"},
	} {
		if got := PathClean(c[0]); got != c[1] {
			t.Errorf("PathClean(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestPathRel(t *testing.T) {
	for _, c := range [][3]string{
		{"/root/usr/bin/tar", "/root/usr/bin/gtar", "gtar"},
		{"/root/usr/bin/java", "/root/usr/lib/jvm/jdk1.8.0_202/bin/java", "../lib/jvm/jdk1.8.0_202/bin/java"},
		{"/root/usr/..", "/root/usr/lib/..", "root/usr"},
		{"/root/usr/../bin", "/root/usr/lib/..", "usr"},
		{"/root/usr/../bin", "/root/usr/", "usr"},
		{"/root/usr/bin/tar", "/root/usr/libexec/gtar", "../libexec/gtar"},
		{"/root/usr/bin//tar", "/root/usr/libexec/gtar", "../libexec/gtar"},
		{"/root/usr/bin//tar", "/root/usr/libexec//gtar", "../libexec/gtar"},
		{"/usr/bin/file", "/usr/bin/fileA", "fileA"},
	} {
		if got := PathRel(c[0], c[1]); got != c[2] {
			t.Errorf("PathRel(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestPathJoinAppend(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"a", "b", "c"}, "a/b/c"},
		{[]string{"a/", "/b/", "/c"}, "a/b/c"},
		{[]string{"ab", "c"}, "ab/c"},
		{[]string{"ab/", "/c"}, "ab/c"},
		{[]string{"/ab/", "/c"}, "/ab/c"},
		{[]string{"/a/", "/b/"}, "/a/b/"},
		{[]string{"", "/a/"}, "/a/"},
		{[]string{"a", "b/"}, "a/b/"},
		{[]string{"/", "a/"}, "/a/"},
		{[]string{"/", "a"}, "/a"},
	} {
		if got := PathJoin(c.in...); got != c.want {
			t.Errorf("PathJoin(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range [][3]string{
		{"fizz", "", "fizz"}, {"", "buzz", "buzz"}, {"fizz", "buzz", "fizz/buzz"},
		{"fizz/", "buzz", "fizz/buzz"}, {"fizz", "/buzz", "fizz/buzz"},
		{"fizz/", "/buzz", "fizz/buzz"},
	} {
		if got := PathAppend(c[0], c[1]); got != c[2] {
			t.Errorf("PathAppend(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
		// Prepend is the mirror image.
		if got := PathPrepend(c[1], c[0]); got != c[2] {
			t.Errorf("PathPrepend(%q, %q) = %q, want %q", c[1], c[0], got, c[2])
		}
	}
}

func strArray(s ...string) *plist.Array {
	a := plist.NewArray()
	for _, v := range s {
		a.AddString(v)
	}
	return a
}

func TestPlistMatch(t *testing.T) { // plist_match/main.c, plist_match_virtual/main.c
	a := strArray("foo-2.0_1", "blah-2.1_1")
	if !MatchStringInArray(a, "foo-2.0_1") || MatchStringInArray(a, "foo-2.1_1") {
		t.Error("MatchStringInArray")
	}
	if !MatchPkgnameInArray(a, "foo") || MatchPkgnameInArray(a, "baz") {
		t.Error("MatchPkgnameInArray")
	}
	if !MatchPkgpatternInArray(a, "foo>=1.0") || MatchPkgpatternInArray(a, "blah<1.0") {
		t.Error("MatchPkgpatternInArray")
	}
	if !MatchPkgdepInArray(strArray("foo>=2.0", "blah<1.0"), "foo-2.0_1") {
		t.Error("MatchPkgdepInArray")
	}
	provides := strArray("cron-daemon-0_1", "xbps-9999_1")
	d := plist.NewDict()
	d.Set("provides", provides)
	if !MatchVirtualPkgInDict(d, "cron-daemon") || !MatchVirtualPkgInDict(d, "cron-daemon>=0") ||
		MatchVirtualPkgInDict(d, "cron-daemon>2") {
		t.Error("MatchVirtualPkgInDict")
	}
	if !MatchAnyVirtualpkgInRundeps(strArray("cron-daemon>=0", "xbps>=0.14"), provides) {
		t.Error("MatchAnyVirtualpkgInRundeps")
	}
}

// fixtureHandle returns an initialised handle whose root and metadir
// hold a copy of the named pkgdb fixture.
func fixtureHandle(t *testing.T, fixture string) *Handle {
	t.Helper()
	dir := t.TempDir()
	b, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PkgdbFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XBPS_ARCH", "")
	t.Setenv("XBPS_TARGET_ARCH", "")
	h := &Handle{Rootdir: dir, Metadir: dir}
	if rv := h.Init(); rv != 0 {
		t.Fatalf("Init: %v", rv)
	}
	return h
}

func TestPkgdb(t *testing.T) { // pkgdb/main.c
	h := fixtureHandle(t, "pkgdb-0.38.plist")
	for _, q := range []string{"mixed", "mixed>0", "mixed<2", "mixed-0.1_1"} {
		if d := h.PkgdbGetPkg(q); d.Str("pkgver") != "mixed-0.1_1" {
			t.Errorf("PkgdbGetPkg(%q) = %q, want mixed-0.1_1", q, d.Str("pkgver"))
		}
		if d := h.PkgdbGetVirtualpkg(q); d.Str("pkgver") != "virtual-mixed-0.1_1" {
			t.Errorf("PkgdbGetVirtualpkg(%q) = %q, want virtual-mixed-0.1_1", q, d.Str("pkgver"))
		}
	}
	revdeps := h.PkgdbGetPkgRevdeps("virtual-mixed")
	if got := strings.Join(revdeps.Strings(), ","); got != "four-0.1_1,two-0.1_1" {
		t.Errorf("revdeps of virtual-mixed = %q", got)
	}
	pkgd := h.PkgdbGetPkg("reverts")
	if pkgd == nil {
		t.Fatal("reverts not found")
	}
	for ver, want := range map[string]bool{
		"reverts-0.2_1": false, "reverts-0.3_1": true,
		"reverts-0.4_1": true, "reverts-0.5_1": false,
	} {
		if got := PkgReverts(pkgd, ver); got != want {
			t.Errorf("PkgReverts(%q) = %v, want %v", ver, got, want)
		}
	}
}

func pkgvers(a *plist.Array) string {
	var out []string
	for _, o := range a.Items() {
		d, _ := o.(*plist.Dict)
		out = append(out, d.Str("pkgver"))
	}
	return strings.Join(out, "\n")
}

func TestFindPkgOrphans(t *testing.T) { // find_pkg_orphans/main.c
	h := fixtureHandle(t, "orphans-pkgdb-0.38.plist")
	want := "xbps-git-20130310_2\nlibxbps-git-20130310_2\nconfuse-2.7_2\n" +
		"libarchive-3.1.2_1\nbzip2-1.0.5_1\nliblzma-5.0.4_3\nexpat-2.1.0_3\n" +
		"attr-2.4.46_5\nproplib-0.6.3_1\nlibfetch-2.34_1\nlibssl-1.0.1e_3\n" +
		"zlib-1.2.7_1\nglibc-2.20_1\nxbps-triggers-1.0_1"
	if got := pkgvers(h.FindPkgOrphans(strArray("xbps-git"))); got != want {
		t.Errorf("orphans of xbps-git:\n got: %s\nwant: %s",
			strings.ReplaceAll(got, "\n", " "), strings.ReplaceAll(want, "\n", " "))
	}
	h = fixtureHandle(t, "orphans-pkgdb-0.38.plist")
	want = "orphan2-0_1\nunexistent-pkg-0_1\norphan1-0_1\norphan0-0_1"
	if got := pkgvers(h.FindPkgOrphans(nil)); got != want {
		t.Errorf("all orphans:\n got: %s\nwant: %s",
			strings.ReplaceAll(got, "\n", " "), strings.ReplaceAll(want, "\n", " "))
	}
}
