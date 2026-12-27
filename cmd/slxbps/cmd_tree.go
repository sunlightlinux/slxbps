package main

import (
	"io"
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// depNode is a package of a dependency tree: what satisfies one
// dependency, and what it needs in turn.
type depNode struct {
	// Pkgver is the package that satisfies the dependency, or, when
	// none does, the dependency as declared.
	Pkgver string
	// Missing says no package satisfies it.
	Missing bool
	// Seen says the package is in the tree already, where its own
	// dependencies are; Cycle that it is one of those above it, which
	// need it through it.
	Seen, Cycle bool
	Deps        []*depNode
}

// depTree builds the tree of a package's dependencies: lookup gives,
// for a package name, a pkgver or a pattern, the package that
// satisfies it and its run_depends, or "" when none does. Each package
// is followed once; where it comes again it is marked, and its
// dependencies are not repeated.
func depTree(pkg string, lookup func(string) (string, []string)) *depNode {
	seen := map[string]bool{}
	var walk func(pattern string, path []string) *depNode
	walk = func(pattern string, path []string) *depNode {
		pkgver, deps := lookup(pattern)
		if pkgver == "" {
			return &depNode{Pkgver: pattern, Missing: true}
		}
		n := &depNode{Pkgver: pkgver}
		switch {
		case slices.Contains(path, pkgver):
			n.Cycle = true
			return n
		case seen[pkgver]:
			n.Seen = true
			return n
		}
		seen[pkgver] = true
		for _, d := range deps {
			n.Deps = append(n.Deps, walk(d, append(path, pkgver)))
		}
		return n
	}
	return walk(pkg, nil)
}

// onceEach is lookup, asked once for a package that comes many times in
// a tree, as most do. What the library complained of while it looked is
// said each time all the same: such an answer is not kept.
func onceEach(lookup func(string) (string, []string)) func(string) (string, []string) {
	type answer struct {
		pkgver string
		deps   []string
	}
	asked := map[string]answer{}
	return func(p string) (string, []string) {
		if a, ok := asked[p]; ok {
			return a.pkgver, a.deps
		}
		said := &sayCount{w: xbps.Stderr}
		xbps.Stderr = said
		defer func() { xbps.Stderr = said.w }()
		var a answer
		a.pkgver, a.deps = lookup(p)
		if said.n == 0 {
			asked[p] = a
		}
		return a.pkgver, a.deps
	}
}

// sayCount counts what is written to w.
type sayCount struct {
	w io.Writer
	n int
}

func (s *sayCount) Write(b []byte) (int, error) {
	s.n++
	return s.w.Write(b)
}

// renderTree draws a tree as pactree does, a line a package, with the
// marks of the packages that come again or that are not found.
func renderTree(n *depNode) []string {
	lines := []string{n.Pkgver + treeMark(n)}
	var draw func(n *depNode, prefix string)
	draw = func(n *depNode, prefix string) {
		for i, d := range n.Deps {
			branch, more := "├── ", "│   "
			if i == len(n.Deps)-1 {
				branch, more = "└── ", "    "
			}
			lines = append(lines, prefix+branch+d.Pkgver+treeMark(d))
			draw(d, prefix+more)
		}
	}
	draw(n, "")
	return lines
}

func treeMark(n *depNode) string {
	switch {
	case n.Missing:
		return " (nothing satisfies it)"
	case n.Cycle:
		return " (a cycle: it needs what needs it)"
	case n.Seen && len(n.Deps) == 0:
		return " (above)"
	}
	return ""
}

// pkgdbPkg is the installed package that p, a name, a pkgver or a
// pattern, stands for, a virtual one last; nil for none.
func pkgdbPkg(h *xbps.Handle, p string) *plist.Dict {
	if d := h.PkgdbGetPkg(p); d != nil {
		return d
	}
	return h.PkgdbGetVirtualpkg(p)
}

// availablePkg is the package of the repositories that p, a name, a
// pkgver or a pattern, stands for, a virtual one last; nil for none.
func availablePkg(h *xbps.Handle, p string) *plist.Dict {
	if d, _ := h.RpoolGetPkg(p); d != nil {
		return d
	}
	d, _ := h.RpoolGetVirtualpkg(p)
	return d
}

// packages is a handle for a command that shows packages, with the
// package database read, unless --available leaves it out.
func (e *env) packages() (*xbps.Handle, error) {
	if e.opts.has("available") {
		return e.handle()
	}
	return e.database()
}

// sayUnsatisfied says which dependencies, of pkg and of what it needs
// in turn, no package of the repositories satisfies: xbps-query ends
// the full list of such a package with ENODEV and no word.
func (e *env) sayUnsatisfied(pkg string) {
	h, err := e.handle()
	if err != nil {
		return
	}
	var say func(n *depNode)
	say = func(n *depNode) {
		for _, d := range n.Deps {
			if d.Missing {
				e.errorf("%s needs %s, which nothing in the repositories satisfies", visible(n.Pkgver), visible(d.Pkgver))
			}
			say(d)
		}
	}
	say(depTree(pkg, func(p string) (string, []string) {
		d := availablePkg(h, p)
		if d == nil {
			return "", nil
		}
		return d.Str("pkgver"), d.GetArray("run_depends").Strings()
	}))
}

// dependencyTree is depends --tree: the dependencies of the installed
// package, or of the one in the repositories when it is not installed
// or --available is given, each resolved where the package is. With
// reverse it is rdepends --tree: what depends on the package, and on
// those, as xbps_pkgdb_get_pkg_revdeps() and its rpool twin say.
func dependencyTree(e *env, pkg string, reverse bool) int {
	h, err := e.packages()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	get := func(p string) *plist.Dict { return pkgdbPkg(h, p) }
	_, isInstalled, _ := e.packageOf(h, pkg)
	fromRepos := !isInstalled
	if fromRepos {
		h = e.repositories(h)
		get = func(p string) *plist.Dict { return availablePkg(h, p) }
	}
	var ri revIndex
	lookup := func(p string) (string, []string) {
		d := get(p)
		if d == nil {
			return "", nil
		}
		if !reverse {
			return d.Str("pkgver"), d.GetArray("run_depends").Strings()
		}
		var revdeps []string
		if !fromRepos {
			revdeps = h.PkgdbGetPkgRevdeps(d.Str("pkgver")).Strings()
		} else {
			if ri == nil {
				ri = newRevIndex(h)
			}
			// By the name given: when it is a virtual package, what
			// depends on that and not on all the provider provides.
			revdeps = ri.revdeps(h, p)
		}
		slices.Sort(revdeps)
		return d.Str("pkgver"), revdeps
	}
	t := depTree(pkg, onceEach(lookup))
	if t.Missing {
		return e.noPackage(pkg)
	}
	for _, l := range renderTree(t) {
		e.printf("%s\n", e.shown(l))
	}
	return exitOK
}

// revIndex is, for each repository, its packages under the names of
// their run_depends: xbps_rpool_get_pkg_revdeps() goes through every
// package of every index for one package, which for a tree of
// hundreds is minutes; this goes through them once. A dependency that
// is a glob ("foo*", which "foobar" matches) is under "", which every
// package is looked up in.
type revIndex []struct {
	repo *xbps.Repo
	by   map[string][]*plist.Dict
	// provided are the names of the virtual packages of the
	// repository: one that is none of them is not looked for there.
	provided map[string]bool
}

func newRevIndex(h *xbps.Handle) revIndex {
	var ri revIndex
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		by := map[string][]*plist.Dict{}
		provided := map[string]bool{}
		if r.Idx != nil {
			for _, k := range r.Idx.Keys() {
				pkgd := r.Idx.GetDict(k)
				if pkgd == nil {
					continue
				}
				for _, v := range pkgd.GetArray("provides").Strings() {
					provided[v] = true
					if n, ok := xbps.PkgName(v); ok {
						provided[n] = true
					}
				}
				var names []string
				for _, dep := range pkgd.GetArray("run_depends").Strings() {
					name := ""
					if !strings.ContainsAny(dep, "*?[") {
						var ok bool
						if name, ok = xbps.PkgPatternName(dep); !ok {
							if name, ok = xbps.PkgName(dep); !ok {
								name = dep
							}
						}
					}
					if !slices.Contains(names, name) {
						names = append(names, name)
						by[name] = append(by[name], pkgd)
					}
				}
			}
		}
		ri = append(ri, struct {
			repo     *xbps.Repo
			by       map[string][]*plist.Dict
			provided map[string]bool
		}{r, by, provided})
		return 0
	})
	return ri
}

