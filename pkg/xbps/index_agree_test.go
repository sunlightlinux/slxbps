package xbps

import (
	"os"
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
		// A package for another machine under the name of one for
		// this: the file is found by the architecture of the index.
		{name: "index says another architecture", pkg: props{"architecture": plist.String("aarch64")}, refused: "architecture"},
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
// transaction does not satisfy it and another repository's does; the
// walk of that package's dependencies ends there. The package still
// has it, and is not refused. An index that puts one there, to have
// the walk end before the dependencies the package does have, or
// moves the package's own to the front, is found out: what is compared
// is the array as the index had it.
func TestInternalizeBinpkgDependsOnItself(t *testing.T) {
	for _, c := range []struct {
		name       string
		pkg, index []string
		refused    bool
	}{
		{name: "index has the dependencies of the package", pkg: []string{"G<2", "B>=0", "C>=0"}, index: []string{"G<2", "B>=0", "C>=0"}},
		{name: "index lacks a dependency of the package", pkg: []string{"G<2", "B>=0", "C>=0"}, index: []string{"G<2", "B>=0"}, refused: true},
		{name: "index adds a self-dependency the package has not", pkg: []string{"B>=0", "C>=0"}, index: []string{"G<2", "B>=0", "C>=0"}, refused: true},
		{name: "index moves the self-dependency of the package to the front", pkg: []string{"B>=0", "C>=0", "G<2"},
			index: []string{"G<2", "B>=0", "C>=0"}, refused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := t.TempDir()
			own := altPkg("G", "2_1", nil)
			own.Set("run_depends", strArray(c.pkg...))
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
			idx.Set("G", entry("G-2_1", c.index...))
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
			if n := pkgs.Len(); n != 1 {
				t.Fatalf("%d packages in the transaction; the test expects the walk ended at the dependency on itself", n)
			}
			rv := h.internalizeBinpkg(tp)
			if !c.refused && rv != 0 {
				t.Errorf("internalizeBinpkg = %d, want 0", rv)
			}
			if c.refused && rv != -int(syscall.EINVAL) {
				t.Errorf("internalizeBinpkg = %d, want %d: the package has the dependencies %q, the index gave %q",
					rv, -int(syscall.EINVAL), c.pkg, c.index)
			}
		})
	}
}

// A package of a remote repository that is in the cache directory
// with a valid signature may be one the repository had before under
// the same pkgver, built again since with other dependencies. It is
// not what the index describes: the file and its signature go, what
// the repository has now is downloaded in its place, once, and only a
// file that was just downloaded and still differs is refused.
func TestInternalizeCachedFetchesAgain(t *testing.T) {
	pkg := func(deps ...string) *plist.Dict {
		d := altPkg("G", "1_1", nil)
		d.Set("run_depends", strArray(deps...))
		return d
	}
	for _, c := range []struct {
		name      string
		cached    []string // run_depends of the file in the cache
		served    []string // of the file the repository has; nil: the download fails
		wantRv    int
		wantCalls int
		wantSaid  string
	}{
		{name: "cached file is the one of the index", cached: []string{"C>=0"}, wantRv: 0, wantCalls: 0},
		{name: "cached file is an older build", cached: []string{"B>=0"}, served: []string{"C>=0"}, wantRv: 0, wantCalls: 1,
			wantSaid: "the cached package is not the one the repository has now (run_depends), fetching it again..."},
		{name: "the repository's file differs too", cached: []string{"B>=0"}, served: []string{"B>=0"},
			wantRv: -int(syscall.EINVAL), wantCalls: 1, wantSaid: "[files] run_depends mismatch between repodata and binpkg."},
		{name: "the download fails", cached: []string{"B>=0"}, wantRv: -fetchErrUnavail, wantCalls: 1,
			wantSaid: "fetching it again..."},
	} {
		t.Run(c.name, func(t *testing.T) {
			cache := t.TempDir()
			binpkgWithProps(t, cache, pkg(c.cached...))
			file := cache + "/G-1_1.noarch.xbps"
			if err := os.WriteFile(file+".sig2", []byte("signature of the older build"), 0o644); err != nil {
				t.Fatal(err)
			}
			repod := pkg("C>=0")
			repod.SetString("architecture", "noarch")
			repod.SetString("repository", "http://repository.invalid/current")
			var said []string
			calls := 0
			h := &Handle{Rootdir: t.TempDir(), Cachedir: cache, StateCb: func(d StateCbData) int {
				said = append(said, d.Desc)
				return 0
			}}
			h.downloadFn = func(d *plist.Dict) int {
				calls++
				if d != repod {
					t.Errorf("download asked for %v", d.Str("pkgver"))
				}
				for _, f := range []string{file, file + ".sig2"} {
					if _, err := os.Lstat(f); err == nil {
						t.Errorf("%s is still there when the package is downloaded again", f)
					}
				}
				if c.served == nil {
					return fetchErrUnavail
				}
				binpkgWithProps(t, cache, pkg(c.served...))
				return 0
			}
			if rv := h.internalizeCached(repod); rv != c.wantRv {
				t.Errorf("internalizeCached = %d, want %d (said %q)", rv, c.wantRv, said)
			}
			if calls != c.wantCalls {
				t.Errorf("the package was downloaded %d times, want %d", calls, c.wantCalls)
			}
			if c.wantSaid != "" && (len(said) == 0 || !strings.Contains(said[len(said)-1], c.wantSaid)) {
				t.Errorf("said %q, want at the end %q", said, c.wantSaid)
			}
			if c.wantCalls == 0 {
				if _, err := os.Lstat(file + ".sig2"); err != nil {
					t.Errorf("the signature of a cached package that agrees is gone: %v", err)
				}
			}
		})
	}
}

