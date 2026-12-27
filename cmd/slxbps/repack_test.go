package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// installedPkg makes, under a new root, the package p-1.0_1 as an
// installation leaves it: its files, its list of them, its entry in
// the package database. change is given the list and the entry
// before they are written.
func installedPkg(t *testing.T, change func(filesd, pkgd *plist.Dict)) string {
	t.Helper()
	r := t.TempDir()
	write := func(name, data string) {
		p := filepath.Join(r, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(name, data string) *plist.Dict {
		d := plist.NewDict()
		d.SetString("file", name)
		d.SetString("sha256", sum([]byte(data)))
		return d
	}
	write("usr/bin/p", "program\n")
	write("etc/p.conf", "a=1\n")
	write("usr/share/p/Főtanúsítvány.crt", "certificate\n")
	write("var/lib/p/state", "changes\n")
	os.Symlink("p", filepath.Join(r, "usr/bin/q"))
	filesd := plist.NewDict()
	files, conf, links := plist.NewArray(), plist.NewArray(), plist.NewArray()
	files.Add(entry("/usr/bin/p", "program\n"))
	files.Add(entry("/usr/share/p/Főtanúsítvány.crt", "certificate\n"))
	mutable := entry("/var/lib/p/state", "as packaged\n")
	mutable.SetBool("mutable", true)
	files.Add(mutable)
	conf.Add(entry("/etc/p.conf", "a=1\n"))
	l := plist.NewDict()
	l.SetString("file", "/usr/bin/q")
	l.SetString("target", "/usr/bin/p")
	links.Add(l)
	filesd.Set("files", files)
	filesd.Set("conf_files", conf)
	filesd.Set("links", links)

	pkgd := plist.NewDict()
	for k, v := range map[string]string{
		"pkgver": "p-1.0_1", "architecture": "noarch", "short_desc": "a package", "state": "installed",
		"install-date": "2026-12-08 12:00 EET", "repository": "/repo", "filename-sha256": "00",
	} {
		pkgd.SetString(k, v)
	}
	pkgd.SetBool("automatic-install", true)
	pkgd.SetBool("hold", true)
	pkgd.Set("filename-size", plist.Uint(7))
	pkgd.Set("install-script", plist.Data("#!/bin/sh\nexit 0\n"))
	deps := plist.NewArray()
	deps.AddString("lib>=1")
	pkgd.Set("run_depends", deps)
	// As the package's properties have them: what xbps-create -F was
	// given, patterns and not the files.
	cf := plist.NewArray()
	cf.AddString("/etc/p.conf")
	pkgd.Set("conf_files", cf)
	if change != nil {
		change(filesd, pkgd)
	}
	raw := plist.Externalize(filesd)
	write("var/db/xbps/.p-files.plist", string(raw))
	if _, has := pkgd.GetString("metafile-sha256"); !has {
		pkgd.SetString("metafile-sha256", sum(raw))
	}
	db := plist.NewDict()
	db.Set("p", pkgd)
	write("var/db/xbps/pkgdb-0.38.plist", string(plist.Externalize(db)))
	return r
}

// The package made has the properties of the package and none of
// the database's own, the list of files as it was unpacked, and is
// kept for root alone.
func TestRepack(t *testing.T) {
	r := installedPkg(t, nil)
	file := filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps")
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "repack", "p")
	if rv != 0 || out != "p: made "+file+"\n" || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q: %q %q", rv, f.calls, out, stderr)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v, %v", st, err)
	}
	props, err := xbps.ArchiveFetchPlist(file, "/props.plist")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"architecture", "conf_files", "pkgname", "pkgver", "run_depends", "short_desc", "version"}
	if got := props.Keys(); !reflect.DeepEqual(got, want) || props.Str("pkgname") != "p" || props.Str("version") != "1.0_1" {
		t.Fatalf("props: %q", got)
	}
	filesd, err := xbps.ArchiveFetchPlist(file, "/files.plist")
	disk, _ := os.ReadFile(filepath.Join(r, "var/db/xbps/.p-files.plist"))
	if err != nil || string(plist.Externalize(filesd)) != string(disk) {
		t.Fatalf("files.plist differs: %v", err)
	}
	// Again: there is one, and it is left as it is.
	before, _ := os.Stat(file)
	out, _, rv = slx(t, &fake{}, "-r", r, "repack", "p")
	after, _ := os.Stat(file)
	if rv != 0 || out != "p: "+file+" is there already\n" || !os.SameFile(before, after) {
		t.Fatalf("again: status %d: %q", rv, out)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "repack", "p", "nothere"); rv != 2 || !strings.Contains(stderr, "nothere is not installed") {
		t.Fatalf("status %d: %q", rv, stderr)
	}
}

