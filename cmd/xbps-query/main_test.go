package main

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// -X looks the package up once, as xbps_pkgdb_get_pkg_revdeps() does: a
// pattern that is none is said once, not once for the lookup and once
// more to find out why there was nothing.
func TestRevdepsLooksThePackageUpOnce(t *testing.T) {
	r := t.TempDir()
	db := plist.NewDict()
	for _, pv := range []string{"aa-1.0_1", "bb-1.0_1"} {
		d := plist.NewDict()
		d.SetString("pkgver", pv)
		d.SetString("state", "installed")
		if pv[0] == 'b' {
			deps := plist.NewArray()
			deps.Add(plist.String("aa>=0"))
			d.Set("run_depends", deps)
		}
		db.Set(pv[:2], d)
	}
	if err := os.MkdirAll(filepath.Join(r, "var/db/xbps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := plist.WriteFile(filepath.Join(r, "var/db/xbps", xbps.PkgdbFile), db); err != nil {
		t.Fatal(err)
	}
	h := &xbps.Handle{Rootdir: r, Confdir: filepath.Join(r, "none")}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	var errs bytes.Buffer
	old := xbps.Stderr
	xbps.Stderr = &errs
	defer func() { xbps.Stderr = old }()
	for _, c := range []struct {
		pkg  string
		rv   int
		said string
	}{
		{"*", int(syscall.ENOENT), "ERROR: invalid pkgpattern: *\n"},
		{"[", int(syscall.ENOENT), "ERROR: invalid pkgpattern: [\n"},
		{"nosuch", int(syscall.ENOENT), ""},
		{"bb", 0, ""},
		{"aa", 0, ""},
	} {
		errs.Reset()
		if rv := showPkgRevdeps(h, c.pkg, false); rv != c.rv || errs.String() != c.said {
			t.Errorf("-X %s: status %d, said %q; want %d, %q", c.pkg, rv, errs.String(), c.rv, c.said)
		}
	}
}
