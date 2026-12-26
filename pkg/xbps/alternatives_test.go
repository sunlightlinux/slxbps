package xbps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"reflect"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// altFixture is a root directory with a package database in memory, and
// everything the library tells the client.
type altFixture struct {
	t    *testing.T
	h    *Handle
	said []string
}

func newAltFixture(t *testing.T) *altFixture {
	f := &altFixture{t: t, h: &Handle{Rootdir: t.TempDir()}}
	f.h.pkgdb = plist.NewDict()
	f.h.vpkgd = plist.NewDict()
	f.h.StateCb = func(d StateCbData) int {
		f.said = append(f.said, d.Desc)
		return 0
	}
	return f
}

// pkg builds a package dictionary: groups maps a group to its
// "link:target" entries.
func altPkg(name, version string, groups map[string][]string) *plist.Dict {
	d := plist.NewDict()
	d.SetString("pkgname", name)
	d.SetString("pkgver", name+"-"+version)
	if groups != nil {
		alts := plist.NewDict()
		for g, entries := range groups {
			a := plist.NewArray()
			for _, e := range entries {
				a.AddString(e)
			}
			alts.Set(g, a)
		}
		d.Set("alternatives", alts)
	}
	return d
}

// install registers the package's alternatives and records it as
// installed, in the order a transaction does.
func (f *altFixture) install(d *plist.Dict) {
	f.t.Helper()
	if rv := f.h.AlternativesRegister(d); rv != 0 {
		f.t.Fatalf("register %s: %d", d.Str("pkgver"), rv)
	}
	f.h.pkgdb.Set(d.Str("pkgname"), d)
}

func (f *altFixture) providers(group string) []string {
	return f.h.pkgdb.GetDict(alternativesKey).GetArray(group).Strings()
}

func (f *altFixture) link(path string) string {
	l, err := os.Readlink(f.h.Rootdir + path)
	if err != nil {
		return ""
	}
	return l
}

