package xbps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"reflect"
	"strings"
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
	d.SetString("architecture", "noarch")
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
	// What is stored in the database in place of the groups is not looked
	// at: as upstream, nothing is done, and only the package and the
	// group asked for are checked.
	groups := f.h.pkgdb.Get(alternativesKey)
	f.h.pkgdb.SetString(alternativesKey, "x")
	if rv := f.h.AlternativesSet("a", nil); rv != 0 {
		t.Errorf("groups that are no dictionary: %d, want 0", rv)
	}
	if rv := f.h.AlternativesSet("a", &vi); rv != int(syscall.ENOENT) {
		t.Errorf("groups that are no dictionary, and another group: %d", rv)
	}
	f.h.pkgdb.Set(alternativesKey, groups)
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

// outsideFixture is a fixture whose root directory has a sibling
// "outside" with a file "victim" and a symlink "lnk".
func outsideFixture(t *testing.T) (f *altFixture, outside string) {
	t.Helper()
	top := t.TempDir()
	outside = top + "/outside"
	f = newAltFixture(t)
	f.h.Rootdir = top + "/root"
	for _, d := range []string{outside, f.h.Rootdir + "/usr/bin"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(outside+"/victim", []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("victim", outside+"/lnk"); err != nil {
		t.Fatal(err)
	}
	return f, outside
}

// untouched fails the test when something outside the root directory
// is not as outsideFixture made it.
func untouched(t *testing.T, outside string) {
	t.Helper()
	names, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range names {
		got = append(got, n.Name())
	}
	if want := []string{"lnk", "victim"}; !reflect.DeepEqual(got, want) {
		t.Errorf("outside the root directory there is %q, want %q", got, want)
	}
	if st, err := os.Lstat(outside + "/victim"); err != nil {
		t.Errorf("the file outside the root directory is gone: %v", err)
	} else if !st.Mode().IsRegular() {
		t.Errorf("the file outside the root directory was replaced: %v", st.Mode())
	}
	if l, _ := os.Readlink(outside + "/lnk"); l != "victim" {
		t.Errorf("the symlink outside the root directory is %q, want it left as it was", l)
	}
}

// A link of an alternatives group is made inside the root directory or
// not at all, whoever wrote the entry: a package, or a package
// database from before.
func TestAlternativesLinkOutsideRootRefused(t *testing.T) {
	for _, c := range []struct {
		name, entry string
		setup       func(root, outside string)
	}{
		{name: "relative link with ..", entry: "../outside/victim:x"},
		{name: "relative link into a new directory", entry: "../outside/newdir/l:y"},
		{name: "absolute link with ..", entry: "/../outside/victim:/usr/bin/x"},
		{name: "absolute link with .. after a directory", entry: "/usr/../../outside/victim:/usr/bin/x"},
		{name: "directory of a relative target", entry: "/usr/bin/l:../outside/newdir/t"},
		{name: "directory of an absolute target", entry: "/usr/bin/l:/../outside/newdir/t"},
		{name: "relative link in the directory of the target", entry: "victim:/../outside/x"},
		{name: "parent is a relative symlink out", entry: "/usr/esc/victim:/usr/bin/x",
			setup: func(root, outside string) { os.Symlink("../../outside", root+"/usr/esc") }},
		{name: "parent is an absolute symlink out", entry: "/usr/esc/victim:/usr/bin/x",
			setup: func(root, outside string) { os.Symlink(outside, root+"/usr/esc") }},
		{name: "new directory under a symlink out", entry: "/usr/esc/newdir/l:/usr/bin/x",
			setup: func(root, outside string) { os.Symlink("../../outside", root+"/usr/esc") }},
		{name: "target directory is a symlink out", entry: "l:/usr/esc/newdir/t",
			setup: func(root, outside string) { os.Symlink("../../outside", root+"/usr/esc") }},
		{name: ".. after a symlink that goes up", entry: "/a/b/up/../outside/victim:/usr/bin/x",
			setup: func(root, outside string) {
				os.MkdirAll(root+"/a/b", 0o755)
				os.Symlink("../..", root+"/a/b/up")
			}},
		{name: "symlinks in a circle", entry: "/usr/loop/l:/usr/bin/x",
			setup: func(root, outside string) { os.Symlink("loop", root+"/usr/loop") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, outside := outsideFixture(t)
			if c.setup != nil {
				c.setup(f.h.Rootdir, outside)
			}
			var said bytes.Buffer
			defer func(w io.Writer) { Stderr = w }(Stderr)
			Stderr = &said
			d := altPkg("a", "1_1", map[string][]string{"g": {c.entry}})
			if rv := f.h.AlternativesRegister(d); rv != int(syscall.EPERM) {
				t.Errorf("AlternativesRegister = %d, want EPERM", rv)
			}
			link, target, _ := strings.Cut(c.entry, ":")
			if want := "ERROR: alternatives group 'g': symlink " + link + " -> " + target +
				" would be made outside the root directory\n"; said.String() != want {
				t.Errorf("said %q, want %q", said.String(), want)
			}
			untouched(t, outside)

			// The same entry in a package database written before:
			// the group is set, then the package is removed.
			f.h.pkgdb.Set("a", d)
			if rv := f.h.AlternativesSet("a", nil); rv != int(syscall.EPERM) {
				t.Errorf("AlternativesSet = %d, want EPERM", rv)
			}
			untouched(t, outside)
			if rv := f.h.AlternativesUnregister(d); rv != 0 {
				t.Errorf("AlternativesUnregister = %d", rv)
			}
			untouched(t, outside)
		})
	}
}

// Removing the links of a group takes no symlink away outside the root
// directory.
func TestAlternativesRemoveLeavesLinksOutsideRoot(t *testing.T) {
	for _, entry := range []string{"../outside/lnk:x", "/../outside/lnk:/usr/bin/x", "lnk:/../outside/x"} {
		f, outside := outsideFixture(t)
		d := altPkg("a", "1_1", map[string][]string{"g": {entry}})
		f.h.pkgdb.Set("a", d)
		groups := plist.NewDict()
		providers := plist.NewArray()
		providers.AddString("a")
		groups.Set("g", providers)
		f.h.pkgdb.Set(alternativesKey, groups)
		if rv := f.h.AlternativesUnregister(d); rv != 0 {
			t.Errorf("%s: AlternativesUnregister = %d", entry, rv)
		}
		untouched(t, outside)
		for _, s := range f.takeSaid() {
			if strings.HasPrefix(s, "Removing ") {
				t.Errorf("%s: said %q of a link it must leave", entry, s)
			}
		}
	}
}

// A relative link with a relative target: the path upstream puts
// together has no slash between the root directory and the directory
// of the target, so that "localtime:2/etc/x" under DIR/root names
// DIR/root2/etc/localtime. That is not a path of the root directory.
func TestAlternativesRemoveLeavesSiblingOfRoot(t *testing.T) {
	f, _ := outsideFixture(t)
	sibling := f.h.Rootdir + "2/etc"
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("x", sibling+"/localtime"); err != nil {
		t.Fatal(err)
	}
	a := plist.NewArray()
	a.AddString("localtime:2/etc/x")
	f.h.removeAltSymlinks(a, "g")
	if l, err := os.Readlink(sibling + "/localtime"); err != nil || l != "x" {
		t.Errorf("the symlink in the directory beside the root directory: %q %v, want it left", l, err)
	}
	if said := f.takeSaid(); len(said) != 0 {
		t.Errorf("said %q of a link it must leave", said)
	}
}

// A path that cannot be looked at is not inside. The kernel follows a
// chain of symlinks whose expansion is longer than a path may be;
// reading the expanded path fails with ENAMETOOLONG, which says
// nothing about where it leads.
func TestAlternativesLinkThroughUnreadablePathRefused(t *testing.T) {
	f, outside := outsideFixture(t)
	keepCwd(t)
	if err := os.Chdir(f.h.Rootdir); err != nil {
		t.Fatal(err)
	}
	// s -> a directory 1000 bytes down, six times over, then a
	// symlink out: /s/s/s/s/s/s/esc is short, what it stands for
	// is over 6000 bytes.
	deep := strings.TrimSuffix(strings.Repeat(strings.Repeat("d", 199)+"/", 5), "/")
	for i := 0; i < 6; i++ {
		if err := os.MkdirAll(deep, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(deep, "s"); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir("s"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, "esc"); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	defer func(w io.Writer) { Stderr = w }(Stderr)
	Stderr = &said
	a := plist.NewArray()
	a.AddString("/s/s/s/s/s/s/esc/victim:usr/x")
	if rv := f.h.createAltSymlinks(a, "g"); rv != int(syscall.EPERM) {
		t.Errorf("createAltSymlinks = %d, want EPERM", rv)
	}
	untouched(t, outside)
	a = plist.NewArray()
	a.AddString("/s/s/s/s/s/s/esc/lnk:usr/x")
	f.h.removeAltSymlinks(a, "g")
	untouched(t, outside)
}

// What stays inside the root directory is made as before, through
// symlinks and ".." included.
func TestAlternativesLinkInsideRootAllowed(t *testing.T) {
	for _, c := range []struct {
		name, entry, at, want string
		setup                 func(root string)
	}{
		{name: "plain", entry: "/usr/bin/sh:/usr/bin/dash", at: "/usr/bin/sh", want: "dash"},
		{name: "relative link", entry: "sh.1:/usr/share/man/man1/dash.1", at: "/usr/share/man/man1/sh.1", want: "dash.1"},
		{name: "relative target", entry: "polly.1:usr/share/man/man1/polly-23.1", at: "/usr/share/man/man1/polly.1",
			want: "usr/share/man/man1/polly-23.1"},
		{name: "parent is a symlink that stays", entry: "/bin/sh:/usr/bin/dash", at: "/usr/bin/sh", want: "../usr/bin/dash",
			setup: func(root string) { os.Symlink("usr/bin", root+"/bin") }},
		{name: "parent is a symlink up that stays", entry: "/var/run/l:/usr/bin/x", at: "/run/l", want: "../../usr/bin/x",
			setup: func(root string) {
				os.MkdirAll(root+"/var", 0o755)
				os.MkdirAll(root+"/run", 0o755)
				os.Symlink("../run", root+"/var/run")
			}},
		{name: "parent is an absolute symlink into the root", entry: "/bin/sh:/usr/bin/dash", at: "/usr/bin/sh", want: "../usr/bin/dash",
			setup: func(root string) { os.Symlink(root+"/usr/bin", root+"/bin") }},
		{name: ".. that stays", entry: "/usr/bin/../lib/l:/usr/bin/x", at: "/usr/lib/l", want: "../bin/x"},
		{name: ".. after a symlink that goes down", entry: "/usr/deep/../../../x/l:t", at: "/x/l", want: "t",
			setup: func(root string) {
				os.MkdirAll(root+"/a/b/c", 0o755)
				os.Symlink("../a/b/c", root+"/usr/deep")
			}},
		{name: "the link's place is a symlink out", entry: "/usr/bin/l:/usr/bin/x", at: "/usr/bin/l", want: "x",
			setup: func(root string) { os.Symlink("../../../outside/victim", root+"/usr/bin/l") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, outside := outsideFixture(t)
			if c.setup != nil {
				c.setup(f.h.Rootdir)
			}
			f.install(altPkg("a", "1_1", map[string][]string{"g": {c.entry}}))
			f.expect("link", f.link(c.at), c.want)
			untouched(t, outside)
		})
	}
	// Nothing is outside "/".
	h := &Handle{Rootdir: "/"}
	if !h.underRoot("/../../etc/x", false) || !h.underRoot("..", true) {
		t.Error("a path was found to be outside the root directory /")
	}
}
