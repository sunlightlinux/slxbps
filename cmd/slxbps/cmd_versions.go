package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A pkgVersion is one version of a package and where it is to be had:
// installed, in a repository, as a package file of the cache, or one
// slxbps kept when it replaced or removed it.
type pkgVersion struct {
	Pkgver       string
	Installed    bool
	Repositories []string // the URLs of those that have it
	Cache        string   // the file, "" when the cache has none
	Signed       bool     // the cache's file, by a key of a repository in use
	Kept         string   // the file, "" when none was kept
	// Of these two, whether the file cannot be read to its end: it is
	// there, and nothing to install.
	CacheDamaged, KeptDamaged bool
}

// available says whether it can be installed as it is: a file of the
// cache without a signature that stands is not, unless unverified, and a
// damaged one never.
func (v pkgVersion) available(unverified bool) bool {
	return v.Installed || len(v.Repositories) > 0 || (v.Kept != "" && !v.KeptDamaged) ||
		(v.Cache != "" && !v.CacheDamaged && (v.Signed || unverified))
}

func (v pkgVersion) where() string {
	var w []string
	if v.Installed {
		w = append(w, "installed")
	}
	w = append(w, redact(v.Repositories)...)
	if v.Cache != "" {
		switch {
		case v.CacheDamaged:
			w = append(w, "cache (damaged)")
		case v.Signed:
			w = append(w, "cache")
		default:
			w = append(w, "cache (no signature that stands)")
		}
	}
	switch {
	case v.Kept != "" && v.KeptDamaged:
		w = append(w, "kept (damaged)")
	case v.Kept != "":
		w = append(w, "kept")
	}
	return strings.Join(w, ", ")
}

// versionsOf finds the versions of the package name, newest first.
func versionsOf(h *xbps.Handle, name, installed string) []pkgVersion {
	by := map[string]*pkgVersion{}
	get := func(pkgver string) *pkgVersion {
		if by[pkgver] == nil {
			by[pkgver] = &pkgVersion{Pkgver: pkgver}
		}
		return by[pkgver]
	}
	if installed != "" {
		get(installed).Installed = true
	}
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		if d, _ := r.GetPkg(name); d != nil {
			if pv, ok := d.GetString("pkgver"); ok {
				if n, _ := xbps.PkgName(pv); n == name {
					v := get(pv)
					v.Repositories = append(v.Repositories, r.URI)
				}
			}
		}
		return 0
	})
	files := func(dir string, split func(string) (string, string, bool), set func(*pkgVersion, string)) {
		ents, _ := os.ReadDir(dir)
		for _, ent := range ents {
			pv, arch, ok := split(ent.Name())
			if !ok || (arch != h.Arch() && arch != "noarch") || !ent.Type().IsRegular() {
				continue
			}
			if n, _ := xbps.PkgName(pv); n == name {
				set(get(pv), dir+"/"+ent.Name())
			}
		}
	}
	files(h.Cachedir, cachedName, func(v *pkgVersion, f string) {
		if v.Cache == "" || !v.Signed {
			v.Cache, v.Signed = f, signedByTrustedKey(h, f)
			v.CacheDamaged = !v.Signed && damaged(f)
		}
	})
	// A version kept under its plain name is the one findSources
	// takes; one set aside, of another build, only when there is no
	// other that can be read.
	files(keptDir(h), keptName, func(v *pkgVersion, f string) {
		bad, plain := damaged(f), !strings.Contains(filepath.Base(f), ".build-")
		if v.Kept == "" || (v.KeptDamaged && !bad) || (v.KeptDamaged == bad && plain) {
			v.Kept, v.KeptDamaged = f, bad
		}
	})
	out := make([]pkgVersion, 0, len(by))
	for _, v := range by {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if c := xbps.Cmpver(out[i].Pkgver, out[j].Pkgver); c != 0 {
			return c > 0
		}
		return out[i].Pkgver < out[j].Pkgver
	})
	return out
}

type jsonVersion struct {
	Pkgver       string   `json:"pkgver"`
	Installed    bool     `json:"installed"`
	Repositories []string `json:"repositories"`
	Cache        string   `json:"cache"`
	Signed       bool     `json:"signed"`
	Kept         string   `json:"kept"`
	Damaged      []string `json:"damaged"`
}

func init() {
	register(&command{
		reads: true,
		name:  "versions", alias: "vs", group: "Queries", operand: "PACKAGE",
		summary: "List the versions of a package there are to install, and where",
		long: "Lists, newest first, the versions of a package that can be had: the one\n" +
			"installed, those of the repositories, the package files of the cache\n" +
			"and those slxbps kept (see \"repack\"). A file of the cache is said to\n" +
			"have no signature that stands when no key of a repository in use\n" +
			"vouches for it: \"downgrade\" takes it only with --unverified. One that\n" +
			"cannot be read to its end is damaged: \"downgrade\" passes over it.",
		max: 1, min: 1,
		json: true,
		run:  runVersions,
	}, &command{
		dry:       true,
		downloads: true,
		name:      "downgrade", group: "Packages", operand: "PACKAGE [VERSION]",
		summary: "Install an older version of a package",
		long: "Installs the version given (\"name 1.2_1\", or \"name-1.2_1\"), or else the\n" +
			"newest one older than the one installed, from the repositories, the\n" +
			"cache or the package files slxbps kept: \"versions\" lists them. A\n" +
			"file of the cache is installed only with a signature by a key of a\n" +
			"repository in use, as a download is. The package keeps its marks;\n" +
			"--hold puts it on hold too, so that \"upgrade\" leaves it there.\n" +
			"It is one operation in the history, which --undo takes back.",
		runs: "xbps-install -f --repository=DIR PACKAGE-VERSION; xbps-pkgdb -m hold",
		flags: []flag{
			{"hold", 0, "", "Put the package on hold at that version"},
			{"unverified", 0, "", "Accept cached packages that have no valid signature"},
			{"repack", 0, "", "Keep a package file of the version that goes, where there is none"},
			{"no-repack", 0, "", "Do not, though the settings say to repack"},
			{"ignore-safety", 0, "", "Go on even when an older version would leave out what the system needs"},
		},
		min: 1, max: 2,
		run: runDowngrade,
	})
}

