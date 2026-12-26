package xbps

import (
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// A transaction is put together from the repository index, which is
// not signed, before any binary package is there: what a package
// depends on, provides, conflicts with, replaces and reverts, and
// whether the files of its old version stay. Once the package is
// verified its own props.plist must say the same, or nothing of the
// transaction is run.
func TestInternalizeBinpkgIndexMustAgreeWithThePackage(t *testing.T) {
	type props map[string]plist.Object
	for _, c := range []struct {
		name       string
		pkg, index props
		refused    string // the key named, "" for accepted
	}{
		{name: "nothing of it in either"},
		{name: "all of it, the same",
			pkg: props{"run_depends": strArray("B>=1", "C>=0"), "provides": strArray("v-1_1"), "replaces": strArray("old>=0"),
				"conflicts": strArray("X>=0"), "reverts": strArray("2.0_1"), "preserve": plist.Bool(true),
				"shlib-provides": strArray("liba.so.1"), "shlib-requires": strArray("libc.so.6")},
			index: props{"run_depends": strArray("B>=1", "C>=0"), "provides": strArray("v-1_1"), "replaces": strArray("old>=0"),
				"conflicts": strArray("X>=0"), "reverts": strArray("2.0_1"), "preserve": plist.Bool(true),
				"shlib-provides": strArray("liba.so.1"), "shlib-requires": strArray("libc.so.6")}},
		{name: "index adds a dependency", pkg: props{"run_depends": strArray("B>=1")},
			index: props{"run_depends": strArray("B>=1", "X>=0")}, refused: "run_depends"},
		{name: "index drops a dependency", pkg: props{"run_depends": strArray("B>=1", "C>=0")},
			index: props{"run_depends": strArray("B>=1")}, refused: "run_depends"},
		{name: "index drops all dependencies", pkg: props{"run_depends": strArray("B>=1")}, refused: "run_depends"},
		{name: "index gives dependencies to a package without", index: props{"run_depends": strArray("X>=0")}, refused: "run_depends"},
		{name: "index loosens a dependency", pkg: props{"run_depends": strArray("B>=2")},
			index: props{"run_depends": strArray("B>=1")}, refused: "run_depends"},
		{name: "index makes it replace a package", index: props{"replaces": strArray("V>=0")}, refused: "replaces"},
		{name: "index drops a replacement", pkg: props{"replaces": strArray("old>=0")}, refused: "replaces"},
		{name: "index makes it revert a version", index: props{"reverts": strArray("5.0_1")}, refused: "reverts"},
		{name: "index makes it provide a package", index: props{"provides": strArray("V-9_1")}, refused: "provides"},
		{name: "index drops a conflict", pkg: props{"conflicts": strArray("X>=0")}, refused: "conflicts"},
		{name: "index adds a conflict", index: props{"conflicts": strArray("X>=0")}, refused: "conflicts"},
		{name: "index makes it keep the old files", index: props{"preserve": plist.Bool(true)}, refused: "preserve"},
		{name: "index makes it remove the old files", pkg: props{"preserve": plist.Bool(true)}, refused: "preserve"},
		{name: "index says the opposite", pkg: props{"preserve": plist.Bool(true)},
			index: props{"preserve": plist.Bool(false)}, refused: "preserve"},
		{name: "index makes it provide a library", index: props{"shlib-provides": strArray("libnosuch.so.1")}, refused: "shlib-provides"},
		{name: "index drops a library it needs", pkg: props{"shlib-requires": strArray("libnosuch.so.1")}, refused: "shlib-requires"},
		{name: "index has another type", pkg: props{"replaces": strArray("old>=0")},
			index: props{"replaces": plist.String("old>=0")}, refused: "replaces"},
		// What is not acted on before the package is read may differ:
		// old indexes have a build-date that the packages have not.
		{name: "other properties differ", pkg: props{"short_desc": plist.String("own")},
			index: props{"short_desc": plist.String("index"), "build-date": plist.String("2019"),
				"filename-sha256": plist.String("00"), "filename-size": plist.Uint(1)}},
		// A package that says it replaces itself, as freerdp-server
		// does: the transaction adds that to every package, and
		// the package database gets the list without it.
		{name: "package replaces itself", pkg: props{"replaces": strArray("a>=0", "old>=0")},
			index: props{"replaces": strArray("a>=0", "old>=0")}},
		{name: "package replaces only itself", pkg: props{"replaces": strArray("a>=0")}, index: props{"replaces": strArray("a>=0")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := t.TempDir()
			own := altPkg("a", "1_1", nil)
			for k, v := range c.pkg {
				own.Set(k, v)
			}
			binpkgWithProps(t, repo, own)
			repod := altPkg("a", "1_1", nil)
			for k, v := range c.index {
				repod.Set(k, v)
			}
			repod.SetString("architecture", "noarch")
			repod.SetString("repository", repo)
			var said []string
			h := &Handle{Rootdir: t.TempDir(), StateCb: func(d StateCbData) int {
				said = append(said, d.Desc)
				return 0
			}}
			// As the transaction has it: a copy, replacing itself.
			h.transactionInit()
			pkgs := h.transd.GetArray("packages")
			TransactionPkgTypeSet(repod, TransInstall)
			if !h.transactionStore(pkgs, repod, false) {
				t.Fatal("transactionStore failed")
			}
			tp, _ := pkgs.Get(0).(*plist.Dict)
			rv := h.internalizeBinpkg(tp)
			if c.refused == "" {
				if rv != 0 {
					t.Fatalf("internalizeBinpkg = %d (%q), want 0: the index says what the package says", rv, said)
				}
				return
			}
			if rv != -int(syscall.EINVAL) {
				t.Fatalf("internalizeBinpkg = %d, want %d: the index and the package differ in %s", rv, -int(syscall.EINVAL), c.refused)
			}
			want := "[files] " + c.refused + " mismatch between repodata and binpkg."
			if len(said) == 0 || !strings.Contains(said[len(said)-1], want) {
				t.Errorf("said %q, want %q", said, want)
			}
		})
	}
}

// Dependency resolution takes a dependency of a package on itself out
// of the index's array, when it is the first one, the package in the
// transaction does not satisfy it and another repository's does. The
// package still has it, and is not refused.
func TestInternalizeBinpkgDependsOnItself(t *testing.T) {
	for _, hostile := range []bool{false, true} {
		repo := t.TempDir()
		own := altPkg("G", "2_1", nil)
		own.Set("run_depends", strArray("G<2", "B>=0", "C>=0"))
		binpkgWithProps(t, repo, own)
		entry := func(pkgver string, deps ...string) *plist.Dict {
			d := plist.NewDict()
			d.SetString("pkgver", pkgver)
			d.SetString("architecture", "noarch")
			if len(deps) != 0 {
				d.Set("run_depends", strArray(deps...))
			}
			return d
		}
		idx := plist.NewDict()
		if hostile {
			// And one more is gone that nothing took out.
			idx.Set("G", entry("G-2_1", "G<2", "B>=0"))
		} else {
			idx.Set("G", entry("G-2_1", "G<2", "B>=0", "C>=0"))
		}
		idx.Set("B", entry("B-1_1"))
		idx.Set("C", entry("C-1_1"))
		idx2 := plist.NewDict()
		idx2.Set("G", entry("G-1_1"))
		h := &Handle{Rootdir: t.TempDir(), Repositories: []string{repo, "/another"}, pkgdb: plist.NewDict(), vpkgd: plist.NewDict()}
		h.rpool = []*Repo{{h: h, URI: repo, Idx: idx}, {h: h, URI: "/another", Idx: idx2}}
		if rv := h.transFindPkg("G", false); rv != 0 {
			t.Fatalf("transFindPkg(G) = %d", rv)
		}
		pkgs := h.transd.GetArray("packages")
		tp, _ := pkgs.Get(0).(*plist.Dict)
		if rv := h.transactionPkgDeps(pkgs, tp); rv != 0 {
			t.Fatalf("transactionPkgDeps = %d", rv)
		}
		if got := strings.Join(tp.GetArray("run_depends").Strings(), " "); strings.Contains(got, "G<2") {
			t.Fatalf("run_depends of the entry after resolution: %q; the test expects the dependency on itself taken out", got)
		}
		rv := h.internalizeBinpkg(tp)
		if !hostile && rv != 0 {
			t.Errorf("internalizeBinpkg = %d, want 0: the index has the dependencies of the package", rv)
		}
		if hostile && rv != -int(syscall.EINVAL) {
			t.Errorf("internalizeBinpkg = %d, want %d: the index lacks a dependency of the package", rv, -int(syscall.EINVAL))
		}
	}
}
