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

// Whether a package is on hold, locked to its repository or installed
// automatically is the user's to say, and kept in the package
// database, where the library marks a package that is being updated
// too. An index, which is not signed, that says so of an entry is not
// listened to: the package is installed as asked, and the database
// gets no mark the user or the library did not make. The same for
// what the library records of a package it registers: that another
// took its place, when it was installed, the hash of its files list.
func TestRepoGetPkgMarksAreNotTheIndexs(t *testing.T) {
	marks := []string{"alternatives-update", "automatic-install", "hold", "install-date", "metafile-sha256", "replaced", "repolock"}
	entry := func(pkgver string, annotated bool) *plist.Dict {
		d := plist.NewDict()
		d.SetString("pkgver", pkgver)
		d.SetString("architecture", "noarch")
		a := plist.NewArray()
		a.AddString("vt-1.0_1")
		d.Set("provides", a)
		for _, k := range marks {
			if k == "install-date" || k == "metafile-sha256" {
				d.SetString(k, "of the index")
				continue
			}
			d.SetBool(k, true)
		}
		if annotated {
			// As the library would have set them: upstream takes
			// such an entry for one it has seen already.
			name, _ := PkgName(pkgver)
			d.SetString("pkgname", name)
			d.SetString("repository", "/the/repository")
		}
		return d
	}
	for _, annotated := range []bool{false, true} {
		idx := plist.NewDict()
		idx.Set("T", entry("T-1.1_1", annotated))
		h := &Handle{Repositories: []string{"/the/repository"}, pkgdb: plist.NewDict(), vpkgd: plist.NewDict()}
		r := &Repo{h: h, URI: "/the/repository", Idx: idx}
		h.rpool = []*Repo{r}
		check := func(how string, d *plist.Dict) {
			t.Helper()
			if d == nil {
				t.Fatalf("%s: not found", how)
			}
			for _, k := range marks {
				if d.Get(k) != nil {
					t.Errorf("%s (entry with pkgname and repository: %v): the entry has %q, which the index gave it", how, annotated, k)
				}
			}
		}
		d, _ := r.GetPkg("T")
		check("GetPkg", d)
		check("GetVirtualpkg", r.GetVirtualpkg("vt"))

		// Not installed: installed as asked, by hand, not held.
		rv := h.transFindPkg("T", false)
		tp, _ := h.transd.GetArray("packages").Get(0).(*plist.Dict)
		if rv != 0 || TransactionPkgType(tp) != TransInstall {
			t.Fatalf("transFindPkg(T) = %d, type %d; want 0 and an installation", rv, TransactionPkgType(tp))
		}
		check("the package in the transaction", tp)

		// Installed by hand, no marks: updated, and no mark comes.
		inst := plist.NewDict()
		inst.SetString("pkgver", "T-1.0_1")
		inst.SetString("pkgname", "T")
		inst.SetString("state", "installed")
		inst.SetString("repository", "/the/repository")
		h.pkgdb.Set("T", inst)
		h.transd = nil
		rv = h.transFindPkg("T", false)
		tp, _ = h.transd.GetArray("packages").Get(0).(*plist.Dict)
		if rv != 0 || TransactionPkgType(tp) != TransUpdate {
			t.Fatalf("transFindPkg(T) with T-1.0_1 installed = %d, type %d; want 0 and an update", rv, TransactionPkgType(tp))
		}
		check("the update in the transaction", tp)

		// The marks of the installed package are the ones that stay.
		inst.SetBool("repolock", true)
		inst.SetBool("automatic-install", true)
		h.transd = nil
		if rv = h.transFindPkg("T", false); rv != 0 {
			t.Fatalf("transFindPkg(T) = %d", rv)
		}
		tp, _ = h.transd.GetArray("packages").Get(0).(*plist.Dict)
		if tp.Get("repolock") == nil || tp.Get("automatic-install") == nil || tp.Get("hold") != nil {
			t.Errorf("update of a package the user locked and that was installed automatically: repolock %v, automatic-install %v, hold %v; want the first two",
				tp.Get("repolock"), tp.Get("automatic-install"), tp.Get("hold"))
		}
		inst.SetBool("hold", true)
		h.transd = nil
		if rv = h.transFindPkg("T", false); rv != 0 {
			t.Fatalf("transFindPkg(T) = %d", rv)
		}
		tp, _ = h.transd.GetArray("packages").Get(0).(*plist.Dict)
		if TransactionPkgType(tp) != TransHold {
			t.Errorf("update of a package the user holds: type %d, want hold", TransactionPkgType(tp))
		}
	}
}

// The binary package of an entry is "<pkgver>.<architecture>.xbps" in
// the repository or in the cache directory. An index, which is not
// signed, with a slash in either would have that file looked for,
// verified and, when its signature is not valid, removed in another
// directory: such an entry is not found.
func TestRepoGetPkgEntryThatNamesAPath(t *testing.T) {
	entry := func(pkgver, arch string) *plist.Dict {
		d := plist.NewDict()
		d.SetString("pkgver", pkgver)
		d.SetString("architecture", arch)
		a := plist.NewArray()
		a.AddString("vt-1.0_1")
		d.Set("provides", a)
		return d
	}
	for _, c := range []struct{ key, pkgver, arch, ask string }{
		{"../x/E", "../x/E-1.0_1", "noarch", "../x/E>=0"},
		{"/abs/E", "/abs/E-1.0_1", "noarch", "/abs/E-1.0_1"},
		{"E", "E-1.0_1", "noarch/../../x", "E"},
		{"E", "E-1.0_1", "/", "E"},
	} {
		idx := plist.NewDict()
		idx.Set(c.key, entry(c.pkgver, c.arch))
		h := &Handle{Repositories: []string{"/the/repository"}, pkgdb: plist.NewDict(), vpkgd: plist.NewDict(),
			Cachedir: "/the/cache"}
		r := &Repo{h: h, URI: "/the/repository", Idx: idx}
		h.rpool = []*Repo{r}
		if d, e := r.GetPkg(c.ask); d != nil || e != syscall.ENOENT {
			path, _ := h.pkgPath(d)
			t.Errorf("GetPkg(%q) = %v, %v, its file %q; want not found, ENOENT", c.ask, d.Str("pkgver"), e, path)
		}
		if d := r.GetVirtualpkg("vt"); d != nil {
			t.Errorf("GetVirtualpkg(vt) = %v with architecture %q; want not found", d.Str("pkgver"), d.Str("architecture"))
		}
		h.transd = nil
		if rv := h.transFindPkg(c.ask, false); rv != int(syscall.ENOENT) || h.transd.GetArray("packages").Len() != 0 {
			t.Errorf("transFindPkg(%q) = %d, %d packages in the transaction; want ENOENT and none",
				c.ask, rv, h.transd.GetArray("packages").Len())
		}
	}
	// A name with dots is a name.
	idx := plist.NewDict()
	idx.Set("..E", entry("..E-1.0_1", "noarch"))
	r := &Repo{h: &Handle{}, URI: "/the/repository", Idx: idx}
	if d, e := r.GetPkg("..E"); d.Str("pkgver") != "..E-1.0_1" || e != 0 {
		t.Errorf("GetPkg(..E) = %v, %v; want ..E-1.0_1", d.Str("pkgver"), e)
	}
}
