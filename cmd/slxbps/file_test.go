package main

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// binpkg writes a package file that has only its properties.
func binpkg(t *testing.T, path, pkgver, arch string) string {
	t.Helper()
	props := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>` +
		"<key>architecture</key><string>" + arch + "</string><key>pkgver</key><string>" + pkgver + "</string></dict></plist>\n"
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
			for _, e := range ents {
				target, _ := os.Readlink(filepath.Join(repo, e.Name()))
				listed = append(listed, e.Name()+" -> "+target)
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
	for _, c := range []struct{ files, msg string }{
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
