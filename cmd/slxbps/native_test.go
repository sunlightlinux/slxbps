package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// root makes a root directory whose package database has the packages
// given: "name-version", then "+auto" for a dependency, then the names
// it depends on.
func root(t *testing.T, pkgs ...string) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>`)
	for _, p := range pkgs {
		f := strings.Fields(p)
		auto := false
		if len(f) > 1 && f[1] == "+auto" {
			auto = true
			f = append(f[:1], f[2:]...)
		}
		name := f[0][:strings.LastIndexByte(f[0], '-')]
		b.WriteString("<key>" + name + "</key><dict>")
		if auto {
			b.WriteString("<key>automatic-install</key><true/>")
		}
		b.WriteString("<key>pkgver</key><string>" + f[0] + "</string>")
		if len(f) > 1 {
			b.WriteString("<key>run_depends</key><array>")
			for _, d := range f[1:] {
				b.WriteString("<string>" + d + "&gt;=0</string>")
			}
			b.WriteString("</array>")
		}
		b.WriteString("<key>state</key><string>installed</string></dict>")
	}
	b.WriteString("</dict></plist>\n")
	db := filepath.Join(dir, "var/db/xbps")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(db, "pkgdb-0.38.plist"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWhy(t *testing.T) {
	// app and tool were asked for. lib is needed by both, by tool
	// directly and through mid; the shorter way is shown. deep is
	// under a requested package that another requested one needs:
	// the search stops at the first. orphan is needed by nothing, and
	// loop1 and loop2 only by each other.
	r := root(t,
		"app-1.0_1 mid tool",
		"tool-2.0_1 lib deep",
		"mid-1.0_1 +auto lib",
		"lib-3.0_1 +auto",
		"deep-1.0_1 +auto",
		"orphan-1.0_1 +auto",
		"loop1-1.0_1 +auto loop2",
		"loop2-1.0_1 +auto loop1",
	)
	for _, c := range []struct {
		pkg, want string
		rv        int
	}{
		{"lib", "lib-3.0_1 was installed as a dependency. It is needed by:\n" +
			"  app-1.0_1 -> mid-1.0_1 -> lib-3.0_1\n" +
			"  tool-2.0_1 -> lib-3.0_1\n", 0},
		{"deep", "deep-1.0_1 was installed as a dependency. It is needed by:\n  tool-2.0_1 -> deep-1.0_1\n", 0},
		{"tool", "tool-2.0_1 was installed on request. It is also needed by:\n  app-1.0_1 -> tool-2.0_1\n", 0},
		{"app", "app-1.0_1 was installed on request.\n", 0},
		{"orphan", "orphan-1.0_1 was installed as a dependency, and nothing installed on request needs it any more.\n" +
			"\"slxbps remove-orphans\" removes such packages.\n", 0},
		{"loop1", "loop1-1.0_1 was installed as a dependency, and nothing installed on request needs it any more.\n" +
			"\"slxbps remove-orphans\" removes such packages.\n", 0},
		{"lib-3.0_1", "lib-3.0_1 was installed as a dependency. It is needed by:\n" +
			"  app-1.0_1 -> mid-1.0_1 -> lib-3.0_1\n" +
			"  tool-2.0_1 -> lib-3.0_1\n", 0},
		{"nothing", "", 2},
	} {
		f := &fake{}
		out, stderr, rv := slx(t, f, "-r", r, "why", c.pkg)
		if out != c.want || rv != c.rv || len(f.calls) != 0 {
			t.Errorf("why %s: status %d, stderr %q\n%s", c.pkg, rv, stderr, out)
		}
	}
	// Several: each answered, a blank line between, the failure kept.
	out, stderr, rv := slx(t, &fake{}, "-r", r, "why", "app", "nothing", "orphan")
	if rv != 2 || !strings.Contains(stderr, "nothing is not installed") ||
		!strings.HasPrefix(out, "app-1.0_1 was installed on request.\n\n") || !strings.Contains(out, "\norphan-1.0_1 was") {
		t.Errorf("several: status %d, stderr %q\n%s", rv, stderr, out)
	}
}

// list-installed --needed-by: the nearest package asked for that needs
// each, and the way from it.
func TestListInstalledNeededBy(t *testing.T) {
	// deep is needed by zed directly and by app through mid.
	r := root(t,
		"app-1.0_1 mid",
		"zed-2.0_1 deep app",
		"mid-1.0_1 +auto low deep",
		"low-1.0_1 +auto",
		"deep-3.0_1 +auto",
		"orphan-1.0_1 +auto",
		"loop1-1.0_1 +auto loop2",
		"loop2-1.0_1 +auto loop1",
	)
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "list-installed", "-a", "--needed-by")
	want := "PACKAGE       NEEDED BY\n" +
		"deep-3.0_1    zed-2.0_1\n" +
		"loop1-1.0_1   -\n" +
		"loop2-1.0_1   -\n" +
		"low-1.0_1     app-1.0_1 -> mid-1.0_1\n" +
		"mid-1.0_1     app-1.0_1\n" +
		"orphan-1.0_1  -\n"
	if out != want || stderr != "" || rv != 0 || len(f.calls) != 0 {
		t.Errorf("status %d, ran %q, %q\n%s", rv, f.calls, stderr, out)
	}
	// Of those asked for too, which need no reason and may have one.
	if out, _, _ := slx(t, f, "-r", r, "list-installed", "-m", "--needed-by"); out != "PACKAGE    NEEDED BY\napp-1.0_1  zed-2.0_1\nzed-2.0_1  -\n" {
		t.Errorf("-m:\n%s", out)
	}
	got := compact(jsonOf(t, f, 0, "-r", r, "list-installed", "-a", "--needed-by"))
	if !strings.Contains(got, `"name":"low","needed_by":["app-1.0_1","mid-1.0_1"],"pkgver"`) || !strings.Contains(got, `"name":"orphan","needed_by":[],"pkgver"`) {
		t.Errorf("json: %s", got)
	}
	if _, stderr, rv := slx(t, f, "-r", r, "list-installed", "--needed-by", "--size"); rv != exitUsage || !strings.Contains(stderr, "only one of") {
		t.Errorf("with --size: status %d, %q", rv, stderr)
	}
}

// A package database that cannot be read is an error, not an empty
// system: recorded as one, every package would count as removed.
func TestUnreadablePkgdb(t *testing.T) {
	r := root(t, "app-1.0_1")
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"history", "history -s", "-y install foo", "why app"} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitFailure || !strings.Contains(stderr, "cannot read the package database") || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q, stderr %q", line, rv, f.calls, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(r, "var/db/slxbps/history")); !os.IsNotExist(err) {
		t.Errorf("a history was started: %v", err)
	}
}
