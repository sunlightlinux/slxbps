package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// As root, slxbps writes nothing of its own through a symbolic link
// under the root directory: a root directory another user may write
// would otherwise have it create or truncate files anywhere.
func TestStateLinks(t *testing.T) {
	old := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot = old })
	elsewhere := t.TempDir()
	for _, p := range []string{"var/db/slxbps", heldNotePath, "var/db/slxbps/history"} {
		r := root(t, "foo-1.0_1")
		os.MkdirAll(filepath.Join(r, filepath.Dir(p)), 0o755)
		if err := os.Symlink(elsewhere, filepath.Join(r, p)); err != nil {
			t.Fatal(err)
		}
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "hold", "foo")
		if rv != exitFailure || len(f.calls) != 0 || stderr != "slxbps: "+filepath.Join(r, p)+" is a symbolic link: slxbps does not write its state through one; nothing was done\n" {
			t.Errorf("%s: status %d, ran %q, %q", p, rv, f.calls, stderr)
		}
		if _, _, rv := slx(t, &fake{}, "-r", r, "help"); rv != 0 {
			t.Errorf("%s: help: status %d", p, rv)
		}
		asRoot = func() bool { return false }
		if _, _, rv := slx(t, &fake{}, "-r", r, "list-installed"); rv != 0 {
			t.Errorf("%s: as a user: status %d", p, rv)
		}
		asRoot = func() bool { return true }
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Errorf("written through the link: %v", ents)
	}

	// The note of what is held for an upgrade is not written through
	// a link, whatever made it.
	target := filepath.Join(t.TempDir(), "shadow")
	os.WriteFile(target, []byte("keep"), 0o644)
	note := filepath.Join(t.TempDir(), "held-for-upgrade")
	os.Symlink(target, note)
	if err := writeNote(note, []string{"foo"}); err == nil {
		t.Errorf("writeNote wrote through a link")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("the target is %q", b)
	}
}

// --purge takes no path of the package database out of the root
// directory: not by "..", not through a directory that is a link.
func TestPurgeStaysInRoot(t *testing.T) {
	r := root(t, "p-1.0_1")
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "x.conf.new-1.0_1"), []byte("host"), 0o644)
	os.WriteFile(filepath.Join(outside, "x.conf"), []byte("host"), 0o644)
	rel, _ := filepath.Rel(filepath.Join(r, "etc"), outside)
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.Symlink(outside, filepath.Join(r, "etc/linked"))
	os.MkdirAll(filepath.Join(r, "etc/p"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/p/p.conf"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/p/p.conf.new-1.0_1"), []byte("new"), 0o644)
	files := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>conf_files</key><array>
<dict><key>file</key><string>/etc/` + rel + `/x.conf</string><key>sha256</key><string>00</string></dict>
<dict><key>file</key><string>/etc/linked/x.conf</string><key>sha256</key><string>00</string></dict>
<dict><key>file</key><string>/etc/p/p.conf</string><key>sha256</key><string>00</string></dict>
</array></dict></plist>
`
	os.WriteFile(filepath.Join(r, "var/db/xbps/.p-files.plist"), []byte(files), 0o644)
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: (&fake{}).run}
	e.opts = options{"rootdir": {r}}
	_, leftover := purgeTargets(e, []string{"p-1.0_1"})
	got := leftover["p"]
	// The link is found as a candidate; purgeLeftover leaves it, its
	// directory being out of the root.
	for _, f := range got {
		if !strings.HasPrefix(f, r+"/") {
			t.Errorf("a path out of the root: %q", got)
		}
	}
	setPkgdb(t, r)
	if rv := purgeLeftover(e, leftover); rv != exitOK {
		t.Errorf("purgeLeftover: %d", rv)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.conf.new-1.0_1")); err != nil {
		t.Errorf("removed outside the root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r, "etc/p/p.conf.new-1.0_1")); err == nil {
		t.Errorf("the file in the root stays")
	}
}

// The repository installed from at a takeback has copies of the
// cached files, in slxbps's own directory, not links to the cache;
// a copy whose signature does not stand is refused.
func TestCacheRepositoryCopies(t *testing.T) {
	r := root(t, "p-1.0_1")
	cache := t.TempDir()
	f := filepath.Join(cache, "p-1.0_1.noarch.xbps")
	os.WriteFile(f, []byte("package"), 0o644)
	tl := &tools{}
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: tl.run}
	e.opts = options{"rootdir": {r}}
	dir, err := cacheRepository(e, []string{f})
	if err != nil {
		t.Fatal(err)
	}
	copy := filepath.Join(dir, "p-1.0_1.noarch.xbps")
	fi, err := os.Lstat(copy)
	if err != nil || !fi.Mode().IsRegular() || !strings.HasPrefix(dir, filepath.Join(r, "var/db/slxbps")+"/") {
		t.Errorf("%s: %v, %v", copy, fi, err)
	}
	os.WriteFile(f, []byte("another"), 0o644)
	if b, _ := os.ReadFile(copy); string(b) != "package" {
		t.Errorf("the copy follows the cache: %q", b)
	}
	// A signature beside it that no accepted key made.
	os.WriteFile(f+".sig2", []byte("not a signature"), 0o644)
	if _, err := cacheRepository(e, []string{f}); err == nil || !strings.Contains(err.Error(), "its signature does not stand any more") {
		t.Errorf("unsigned copy: %v", err)
	}
	e.opts["unverified"] = []string{""}
	if _, err := cacheRepository(e, []string{f}); err != nil {
		t.Errorf("--unverified: %v", err)
	}
}

// As root, a tool of SLXBPS_TOOLS that another user may replace is
// not run.
func TestToolsForRoot(t *testing.T) {
	old := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot = old })
	if fi, err := os.Stat("/usr/bin/env"); err != nil || fi.Mode().Perm()&0o022 != 0 {
		t.Skip("no /usr/bin/env of root's")
	}
	t.Setenv("SLXBPS_TOOLS", "/usr/bin")
	if p, err := toolPath("env"); err != nil || p != "/usr/bin/env" {
		t.Errorf("/usr/bin: %q, %v", p, err)
	}
	mine := t.TempDir()
	os.WriteFile(filepath.Join(mine, "xbps-query"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("SLXBPS_TOOLS", mine)
	if os.Geteuid() != 0 {
		if _, err := toolPath("xbps-query"); err == nil || !strings.Contains(err.Error(), "may be changed by another user than root: not run as root") {
			t.Errorf("a user's directory: %v", err)
		}
	}
	asRoot = func() bool { return false }
	if p, err := toolPath("xbps-query"); err != nil || p != filepath.Join(mine, "xbps-query") {
		t.Errorf("as a user: %q, %v", p, err)
	}
}