// What is not the package that was installed is not made into one,
// and nothing is left of the attempt.
func TestRepackRefuses(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(filesd, pkgd *plist.Dict)
		after  func(r string)
		msg    string
	}{
		{"a changed file", nil, func(r string) { os.WriteFile(filepath.Join(r, "usr/bin/p"), []byte("other\n"), 0o644) },
			"/usr/bin/p: is not the file that was installed"},
		{"a changed configuration file", nil, func(r string) { os.WriteFile(filepath.Join(r, "etc/p.conf"), []byte("a=2\n"), 0o644) },
			"/etc/p.conf: the configuration file was changed since the installation"},
		{"a missing file", nil, func(r string) { os.Remove(filepath.Join(r, "usr/bin/p")) }, "/usr/bin/p: no such file or directory"},
		{"a link in the place of a file", nil, func(r string) {
			os.Rename(filepath.Join(r, "usr/bin/p"), filepath.Join(r, "usr/bin/real"))
			os.Symlink("real", filepath.Join(r, "usr/bin/p"))
		}, "/usr/bin/p: is no longer a regular file"},
		{"a file in the place of a link", nil, func(r string) {
			os.Remove(filepath.Join(r, "usr/bin/q"))
			os.WriteFile(filepath.Join(r, "usr/bin/q"), nil, 0o644)
		}, "/usr/bin/q: is no longer a symbolic link"},
		{"a list of files that was changed", nil, func(r string) {
			f, _ := os.OpenFile(filepath.Join(r, "var/db/xbps/.p-files.plist"), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("\n")
			f.Close()
		}, "its list of files is not the one that was installed"},
		{"a link that leads elsewhere", nil, func(r string) {
			os.Remove(filepath.Join(r, "usr/bin/q"))
			os.Symlink("/etc/shadow", filepath.Join(r, "usr/bin/q"))
		}, "/usr/bin/q: the link does not lead where the package had it (/usr/bin/p)"},
		{"a pipe in the place of a file", nil, func(r string) {
			os.Remove(filepath.Join(r, "usr/bin/p"))
			syscall.Mkfifo(filepath.Join(r, "usr/bin/p"), 0o644)
		}, "/usr/bin/p: is no longer a regular file"},
		{"a path that leaves the root", func(filesd, _ *plist.Dict) {
			d := plist.NewDict()
			d.SetString("file", "/usr/../../etc/passwd")
			filesd.GetArray("files").Add(d)
		}, nil, `its list of files has the path "/usr/../../etc/passwd"`},
		{"a package half installed", func(_, pkgd *plist.Dict) { pkgd.SetString("state", "unpacked") }, nil, "it is not fully installed (unpacked)"},
		{"a version that is a path", func(_, pkgd *plist.Dict) { pkgd.SetString("pkgver", "p-1/../../x_1") }, nil, "the package database has it as"},
		{"another architecture", func(_, pkgd *plist.Dict) { pkgd.SetString("architecture", "../x") }, nil, "the package database has it as"},
	} {
		r := installedPkg(t, c.change)
		if c.after != nil {
			c.after(r)
		}
		out, stderr, rv := slx(t, &fake{}, "-r", r, "repack", "p")
		ents, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/files"))
		if rv != exitFailure || !strings.Contains(stderr, "p: not repacked: ") || !strings.Contains(stderr, c.msg) || out != "" || len(ents) != 0 {
			t.Errorf("%s: status %d, %d files left: %q %q", c.name, rv, len(ents), out, stderr)
		}
	}
}

// upgrade --repack: the indexes are fetched by a run of their own,
// since the dry run that tells what is replaced fetches none; what
// that names and is installed is repacked, and the upgrade follows.
func TestUpgradeRepack(t *testing.T) {
	r := installedPkg(t, nil)
	base := "xbps-install -r " + r + " --repository=/repo -y"
	type answer = struct {
		out string
		rv  int
	}
	dry := "xbps-install -n -r " + r + " --repository=/repo -y -u"
	f := &fake{answers: map[string]answer{dry: {out: "p-1.1_1 update noarch /repo 10 10\nnew-1_1 install noarch /repo 1 1\nother-2_1 update noarch /repo 1 1\n"}}}
	out, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "--repack")
	want := []string{base + " -S", dry, base + " -u"}
	if rv != 0 || !reflect.DeepEqual(f.calls, want) || !strings.Contains(out, "Kept p-1.0_1.noarch.xbps\n") || stderr != "" {
		t.Fatalf("status %d: %q %q\n ran %q\nwant %q", rv, out, stderr, f.calls, want)
	}
	if !exists(filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps")) {
		t.Fatal("nothing was kept")
	}
	// The indexes cannot be fetched: nothing else runs.
	f = &fake{answers: map[string]answer{base + " -S": {rv: 5}}}
	if _, _, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "--repack"); rv != 5 || !reflect.DeepEqual(f.calls, want[:1]) {
		t.Fatalf("sync failed: status %d, ran %q", rv, f.calls)
	}
	// One that cannot be repacked is said, and the upgrade goes on.
	r = installedPkg(t, nil)
	os.WriteFile(filepath.Join(r, "etc/p.conf"), []byte("mine\n"), 0o644)
	dry = "xbps-install -n -r " + r + " --repository=/repo -y -u"
	f = &fake{answers: map[string]answer{dry: {out: "p-1.1_1 update noarch /repo 10 10\n"}}}
	_, stderr, rv = slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "--repack", "--no-sync")
	if rv != 0 || len(f.calls) != 2 || !strings.Contains(stderr, "p: not repacked: /etc/p.conf") {
		t.Fatalf("status %d, ran %q: %q", rv, f.calls, stderr)
	}
	// A dry run makes nothing.
	r = installedPkg(t, nil)
	f = &fake{}
	slx(t, f, "-r", r, "-R", "/repo", "-n", "upgrade", "--repack")
	if exists(filepath.Join(r, "var/db/slxbps/files")) || len(f.calls) != 1 {
		t.Fatalf("dry run: ran %q", f.calls)
	}
}

