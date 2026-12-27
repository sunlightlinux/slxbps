package main

import (
	"archive/tar"
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// versionsRoot has a-1.1_1 installed, on hold, and in the cache and
// among the kept files older versions of it, and of others.
func versionsRoot(t *testing.T) string {
	t.Helper()
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.1_1", "b-1.0_1 a")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key><string>a-1.1_1",
		"<key>hold</key><true/><key>pkgver</key><string>a-1.1_1", 1)), 0o644)
	cache := filepath.Join(r, "var/cache/xbps")
	kept := filepath.Join(r, keptPath)
	os.MkdirAll(cache, 0o755)
	os.MkdirAll(kept, 0o755)
	for _, f := range []string{
		"a-1.0_1.x86_64.xbps",
		"a-0.9_1.noarch.xbps",
		"a-0.8_1.aarch64.xbps", // another architecture
		"a-b-0.1_1.x86_64.xbps",
		"b-0.5_1.x86_64.xbps",
	} {
		pkgver, arch, _ := cachedName(f)
		binpkg(t, filepath.Join(cache, f), pkgver, arch)
	}
	os.Mkdir(filepath.Join(cache, "a-0.7_1.x86_64.xbps"), 0o755)
	binpkg(t, filepath.Join(kept, "a-1.0_1.x86_64.xbps"), "a-1.0_1", "x86_64")
	binpkg(t, filepath.Join(kept, "a-1.0_1.x86_64.build-0123456789abcdef.xbps"), "a-1.0_1", "x86_64")
	// A build set aside, and no other file of its version: a package
	// file with a list of files, which says the build.
	files := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict><key>files</key><array/></dict></plist>` + "\n"
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0o644})
	w.WriteHeader(&tar.Header{Name: "./files.plist", Mode: 0o644, Size: int64(len(files))})
	w.Write([]byte(files))
	w.Close()
	tmp := filepath.Join(t.TempDir(), "p.xbps")
	os.WriteFile(tmp, b.Bytes(), 0o644)
	build := buildOf(tmp)
	if build == "" {
		t.Fatal("no build of the file set aside")
	}
	os.WriteFile(filepath.Join(kept, asideName("a-0.6_1", "x86_64", build)), b.Bytes(), 0o644)
	return r
}

// noRepos runs as f does, with repositories that have no version.
func noRepos(f *tools) func(string, []string, io.Writer) int {
	return func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-query" {
			return 2
		}
		return f.run(tool, args, w)
	}
}

func TestVersions(t *testing.T) {
	r := versionsRoot(t)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "versions", "a")
	want := "VERSION  WHERE\n" +
		"1.1_1    installed\n" +
		"1.0_1    cache (no signature that stands), kept\n" +
		"0.9_1    cache (no signature that stands)\n" +
		"0.6_1    kept\n"
	if rv != 0 || out != want {
		t.Errorf("status %d, %q\n%s", rv, stderr, out)
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "versions", "b"))
	wantJSON := `[{"cache":"","damaged":[],"installed":true,"kept":"","pkgver":"b-1.0_1","repositories":[],"signed":false},` +
		`{"cache":"` + r + `/var/cache/xbps/b-0.5_1.x86_64.xbps","damaged":[],"installed":false,"kept":"","pkgver":"b-0.5_1","repositories":[],"signed":false}]`
	if got != wantJSON {
		t.Errorf("json\n got %s\nwant %s", got, wantJSON)
	}
	// Of the two kept files of 1.0_1, the one of the plain name.
	if j := jsonOf(t, &fake{}, 0, "-r", r, "versions", "a"); !strings.Contains(compact(j), `"kept":"`+r+`/var/db/slxbps/files/a-1.0_1.x86_64.xbps"`) {
		t.Errorf("kept file of a-1.0_1: %s", compact(j))
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "versions", "nothing"); rv != 2 || !strings.Contains(stderr, "no version of nothing") {
		t.Errorf("none: status %d, %q", rv, stderr)
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "--json", "versions", "nothing"); rv != 2 || out != "[]\n" || !strings.Contains(stderr, "no version of nothing") {
		t.Errorf("none, json: status %d, %q, %q", rv, out, stderr)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "versions", "-a"); rv != exitUsage {
		t.Errorf("an option as the name: status %d, %q", rv, stderr)
	}
}

// downgrade goes to the newest older version that can be installed:
// the kept file of 1.0_1 here; the cache's has no signature. The hold
// is lifted for it and set again, as in a takeback.
func TestDowngrade(t *testing.T) {
	r := versionsRoot(t)
	f := &tools{}
	var out, errb strings.Builder
	run := noRepos(f)
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			setPkgdb(t, r, "a-1.0_1", "b-1.0_1 a")
		}
		return run(tool, args, w)
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "downgrade", "a"}); rv != 0 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	tmp := regexp.MustCompile(`tmp-repo-[0-9]+-[0-9]+`)
	for i := range f.calls {
		f.calls[i] = tmp.ReplaceAllString(strings.ReplaceAll(f.calls[i], r, "R"), "TMP")
	}
	want := []string{
		"xbps-rindex -a -- R/var/db/slxbps/TMP/a-1.0_1.x86_64.xbps",
		"xbps-pkgdb -r R -m unhold -- a",
		"xbps-install -r R -y -f --repository=R/var/db/slxbps/TMP -- a-1.0_1",
		"xbps-pkgdb -r R -m hold -- a",
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("ran\n%q\nwant\n%q", f.calls, want)
	}
	if !strings.Contains(out.String(), "Downgrading a:\n\n  downgraded a 1.1_1 -> 1.0_1\n") {
		t.Errorf("stdout %q", out.String())
	}
	hist, _, _ := slx(t, &fake{}, "-r", r, "history", "-l", "1")
	if !strings.Contains(hist, " downgrade ") {
		t.Errorf("history:\n%s", hist)
	}
}

func TestDowngradeVersion(t *testing.T) {
	for _, c := range []struct {
		args []string
		rv   int
		msg  string
		ran  string
	}{
		// The cache's file has no signature: it is not taken.
		{[]string{"downgrade", "a", "0.9_1"}, 1, "no signature by a repository key you trust", ""},
		{[]string{"downgrade", "--unverified", "a", "a-0.9_1"}, 0, "", "-- a-0.9_1"},
		{[]string{"downgrade", "--hold", "a", "0.6_1"}, 0, "", "-- a-0.6_1"},
		{[]string{"downgrade", "a", "1.2_1"}, exitUsage, "a-1.2_1 is newer than a-1.1_1, the version installed", ""},
		{[]string{"downgrade", "a", "1.1_1"}, exitUsage, "a-1.1_1 is the version installed", ""},
		{[]string{"downgrade", "a", "0.5_1"}, 2, "a-0.5_1 is in no repository", ""},
		{[]string{"downgrade", "a", "b-0.5_1"}, exitUsage, "is not a version of a", ""},
		{[]string{"downgrade", "a-0.6_1"}, 0, "", "-- a-0.6_1"},
		{[]string{"downgrade", "a-1.2_1"}, exitUsage, "a-1.2_1 is newer than a-1.1_1, the version installed", ""},
		{[]string{"downgrade", "a-0.6_1", "0.9_1"}, exitUsage, `"a-0.6_1" has it already`, ""},
		{[]string{"downgrade", "zz-1.0_1", "extra"}, exitUsage, `"extra" comes after it`, ""},
		{[]string{"downgrade", "zz-1.0_1"}, 2, "zz is not installed", ""},
		{[]string{"downgrade", "a", "junk"}, exitUsage, "is not a version of a", ""},
		{[]string{"downgrade", "zz"}, 2, "zz is not installed", ""},
		// b has nothing older that can be installed: the cache's is
		// not signed.
		{[]string{"downgrade", "b"}, 2, "no version of b older than b-1.0_1", ""},
		{[]string{"downgrade", "--", "-a"}, exitUsage, "is not a package name", ""},
	} {
		r := versionsRoot(t)
		f := &tools{}
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
		rv := dispatch(e, append([]string{"-r", r, "-y"}, c.args...))
		installed := ""
		for _, call := range f.calls {
			if strings.HasPrefix(call, "xbps-install") {
				installed = call
			}
		}
		if rv != c.rv || !strings.Contains(errb.String(), c.msg) || (c.ran == "") != (installed == "") || !strings.HasSuffix(installed, c.ran) {
			t.Errorf("%q: status %d, %q, installed %q", c.args, rv, errb.String(), installed)
		}
	}
}

// A dry run says what it would take from where, and changes nothing.
func TestDowngradeDryRun(t *testing.T) {
	r := versionsRoot(t)
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
	if rv := dispatch(e, []string{"-r", r, "-n", "downgrade", "a"}); rv != 0 || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q, %q", rv, f.calls, errb.String())
	}
	if !strings.Contains(out.String(), "1 from the package files slxbps kept.\nNothing was changed.\n") {
		t.Errorf("stdout %q", out.String())
	}
}

// --hold puts on hold a package that was not.
func TestDowngradeHold(t *testing.T) {
	r := versionsRoot(t)
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
	if rv := dispatch(e, []string{"-r", r, "-y", "downgrade", "--unverified", "--hold", "b"}); rv != 0 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	if last := f.calls[len(f.calls)-1]; last != "xbps-pkgdb -r "+r+" -m hold -- b" {
		t.Errorf("ran %q", f.calls)
	}
}

// A package file that has the name of the version and cannot be read
// to its end is there, and is not installed: not as unsigned, for
// --unverified to take, and not said to be nowhere. Its properties and
// its list of files, at the start, can be read all the same.
func TestDowngradeDamagedFile(t *testing.T) {
	for _, c := range []struct {
		dir    string
		damage func([]byte) []byte
		reason string
	}{
		{"var/cache/xbps", func(b []byte) []byte { return b[:len(b)/2] }, "it is not a package that can be read"},
		{"var/cache/xbps", func(b []byte) []byte { return append(b, "x\n"...) }, "it is not a package that can be read"},
		{keptPath, func(b []byte) []byte { return b[:len(b)/2] }, "it is not a package that can be read"},
		// What the archive library has words for is said in them.
		{"var/cache/xbps", func(b []byte) []byte { return cutPlain(b) }, "Truncated tar archive detected while reading next header"},
	} {
		for _, opt := range []string{"--no-repack", "--unverified"} {
			r := root(t, "a-1.1_1")
			file := filepath.Join(r, c.dir, "a-0.9_1.noarch.xbps")
			os.MkdirAll(filepath.Dir(file), 0o755)
			os.WriteFile(file, c.damage(bigPackage(t, "a-0.9_1")), 0o644)
			if d, err := xbps.ArchiveFetchPlist(file, "/props.plist"); err != nil || d.Str("pkgver") != "a-0.9_1" {
				t.Fatalf("the properties: %v", err)
			}
			f := &tools{}
			var out, errb strings.Builder
			e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
			rv := dispatch(e, []string{"-r", r, "-y", "downgrade", opt, "a", "0.9_1"})
			want := "slxbps: these package files are damaged or were changed, or are not for you to read:\n  " + file + ": " + c.reason + "\n" +
				"Nothing was changed. --unverified does not install them either.\n"
			if rv != exitFailure || errb.String() != want || len(f.calls) != 0 {
				t.Errorf("%s %s: status %d, ran %q, %q\nwant %q", c.dir, opt, rv, f.calls, errb.String(), want)
			}
		}
	}
}

// Such a file does not stand in the way of a good one.
func TestDowngradeDamagedAndKept(t *testing.T) {
	r := versionsRoot(t)
	os.Truncate(filepath.Join(r, "var/cache/xbps/a-1.0_1.x86_64.xbps"), 700)
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
	rv := dispatch(e, []string{"-r", r, "-n", "downgrade", "--unverified", "a", "1.0_1"})
	if rv != 0 || !strings.Contains(out.String(), "0 from the cache, 0 from the repositories, 1 from the package files slxbps kept.") {
		t.Errorf("status %d, %q %q", rv, out.String(), errb.String())
	}
}

// cutPlain is the package not compressed, and cut in the header of its
// second member.
func cutPlain(b []byte) []byte {
	z, _ := zstd.NewReader(bytes.NewReader(b))
	defer z.Close()
	plain, _ := io.ReadAll(z)
	return plain[:1024+100]
}

// bigPackage is a compressed package of more than libarchive reads
// ahead when it opens one: damage behind that is not seen until it is
// read so far.
func bigPackage(t *testing.T, pkgver string) []byte {
	t.Helper()
	plain, err := os.ReadFile(binpkg(t, filepath.Join(t.TempDir(), "p"), pkgver, "noarch"))
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(data)
	var tail, b bytes.Buffer
	w := tar.NewWriter(&tail)
	w.WriteHeader(&tar.Header{Name: "./usr/share/a", Mode: 0o644, Size: int64(len(data))})
	w.Write(data)
	w.Close()
	z, err := zstd.NewWriter(&b)
	if err != nil {
		t.Fatal(err)
	}
	z.Write(plain[:len(plain)-1024]) // without the end of the archive
	z.Write(tail.Bytes())
	z.Close()
	return b.Bytes()
}

// Damaged files are shown as that, and "downgrade" goes to the newest
// version that can be installed.
func TestVersionsDamaged(t *testing.T) {
	r := versionsRoot(t)
	cached, kept := filepath.Join(r, "var/cache/xbps/a-0.9_1.noarch.xbps"), filepath.Join(r, keptPath, "a-1.0_1.x86_64.xbps")
	aside := filepath.Join(r, keptPath, "a-1.0_1.x86_64.build-0123456789abcdef.xbps")
	for _, f := range []string{cached, kept, aside, filepath.Join(r, "var/cache/xbps/a-1.0_1.x86_64.xbps")} {
		os.Truncate(f, 700)
	}
	out, stderr, rv := slx(t, &fake{}, "-r", r, "versions", "a")
	want := "VERSION  WHERE\n" +
		"1.1_1    installed\n" +
		"1.0_1    cache (damaged), kept (damaged)\n" +
		"0.9_1    cache (damaged)\n" +
		"0.6_1    kept\n"
	if rv != 0 || out != want {
		t.Errorf("status %d, %q\n%s", rv, stderr, out)
	}
	if j := compact(jsonOf(t, &fake{}, 0, "-r", r, "versions", "a")); !strings.Contains(j, `"damaged":["`+cached+`"]`) || !strings.Contains(j, `xbps","`+kept+`"]`) {
		t.Errorf("json: %s", j)
	}
	var o, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &o, stderr: &errb, run: noRepos(&tools{})}
	if rv := dispatch(e, []string{"-r", r, "-n", "downgrade", "--unverified", "a"}); rv != 0 || !strings.Contains(o.String(), "downgraded a 1.1_1 -> 0.6_1") {
		t.Errorf("downgrade: status %d, %q %q", rv, o.String(), errb.String())
	}
}
