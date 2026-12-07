package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// The files in testdata are from a package the C xbps-create 0.60.7
// made of the destdir built below, with the same options: its
// props.plist, its files.plist and the names of its members, in order.
// The property lists do not say who built the package or when, so they
// have to be the same here, byte for byte.
func TestPackageMatchesUpstream(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "xbps-create")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	pkg := filepath.Join(dir, "pkg")
	for _, d := range []string{"usr/bin", "etc", "usr/lib", "usr/share/empty"} {
		if err := os.MkdirAll(filepath.Join(pkg, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct {
		name, data string
		mode       os.FileMode
	}{
		{"usr/bin/tool", "#!/bin/sh\n", 0755},
		{"etc/tool.conf", "conf\n", 0644},
		{"usr/lib/libtool.so.1", "lib\n", 0644},
	} {
		if err := os.WriteFile(filepath.Join(pkg, f.name), []byte(f.data), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("libtool.so.1", filepath.Join(pkg, "usr/lib/libtool.so")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(pkg, "usr/bin/tool"), filepath.Join(pkg, "usr/bin/tool2")); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1700000000, 0)
	filepath.Walk(pkg, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode()&os.ModeSymlink == 0 {
			os.Chtimes(p, when, when)
		}
		return nil
	})

	cmd := exec.Command(bin, "-q", "-A", "noarch", "-n", "tool-1.0_1", "-s", "A tool",
		"--config-files", "/etc/tool.conf", "-D", "dep>=1", "-H", "http://example.org",
		"-l", "MIT", "-m", "Maint <m@example.org>", "--compression", "none", "pkg")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("xbps-create: %v\n%s", err, out)
	}
	binpkg := filepath.Join(dir, "tool-1.0_1.noarch.xbps")

	for _, member := range []string{"props.plist", "files.plist"} {
		want, err := os.ReadFile("testdata/" + member)
		if err != nil {
			t.Fatal(err)
		}
		got, err := xbps.ArchiveFetchFile(binpkg, "/"+member)
		if err != nil {
			t.Fatalf("%s: %v", member, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the C tool's:\n%s", member, got)
		}
	}

	want, err := os.ReadFile("testdata/members.txt")
	if err != nil {
		t.Fatal(err)
	}
	a, err := xbps.OpenArchive(binpkg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var names []string
	for {
		hdr, err := a.Next()
		if err != nil {
			break
		}
		names = append(names, hdr.Name)
		if hdr.Name == "./usr/bin/tool" && hdr.Linkname != "./usr/bin/tool2" {
			t.Errorf("the second link is not a hard link to the first: %q", hdr.Linkname)
		}
	}
	if got := strings.Join(names, "\n") + "\n"; got != string(want) {
		t.Errorf("members:\n%swant:\n%s", got, want)
	}

	// Nothing but the package is left in the directory.
	left, _ := os.ReadDir(dir)
	if len(left) != 3 {
		t.Errorf("%d entries left beside the package", len(left))
	}
}
