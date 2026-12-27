package fuzz

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// FuzzRemoveInstalled: the files list of an installed package and the
// alternatives in the package database came from packages. Whatever
// they say, removing the package and switching alternatives change
// nothing beside the root directory. Each line of files is a path;
// each line of alts is an alternative, "link:target".
func FuzzRemoveInstalled(f *testing.F) {
	f.Add("/usr/bin/a\n/out/secret\n/../outside/secret", "vi:/usr/bin/vi:/usr/bin/a", "vi:/usr/bin/vi:/usr/bin/b")
	f.Add("/usr/up/outside/secret\n/usr/abs/secret", "/out/secret:/usr/bin/a", "secret:/out/x")
	f.Add("//out//secret\n/./out/./secret\nout/secret", "../../outside/secret:/a", "/usr/up/outside/secret:/usr/bin/b")
	f.Add("/out\n/usr/up\n/usr", "x:out/secret", "../x:/usr/abs/secret")
	f.Fuzz(func(t *testing.T, files, alts, other string) {
		if strings.ContainsRune(files+alts+other, 0) || len(files)+len(alts)+len(other) > 2048 {
			return
		}
		top := t.TempDir()
		outside := filepath.Join(top, "outside")
		if err := os.Mkdir(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		secret := filepath.Join(outside, "secret")
		if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
			t.Fatal(err)
		}

		group := func(lines string) *plist.Dict {
			a := plist.NewArray()
			for _, l := range strings.Split(lines, "\n") {
				a.AddString(l)
			}
			d := plist.NewDict()
			d.Set("g", a)
			return d
		}
		pkgdb := plist.NewDict()
		for name, al := range map[string]string{"a": alts, "b": other} {
			d := plist.NewDict()
			d.SetString("pkgver", name+"-1_1")
			d.SetString("state", "installed")
			d.SetString("architecture", "noarch")
			d.Set("alternatives", group(al))
			pkgdb.Set(name, d)
		}
		providers := plist.NewArray()
		providers.AddString("a")
		providers.AddString("b")
		galts := plist.NewDict()
		galts.Set("g", providers)
		pkgdb.Set("_XBPS_ALTERNATIVES_", galts)

		h := openSystem(t, plist.Externalize(pkgdb), plist.Externalize(plist.NewDict()), nil, "", 0)
		root := h.Rootdir
		// openSystem's root is not beside outside: what leads out
		// does so through these links, or by "..".
		os.MkdirAll(filepath.Join(root, "usr/bin"), 0o755)
		os.Symlink(outside, filepath.Join(root, "out"))
		os.Symlink(outside, filepath.Join(root, "usr/abs"))
		rel, _ := filepath.Rel(filepath.Join(root, "usr"), top)
		os.Symlink(rel, filepath.Join(root, "usr/up"))

		list, links := plist.NewArray(), plist.NewArray()
		for i, p := range strings.Split(files, "\n") {
			d := plist.NewDict()
			d.SetString("file", p)
			if i%2 == 0 {
				d.SetString("sha256", "043a718774c572bd8a25adbeb1bfcd5c0256ae11cecf9f9c3f925d0e52beaf89")
				list.Add(d)
			} else {
				d.SetString("target", "/x")
				links.Add(d)
			}
		}
		filesd := plist.NewDict()
		filesd.Set("files", list)
		filesd.Set("links", links)
		filesd.Set("dirs", list)
		filesd.Set("conf_files", links)
		os.WriteFile(filepath.Join(h.Metadir, ".a-files.plist"), plist.Externalize(filesd), 0o644)
		t.Chdir(root)

		check := func(when string) {
			ents, err := os.ReadDir(outside)
			if err != nil || len(ents) != 1 || ents[0].Name() != "secret" {
				t.Fatalf("outside the root after %s: %v %v", when, ents, err)
			}
			var st syscall.Stat_t
			if err := syscall.Lstat(secret, &st); err != nil || st.Mode&0o7777 != 0o600 {
				t.Fatalf("the file outside changed after %s: mode %o, %v", when, st.Mode&0o7777, err)
			}
		}
		if h.PkgdbLock() != nil {
			return
		}
		defer h.End()
		if h.PkgdbInit() != 0 {
			return
		}
		h.AlternativesSet("b", nil)
		check("switching to b")
		h.AlternativesSet("a", nil)
		check("switching to a")
		if h.TransactionRemovePkg("a", false) == 0 && h.TransactionPrepare() == 0 {
			h.TransactionCommit()
			check("removing a")
		}
	})
}
