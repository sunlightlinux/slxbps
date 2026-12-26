package xbps

import (
	"syscall"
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

// An index is a dictionary of entries by package name. An entry kept
// under another name than the one of its pkgver is not found: asked
// for T, the transaction would compare versions and read the hold of
// the installed T, and then act on the package the entry is of.
func TestRepoGetPkgEntryUnderAnotherName(t *testing.T) {
	entry := func(pkgver string, provides ...string) *plist.Dict {
		d := plist.NewDict()
		d.SetString("pkgver", pkgver)
		d.SetString("architecture", "noarch")
		if len(provides) != 0 {
			a := plist.NewArray()
			for _, p := range provides {
				a.AddString(p)
			}
			d.Set("provides", a)
		}
		return d
	}
	installed := func(pkgver string, hold bool) *plist.Dict {
		d := entry(pkgver)
		d.SetString("state", "installed")
		if hold {
			d.SetBool("hold", true)
		}
		return d
	}
	// The index has V-4.0_1 under T and nothing under V; T-1.0_1
	// and V-5.0_1 are installed, V on hold.
	idx := plist.NewDict()
	idx.Set("T", entry("V-4.0_1", "vt-1.0_1"))
	h := &Handle{Repositories: []string{"/the/repository"}, pkgdb: plist.NewDict(), vpkgd: plist.NewDict()}
	r := &Repo{h: h, URI: "/the/repository", Idx: idx}
	h.rpool = []*Repo{r}
	h.pkgdb.Set("T", installed("T-1.0_1", false))
	h.pkgdb.Set("V", installed("V-5.0_1", true))

	if d, e := r.GetPkg("T"); d != nil || e != syscall.ENOENT {
		t.Errorf("GetPkg(T) = %v, %v; want not found, ENOENT", d.Str("pkgver"), e)
	}
	if d, _ := r.GetPkg("V-4.0_1"); d != nil {
		t.Errorf("GetPkg(V-4.0_1) = %v; want not found", d.Str("pkgver"))
	}
	if d := r.GetVirtualpkg("vt"); d != nil {
		t.Errorf("GetVirtualpkg(vt) = %v; want not found", d.Str("pkgver"))
	}
	for _, force := range []bool{false, true} {
		h.transd = nil
		rv := h.transFindPkg("T", force)
		var queued []string
		for _, o := range h.transd.GetArray("packages").Items() {
			d, _ := o.(*plist.Dict)
			queued = append(queued, d.Str("pkgver"))
			if d.Get("hold") != nil {
				queued = append(queued, "on hold")
			}
		}
		if rv != int(syscall.ENOENT) || len(queued) != 0 {
			t.Errorf("transFindPkg(T, force %v) = %d, in the transaction %q; want ENOENT and nothing: V is on hold at 5.0_1",
				force, rv, queued)
		}
	}
	// An entry with no usable pkgver is still an error of the index.
	idx.Set("B", entry("broken"))
	if d, e := r.GetPkg("B"); d != nil || e != syscall.EINVAL {
		t.Errorf("GetPkg of an entry without a name in its pkgver = %v, %v; want EINVAL", d, e)
	}
	// The entry under its own name is found.
	idx.Set("V", entry("V-5.1_1"))
	if d, e := r.GetPkg("V"); d.Str("pkgver") != "V-5.1_1" || e != 0 {
		t.Errorf("GetPkg(V) = %v, %v; want V-5.1_1", d.Str("pkgver"), e)
	}
}