// --repack of a removal and of an installation: what the dry run of
// the same command says is removed or replaced is repacked first.
func TestRemoveAndInstallRepack(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	kept := "var/db/slxbps/files/p-1.0_1.noarch.xbps"
	for _, c := range []struct {
		line, tool, args, dry string
	}{
		{"remove --repack p", "xbps-remove", "-- p", "p-1.0_1 remove noarch /repo 10 0\n"},
		{"autoremove --repack p", "xbps-remove", "-R -- p", "p-1.0_1 remove noarch /repo 10 0\n"},
		{"remove-orphans --repack", "xbps-remove", "-o", "p-1.0_1 remove noarch /repo 10 0\n"},
		{"install --repack q", "xbps-install", "-- q", "q-1_1 install noarch /repo 1 1\np-1.1_1 update noarch /repo 10 10\n"},
	} {
		r := installedPkg(t, nil)
		base := c.tool + " -r " + r + " -y "
		f := &fake{answers: map[string]answer{c.tool + " -n -r " + r + " -y " + c.args: {out: c.dry}}}
		out, _, rv := slx(t, f, append([]string{"-r", r, "-y"}, strings.Fields(c.line)...)...)
		want := []string{c.tool + " -n -r " + r + " -y " + c.args, base + c.args}
		if rv != 0 || !reflect.DeepEqual(f.calls, want) || !strings.Contains(out, "Kept p-1.0_1.noarch.xbps") || !exists(filepath.Join(r, kept)) {
			t.Errorf("%s: status %d, ran %q: %q", c.line, rv, f.calls, out)
		}
		// Without the option, and in a dry run, nothing is made.
		for _, line := range []string{strings.Replace(c.line, " --repack", "", 1), "-n " + c.line} {
			r := installedPkg(t, nil)
			f := &fake{answers: map[string]answer{c.tool + " -n -r " + r + " -y " + c.args: {out: c.dry}}}
			slx(t, f, append([]string{"-r", r, "-y"}, strings.Fields(line)...)...)
			if exists(filepath.Join(r, "var/db/slxbps/files")) || len(f.calls) != 1 {
				t.Errorf("%s: ran %q", line, f.calls)
			}
		}
	}
	// install --sync --repack: the indexes first, by themselves.
	r := installedPkg(t, nil)
	f := &fake{}
	slx(t, f, "-r", r, "-y", "install", "--sync", "--repack", "q")
	b := "xbps-install -r " + r + " -y"
	if want := []string{b + " -S", "xbps-install -n -r " + r + " -y -- q", b + " -- q"}; !reflect.DeepEqual(f.calls, want) {
		t.Errorf("ran %q\nwant %q", f.calls, want)
	}
}

// check --conf-files: the configuration files that are not as the
// package has them, and nothing of the other files.
func TestCheckConfFiles(t *testing.T) {
	r := installedPkg(t, nil)
	f := &fake{}
	out, _, rv := slx(t, f, "-r", r, "check", "--conf-files")
	if rv != 0 || out != "Every configuration file is as its package has it.\n" || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q: %q", rv, f.calls, out)
	}
	os.WriteFile(filepath.Join(r, "etc/p.conf"), []byte("a=2\n"), 0o644)
	os.WriteFile(filepath.Join(r, "usr/bin/p"), []byte("other\n"), 0o644)
	out, _, rv = slx(t, &fake{}, "-r", r, "check", "--conf-files", "p")
	if rv != 0 || out != "FILE         PACKAGE  STATE    TO MERGE\n/etc/p.conf  p        changed  -\n" {
		t.Fatalf("status %d: %q", rv, out)
	}
	// A link in its place is a change, and is not followed: this
	// one leads to a file with the content of the package.
	os.Remove(filepath.Join(r, "etc/p.conf"))
	os.WriteFile(filepath.Join(r, "etc/same"), []byte("a=1\n"), 0o644)
	os.Symlink("same", filepath.Join(r, "etc/p.conf"))
	if out, _, _ := slx(t, &fake{}, "-r", r, "check", "--conf-files"); !strings.Contains(out, "/etc/p.conf  p        changed  -\n") {
		t.Fatalf("a link: %q", out)
	}
	// What a later version brought for a changed file waits beside
	// it; a directory of that name, or the file of another, does not.
	os.WriteFile(filepath.Join(r, "etc/p.conf.new-1.1_1"), []byte("a=3\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/p.conf.new-1.0_2"), []byte("a=3\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/p.confx.new-1.1_1"), []byte("a=3\n"), 0o644)
	os.Mkdir(filepath.Join(r, "etc/p.conf.new-dir"), 0o755)
	if out, _, _ := slx(t, &fake{}, "-r", r, "check", "--conf-files"); !strings.Contains(out, "/etc/p.conf  p        changed  /etc/p.conf.new-1.0_2 /etc/p.conf.new-1.1_1\n") {
		t.Fatalf("new files: %q", out)
	}
	// Merged by taking the package's file: listed until they are gone.
	os.Remove(filepath.Join(r, "etc/p.conf"))
	os.WriteFile(filepath.Join(r, "etc/p.conf"), []byte("a=1\n"), 0o644)
	os.Remove(filepath.Join(r, "etc/p.conf.new-1.0_2"))
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "check", "--conf-files")); got != `[{"file":"/etc/p.conf","new":["/etc/p.conf.new-1.1_1"],"package":"p","pkgver":"p-1.0_1","state":"unchanged"}]` {
		t.Fatalf("%s", got)
	}
	os.Remove(filepath.Join(r, "etc/p.conf.new-1.1_1"))
	if out, _, _ := slx(t, &fake{}, "-r", r, "check", "--conf-files"); out != "Every configuration file is as its package has it.\n" {
		t.Fatalf("merged: %q", out)
	}
	os.Remove(filepath.Join(r, "etc/p.conf"))
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "check", "--conf-files"))
	if got != `[{"file":"/etc/p.conf","new":[],"package":"p","pkgver":"p-1.0_1","state":"missing"}]` {
		t.Fatalf("%s", got)
	}
	for _, c := range []struct {
		line string
		rv   int
		msg  string
	}{
		{"check --conf-files nothere", 2, "nothere is not installed"},
		{"--json check", exitUsage, "--json is for --conf-files"},
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...); rv != c.rv || !strings.Contains(stderr, c.msg) || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q: %q", c.line, rv, f.calls, stderr)
		}
	}
}

