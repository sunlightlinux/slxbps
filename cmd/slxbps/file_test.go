package main

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// binpkg writes a package file that has only its properties.
func binpkg(t *testing.T, path, pkgver, arch string) string {
	t.Helper()
	return binpkgWith(t, path, pkgver, arch, "")
}

// binpkgWith is binpkg with more properties, as XML, after "pkgver".
func binpkgWith(t *testing.T, path, pkgver, arch, more string) string {
	t.Helper()
	props := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>` +
		"<key>architecture</key><string>" + arch + "</string><key>pkgver</key><string>" + pkgver + "</string>" + more + "</dict></plist>\n"
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0o644, Size: int64(len(props))})
	w.Write([]byte(props))
	w.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// installedFrom rewrites the package database of r as xbps-install
// leaves it after installing pkgvers from the repository of links
// given as the first argument of the tool: each with that repository
// and the hash of its file. Other packages are as setPkgdb makes them.
func installedFrom(t *testing.T, r string, args []string, all []string, fromRepo ...string) {
	t.Helper()
	setPkgdb(t, r, all...)
	repo := strings.TrimPrefix(args[0], "--repository=")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := string(data)
	for _, pkgver := range fromRepo {
		links, _ := filepath.Glob(filepath.Join(repo, pkgver+".*.xbps"))
		if len(links) != 1 {
			t.Fatalf("%s is not in the repository %s", pkgver, repo)
		}
		sum, err := xbps.FileSHA256(links[0])
		if err != nil {
			t.Fatal(err)
		}
		old := "<key>pkgver</key><string>" + pkgver + "</string>"
		s = strings.Replace(s, old, "<key>filename-sha256</key><string>"+sum+"</string>"+old+"<key>repository</key><string>"+repo+"</string>", 1)
	}
	if s == string(data) && len(fromRepo) > 0 {
		t.Fatal("the database was not changed")
	}
	os.WriteFile(db, []byte(s), 0o644)
}

// A package file is installed through a repository made for it, which
// comes before the others; what it is comes from its properties.
func TestInstallFile(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "old-1.0_1", "new-2.0_1")
	d := t.TempDir()
	// The name of the file says nothing.
	a := binpkg(t, filepath.Join(d, "whatever.xbps"), "a-1.1_1", "x86_64")
	old := binpkg(t, filepath.Join(d, "old-1.1_1.noarch.xbps"), "old-1.1_1", "noarch")

	var repo string
	var listed []string
	f := &fake{}
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-rindex" {
			repo = filepath.Dir(args[len(args)-1])
			ents, _ := os.ReadDir(repo)
			// Each link is to a copy among the kept files, not
			// yet under its name; which file it is a copy of is
			// told by the contents.
			for _, e := range ents {
				target, _ := os.Readlink(filepath.Join(repo, e.Name()))
				if filepath.Dir(target) != filepath.Join(r, "var/db/slxbps/files") {
					t.Errorf("%s points to %s", e.Name(), target)
				}
				got, _ := os.ReadFile(target)
				for _, orig := range []string{a, old} {
					if want, _ := os.ReadFile(orig); bytes.Equal(got, want) {
						listed = append(listed, e.Name()+" -> "+orig)
					}
				}
			}
		}
		return f.run(tool, args, out)
	}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
	rv := dispatch(e, []string{"-r", r, "-R", "/other", "-y", "install", a, "zlib", old})
	if rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	if want := []string{"a-1.1_1.x86_64.xbps -> " + a, "old-1.1_1.noarch.xbps -> " + old}; strings.Join(listed, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the repository had %q", listed)
	}
	want := "xbps-install --repository=" + repo + " -r " + r + " --repository=/other -y -- a-1.1_1 zlib old-1.1_1"
	if len(f.calls) != 2 || f.calls[1] != want {
		t.Fatalf(" ran %q\nwant %q", f.calls, want)
	}
	if _, err := os.Stat(repo); !os.IsNotExist(err) {
		t.Fatalf("the repository %s was left behind", repo)
	}
	// The fake tools installed nothing: no copy is kept.
	if ents, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/files")); len(ents) != 0 {
		t.Fatalf("%d files kept of packages that were not installed", len(ents))
	}
}

// The file of a package that got installed is kept, the history goes
// back with it, and cleaning lets go of it when no state has it.
func TestInstalledFileIsKept(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	d := t.TempDir()
	a := binpkg(t, filepath.Join(d, "x.xbps"), "a-1.1_1", "x86_64")
	b := binpkg(t, filepath.Join(d, "y.xbps"), "b-1.0_1", "noarch")
	orig, _ := os.ReadFile(a)
	// These tools install a and not b.
	f := &tools{}
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-install" {
			installedFrom(t, r, args, []string{"a-1.1_1"}, "a-1.1_1")
		}
		return f.run(tool, args, out)
	}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
	os.Chmod(a, 0o600)
	// A copy that an interrupted run left is cleared on the way.
	os.MkdirAll(filepath.Join(r, "var/db/slxbps/files"), 0o755)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/files/.new-123"), []byte("left behind"), 0o600)
	if rv := dispatch(e, []string{"-r", r, "-y", "install", a, b}); rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	// What only its owner could read is not opened to everybody.
	if fi, err := os.Stat(filepath.Join(r, "var/db/slxbps/files/a-1.1_1.x86_64.xbps")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the kept copy of a private file: %v, %v", fi, err)
	}
	keptDir := filepath.Join(r, "var/db/slxbps/files")
	list := func() string {
		ents, _ := os.ReadDir(keptDir)
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	kept := filepath.Join(keptDir, "a-1.1_1.x86_64.xbps")
	if got, _ := os.ReadFile(kept); list() != "a-1.1_1.x86_64.xbps" || !bytes.Equal(got, orig) {
		t.Fatalf("kept: %q", list())
	}
	// Back at 1.0 by other means, the way to 1.1 is the kept file: no
	// repository has it (the stand-in for xbps-query here says every
	// version is in the repositories, so ask the dry run).
	os.Remove(a)
	setPkgdb(t, r, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	stdout, stderr, rv := slx(t, &fake{}, "-r", r, "-n", "history", "-t", "2")
	if rv != 0 || !strings.Contains(stdout, "0 from the cache, 0 from the repositories, 1 from the package files slxbps kept.") {
		t.Fatalf("takeback: status %d\n%s%s", rv, stdout, stderr)
	}
	f = &tools{}
	norepo := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-query" {
			return 2
		}
		return f.run(tool, args, out)
	}
	e = &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: norepo}
	if rv := dispatch(e, []string{"-r", r, "-y", "history", "-t", "2"}); rv != 0 || len(f.calls) < 2 ||
		!strings.HasPrefix(f.calls[0], "xbps-rindex ") || !strings.HasSuffix(f.calls[0], "/a-1.1_1.x86_64.xbps") {
		t.Fatalf("takeback: status %d, ran %q", rv, f.calls)
	}
	// Cleaning keeps it while a state has its version.
	if out, _, _ := slx(t, &fake{}, "-r", r, "delete-cache"); list() == "" || strings.Contains(out, "kept for going back") {
		t.Fatalf("delete-cache: %q\n%s", list(), out)
	}
	slx(t, &fake{}, "-r", r, "history", "--keep", "1")
	if out, _, _ := slx(t, &fake{}, "-r", r, "-n", "delete-cache"); list() == "" || !strings.Contains(out, "Would remove 1 package files kept for going back") {
		t.Fatalf("dry run: %q\n%s", list(), out)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "delete-cache"); list() != "" || !strings.Contains(out, "Removed 1 package files kept for going back") {
		t.Fatalf("after --keep 1: %q\n%s", list(), out)
	}
	// --all takes them whatever the record says.
	os.WriteFile(filepath.Join(keptDir, "a-1.0_1.x86_64.xbps"), orig, 0o644)
	if slx(t, &fake{}, "-r", r, "delete-cache", "--all"); list() != "" {
		t.Fatalf("--all: %q", list())
	}
}

func TestInstallFileRefused(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "new-2.0_1")
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "junk.xbps"), []byte("not an archive"), 0o644)
	os.Mkdir(filepath.Join(d, "dir.xbps"), 0o755)
	binpkg(t, filepath.Join(d, "arm.xbps"), "a-1.0_1", "aarch64")
	binpkg(t, filepath.Join(d, "a1.xbps"), "a-1.0_1", "x86_64")
	binpkg(t, filepath.Join(d, "a2.xbps"), "a-1.1_1", "noarch")
	binpkg(t, filepath.Join(d, "older.xbps"), "new-1.0_1", "noarch")
	binpkg(t, filepath.Join(d, "slash.xbps"), "../../x-1.0_1", "noarch")
	binpkg(t, filepath.Join(d, "archslash.xbps"), "x-1.0_1", "../noarch")
	binpkg(t, filepath.Join(d, "noname.xbps"), "nothing", "noarch")
	big := bigPackage(t, "a-1.0_1")
	os.WriteFile(filepath.Join(d, "half.xbps"), big[:len(big)/2], 0o644)
	os.WriteFile(filepath.Join(d, "longer.xbps"), append(big, "x\n"...), 0o644)
	for _, c := range []struct{ files, msg string }{
		{"half.xbps", "half.xbps is damaged and cannot be installed: invalid argument"},
		{"longer.xbps", "longer.xbps is damaged and cannot be installed: invalid argument"},
		{"missing.xbps", "no such file"},
		{"junk.xbps", "is not a package of XBPS"},
		{"dir.xbps", "is not a file"},
		{"arm.xbps", "is a package for aarch64; this system is x86_64"},
		{"a1.xbps a2.xbps", "are both the package a"},
		{"older.xbps", "new-2.0_1 is installed, which is newer than"},
		{"slash.xbps", "do not name a package"},
		{"archslash.xbps", "do not name a package"},
		{"noname.xbps", "do not name a package"},
		{"a1.xbps junk.xbps", "is not a package of XBPS"},
	} {
		args := []string{"-r", r, "-y", "install"}
		for _, n := range strings.Fields(c.files) {
			args = append(args, filepath.Join(d, n))
		}
		f := &fake{}
		_, stderr, rv := slx(t, f, args...)
		if rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, c.msg) {
			t.Errorf("%s: status %d, ran %q, stderr %q", c.files, rv, f.calls, stderr)
		}
	}
	// --force lets the older one through.
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "install", "-f", filepath.Join(d, "older.xbps")); rv != 0 || len(f.calls) != 2 ||
		!strings.HasSuffix(f.calls[1], "-y -f -- new-1.0_1") {
		t.Errorf("--force: status %d, ran %q, stderr %q", rv, f.calls, stderr)
	}
	// Without a file nothing is different, and no handle is needed.
	f = &fake{}
	if slx(t, f, "-r", r, "install", "zlib"); len(f.calls) != 1 || f.calls[0] != "xbps-install -r "+r+" -- zlib" {
		t.Errorf("no file: ran %q", f.calls)
	}
}

// What is kept is what was installed. A file of a version that is
// installed already, from elsewhere, is not installed (the tool says
// "already installed" and succeeds) and must not be kept under that
// version's name: the history would go back with a file that never
// was on the system.
func TestFileNotInstalledIsNotKept(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1")
	a := binpkg(t, filepath.Join(t.TempDir(), "other-build.xbps"), "a-1.0_1", "x86_64")
	kept := filepath.Join(r, "var/db/slxbps/files")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "install", a); rv != 0 {
		t.Fatalf("status %d: %s", rv, stderr)
	}
	if ents, _ := os.ReadDir(kept); len(ents) != 0 {
		t.Fatalf("kept %d files of a package that was not installed from them", len(ents))
	}
	// Nor when the database has that version from this repository
	// with another hash: another file was installed, not this copy.
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-install" {
			installedFrom(t, r, args, []string{"a-1.0_1"}, "a-1.0_1")
			db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
			data, _ := os.ReadFile(db)
			i := strings.Index(string(data), "<key>filename-sha256</key><string>") + len("<key>filename-sha256</key><string>")
			data[i] ^= 1 // one hex digit becomes another character
			os.WriteFile(db, data, 0o644)
		}
		return 0
	}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
	if rv := dispatch(e, []string{"-r", r, "-y", "install", "-f", a}); rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	if ents, _ := os.ReadDir(kept); len(ents) != 0 {
		t.Fatalf("kept %d files whose hash is not the installed one", len(ents))
	}
}

// A transaction that fails can leave packages installed all the same,
// a script having failed after the unpacking: the record has them,
// and so their files are kept.
func TestFileOfFailedTransactionIsKept(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "z-1.0_1")
	a := binpkg(t, filepath.Join(t.TempDir(), "a.xbps"), "a-1.0_1", "x86_64")
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-install" {
			installedFrom(t, r, args, []string{"a-1.0_1", "z-1.0_1"}, "a-1.0_1")
			return 1
		}
		return 0
	}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
	if rv := dispatch(e, []string{"-r", r, "-y", "install", a}); rv != 1 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	ents, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/files"))
	if len(ents) != 1 || ents[0].Name() != "a-1.0_1.x86_64.xbps" {
		t.Fatalf("kept: %v", ents)
	}
}

// Copies left under temporary names are cleared by delete-cache,
// with --all too; a dry run leaves them.
func TestStaleCopiesAreCleared(t *testing.T) {
	r := root(t, "a-1.0_1")
	dir := filepath.Join(r, "var/db/slxbps/files")
	os.MkdirAll(dir, 0o755)
	stale := filepath.Join(dir, ".new-42")
	for _, line := range []string{"delete-cache", "delete-cache --all"} {
		os.WriteFile(stale, []byte("x"), 0o600)
		if slx(t, &fake{}, append([]string{"-r", r, "-n"}, strings.Fields(line)...)...); !exists(stale) {
			t.Fatalf("-n %s removed it", line)
		}
		if slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); exists(stale) {
			t.Fatalf("%s left it", line)
		}
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestPlainName(t *testing.T) {
	for _, s := range []string{"foo-1.0_1", "gtk+3-3.24.1_2", "libstdc++-13.2_1", "x86_64", "armv7l-musl", "noarch", "9base-6_1"} {
		if !plainName(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "-foo-1.0_1", ".new-x-1.0_1", "foo bar-1.0_1", "*-1.0_1", "a\\b-1_1", "a/b-1_1", "foo-1.0_1\x1b[31m", "foo-1\n", "fo\x00o-1_1", "f\u00f6\u00f6-1_1", "+x-1_1"} {
		if plainName(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

// The copy is checked again: a file exchanged after it was looked at
// is not installed as the package it was found to be.
func TestKeepFilesChecksTheCopy(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "z-1.0_1")
	other := binpkg(t, filepath.Join(t.TempDir(), "b.xbps"), "b-9_1", "x86_64")
	var out, errb strings.Builder
	e := &env{opts: options{"rootdir": {r}}, stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: (&fake{}).run}
	files := [][2]string{{"a-1.0_1.x86_64.xbps", other}}
	kept, ok := keepFiles(e, files)
	if ok || files[0][1] != other || !strings.Contains(errb.String(), "it is no longer the package a-1.0_1") {
		t.Fatalf("ok %v, files %q, stderr %q", ok, files, errb.String())
	}
	// The caller removes what was copied.
	if len(kept) != 1 || !exists(kept[0].tmp) {
		t.Fatalf("kept %v", kept)
	}
	// A file that cannot be read stops the installation.
	f := &fake{}
	a := binpkg(t, filepath.Join(t.TempDir(), "a.xbps"), "a-1.0_1", "x86_64")
	r = root(t, "z-1.0_1")
	os.MkdirAll(filepath.Join(r, "var/db/slxbps"), 0o755)
	if err := os.WriteFile(filepath.Join(r, "var/db/slxbps/files"), nil, 0o644); err != nil { // not a directory
		t.Fatal(err)
	}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "install", a); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "cannot keep a copy of") {
		t.Fatalf("status %d, ran %q, stderr %q", rv, f.calls, stderr)
	}
}

// A file kept of another build of the version that a package file
// brings makes room for the copy and stays, under its build's name.
func TestInstalledFileSetsAsideOtherBuild(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	// A package with a list of files, to stand for the other build.
	rp := installedPkg(t, nil)
	slx(t, &fake{}, "-r", rp, "repack", "p")
	other, err := os.ReadFile(filepath.Join(rp, "var/db/slxbps/files/p-1.0_1.noarch.xbps"))
	if err != nil {
		t.Fatal(err)
	}

	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	dir := filepath.Join(r, "var/db/slxbps/files")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "a-1.1_1.x86_64.xbps"), other, 0o600)
	a := binpkg(t, filepath.Join(t.TempDir(), "x.xbps"), "a-1.1_1", "x86_64")
	orig, _ := os.ReadFile(a)
	f := &tools{}
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-install" {
			installedFrom(t, r, args, []string{"a-1.1_1"}, "a-1.1_1")
		}
		return f.run(tool, args, out)
	}
	var out, errb strings.Builder
	if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}, []string{"-r", r, "-y", "install", a}); rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	aside, _ := filepath.Glob(filepath.Join(dir, "a-1.1_1.x86_64.build-*.xbps"))
	if len(aside) != 1 {
		t.Fatalf("set aside: %q", aside)
	}
	was, _ := os.ReadFile(aside[0])
	now, _ := os.ReadFile(filepath.Join(dir, "a-1.1_1.x86_64.xbps"))
	if !bytes.Equal(was, other) || !bytes.Equal(now, orig) {
		t.Fatal("the files are not the two builds")
	}
}

// The names of kept files: plain, set aside, and a package whose own
// name has what a file set aside ends with.
func TestKeptName(t *testing.T) {
	for _, c := range []struct{ name, pkgver, arch string }{
		{"a-1.0_1.x86_64.xbps", "a-1.0_1", "x86_64"},
		{"a-1.0_1.noarch.build-0123456789abcdef.xbps", "a-1.0_1", "noarch"},
		{"foo.build-1.2.3.4_1.x86_64.xbps", "foo.build-1.2.3.4_1", "x86_64"},
		{"a-1.0_1.noarch.build-0123.xbps", "", ""},
		{"a-1.0_1.x86_64", "", ""},
	} {
		pkgver, arch, ok := keptName(c.name)
		if pkgver != c.pkgver || arch != c.arch || ok != (c.pkgver != "") {
			t.Errorf("%s: %q %q %v", c.name, pkgver, arch, ok)
		}
	}
}

// A package file is asked about through a repository made of it: of
// the repositories, never of the system, though a package of that
// version is installed; and the repository is gone afterwards.
func TestQueryFile(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "old-1.0_1")
	d := t.TempDir()
	file := binpkg(t, filepath.Join(d, "whatever.xbps"), "old-1.0_1", "noarch")
	for _, c := range []struct {
		args []string
		tail string
	}{
		{[]string{"info", file}, " -R -- old-1.0_1"},
		{[]string{"info", "-f", file}, " -R -f -- old-1.0_1"},
		{[]string{"files", file}, " -R -f -- old-1.0_1"},
		{[]string{"depends", file}, " -R -x -- old-1.0_1"},
		{[]string{"show-file", file, "/etc/x"}, " -R --cat=/etc/x -- old-1.0_1"},
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/conf"}, c.args...)...); rv != 0 || len(f.calls) != 2 {
			t.Fatalf("%q: status %d, ran %q, %q", c.args, rv, f.calls, stderr)
		}
		repo, ok := strings.CutPrefix(f.calls[0], "xbps-rindex -a -- ")
		repo, ok2 := strings.CutSuffix(repo, "/old-1.0_1.noarch.xbps")
		if !ok || !ok2 || f.calls[1] != "xbps-query -r "+r+" --repository="+repo+" --repository=/conf"+c.tail {
			t.Errorf("%q ran %q", c.args, f.calls)
		}
		if _, err := os.Stat(repo); err == nil {
			t.Errorf("%q: %s is left", c.args, repo)
		}
	}
	// What the tool says of the repository is said of the file.
	f := &fake{}
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-query" && out != nil {
			io.WriteString(out, "pkgver: old-1.0_1\n"+strings.Replace(args[2], "--repository=", "repository: ", 1)+"\n")
		}
		return f.run(tool, args, nil)
	}
	var o, eb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &o, stderr: &eb, run: run}
	if rv := dispatch(e, []string{"-r", r, "info", file}); rv != 0 || o.String() != "pkgver: old-1.0_1\nrepository: "+file+"\n" {
		t.Errorf("info: status %d, %q %q (ran %q)", rv, o.String(), eb.String(), f.calls)
	}
	// A name beside a file is asked as names are; a file that is no
	// package, or of another architecture, is refused before anything
	// is run.
	f = &fake{}
	slx(t, f, "-r", r, "info", "old", file)
	if len(f.calls) != 3 || !strings.HasSuffix(f.calls[1], " -- old") || strings.Contains(f.calls[1], " -R ") {
		t.Errorf("a name and a file ran %q", f.calls)
	}
	os.WriteFile(filepath.Join(d, "junk.xbps"), []byte("junk"), 0o644)
	arm := binpkg(t, filepath.Join(d, "arm.xbps"), "b-1_1", "aarch64")
	for _, bad := range []string{filepath.Join(d, "junk.xbps"), arm, filepath.Join(d, "none.xbps")} {
		f = &fake{}
		if _, _, rv := slx(t, f, "-r", r, "info", bad); rv != exitFailure || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q", bad, rv, f.calls)
		}
	}
}