// downgradeTarget reads the package database for the package name: the
// state of every package, and the pkgver of that one. A package that
// is not installed is said, with the names meant, and its status is
// ENOENT.
func downgradeTarget(e *env, name string) (*xbps.Handle, history.State, int) {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, exitFailure
	}
	if _, ok := cur[name]; !ok {
		return nil, nil, e.notInstalled(name)
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, exitFailure
	}
	return h, cur, exitOK
}

func runVersions(e *env, a []string) int {
	name := a[0]
	if !pkgnameRE.MatchString(name) {
		e.errorf("versions: %q is not a package name", name)
		return exitUsage
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	vs := versionsOf(h, name, cur[name].Pkgver)
	if e.opts.has("json") {
		out := []jsonVersion{}
		for _, v := range vs {
			repos := redact(v.Repositories)
			if repos == nil {
				repos = []string{}
			}
			bad := []string{}
			if v.CacheDamaged {
				bad = append(bad, v.Cache)
			}
			if v.KeptDamaged {
				bad = append(bad, v.Kept)
			}
			out = append(out, jsonVersion{v.Pkgver, v.Installed, repos, v.Cache, v.Signed, v.Kept, bad})
		}
		if rv := e.jsonOut(out); rv != exitOK || len(vs) > 0 {
			return rv
		}
	}
	// As the list, the status: none is ENOENT, said on standard error.
	if len(vs) == 0 {
		e.errorf("no version of %s is installed, in a repository, in the cache or kept", name)
		e.didYouMean([]string{name}, false)
		return int(syscall.ENOENT)
	}
	var rows [][]string
	for _, v := range vs {
		ver, _ := xbps.PkgVersion(v.Pkgver)
		rows = append(rows, []string{ver, v.where()})
	}
	e.table([]string{"VERSION", "WHERE"}, rows)
	return exitOK
}

func runDowngrade(e *env, a []string) int {
	// "tool-1.0_1" is that version of tool, as install has it: no name
	// of a package ends as a version does.
	if n, ok := xbps.PkgName(a[0]); ok {
		if len(a) == 2 {
			e.errorf("downgrade: one version is asked for: %q has it already, and %q comes after it", a[0], a[1])
			return exitUsage
		}
		a = []string{n, a[0]}
	}
	name := a[0]
	if !pkgnameRE.MatchString(name) {
		e.errorf("downgrade: %q is not a package name", name)
		return exitUsage
	}
	// The version to leave is the one installed once no other slxbps
	// is at work: read under the lock, as a takeback reads its state.
	if !e.opts.has("dry-run") {
		unlock, rv := e.lockForChange()
		if rv != exitOK {
			return rv
		}
		defer unlock()
	}
	h, cur, rv := downgradeTarget(e, name)
	if rv != exitOK {
		return rv
	}
	have := cur[name].Pkgver
	vs := versionsOf(h, name, have)
	unverified := e.opts.has("unverified")
	var want string
	if len(a) == 2 {
		want = a[1]
		if !strings.HasPrefix(want, name+"-") {
			want = name + "-" + want
		}
		if n, ok := xbps.PkgName(want); !ok || n != name {
			e.errorf("downgrade: %q is not a version of %s (as 1.2_1)", a[1], name)
			return exitUsage
		}
		switch c := xbps.Cmpver(want, have); {
		case c == 0:
			e.errorf("downgrade: %s is the version installed", want)
			return exitUsage
		case c > 0:
			e.errorf("downgrade: %s is newer than %s, the version installed: \"slxbps upgrade %s\" updates it", want, have, name)
			return exitUsage
		}
		found := false
		for _, v := range vs {
			found = found || v.Pkgver == want
		}
		if !found {
			e.errorf("%s is in no repository, nor in the cache, nor kept; \"slxbps versions %s\" lists those there are", want, name)
			return int(syscall.ENOENT)
		}
	} else {
		for _, v := range vs {
			if xbps.Cmpver(v.Pkgver, have) < 0 && v.available(unverified) {
				want = v.Pkgver
				break
			}
		}
		if want == "" {
			e.errorf("no version of %s older than %s is in a repository, in the cache or kept\n"+
				"(\"slxbps versions %s\" lists those there are; --repack, or the setting, keeps the versions that are replaced)", name, have, name)
			return int(syscall.ENOENT)
		}
	}
	target := history.State{}
	for n, p := range cur {
		target[n] = p
	}
	p := cur[name]
	p.Pkgver, p.Build = want, ""
	// A file set aside under the name of its build is found by that
	// build, which is in the file: where no repository has the version,
	// that is the build wanted.
	for _, v := range vs {
		if v.Pkgver == want && len(v.Repositories) == 0 && strings.Contains(filepath.Base(v.Kept), ".build-") {
			p.Build = buildOf(v.Kept)
		}
	}
	p.Hold = p.Hold || e.opts.has("hold")
	target[name] = p
	return goTo(e, cur, target, wayTo{
		record: "downgrade",
		same:   fmt.Sprintf("%s is installed: nothing to do.", want),
		intro:  fmt.Sprintf("Downgrading %s:", name),
		ask:    "Do you want to downgrade?",
		had:    "was asked for",
		rest:   "configure-pending",
	})
}