// A file that is there is "there already" only when it is this
// build: the file that was unpacked, or one with this list of files.
// Another build of the version is replaced. What an interrupted
// repack left is cleared, and nothing else.
func TestRepackSameVersionOtherBuild(t *testing.T) {
	r := installedPkg(t, nil)
	dir := filepath.Join(r, "var/db/slxbps/files")
	file := filepath.Join(dir, "p-1.0_1.noarch.xbps")
	// The package named by its version: the name is the database's.
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "repack", "p-1.0_1"); rv != 0 || !exists(file) {
		t.Fatalf("status %d: %q %q", rv, out, stderr)
	}
	if props, err := xbps.ArchiveFetchPlist(file, "/props.plist"); err != nil || props.Str("pkgname") != "p" {
		t.Fatalf("pkgname %q, %v", props.Str("pkgname"), err)
	}
	first, _ := os.ReadFile(file)

	// The version built again with another file, installed over it.
	r2 := installedPkg(t, func(filesd, _ *plist.Dict) {
		d := plist.NewDict()
		d.SetString("file", "/usr/bin/p")
		d.SetString("sha256", sum([]byte("rebuilt\n")))
		files := plist.NewArray()
		files.Add(d)
		filesd.Set("files", files)
	})
	os.WriteFile(filepath.Join(r2, "usr/bin/p"), []byte("rebuilt\n"), 0o644)
	dir2 := filepath.Join(r2, "var/db/slxbps/files")
	file2 := filepath.Join(dir2, "p-1.0_1.noarch.xbps")
	os.MkdirAll(dir2, 0o755)
	os.WriteFile(file2, first, 0o600)
	os.WriteFile(filepath.Join(dir2, ".repack-123"), []byte("left behind"), 0o600)
	os.WriteFile(filepath.Join(dir2, ".new-123"), []byte("a copy being installed"), 0o600)
	out, stderr, rv := slx(t, &fake{}, "-r", r2, "repack", "p")
	now, _ := os.ReadFile(file2)
	if rv != 0 || out != "p: made "+file2+"\n" || string(now) == string(first) {
		t.Fatalf("another build: status %d: %q %q", rv, out, stderr)
	}
	// The other build made room and is kept under its own name;
	// cleaning everything takes it too.
	if got, _ := filepath.Glob(filepath.Join(dir2, "p-1.0_1.noarch.build-*.xbps")); len(got) != 1 {
		t.Fatalf("set aside: %q", got)
	}
	r5 := installedPkg(t, nil)
	dir5 := filepath.Join(r5, "var/db/slxbps/files")
	os.MkdirAll(dir5, 0o755)
	os.WriteFile(filepath.Join(dir5, "gone-1.0_1.noarch.build-0123456789abcdef.xbps"), []byte("package"), 0o600)
	if out, _, _ := slx(t, &fake{}, "-r", r5, "delete-cache"); !strings.Contains(out, "Removed 1 package files kept for going back") {
		t.Fatalf("a build set aside of a version nothing records: %q", out)
	}
	if exists(filepath.Join(dir2, ".repack-123")) || !exists(filepath.Join(dir2, ".new-123")) {
		t.Fatal("what was cleared is not what a repack left")
	}

	// The very file that was unpacked, whatever is in it.
	pkg, _ := os.ReadFile(binpkg(t, filepath.Join(t.TempDir(), "p"), "p-1.0_1", "noarch"))
	r3 := installedPkg(t, func(_, pkgd *plist.Dict) { pkgd.SetString("filename-sha256", sum(pkg)) })
	file3 := filepath.Join(r3, "var/db/slxbps/files/p-1.0_1.noarch.xbps")
	os.MkdirAll(filepath.Dir(file3), 0o755)
	os.WriteFile(file3, pkg, 0o600)
	if out, _, rv := slx(t, &fake{}, "-r", r3, "repack", "p"); rv != 0 || out != "p: "+file3+" is there already\n" {
		t.Fatalf("the file unpacked: status %d: %q", rv, out)
	}
	// Unless it cannot be read any more: it is no way back then.
	r6 := installedPkg(t, func(_, pkgd *plist.Dict) { pkgd.SetString("filename-sha256", sum(pkg[:700])) })
	file6 := filepath.Join(r6, "var/db/slxbps/files/p-1.0_1.noarch.xbps")
	os.MkdirAll(filepath.Dir(file6), 0o755)
	os.WriteFile(file6, pkg[:700], 0o600)
	if out, _, rv := slx(t, &fake{}, "-r", r6, "repack", "p"); rv != 0 || out != "p: made "+file6+"\n" {
		t.Fatalf("a damaged file: status %d: %q", rv, out)
	}
	// In the cache with no signature that counts, it is no way back.
	r4 := installedPkg(t, func(_, pkgd *plist.Dict) { pkgd.SetString("filename-sha256", sum([]byte("the package"))) })
	os.MkdirAll(filepath.Join(r4, "var/cache/xbps"), 0o755)
	os.WriteFile(filepath.Join(r4, "var/cache/xbps/p-1.0_1.noarch.xbps"), []byte("the package"), 0o644)
	if out, _, rv := slx(t, &fake{}, "-r", r4, "repack", "p"); rv != 0 || !strings.Contains(out, "p: made ") {
		t.Fatalf("unsigned cache: status %d: %q", rv, out)
	}
}

// What the dry run calls the action does not matter: a version that
// is installed and will not be afterwards is repacked. A forced
// downgrade is a "reinstall" there.
func TestRepackBeforeReadsVersions(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	for _, c := range []struct {
		line string
		kept bool
	}{
		{"p-0.9_1 reinstall noarch /repo 1 1", true},
		// The version itself again: what comes may be another build.
		{"p-1.0_1 reinstall noarch /repo 1 1", true},
		{"p-1.0_1 configure noarch /repo 1 1", false},
		{"p-1.0_1 hold noarch /repo 1 1", false},
		// A package on hold is named with the version it would get,
		// and does not get it.
		{"p-2.0_1 hold noarch /repo 1 1", false},
		{"p-1.0_1 remove noarch /repo 1 1", true},
		{"p-2.0_1 update noarch /repo 1 1", true},
		{"other-2.0_1 update noarch /repo 1 1", false},
	} {
		r := installedPkg(t, nil)
		f := &fake{answers: map[string]answer{"xbps-install -n -r " + r + " -y -f -- p": {out: c.line + "\n"}}}
		slx(t, f, "-r", r, "-y", "install", "-f", "--repack", "p")
		if got := exists(filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps")); got != c.kept || len(f.calls) != 2 {
			t.Errorf("%s: kept %v, ran %q", c.line, got, f.calls)
		}
	}
}

