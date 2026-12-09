package main

import (
	"slices"
	"strings"
	"syscall"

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

// dependencyTree is depends --tree: the dependencies of the installed
// package, or of the one in the repositories when it is not installed
// or --available is given, each resolved where the package is.
func dependencyTree(e *env, pkg string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	// As xbps_pkgdb_get_pkg_fulldeptree() and its rpool twin: a
	// package by its name or a pattern, then a virtual one.
	installed := func(p string) *plist.Dict {
		if d := h.PkgdbGetPkg(p); d != nil {
			return d
		}
		return h.PkgdbGetVirtualpkg(p)
	}
	available := func(p string) *plist.Dict {
		if d, _ := h.RpoolGetPkg(p); d != nil {
			return d
		}
		d, _ := h.RpoolGetVirtualpkg(p)
		return d
	}
	get := installed
	if e.opts.has("available") || installed(pkg) == nil {
		get = available
	}
	lookup := func(p string) (string, []string) {
		d := get(p)
		if d == nil {
			return "", nil
		}
		return d.Str("pkgver"), d.GetArray("run_depends").Strings()
	}
	t := depTree(pkg, lookup)
	if t.Missing {
		e.errorf("no package %s, installed or in the repositories", pkg)
		e.didYouMean([]string{pkg}, false)
		return int(syscall.ENOENT)
	}
	e.printf("%s\n", strings.Join(renderTree(t), "\n"))
	return exitOK
}