func (f *altFixture) expect(what string, got, want any) {
	f.t.Helper()
	if !reflect.DeepEqual(got, want) {
		f.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func (f *altFixture) takeSaid() []string {
	s := f.said
	f.said = nil
	return s
}

func TestAlternativesRegisterUnregister(t *testing.T) {
	f := newAltFixture(t)
	a := altPkg("a", "1_1", map[string][]string{"sh": {"sh:/usr/bin/a", "/usr/share/man/sh.1:/usr/lib/a/a.1"}})
	b := altPkg("b", "1_1", map[string][]string{"sh": {"sh:/usr/bin/b"}})

	// The first provider of a group is applied.
	f.install(a)
	f.expect("providers", f.providers("sh"), []string{"a"})
	f.expect("link", f.link("/usr/bin/sh"), "a")
	f.expect("absolute link", f.link("/usr/share/man/sh.1"), "../../lib/a/a.1")
	f.expect("messages", f.takeSaid(), []string{
		"a-1_1: registered 'sh' alternatives group",
		"Creating 'sh' alternatives group symlink: sh -> /usr/bin/a",
		"Creating 'sh' alternatives group symlink: /usr/share/man/sh.1 -> /usr/lib/a/a.1",
	})

	// A second one is only recorded, after the first.
	f.install(b)
	f.expect("providers", f.providers("sh"), []string{"a", "b"})
	f.expect("link", f.link("/usr/bin/sh"), "a")
	f.expect("messages", f.takeSaid(), []string{"b-1_1: registered 'sh' alternatives group"})

	// Registering the current provider again refreshes its links.
	os.Remove(f.h.Rootdir + "/usr/bin/sh")
	f.install(a)
	f.expect("providers", f.providers("sh"), []string{"a", "b"})
	f.expect("link", f.link("/usr/bin/sh"), "a")
	f.takeSaid()

	// Registering one that is not current changes nothing.
	f.install(b)
	f.expect("messages", f.takeSaid(), []string(nil))

	// Removing the current provider hands the group to the next.
	if rv := f.h.AlternativesUnregister(a); rv != 0 {
		t.Fatalf("unregister: %d", rv)
	}
	f.h.pkgdb.Remove("a")
	f.expect("providers", f.providers("sh"), []string{"b"})
	f.expect("link", f.link("/usr/bin/sh"), "b")
	f.expect("the old provider's other link", f.link("/usr/share/man/sh.1"), "")
	f.expect("messages", f.takeSaid(), []string{
		"Removing 'sh' alternatives group symlink: sh",
		"Removing 'sh' alternatives group symlink: /usr/share/man/sh.1",
		"a-1_1: unregistered 'sh' alternatives group",
		"Switched 'sh' alternatives group to 'b'",
		"Creating 'sh' alternatives group symlink: sh -> /usr/bin/b",
	})

	// Removing the last one removes the group.
	f.h.AlternativesUnregister(b)
	f.expect("link", f.link("/usr/bin/sh"), "")
	if f.h.pkgdb.GetDict(alternativesKey).Get("sh") != nil {
		t.Error("the group outlived its last provider")
	}
}

func TestAlternativesUnregisterNotCurrent(t *testing.T) {
	f := newAltFixture(t)
	a := altPkg("a", "1_1", map[string][]string{"sh": {"sh:/usr/bin/a"}})
	b := altPkg("b", "1_1", map[string][]string{"sh": {"sh:/usr/bin/b"}})
	f.install(a)
	f.install(b)
	f.takeSaid()
	f.h.AlternativesUnregister(b)
	f.expect("providers", f.providers("sh"), []string{"a"})
	f.expect("link", f.link("/usr/bin/sh"), "a")
	f.expect("messages", f.takeSaid(), []string{"b-1_1: unregistered 'sh' alternatives group"})
}

// A package whose alternative is not "link:target" can be the provider
// of a group: it was added to one that had a provider, which then went.
// Removing it is where xbps 0.60.7 crashes (doc/divergences.md); here
// the entry has no link to remove, and the others go.
func TestAlternativesUnregisterMalformed(t *testing.T) {
	f := newAltFixture(t)
	a := altPkg("a", "1_1", map[string][]string{"sh": {"sh:/usr/bin/a"}})
	bad := altPkg("bad", "1_1", map[string][]string{"sh": {"nocolon", "", "sh:/usr/bin/bad"}})
	f.install(a)
	f.install(bad)
	f.h.AlternativesUnregister(a)
	f.expect("providers", f.providers("sh"), []string{"bad"})
	os.Remove(f.h.Rootdir + "/usr/bin/sh")
	if err := os.Symlink("bad", f.h.Rootdir+"/usr/bin/sh"); err != nil {
		t.Fatal(err)
	}
	f.takeSaid()
	if rv := f.h.AlternativesUnregister(bad); rv != 0 {
		t.Fatalf("unregister: %d", rv)
	}
	f.expect("link", f.link("/usr/bin/sh"), "")
	f.expect("messages", f.takeSaid(), []string{
		"Removing 'sh' alternatives group symlink: sh",
		"bad-1_1: unregistered 'sh' alternatives group",
	})
	if g := f.h.pkgdb.GetDict(alternativesKey).GetArray("sh"); g != nil {
		t.Errorf("the group is still there: %q", g.Strings())
	}
}

// On an update the package stays registered: only its links go, to be
// made again when the new version is registered.
func TestAlternativesUnregisterForUpdate(t *testing.T) {
	f := newAltFixture(t)
	a := altPkg("a", "1_1", map[string][]string{"sh": {"sh:/usr/bin/a"}})
	b := altPkg("b", "1_1", map[string][]string{"sh": {"sh:/usr/bin/b"}})
	f.install(a)
	f.install(b)
	f.takeSaid()
	a.SetBool("alternatives-update", true)
	f.h.AlternativesUnregister(a)
	f.expect("providers", f.providers("sh"), []string{"a", "b"})
	f.expect("link", f.link("/usr/bin/sh"), "")
	f.expect("messages", f.takeSaid(), []string{"Removing 'sh' alternatives group symlink: sh"})
}

// A new version that no longer provides a group: the group moves to
// another provider, the first when the package became an empty one, the
// last registered when it still has dependencies (a transitional
// package, whose replacement registered last).
func TestAlternativesRegisterPrunes(t *testing.T) {
	for _, c := range []struct {
		name      string
		deps      bool
		providers []string
		link      string
	}{
		{"removed package", false, []string{"b", "c"}, "b"},
		{"transitional package", true, []string{"c", "b"}, "c"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAltFixture(t)
			for _, n := range []string{"a", "b", "c"} {
				f.install(altPkg(n, "1_1", map[string][]string{"sh": {"sh:/usr/bin/" + n}}))
			}
			f.takeSaid()
			a2 := altPkg("a", "2_1", nil)
			if c.deps {
				deps := plist.NewArray()
				deps.AddString("c>=0")
				a2.Set("run_depends", deps)
			}
			f.install(a2)
			f.expect("providers", f.providers("sh"), c.providers)
			f.expect("link", f.link("/usr/bin/sh"), c.link)
			f.expect("messages", f.takeSaid(), []string{
				"a-2_1: unregistered 'sh' alternatives group",
				"Switched 'sh' alternatives group to '" + c.link + "'",
				"Creating 'sh' alternatives group symlink: sh -> /usr/bin/" + c.link,
			})
		})
	}
}

func TestAlternativesSetErrors(t *testing.T) {
	f := newAltFixture(t)
	if rv := f.h.AlternativesSet("a", nil); rv != int(syscall.ENOENT) {
		t.Errorf("no alternatives in the database: %d", rv)
	}
	f.install(altPkg("a", "1_1", map[string][]string{"sh": {"sh:/usr/bin/a"}}))
	f.install(altPkg("plain", "1_1", nil))
	sh, vi := "sh", "vi"
	for _, c := range []struct {
		pkg   string
		group *string
		want  int
	}{
		{"nosuch", nil, int(syscall.ENOENT)},
		{"plain", nil, int(syscall.ENOENT)},
		{"a", &vi, int(syscall.ENOENT)},
		{"a", &sh, 0},
		{"a", nil, 0},
	} {
		if rv := f.h.AlternativesSet(c.pkg, c.group); rv != c.want {
			t.Errorf("AlternativesSet(%q, %v) = %d, want %d", c.pkg, c.group, rv, c.want)
		}
	}
	// An entry without a target is refused, where it is first applied:
	// with -1, which is what 0.60.7 returns (an errno only later).
	bad := altPkg("bad", "1_1", map[string][]string{"x": {"onlylink"}})
	if rv := f.h.AlternativesRegister(bad); rv != -1 {
		t.Errorf("malformed entry registered: %d, want -1", rv)
	}
	f.h.pkgdb.Set("bad", bad)
	if rv := f.h.AlternativesSet("bad", nil); rv != -1 {
		t.Errorf("malformed entry set: %d, want -1", rv)
	}
}

// binpkgWithProps writes dir/<pkgver>.noarch.xbps, a package whose
// props.plist is props and that has no files.
func binpkgWithProps(t *testing.T, dir string, props *plist.Dict) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, m := range []struct {
		name string
		body []byte
	}{
		{"./props.plist", plist.Externalize(props)},
		{"./files.plist", plist.Externalize(plist.NewDict())},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write(m.body)
	}
	tw.Close()
	zw.Close()
	if err := os.WriteFile(dir+"/"+props.Str("pkgver")+".noarch.xbps", buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The alternatives a transaction registers, makes links of and stores
// in the package database are those of the package, whose signature or
// hash was checked, whatever the repository index says they are.
func TestInternalizeBinpkgTakesAlternativesOfThePackage(t *testing.T) {
	own := map[string][]string{"sh": {"sh:/usr/bin/a"}}
	for _, c := range []struct {
		name         string
		pkg, index   map[string][]string
		wantInRepod  map[string][]string
		wantNoneLeft bool
	}{
		{name: "index says another link", pkg: own,
			index: map[string][]string{"sh": {"../outside/victim:x"}}, wantInRepod: own},
		{name: "index adds a group", pkg: own,
			index: map[string][]string{"g": {"/etc/shadow:x"}, "sh": {"sh:/usr/bin/a"}}, wantInRepod: own},
		{name: "index has some, the package none", pkg: nil,
			index: map[string][]string{"g": {"/etc/shadow:x"}}, wantNoneLeft: true},
		{name: "index has none, the package some", pkg: own, index: nil, wantInRepod: own},
		{name: "both agree", pkg: own, index: own, wantInRepod: own},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := t.TempDir()
			binpkgWithProps(t, repo, altPkg("a", "1_1", c.pkg))
			repod := altPkg("a", "1_1", c.index)
			repod.SetString("architecture", "noarch")
			repod.SetString("repository", repo)
			h := &Handle{Rootdir: t.TempDir()}
			if rv := h.internalizeBinpkg(repod); rv != 0 {
				t.Fatalf("internalizeBinpkg = %d", rv)
			}
			got := repod.GetDict("alternatives")
			if c.wantNoneLeft {
				if repod.Get("alternatives") != nil {
					t.Fatalf("alternatives of the index were kept: %s", plist.Externalize(got))
				}
				return
			}
			if want := altPkg("a", "1_1", c.wantInRepod).GetDict("alternatives"); !plist.Equal(got, want) {
				t.Fatalf("alternatives after the package was read:\n got %s\nwant %s",
					plist.Externalize(got), plist.Externalize(want))
			}
		})
	}
}