// rebuildInPlace makes the package p of the root r another build of
// its version, as installing a rebuilt package over it does: another
// file, another list of files, the hash of that in the database.
func rebuildInPlace(t *testing.T, r, content string) {
	t.Helper()
	meta := filepath.Join(r, "var/db/xbps/.p-files.plist")
	filesd, err := plist.DictFromFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	filesd.GetArray("files").Get(0).(*plist.Dict).SetString("sha256", sum([]byte(content)))
	os.WriteFile(filepath.Join(r, "usr/bin/p"), []byte(content), 0o644)
	raw := plist.Externalize(filesd)
	os.WriteFile(meta, raw, 0o644)
	dbfile := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	db, err := plist.DictFromFile(dbfile)
	if err != nil {
		t.Fatal(err)
	}
	db.GetDict("p").SetString("metafile-sha256", sum(raw))
	os.WriteFile(dbfile, plist.Externalize(db), 0o644)
}

// A version built again and installed over itself is a change: the
// record shows it, and going back takes the build that was there,
// from a file that is that build, not whatever has the version.
func TestRebuiltVersion(t *testing.T) {
	r := installedPkg(t, nil)
	kept := filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps")
	slx(t, &fake{}, "-r", r, "history", "-s")
	slx(t, &fake{}, "-r", r, "repack", "p")
	first, _ := os.ReadFile(kept)

	// Installed over itself by an operation of slxbps: recorded.
	f := &fake{}
	run := func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			rebuildInPlace(t, r, "rebuilt\n")
		}
		return f.run(tool, args, w)
	}
	var out, errb bytes.Buffer
	if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}, []string{"-r", r, "-y", "install", "-f", "p"}); rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	list, _, _ := slx(t, &fake{}, "-r", r, "history")
	since, _, _ := slx(t, &fake{}, "-r", r, "history", "--since", "1")
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "2"))
	if !strings.Contains(list, "install    +0 ~1 -0") || !strings.Contains(since, "  rebuilt    p-1.0_1\n") ||
		!strings.Contains(got, `"rebuilt":[{"name":"p","new":"p-1.0_1","old":"p-1.0_1"}]`) {
		t.Fatalf("the record:\n%s\n%s\n%s", list, since, got)
	}

	// Going back: the kept file is the build of operation 1, and is
	// taken though the repositories have the version (as the stand-in
	// says of every version), without their being asked.
	tl := &tools{}
	dry, stderr, rv := slx2(t, tl, "-r", r, "-n", "history", "--undo")
	if rv != 0 || !strings.Contains(dry, "0 from the cache, 0 from the repositories, 1 from the package files slxbps kept.") {
		t.Fatalf("status %d: %q %q", rv, dry, stderr)
	}
	if st, _, _ := slx(t, &fake{}, "-r", r, "status"); !strings.Contains(st, "Undo:          back to operation 1; every version it needs is at hand\n") {
		t.Fatalf("status:\n%s", st)
	}
	// The build installed now repacked too: it takes the plain name,
	// the first build makes room and is still what going back takes,
	// under the plain name in the repository made for xbps-install.
	slx(t, &fake{}, "-r", r, "repack", "p")
	ents, _ := os.ReadDir(filepath.Dir(kept))
	aside := ""
	for _, de := range ents {
		if strings.Contains(de.Name(), ".build-") {
			aside = filepath.Join(filepath.Dir(kept), de.Name())
		}
	}
	now, _ := os.ReadFile(kept)
	was, _ := os.ReadFile(aside)
	if len(ents) != 2 || string(now) == string(first) || string(was) != string(first) {
		t.Fatalf("kept files: %v", ents)
	}
	tl = &tools{}
	// The stand-in installs nothing: that the build is not back
	// afterwards is seen and said, not passed for success.
	if _, stderr, rv := slx2(t, tl, "-r", r, "-y", "--no-history", "history", "--undo"); rv != exitFailure || len(tl.calls) != 3 ||
		!strings.HasPrefix(tl.calls[0], "xbps-rindex -a -- "+r+"/var/db/slxbps/tmp-repo-"+strconv.Itoa(os.Getpid())+"-") || !strings.HasSuffix(tl.calls[0], "/p-1.0_1.noarch.xbps") ||
		!strings.Contains(stderr, "is another build than the one\noperation 1 had:\n  p-1.0_1\n") {
		t.Fatalf("status %d, ran %q: %q", rv, tl.calls, stderr)
	}
	// "delete-cache" knows both for files of a recorded version.
	if out, _, _ := slx(t, &fake{}, "-r", r, "delete-cache"); strings.Contains(out, "kept for going back") || !exists(aside) {
		t.Fatalf("delete-cache: %q", out)
	}
	// Without it, the kept file of the build that is installed now
	// is not the version of operation 1: the repositories are asked,
	// and may have it.
	os.Remove(aside)
	dry, _, rv = slx2(t, &tools{}, "-r", r, "-n", "history", "--undo")
	if rv != 0 || !strings.Contains(dry, "0 from the cache, 1 from the repositories.") {
		t.Fatalf("other build kept: status %d: %q", rv, dry)
	}
	// Nowhere: said, and nothing is changed.
	f = &fake{}
	_, stderr, rv = slx(t, f, "-r", r, "-y", "history", "--undo")
	if rv != exitFailure || !strings.Contains(stderr, "neither in the repositories nor in the cache") || len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "xbps-query ") {
		t.Fatalf("status %d, ran %q: %q", rv, f.calls, stderr)
	}
	if st, _, _ := slx(t, &fake{}, "-r", r, "status"); !strings.Contains(st, "Undo:          not as things are: 1 of the 1 version operation 1 had is nowhere") {
		t.Fatalf("status:\n%s", st)
	}
	// The other build in the cache is not it either, signed or not.
	os.MkdirAll(filepath.Join(r, "var/cache/xbps"), 0o755)
	os.WriteFile(filepath.Join(r, "var/cache/xbps/p-1.0_1.noarch.xbps"), now, 0o644)
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "history", "--undo", "--unverified"); rv != exitFailure || !strings.Contains(stderr, "neither in the repositories nor in the cache") {
		t.Fatalf("other build cached: status %d, ran %q: %q", rv, f.calls, stderr)
	}
	// The build of operation 1 there is, with --unverified.
	os.WriteFile(filepath.Join(r, "var/cache/xbps/p-1.0_1.noarch.xbps"), first, 0o644)
	tl = &tools{}
	// Without it the repositories' package is taken, and when that
	// is not the build (the stand-in installs nothing), the way to
	// the one in the cache is pointed at.
	if _, stderr, rv := slx2(t, &tools{}, "-r", r, "-y", "--no-history", "history", "--undo"); rv != exitFailure ||
		!strings.Contains(stderr, "The cache has that build, without a signature that stands: --unverified takes it.") {
		t.Fatalf("the hint: status %d: %q", rv, stderr)
	}
	// Taken before the repositories' package, which may be another.
	if dry, _, rv := slx2(t, &tools{}, "-r", r, "-n", "history", "--undo", "--unverified"); rv != 0 || !strings.Contains(dry, "1 from the cache, 0 from the repositories.") {
		t.Fatalf("the build cached: status %d: %q", rv, dry)
	}
	os.Remove(filepath.Join(r, "var/cache/xbps/p-1.0_1.noarch.xbps"))
	// An entry from before builds were recorded tells none apart.
	rebuildInPlace(t, r, "program\n")
	hist := filepath.Join(r, "var/db/slxbps/history/00000001.plist")
	data, _ := os.ReadFile(hist)
	i := strings.Index(string(data), "<key>metafile-sha256</key>")
	j := strings.Index(string(data)[i:], "</string>")
	if i < 0 || j < 0 {
		t.Fatal("the entry has no build")
	}
	os.WriteFile(hist, []byte(string(data)[:i]+string(data)[i+j+len("</string>"):]), 0o644)
	rebuildInPlace(t, r, "rebuilt\n")
	if since, _, rv := slx(t, &fake{}, "-r", r, "history", "--since", "1"); rv != 0 || since != "The packages are as they were after operation 1.\n" {
		t.Fatalf("an old entry: %q", since)
	}
}

