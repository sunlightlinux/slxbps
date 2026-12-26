package xbps

import (
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// The name and the origin of a package found in a repository are the
// name of its pkgver and the repository that has the entry, whatever
// the entry itself says: an index is not signed, and with these two a
// transaction decides which installed package it replaces, where the
// binary package is and how it is verified.
func TestRepoGetPkgNameAndOriginAreNotTheIndexs(t *testing.T) {
	for _, c := range []struct {
		name, pkgname, repository string
	}{
		{"both, of another package and repository", "V", "/another/repository"},
		{"both, the name of another package", "V", "/the/repository"},
		{"both, another repository", "T", "/another/repository"},
		{"both, as they would be set", "T", "/the/repository"},
		{"the name alone", "V", ""},
		{"the repository alone", "", "/another/repository"},
		{"neither", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			entry := func() *plist.Dict {
				d := plist.NewDict()
				d.SetString("pkgver", "T-1.0_1")
				d.Set("provides", func() *plist.Array { a := plist.NewArray(); a.AddString("vt-1.0_1"); return a }())
				if c.pkgname != "" {
					d.SetString("pkgname", c.pkgname)
				}
				if c.repository != "" {
					d.SetString("repository", c.repository)
				}
				return d
			}
			check := func(how string, d *plist.Dict) {
				t.Helper()
				if d == nil {
					t.Fatalf("%s: not found", how)
				}
				if got := d.Str("pkgname"); got != "T" {
					t.Errorf("%s: pkgname %q, want the name of pkgver, T", how, got)
				}
				if got := d.Str("repository"); got != "/the/repository" {
					t.Errorf("%s: repository %q, want the one that has the entry", how, got)
				}
			}
			idx := plist.NewDict()
			idx.Set("T", entry())
			r := &Repo{h: &Handle{}, URI: "/the/repository", Idx: idx}
			d, _ := r.GetPkg("T")
			check("GetPkg", d)
			d, _ = r.GetPkg("T")
			check("GetPkg again", d)

			idx = plist.NewDict()
			idx.Set("T", entry())
			r = &Repo{h: &Handle{}, URI: "/the/repository", Idx: idx}
			check("GetVirtualpkg", r.GetVirtualpkg("vt"))
		})
	}
}
