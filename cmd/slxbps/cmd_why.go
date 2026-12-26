package main

import (
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Commands answered from the package database directly: questions no
// xbps tool has a mode for.

func init() {
	register(&command{
		name: "why", group: "Queries", operand: "PACKAGE...",
		summary: "Show what an installed package is there for",
		long: "Says whether a package was installed on request or as a dependency, and\n" +
			"for a dependency shows the packages installed on request that need it,\n" +
			"each with the chain of dependencies that leads to it. A dependency that\n" +
			"nothing needs is an orphan, which remove-orphans removes.",
		min: 1, max: -1,
		json: true,
		run:  runWhy,
	})
}

func runWhy(e *env, args []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	status := exitOK
	list := []jsonWhy{}
	for i, arg := range args {
		d := h.PkgdbGetPkg(arg)
		if d == nil {
			d = h.PkgdbGetVirtualpkg(arg)
		}
		if d == nil {
			e.errorf("%s is not installed", arg)
			e.didYouMean([]string{arg}, true)
			status = int(syscall.ENOENT)
			continue
		}
		pkgver := d.Str("pkgver")
		chains := requesters(h, pkgver, false)
		auto, _ := d.GetBool("automatic-install")
		if e.opts.has("json") {
			if chains == nil {
				chains = [][]string{}
			}
			list = append(list, jsonWhy{pkgver, !auto, chains})
			continue
		}
		pkgver = e.shown(pkgver)
		if i > 0 {
			e.printf("\n")
		}
		switch {
		case !auto && len(chains) == 0:
			e.printf("%s was installed on request.\n", pkgver)
		case !auto:
			e.printf("%s was installed on request. It is also needed by:\n", pkgver)
		case len(chains) == 0:
			e.printf("%s was installed as a dependency, and nothing installed on request needs it any more.\n"+
				"\"slxbps remove-orphans\" removes such packages.\n", pkgver)
		default:
			e.printf("%s was installed as a dependency. It is needed by:\n", pkgver)
		}
		for _, c := range chains {
			e.printf("  %s\n", e.shown(strings.Join(c, " -> ")))
		}
	}
	if e.opts.has("json") {
		if rv := e.jsonOut(list); rv != exitOK {
			return rv
		}
	}
	return status
}

// requesters finds the packages installed on request that need pkgver,
// directly or through others, each with the shortest chain of
// dependencies from it down to pkgver. The search goes up the reverse
// dependencies and stops at a package installed on request: what needs
// that one is not why this one is there. With nearest, only one of them
// is found, the nearest, and of those as near the first by the names on
// the way.
func requesters(h *xbps.Handle, pkgver string, nearest bool) [][]string {
	parent := map[string]string{pkgver: ""}
	queue := []string{pkgver}
	var found []string
	for len(queue) > 0 && !(nearest && len(found) > 0) {
		cur := queue[0]
		queue = queue[1:]
		name, _ := xbps.PkgName(cur)
		revdeps := h.PkgdbGetPkgRevdeps(name).Strings()
		sort.Strings(revdeps)
		for _, rd := range revdeps {
			if _, seen := parent[rd]; seen {
				continue
			}
			parent[rd] = cur
			rname, _ := xbps.PkgName(rd)
			d := h.PkgdbGetPkg(rname)
			if d == nil {
				continue
			}
			if auto, _ := d.GetBool("automatic-install"); auto {
				queue = append(queue, rd)
			} else {
				found = append(found, rd)
				if nearest {
					break
				}
			}
		}
	}
	sort.Strings(found)
	var chains [][]string
	for _, f := range found {
		var chain []string
		for p := f; p != ""; p = parent[p] {
			chain = append(chain, p)
		}
		chains = append(chains, chain)
	}
	return chains
}