// slx2 is slx over the stand-in whose repositories have every version.
func slx2(t *testing.T, f *tools, args ...string) (stdout, stderr string, rv int) {
	t.Helper()
	var out, errb bytes.Buffer
	rv = dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}, args)
	return out.String(), errb.String(), rv
}

// repack=true in the settings is --repack on every operation that
// has it; --no-repack leaves it out; a file that cannot be understood
// stops the operation before anything is run.
func TestRepackBySetting(t *testing.T) {
	kept := "var/db/slxbps/files/p-1.0_1.noarch.xbps"
	for _, c := range []struct {
		line string
		want bool
	}{
		{"-y remove p", true},
		{"-y remove --no-repack p", false},
		{"-y autoremove p", true},
		{"-y remove-orphans", false}, // p is no orphan: the dry run names nothing
		{"-y upgrade", true},
		{"-y upgrade --no-repack", false},
		{"-y upgrade --download-only", false},
		{"-n upgrade", false},
		{"-y install p", true},
		{"-y install --no-repack p", false},
	} {
		r := installedPkg(t, nil)
		os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("# keep the way back\nrepack=true\n"), 0o644)
		if rv, stderr := dryRunTools(r, !strings.Contains(c.line, "remove-orphans"), strings.Fields(c.line)...); rv != 0 {
			t.Errorf("%s: status %d: %q", c.line, rv, stderr)
		}
		if got := exists(filepath.Join(r, kept)); got != c.want {
			t.Errorf("%s: kept %v", c.line, got)
		}
	}
	// Without the file, nothing is repacked unasked.
	r := installedPkg(t, nil)
	if dryRunTools(r, true, "-y", "remove", "p"); exists(filepath.Join(r, kept)) {
		t.Error("repacked without being asked")
	}
	if dryRunTools(r, true, "-y", "remove", "--repack", "p"); !exists(filepath.Join(r, kept)) {
		t.Error("the stand-in does not lead to a repack at all")
	}
	os.Remove(filepath.Join(r, kept))
	for _, c := range []struct{ conf, line, msg string }{
		{"repak=true\n", "-y remove p", `etc/slxbps.conf: line 1: unknown setting "repak"`},
		{"repack=1\n", "-y upgrade", "repack is true or false"},
		// Also when an option decides: the file is still wrong.
		{"x\n", "-y install --repack p", `line 1: not "key=value"`},
		{"x\n", "-y remove-orphans --no-repack", `line 1: not "key=value"`},
	} {
		os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte(c.conf), 0o644)
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...); rv != exitFailure || !strings.Contains(stderr, c.msg) || len(f.calls) != 0 {
			t.Errorf("%s with %q: status %d, ran %q: %q", c.line, c.conf, rv, f.calls, stderr)
		}
	}
	// A package file given: refused before it is copied or indexed.
	xf := binpkg(t, filepath.Join(t.TempDir(), "x.xbps"), "x-1.0_1", "noarch")
	f2 := &fake{}
	if _, stderr, rv := slx(t, f2, "-r", r, "-y", "install", xf); rv != exitFailure || !strings.Contains(stderr, "not \"key=value\"") ||
		len(f2.calls) != 0 {
		t.Errorf("a file: status %d, ran %q: %q", rv, f2.calls, stderr)
	}
	// The root directory is the one XBPS' configuration names.
	outer := t.TempDir()
	os.MkdirAll(filepath.Join(outer, "etc/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(outer, "etc/xbps.d/r.conf"), []byte("rootdir="+r+"\n"), 0o644)
	f2 = &fake{}
	if _, stderr, rv := slx(t, f2, "-r", outer, "-y", "remove", "p"); rv != exitFailure || !strings.Contains(stderr, r+"/etc/slxbps.conf: line 1") || len(f2.calls) != 0 {
		t.Errorf("rootdir of xbps.d: status %d, ran %q: %q", rv, f2.calls, stderr)
	}
	// A directory in its place, and both options at once.
	os.Remove(filepath.Join(r, "etc/slxbps.conf"))
	os.Mkdir(filepath.Join(r, "etc/slxbps.conf"), 0o755)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "upgrade"); rv != exitFailure || !strings.Contains(stderr, "not a regular file") {
		t.Errorf("a directory: status %d: %q", rv, stderr)
	}
	os.Remove(filepath.Join(r, "etc/slxbps.conf"))
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "upgrade", "--repack", "--no-repack"); rv != exitUsage || !strings.Contains(stderr, "only one of --repack and --no-repack") {
		t.Errorf("both: status %d: %q", rv, stderr)
	}
	// What reads only is not stopped by the file.
	os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("x\n"), 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "list-installed"); rv != 0 {
		t.Errorf("list-installed: status %d: %q", rv, stderr)
	}
}