// revdeps is RpoolGetPkgRevdeps(pkg), each pkgver once and sorted:
// in each repository, the packages whose run_depends match the
// package there, its pkgver or what it provides, or only the virtual
// package when pkg names one, as xbps_repo_get_pkg_revdeps().
func (ri revIndex) revdeps(h *xbps.Handle, pkg string) []string {
	var out []string
	seen := map[string]bool{}
	for _, x := range ri {
		tpkgd, _ := x.repo.GetPkg(pkg)
		if tpkgd == nil {
			// Looking for a virtual package goes through the whole
			// index: only where it can be found.
			// The root may be a pattern ("httpd>=0"): its name is
			// the one looked for, as vpkg_user_conf() takes it.
			name := pkg
			if n, ok := xbps.AnyName(pkg); ok {
				name = n
			}
			if x.provided[pkg] || x.provided[name] || h.VpkgConfigured(name) {
				tpkgd = x.repo.GetVirtualpkg(pkg)
			}
			if tpkgd == nil {
				continue
			}
		}
		targets := append(tpkgd.GetArray("provides").Strings(), tpkgd.Str("pkgver"))
		for _, vpkg := range tpkgd.GetArray("provides").Strings() {
			if n, ok := xbps.PkgName(vpkg); ok && n == pkg {
				targets = []string{vpkg}
				break
			}
		}
		for _, t := range targets {
			// A provides that is no pkgver ("foo"), which XBPS warns
			// of, is matched by a dependency of the same text.
			name, ok := xbps.PkgName(t)
			if !ok {
				name = t
			}
			// The package itself is left out, as upstream does by
			// comparing the dictionaries: an index has one a name.
			self := tpkgd.Str("pkgver")
			for _, pkgd := range append(slices.Clip(x.by[name]), x.by[""]...) {
				pv := pkgd.Str("pkgver")
				if pv == self || seen[pv] || !h.PkgArchMatch(pkgd.Str("architecture"), "") {
					continue
				}
				if xbps.MatchPkgdepInArray(pkgd.GetArray("run_depends"), t) {
					seen[pv] = true
					out = append(out, pv)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}