// A package of a local repository, and one this transaction
// downloaded, are read where they are: nothing is removed and nothing
// is downloaded for them, by whichever way they are come to.
func TestInternalizeNeverFetchesAgain(t *testing.T) {
	for _, c := range []struct {
		name    string
		remote  bool
		fetched bool
		call    func(h *Handle, d *plist.Dict, fetched map[*plist.Dict]bool) int
		want    int
	}{
		{name: "local repository", want: -int(syscall.EINVAL),
			call: func(h *Handle, d *plist.Dict, f map[*plist.Dict]bool) int { return h.internalizeTrans(d, f, false) }},
		{name: "local repository, taken for a cached package", want: -int(syscall.EINVAL),
			call: func(h *Handle, d *plist.Dict, _ map[*plist.Dict]bool) int { return h.internalizeCached(d) }},
		{name: "local repository, download only", want: 0,
			call: func(h *Handle, d *plist.Dict, f map[*plist.Dict]bool) int { return h.internalizeTrans(d, f, true) }},
		{name: "downloaded by this transaction", remote: true, fetched: true, want: -int(syscall.EINVAL),
			call: func(h *Handle, d *plist.Dict, f map[*plist.Dict]bool) int { return h.internalizeTrans(d, f, false) }},
		{name: "downloaded by this transaction, download only", remote: true, fetched: true, want: 0,
			call: func(h *Handle, d *plist.Dict, f map[*plist.Dict]bool) int { return h.internalizeTrans(d, f, true) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			own := altPkg("G", "1_1", nil)
			own.Set("run_depends", strArray("B>=0"))
			binpkgWithProps(t, dir, own)
			file := dir + "/G-1_1.noarch.xbps"
			repod := altPkg("G", "1_1", nil)
			repod.Set("run_depends", strArray("C>=0"))
			h := &Handle{Rootdir: t.TempDir(), Cachedir: t.TempDir()}
			if c.remote {
				repod.SetString("repository", "http://repository.invalid/current")
				h.Cachedir = dir
			} else {
				repod.SetString("repository", dir)
			}
			h.downloadFn = func(*plist.Dict) int { t.Error("a download was asked for"); return 0 }
			if rv := c.call(h, repod, map[*plist.Dict]bool{repod: c.fetched}); rv != c.want {
				t.Errorf("returned %d, want %d", rv, c.want)
			}
			if _, err := os.Lstat(file); err != nil {
				t.Errorf("the package is gone: %v", err)
			}
		})
	}
}

// Download only: a cached package that is not the one of the index
// is replaced by the repository's, and nothing is refused.
func TestInternalizeTransDownloadOnly(t *testing.T) {
	cache := t.TempDir()
	own := altPkg("G", "1_1", nil)
	own.Set("run_depends", strArray("B>=0"))
	binpkgWithProps(t, cache, own)
	repod := altPkg("G", "1_1", nil)
	repod.Set("run_depends", strArray("C>=0"))
	repod.SetString("repository", "http://repository.invalid/current")
	calls := 0
	h := &Handle{Rootdir: t.TempDir(), Cachedir: cache}
	h.downloadFn = func(*plist.Dict) int {
		calls++
		if _, err := os.Lstat(cache + "/G-1_1.noarch.xbps"); err == nil {
			t.Error("the cached package is still there when it is downloaded again")
		}
		return 0
	}
	if rv := h.internalizeTrans(repod, map[*plist.Dict]bool{}, true); rv != 0 || calls != 1 {
		t.Errorf("internalizeTrans = %d with %d downloads, want 0 with 1", rv, calls)
	}
	h.downloadFn = func(*plist.Dict) int { return fetchErrUnavail }
	binpkgWithProps(t, cache, own)
	if rv := h.internalizeTrans(repod, map[*plist.Dict]bool{}, true); rv != -fetchErrUnavail {
		t.Errorf("internalizeTrans = %d when the download fails, want %d", rv, -fetchErrUnavail)
	}
}