// dryRunTools runs slxbps over tools whose dry run says, when names
// is set, that p-1.0_1 is removed (xbps-remove) or updated
// (xbps-install), and which change nothing.
func dryRunTools(r string, names bool, line ...string) (int, string) {
	run := func(tool string, args []string, w io.Writer) int {
		if w != nil && names && len(args) > 0 && args[0] == "-n" {
			if tool == "xbps-remove" {
				io.WriteString(w, "p-1.0_1 remove noarch /repo 1 1\n")
			} else if tool == "xbps-install" {
				io.WriteString(w, "p-1.1_1 update noarch /repo 1 1\n")
			}
		}
		return 0
	}
	var out, errb bytes.Buffer
	rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}, append([]string{"-r", r, "-R", "/repo"}, line...))
	return rv, errb.String()
}

// Going back removes and replaces versions too, and keeps the way
// forward again when asked to, by the option or by the setting.
func TestTakebackRepacks(t *testing.T) {
	for _, c := range []struct {
		conf   string
		target history.State
		opts   []string
		want   bool
	}{
		{"", history.State{}, nil, false},
		{"", history.State{}, []string{"--repack"}, true},
		{"repack=true\n", history.State{}, nil, true},
		{"repack=true\n", history.State{}, []string{"--no-repack"}, false},
		{"repack=true\n", history.State{"p": {Pkgver: "p-0.9_1", State: "installed"}}, nil, true},
		{"repack=true\n", history.State{"q": {Pkgver: "q-1_1", State: "installed"}, "p": {Pkgver: "p-1.0_1", State: "installed"}}, nil, false},
	} {
		r := installedPkg(t, nil)
		if c.conf != "" {
			os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte(c.conf), 0o644)
		}
		if err := history.Open(r).Add(&history.Entry{Type: "snapshot", State: c.target}); err != nil {
			t.Fatal(err)
		}
		tl := &tools{}
		_, stderr, rv := slx2(t, tl, append([]string{"-r", r, "-y", "--no-history", "history", "--takeback", "1"}, c.opts...)...)
		if got := exists(filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps")); rv != 0 || got != c.want {
			t.Errorf("%q %v %v: status %d, kept %v, ran %q: %q", c.conf, c.target, c.opts, rv, got, tl.calls, stderr)
		}
	}
	// A settings file that is wrong stops it before anything is run.
	r := installedPkg(t, nil)
	os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("x\n"), 0o644)
	history.Open(r).Add(&history.Entry{Type: "snapshot", State: history.State{}})
	tl := &tools{}
	if _, stderr, rv := slx2(t, tl, "-r", r, "-y", "history", "--undo"); rv != exitFailure || !strings.Contains(stderr, "not \"key=value\"") || len(tl.calls) != 0 {
		t.Errorf("status %d, ran %q: %q", rv, tl.calls, stderr)
	}
}

func TestFailedCheck(t *testing.T) {
	out := "ERROR: b: unexistent file /usr/bin/b.\nERROR: b: files check FAILED.\n" +
		"ERROR: a: conf files check FAILED.\nERROR: a: files check FAILED.\n" +
		"ERROR: c: dependency not satisfied: x>=1\nERROR: d: broken symlink /x (target: /y)\n" +
		"Failed to check `b'\nERROR: files check FAILED.\nWARNING: e: files check FAILED.\nERROR: f: files check FAILED\n"
	if got := failedCheck(out); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("%q", got)
	}
}

// checkTools stands in for the tools of a check: xbps-pkgdb says the
// files of p failed until xbps-install has run, xbps-query says the
// repositories have a version when inRepo is set.
type checkTools struct {
	calls     []string
	inRepo    bool
	installed bool
	installRv int
	alsoQ     bool // q fails the check whatever is installed
}

func (c *checkTools) run(tool string, args []string, w io.Writer) int {
	c.calls = append(c.calls, tool+" "+strings.Join(args, " "))
	switch {
	case tool == "xbps-query":
		if !c.inRepo {
			return 2
		}
		io.WriteString(w, args[len(args)-1]+"\n")
	case tool == "xbps-install":
		c.installed = c.installRv == 0
		return c.installRv
	case tool == "xbps-pkgdb" && !strings.Contains(strings.Join(args, " "), " -m "):
		if !c.installed {
			io.WriteString(w, "ERROR: p: hash mismatch for /usr/bin/p.\nERROR: p: files check FAILED.\n")
		}
		if !c.installed || c.alsoQ {
			io.WriteString(w, "ERROR: q: dependency not satisfied: x\n")
			return 1
		}
	}
	return 0
}

func (c *checkTools) slx(stdin string, args ...string) (string, string, int) {
	var out, errb bytes.Buffer
	rv := dispatch(&env{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errb, run: c.run}, args)
	return out.String(), errb.String(), rv
}

