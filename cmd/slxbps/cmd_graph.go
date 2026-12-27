package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "graph", group: "Queries", operand: "[PACKAGE...]", reads: true,
		summary: "Write the dependencies of packages as a graph for Graphviz",
		long: "Writes the installed packages as a graph, in the language of Graphviz:\n" +
			"each package once, with an arrow to each it depends on. Those installed\n" +
			"on request are coloured, and a dependency that nothing satisfies is in\n" +
			"dashes. \"dot -Tsvg\" draws it; a whole system is large, and \"sfdp\" lays\n" +
			"it out sooner.\n" +
			"\n" +
			"With packages named, those and all they depend on, in one graph; with\n" +
			"--reverse, those and all that depends on them. Each is the installed\n" +
			"package, or the one in the repositories when it is not installed or\n" +
			"--available is given. \"depends --graph\" is that of one package as\n" +
			"xbps-dgraph draws it.",
		flags: []flag{
			{"available", 'a', "", "Ask the repositories, installed or not"},
			{"reverse", 0, "", "What depends on the packages, not what they depend on"},
			{"output", 'o', "FILE", "Write the graph to this file, and not to the standard output"},
		},
		max: -1,
		run: runGraph,
	})
}

func runGraph(e *env, pkgs []string) int {
	reverse := e.opts.has("reverse")
	if len(pkgs) == 0 && (reverse || e.opts.has("available")) {
		e.errorf("graph: --reverse and --available are for packages named; without any the graph is of the installed ones")
		return exitUsage
	}
	if e.opts.has("output") && e.opts.has("dry-run") {
		e.errorf("graph: --output writes a file: not with --dry-run")
		return exitUsage
	}
	for _, p := range pkgs {
		if strings.HasSuffix(p, ".xbps") {
			e.errorf("graph: %s is a package file: the graph is of packages installed or in the repositories", p)
			return exitUsage
		}
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	installed := func(p string) *plist.Dict {
		if d := h.PkgdbGetPkg(p); d != nil {
			return d
		}
		return h.PkgdbGetVirtualpkg(p)
	}
	if len(pkgs) == 0 {
		db := h.Pkgdb()
		for _, name := range db.Keys() {
			if !strings.HasPrefix(name, "_XBPS_") && db.GetDict(name) != nil {
				pkgs = append(pkgs, name)
			}
		}
	}

	// The attributes of each node, and what each has an arrow to.
	nodes := map[string]string{}
	edges := map[string][]string{}
	var ri revIndex
	missing := false
	for _, p := range pkgs {
		d := installed(p)
		fromRepos := d == nil || e.opts.has("available")
		if fromRepos {
			d = availablePkg(h, p)
		}
		if d == nil {
			e.errorf("no package %s, installed or in the repositories", p)
			e.didYouMean([]string{p}, false)
			missing = true
			continue
		}
		get := installed
		if fromRepos {
			// A dependency is asked of the repositories for each
			// package that has it.
			had := map[string]*plist.Dict{}
			get = func(p string) *plist.Dict {
				d, ok := had[p]
				if !ok {
					d = availablePkg(h, p)
					had[p] = d
				}
				return d
			}
		}
		for todo := []*plist.Dict{d}; len(todo) > 0; {
			d, todo = todo[0], todo[1:]
			pkgver := d.Str("pkgver")
			if _, done := nodes[pkgver]; done {
				continue
			}
			nodes[pkgver] = ""
			if auto, _ := d.GetBool("automatic-install"); !fromRepos && !auto {
				nodes[pkgver] = " [style=filled, fillcolor=lightblue]"
			}
			var next []string
			switch {
			case !reverse:
				next = d.GetArray("run_depends").Strings()
			case fromRepos:
				if ri == nil {
					ri = newRevIndex(h)
				}
				next = ri.revdeps(h, pkgver)
			default:
				next = h.PkgdbGetPkgRevdeps(pkgver).Strings()
			}
			for _, n := range next {
				nd := get(n)
				if nd == nil {
					nodes[n] = " [style=dashed]"
					edges[pkgver] = append(edges[pkgver], n)
					continue
				}
				from, to := pkgver, nd.Str("pkgver")
				// One that needs what it provides itself.
				if from == to {
					continue
				}
				if reverse {
					from, to = to, from
				}
				if !slices.Contains(edges[from], to) {
					edges[from] = append(edges[from], to)
				}
				todo = append(todo, nd)
			}
		}
	}
	if missing {
		return int(syscall.ENOENT)
	}

	names := make([]string, 0, len(nodes))
	for n := range nodes {
		names = append(names, n)
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("digraph packages {\n\trankdir=LR;\n\tnode [shape=box, fontname=\"Sans\"];\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\t%s%s;\n", dotName(n), nodes[n])
	}
	for _, n := range names {
		slices.Sort(edges[n])
		for _, to := range edges[n] {
			fmt.Fprintf(&b, "\t%s -> %s;\n", dotName(n), dotName(to))
		}
	}
	b.WriteString("}\n")
	if !e.opts.has("output") {
		e.printf("%s", b.String())
		return exitOK
	}
	if err := writeOver(e.opts.last("output", ""), b.String()); err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	return exitOK
}

// writeOver writes text to a file, whole or not at all, in place of the
// one that is there. Root may run this in a directory of others: what a
// link leads to is not written, and a device is not replaced.
func writeOver(file, text string) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Lstat(file); err == nil {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", file)
		}
		mode = fi.Mode().Perm()
	}
	tmp, err := newFile(filepath.Dir(file), strings.NewReader(text), mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// dotName is a name as a quoted string of Graphviz. What an index has
// for one may hold anything.
func dotName(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(visible(s)) + `"`
}