// check --reinstall: the package whose files failed is installed
// again at its version, its marks taken off for that and put back,
// and checked again; what is not there to install from stops it
// before anything is changed.
func TestCheckReinstall(t *testing.T) {
	r := installedPkg(t, nil) // p-1.0_1, on hold
	R := "-r " + r
	c := &checkTools{inRepo: true, alsoQ: true}
	out, stderr, rv := c.slx("", "-r", r, "-y", "--no-history", "check", "--reinstall")
	if c2 := (&checkTools{inRepo: true}); true {
		if _, _, rv := c2.slx("", "-r", r, "-y", "--no-history", "check", "--reinstall"); rv != 0 {
			t.Fatalf("all put right: status %d, ran %q", rv, c2.calls)
		}
	}
	want := []string{
		"xbps-pkgdb " + R + " -a",
		"xbps-query " + R + " -R -p pkgver -- p-1.0_1",
		"xbps-pkgdb " + R + " -m unhold -- p",
		"xbps-install " + R + " -y -f -- p-1.0_1",
		"xbps-pkgdb " + R + " -m hold -- p",
		"xbps-pkgdb " + R + " -a",
	}
	// The status is the whole check's, done again: p is put right
	// and q still wants a dependency.
	if rv != 1 || !reflect.DeepEqual(c.calls, want) || !strings.Contains(stderr, "ERROR: p: files check FAILED.\n") ||
		!strings.Contains(out, "To be installed again:\n  p-1.0_1\n") {
		t.Fatalf("status %d, ran %q\n%s\n%s", rv, c.calls, out, stderr)
	}
	// A dry run shows it and keeps the status of the check; so does
	// an answer that is not yes.
	for _, line := range [][]string{{"-n", "check", "--reinstall", "p"}, {"check", "--reinstall", "p"}} {
		c = &checkTools{inRepo: true}
		out, _, rv = c.slx("n\n", append([]string{"-r", r}, line...)...)
		if rv != 1 || len(c.calls) != 2 || c.calls[0] != "xbps-pkgdb "+R+" -- p" || !strings.Contains(out, "Nothing was changed.\n") {
			t.Errorf("%q: status %d, ran %q\n%s", line, rv, c.calls, out)
		}
	}
	// Nowhere to install it from.
	c = &checkTools{}
	if _, stderr, rv = c.slx("", "-r", r, "-y", "check", "--reinstall"); rv != exitFailure || len(c.calls) != 2 ||
		!strings.Contains(stderr, "and cannot be installed again:\n  p-1.0_1\nNothing was changed.") {
		t.Errorf("nowhere: status %d, ran %q: %q", rv, c.calls, stderr)
	}
	// The file slxbps kept of this build is taken, before the
	// repositories are asked.
	slx(t, &fake{}, "-r", r, "repack", "p")
	c = &checkTools{}
	if _, _, rv = c.slx("", "-r", r, "-y", "--no-history", "check", "--reinstall"); rv != 0 || len(c.calls) != 6 ||
		!strings.HasPrefix(c.calls[1], "xbps-rindex -a -- ") || !strings.Contains(c.calls[3], " -f --repository=") {
		t.Errorf("from the kept file: status %d, ran %q", rv, c.calls)
	}
	// An installation that fails: the marks are back, the status is
	// its own, and no second check passes for success.
	c = &checkTools{inRepo: true, installRv: 19}
	if _, _, rv = c.slx("", "-r", r, "-y", "--no-history", "check", "--reinstall", "--unverified"); rv != 19 || len(c.calls) != 5 ||
		c.calls[len(c.calls)-1] != "xbps-pkgdb "+R+" -m hold -- p" {
		t.Errorf("failed install: status %d, ran %q", rv, c.calls)
	}
	// Still broken afterwards: the second check says so.
	c = &checkTools{inRepo: true}
	run := func(tool string, args []string, w io.Writer) int {
		rv := c.run(tool, args, w)
		c.installed = false
		return rv
	}
	var o, eb bytes.Buffer
	if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &o, stderr: &eb, run: run}, []string{"-r", r, "-y", "--no-history", "check", "--reinstall"}); rv != 1 {
		t.Errorf("still broken: status %d", rv)
	}
	// What the repositories had was another build: the files are
	// whole, they are not those that were there, and that is said.
	c = &checkTools{inRepo: true}
	run = func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			rebuildInPlace(t, r, "rebuilt\n")
		}
		return c.run(tool, args, w)
	}
	os.Remove(filepath.Join(r, "var/db/slxbps/files/p-1.0_1.noarch.xbps"))
	eb.Reset()
	if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &o, stderr: &eb, run: run}, []string{"-r", r, "-y", "--no-history", "check", "--reinstall"}); rv != exitFailure ||
		!strings.Contains(eb.String(), "the repositories had another build of these than the one that was installed:\n  p-1.0_1\n") {
		t.Errorf("another build: status %d: %q", rv, eb.String())
	}
	// The state is read under the lock: what another slxbps put
	// there meanwhile is what is installed again, not what was there
	// when this one was started.
	r2 := installedPkg(t, nil)
	wait := whileLocked(t, r2, func() {
		db := filepath.Join(r2, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		os.WriteFile(db, []byte(strings.ReplaceAll(string(data), "p-1.0_1", "p-1.1_1")), 0o644)
	})
	c = &checkTools{inRepo: true}
	c.slx("", "-r", r2, "-y", "--no-history", "check", "--reinstall")
	wait()
	if len(c.calls) < 4 || !strings.HasSuffix(c.calls[3], " -f -- p-1.1_1") {
		t.Errorf("under the lock: ran %q", c.calls)
	}
	// Nothing that installing again puts right: the check alone.
	f := &fake{}
	if _, _, rv := slx(t, f, "-r", r, "-y", "check", "--reinstall", "p"); rv != 0 || len(f.calls) != 1 {
		t.Errorf("nothing broken: status %d, ran %q", rv, f.calls)
	}
	for _, c := range []struct{ line, msg string }{
		{"check --conf-files --reinstall", "--conf-files lists"},
		{"-n check --conf-files", "--conf-files lists"},
		{"-n check", "--dry-run and --unverified are for --reinstall"},
		{"check --unverified p", "--dry-run and --unverified are for --reinstall"},
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...); rv != exitUsage || !strings.Contains(stderr, c.msg) || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q: %q", c.line, rv, f.calls, stderr)
		}
	}
}
