package main

import (
	"bytes"
	"cmp"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// queryPackage runs xbps-query in a mode for one package: the installed
// one, and the one of the repositories when it is not installed or
// --available was given, as "info" does. With --json, where the
// command has that, the lines it prints are given as a list: of what
// line makes of each.
func queryPackage(e *env, pkg string, line func(string) any, mode ...string) int {
	var out io.Writer
	var buf bytes.Buffer
	if e.opts.has("json") {
		out = &buf
	}
	pkgs, done, frv := e.queryFiles([]string{pkg})
	defer done()
	if frv != exitOK {
		return frv
	}
	pkg = pkgs[0]
	var rv int
	if out == nil && !strings.HasPrefix(mode[0], "--cat=") {
		rv = e.forTerminal(false, func(out io.Writer) int {
			rv, _ := e.askQuery(e.run, pkg, mode, out)
			return rv
		})
	} else {
		// A file of a package is shown as it is, as cat(1) would.
		rv, _ = e.askQuery(e.run, pkg, mode, out)
	}
	if rv == int(syscall.ENOENT) {
		e.sayNoPackage(pkg, mode)
	}
	if rv == int(syscall.ENODEV) && e.opts.has("full") {
		e.sayUnsatisfied(pkg)
	}
	if out == nil || rv != 0 {
		return rv
	}
	list := []any{}
	for _, l := range strings.Split(buf.String(), "\n") {
		if l != "" {
			list = append(list, line(l))
		}
	}
	return e.jsonOut(list)
}

// readsFiles says whether a mode of xbps-query reads the files of a
// package, and not only what the database or an index has of it.
func readsFiles(mode []string) bool {
	return len(mode) > 0 && (mode[0] == "-f" || strings.HasPrefix(mode[0], "--cat="))
}

// packageOf is the package that pkg, a name, a pkgver or a pattern,
// stands for, in every command: the installed one of that name, or that
// of the repositories, as xbps-query and then xbps-query -R find it, or
// else, with virtual, one that provides pkg, the installed one first;
// nil for none. A package that has the name is never passed over for
// one that provides it. With --available, or for a package file, the
// installed ones are not looked at.
func (e *env) packageOf(h *xbps.Handle, pkg string) (d *plist.Dict, installed, virtual bool) {
	if !e.available(pkg) {
		if d := h.PkgdbGetPkg(pkg); d != nil {
			return d, true, false
		}
		if d := e.installedProvider(h, pkg); d != nil {
			return d, true, true
		}
	}
	h = e.repositories(h)
	if d, _ := h.RpoolGetPkg(pkg); d != nil {
		return d, false, false
	}
	d, _ = h.RpoolGetVirtualpkg(pkg)
	return d, false, d != nil
}

// repositories is the handle to ask the repositories with, as
// xbps-query -R asks them: one that does not read the package database.
// Once a handle has, it takes for a virtual package the provider that is
// installed, before the one the repositories have first. h is that
// handle with --available, when no command reads the database.
//
// There is one for the whole run, and everything that shows a package
// asks the repositories through it: reading the indexes takes longer
// and more memory than all the rest, and with --memory-sync it is a
// download.
func (e *env) repositories(h *xbps.Handle) *xbps.Handle {
	if e.repos == nil {
		e.repos = h
		if !e.opts.has("available") {
			if r, err := e.handle(); err == nil {
				e.repos = r
			}
		}
	}
	return e.repos
}

// installedProvider is the installed package that provides pkg, when no
// package has that name, installed or in the repositories; nil for
// none. The indexes are read only when there is one.
func (e *env) installedProvider(h *xbps.Handle, pkg string) *plist.Dict {
	if h.PkgdbGetPkg(pkg) != nil {
		return nil
	}
	d := providerOf(h, pkg)
	if d == nil {
		return nil
	}
	if real, _ := e.repositories(h).RpoolGetPkg(pkg); real != nil {
		return nil
	}
	return d
}

// providerOf is the installed package that provides pkg; nil for none.
// Of a pkgver ("awk-1.0_1") the library looks at the name alone, as
// upstream's does, and has a provider of any version for it: here it is
// the one that provides that very version.
func providerOf(h *xbps.Handle, pkg string) *plist.Dict {
	d := h.PkgdbGetVirtualpkg(pkg)
	if d == nil || !xbps.IsPkgver(pkg) || xbps.MatchVirtualPkgInDict(d, pkg) {
		return d
	}
	for _, o := range h.Pkgdb().All() {
		if d, _ := o.(*plist.Dict); d != nil && xbps.MatchVirtualPkgInDict(d, pkg) {
			return d
		}
	}
	return nil
}

// askQuery runs xbps-query, with run, in a mode for the package that
// pkg stands for, as packageOf has it. The tool finds the installed one
// and, with -R, that of the repositories; of one that provides pkg it
// finds only those of the repositories, in the modes that read no
// files, and is asked by the pkgver otherwise. installed is the package
// asked for when that is an installed one.
func (e *env) askQuery(run func(string, []string, io.Writer) int, pkg string, mode []string, out io.Writer) (rv int, installed string) {
	ask := func(of string) int {
		return run("xbps-query", e.toolArgs("xbps-query", append(slices.Clone(mode), "--", of)...), out)
	}
	if !e.available(pkg) {
		if rv = ask(pkg); rv != int(syscall.ENOENT) {
			return rv, pkg
		}
		if h, err := e.handle(); err == nil {
			if d := e.installedProvider(h, pkg); d != nil {
				return ask(d.Str("pkgver")), d.Str("pkgver")
			}
		}
	}
	return e.askRepos(run, pkg, mode, out), ""
}

// askRepos is askQuery of the repositories alone. ENOTSUP is how the
// tool ends, saying nothing, when there is no repository to ask: that no
// package was found is ENOENT here, with one or without.
func (e *env) askRepos(run func(string, []string, io.Writer) int, pkg string, mode []string, out io.Writer) int {
	ask := func(of string) int {
		// What it wrote of a package it did not find is no answer.
		if b, ok := out.(*bytes.Buffer); ok {
			b.Reset()
		}
		return run("xbps-query", e.toolArgs("xbps-query", append(append([]string{"-R"}, mode...), "--", of)...), out)
	}
	rv := ask(pkg)
	if rv == int(syscall.ENOTSUP) {
		rv = int(syscall.ENOENT)
	}
	if rv == int(syscall.ENOENT) && readsFiles(mode) {
		if h, err := e.handle(); err == nil {
			if d, installed, virtual := e.packageOf(h, pkg); d != nil && virtual && !installed {
				rv = ask(d.Str("pkgver"))
			}
		}
	}
	return rv
}

// sayNoPackage says why xbps-query, in a mode, ended with ENOENT for
// pkg: there is no such package, or there is and its files are not to
// be had, the package file gone from the repository or the list of
// files from beside the package database.
func (e *env) sayNoPackage(pkg string, mode []string) {
	if readsFiles(mode) {
		if h, err := e.handle(); err == nil {
			if d, _, _ := e.packageOf(h, pkg); d != nil {
				e.errorf("the files of %s cannot be read", pkg)
				return
			}
		}
	}
	e.noPackage(pkg)
}

// dependencyGraph writes the full dependency tree of pkg as a graph
// in the dot language: of the installed package, or, when it is not
// installed or --available is given, of the one in the repositories.
// xbps-dgraph has no --repository=URL, and no package file is taken.
func dependencyGraph(e *env, pkg string) int {
	if e.opts.has("json") || e.opts.has("full") {
		e.errorf("depends: --graph is the whole tree, as a graph; not with --full or --json")
		return exitUsage
	}
	if strings.HasSuffix(pkg, ".xbps") {
		e.errorf("depends: --graph is for a package installed or in the repositories, not a package file")
		return exitUsage
	}
	if e.opts.has("repository") || e.opts.has("ignore-conf-repos") {
		e.errorf("depends: --graph takes the configured repositories: xbps-dgraph has no --repository")
		return exitUsage
	}
	// xbps-dgraph reads ./xbps-dgraph.conf, of wherever it is run, when
	// it is given none: what root draws is not for whoever may write
	// the current directory to say. A file nobody can make leaves it
	// to its defaults.
	args := []string{"-c", "/proc/self/nonexistent", "-f"}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	d, installed, virtual := e.packageOf(h, pkg)
	if !installed {
		args = append(args, "-R")
	}
	// The tool knows a package by its own name alone.
	if d != nil && virtual {
		pkg = d.Str("pkgver")
	}
	return e.run("xbps-dgraph", e.toolArgs("xbps-dgraph", append(args, "--", pkg)...), nil)
}

// asIs is a line of the tool as an element of a list.
func asIs(l string) any { return l }

// jsonFile is a file of a package: a line of xbps-query -f, which
// writes a link as "path -> target".
type jsonFile struct {
	Path   string `json:"path"`
	Target string `json:"target,omitempty"`
}

func fileLine(l string) any {
	path, target, _ := strings.Cut(l, " -> ")
	return jsonFile{path, target}
}

// jsonSizedFile is a file of a package with its size, for files
// --size.
type jsonSizedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// jsonLongFile is a file or a link of a package with all that the
// package says of it, for files --long. A link has a target, and no
// size and digest.
type jsonLongFile struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Target string `json:"target,omitempty"`
}

// fileOrders are the values of files --sort-by.
var fileOrders = []string{"path", "size", "type"}

// filesLong lists the files and links of a package with what they are,
// their sizes and digests, in the order --sort-by names.
func filesLong(e *env, pkg string) int {
	order := e.opts.last("sort-by", "path")
	if !slices.Contains(fileOrders, order) {
		e.errorf("files: --sort-by is one of %s, not %q", strings.Join(fileOrders, ", "), order)
		return exitUsage
	}
	files, rv := listOfFiles(e, pkg)
	if rv != exitOK {
		return rv
	}
	list := []jsonLongFile{}
	var total int64
	links := 0
	// The words are those of search-file --json.
	for _, t := range []struct{ key, word string }{{"files", "file"}, {"conf_files", "configuration"}, {"links", "link"}} {
		for f := range listedFiles(files, t.key) {
			l := jsonLongFile{Path: f.Str("file"), Type: t.word}
			if t.word == "link" {
				l.Target = f.Str("target")
				links++
			} else {
				if num, ok := f.GetNumber("size"); ok {
					l.Size = num.Int64()
				}
				l.SHA256 = f.Str("sha256")
				total += l.Size
			}
			list = append(list, l)
		}
	}
	slices.SortStableFunc(list, func(a, b jsonLongFile) int {
		by := 0
		switch order {
		case "size":
			by = cmp.Compare(b.Size, a.Size)
		case "type":
			by = cmp.Compare(a.Type, b.Type)
		}
		return cmp.Or(by, cmp.Compare(a.Path, b.Path))
	})
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, f := range list {
		row := []string{f.Type, size(f.Size), f.SHA256, f.Path}
		if f.Type == "link" {
			row[1] = "-"
			row[3] += " -> " + f.Target
		}
		if row[2] == "" {
			row[2] = "-"
		}
		rows = append(rows, row)
	}
	e.table([]string{"TYPE", "SIZE", "SHA256", "FILE"}, rows)
	e.printf("\n%s, %s; %s\n", plural(len(list)-links, "file"), size(total), plural(links, "link"))
	return exitOK
}

// listOfFiles is the list of its files that a package has: of the
// installed one, that which XBPS keeps beside the package database, or,
// as queryPackage has it, of the one in the repositories or in a package
// file, that in the package.
func listOfFiles(e *env, pkg string) (files *plist.Dict, rv int) {
	pkgs, done, rv := e.queryFiles([]string{pkg})
	defer done()
	if rv != exitOK {
		return nil, rv
	}
	pkg = pkgs[0]
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	if !e.available(pkg) {
		of := pkg
		if d := e.installedProvider(h, pkg); d != nil {
			of = d.Str("pkgver")
		}
		files = h.PkgdbGetPkgFiles(of)
	}
	if files == nil {
		var out bytes.Buffer
		mode := []string{"--cat=/files.plist"}
		rv := e.askRepos(e.run, pkg, mode, &out)
		if rv == int(syscall.ENOENT) {
			e.sayNoPackage(pkg, mode)
		}
		if rv != 0 {
			return nil, rv
		}
		if files, err = plist.InternalizeDict(out.Bytes()); err != nil {
			e.errorf("%s: its list of files cannot be read: %v", pkg, err)
			return nil, exitFailure
		}
	}
	return files, exitOK
}

// filesBySize lists the files of a package with the size each has in
// it, the largest first.
func filesBySize(e *env, pkg string) int {
	files, rv := listOfFiles(e, pkg)
	if rv != exitOK {
		return rv
	}
	list := []jsonSizedFile{}
	var total int64
	for f := range listedFiles(files, "conf_files", "files") {
		// An empty file has no size there.
		var n int64
		if num, ok := f.GetNumber("size"); ok {
			n = num.Int64()
		}
		list = append(list, jsonSizedFile{f.Str("file"), n})
		total += n
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Size != list[j].Size {
			return list[i].Size > list[j].Size
		}
		return list[i].Path < list[j].Path
	})
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, f := range list {
		rows = append(rows, []string{size(f.Size), f.Path})
	}
	e.table([]string{"SIZE", "FILE"}, rows)
	e.printf("\n%s, %s\n", plural(len(list), "file"), size(total))
	return exitOK
}

// noDryRun refuses --dry-run for a command whose tool has no such
// option and would make the change.
func noDryRun(e *env, what string) bool {
	if e.opts.has("dry-run") {
		e.errorf("%s: --dry-run is not supported here; nothing was changed", what)
		return true
	}
	return false
}

func init() {
	available := flag{"available", 'a', "", "Ask the repositories, installed or not"}
	full := flag{"full", 0, "", "Follow the dependencies all the way down"}
	register(&command{
		name: "depends", alias: "deps", group: "Queries", operand: "PACKAGE",
		summary: "List what a package depends on",
		long: "Lists the dependencies of the package as it declares them (\"foo>=1.0\"):\n" +
			"of the installed one, or of the one in the repositories when it is not\n" +
			"installed or --available is given. With --full, lists the packages that\n" +
			"satisfy them, and the dependencies of those in turn, by name and version;\n" +
			"that fails when one of them is nowhere to be found, and says which.\n" +
			"\n" +
			"With --tree, draws that tree, a package a line under what needs it, as\n" +
			"pactree does: a package that comes again is marked \"(above)\", where its\n" +
			"dependencies were shown, and one that nothing installed or of the\n" +
			"version asked satisfies, \"(nothing satisfies it)\".\n" +
			"With --graph, writes it as a graph for Graphviz, which \"dot -Tsvg\"\n" +
			"draws; the repositories are the configured ones.",
		runs:  "xbps-query [-R] [--fulldeptree] -x PACKAGE; with --graph, xbps-dgraph -c /proc/self/nonexistent [-R] -f PACKAGE; --tree reads the package database and the repository indexes",
		flags: []flag{available, full, {"tree", 't', "", "Draw the whole tree, each package under what needs it"}, {"graph", 0, "", "Write the whole tree as a Graphviz graph"}},
		json:  true,
		min:   1, max: 1,
		run: func(e *env, a []string) int {
			if e.opts.has("tree") {
				if e.opts.has("full") || e.opts.has("graph") || e.opts.has("json") {
					e.errorf("depends: --tree is the whole tree already, drawn: not with --full, --graph or --json")
					return exitUsage
				}
				return dependencyTree(e, a[0], false)
			}
			if e.opts.has("graph") {
				return dependencyGraph(e, a[0])
			}
			if e.opts.has("full") {
				return queryPackage(e, a[0], asIs, "--fulldeptree", "-x")
			}
			return queryPackage(e, a[0], asIs, "-x")
		},
	}, &command{
		name: "rdepends", alias: "rdeps", group: "Queries", operand: "PACKAGE",
		summary: "List what depends on a package",
		long: "Lists the installed packages that depend on the package; or, when it is\n" +
			"not installed or --available is given, the packages of the repositories\n" +
			"that do. Only those that name it themselves are listed, not those that\n" +
			"need it through another package; --tree draws those too, a package a\n" +
			"line under what it depends on: what goes with it, and through what.",
		// No --full: xbps-query takes --fulldeptree with -X and lists the
		// same packages.
		runs: "xbps-query [-R] -X PACKAGE",
		flags: []flag{available,
			{"tree", 't', "", "Draw the whole tree of what depends on it, and on those"}},
		json: true,
		min:  1, max: 1,
		run: func(e *env, a []string) int {
			if e.opts.has("tree") {
				if e.opts.has("json") {
					e.errorf("rdepends: --tree draws: not with --json")
					return exitUsage
				}
				return dependencyTree(e, a[0], true)
			}
			return queryPackage(e, a[0], asIs, "-X")
		},
	}, &command{
		name: "files", alias: "fl", group: "Queries", operand: "PACKAGE",
		summary: "List the files of a package",
		long: "Lists the files and links of the package: of the installed one, or of the\n" +
			"one in the repositories when it is not installed or --available is given,\n" +
			"which reads the package itself and downloads what it needs of it.\n" +
			"\n" +
			"With --size, its files with the size each has in the package, the\n" +
			"largest first, and the sum, as eopkg's \"info --files --sort-by size\";\n" +
			"links take no room and are left out. A file changed since it was\n" +
			"installed may have another size on the disk.\n" +
			"\n" +
			"With --long, all that the package says of each file and link: what it\n" +
			"is, its size, its SHA256 and where a link points, by path or as\n" +
			"--sort-by says, as eopkg's \"info --files\".",
		runs: "xbps-query [-R] -f PACKAGE; --size and --long read the list of files XBPS keeps of an installed package, or xbps-query -R --cat=/files.plist PACKAGE",
		flags: []flag{
			available,
			{"size", 's', "", "The files with their sizes, the largest first"},
			{"long", 'l', "", "The files and links with type, size, SHA256 and target"},
			{"sort-by", 0, "ORDER", "The order of --long: path, size (the largest first) or type"},
		},
		json: true,
		min:  1, max: 1,
		run: func(e *env, a []string) int {
			if e.opts.has("size") && e.opts.has("long") {
				e.errorf("files: only one of --size and --long")
				return exitUsage
			}
			if e.opts.has("sort-by") && !e.opts.has("long") {
				e.errorf("files: --sort-by is for --long")
				return exitUsage
			}
			if e.opts.has("size") {
				return filesBySize(e, a[0])
			}
			if e.opts.has("long") {
				return filesLong(e, a[0])
			}
			return queryPackage(e, a[0], fileLine, "-f")
		},
	}, &command{
		name: "show-file", alias: "cat", group: "Queries", operand: "PACKAGE FILE",
		summary: "Print a file of a package",
		long: "Prints a file as the package has it, named by its full path. It is read\n" +
			"from the package in the repository, not from the disk: for an installed\n" +
			"package that is the file as it was delivered, from the repository it was\n" +
			"installed from. A path the package does not have prints nothing.",
		runs:  "xbps-query [-R] --cat=FILE PACKAGE",
		flags: []flag{available},
		min:   2, max: 2,
		run: func(e *env, a []string) int { return queryPackage(e, a[0], nil, "--cat="+a[1]) },
	})

	register(&command{
		name: "mark", group: "Packages", operand: "auto|manual PACKAGE...",
		summary: "Say whether packages were asked for or came as dependencies",
		long: "Marks the installed packages named as installed automatically (\"auto\"),\n" +
			"as dependencies are, or on request (\"manual\"). \"remove-orphans\" and\n" +
			"\"autoremove\" take away automatic packages that nothing needs, and leave\n" +
			"the manual ones.",
		runs: "xbps-pkgdb -m auto|manual PACKAGE...",
		min:  2, max: -1,
		run: func(e *env, a []string) int {
			if a[0] != "auto" && a[0] != "manual" {
				e.errorf("mark: %q is neither auto nor manual", a[0])
				return exitUsage
			}
			return e.recordedMode("mark", a[0], a[1:])
		},
	}, &command{
		name: "repolock", group: "Packages", operand: "PACKAGE...",
		summary: "Keep packages to the repository they were installed from",
		long: "Locks the installed packages named to their repository: \"upgrade\" takes\n" +
			"a newer version of them from that repository only, whatever the others\n" +
			"have, until \"repounlock\".",
		runs: "xbps-pkgdb -m repolock PACKAGE...",
		min:  1, max: -1,
		run: func(e *env, a []string) int { return e.recordedMode("repolock", "repolock", a) },
	}, &command{
		name: "repounlock", group: "Packages", operand: "PACKAGE...",
		summary: "Let packages be upgraded from any repository again",
		long:    "Takes the lock of \"repolock\" off the packages named.",
		runs:    "xbps-pkgdb -m repounlock PACKAGE...",
		min:     1, max: -1,
		run: func(e *env, a []string) int { return e.recordedMode("repounlock", "repounlock", a) },
	})

	register(&command{
		reads: true,
		name:  "alternatives", alias: "alt", group: "Maintenance", operand: "[GROUP]",
		summary: "List the alternatives, or choose a package for them",
		long: "Packages that bring the same thing under different names, an editor as\n" +
			"\"vi\" for one, register it as an alternative of a group; a symbolic link\n" +
			"leads to the one that is current. Without an option, lists the groups, or\n" +
			"the one named, with the installed packages of each and the current one;\n" +
			"with --package, the groups of one package and what it brings to each.\n" +
			"With --available, the packages of the repositories in place of those\n" +
			"installed: what there is to be a \"vi\".\n" +
			"With --set, makes the package the current one of every group it is in,\n" +
			"or of the one given with --group.",
		runs: "xbps-alternatives -l [-R] [-g GROUP | PACKAGE] | xbps-alternatives -s PACKAGE [-g GROUP]",
		flags: []flag{
			{"set", 's', "PACKAGE", "Make this package the current alternative"},
			{"group", 'g', "GROUP", "With --set: only in this group"},
			{"package", 0, "PACKAGE", "List the alternatives this installed package has"},
			{"available", 'a', "", "List the packages of the repositories that have alternatives"},
		},
		json: true,
		max:  1,
		run: func(e *env, a []string) int {
			if !e.opts.has("set") {
				if e.opts.has("group") {
					e.errorf("alternatives: --group goes with --set; to list a group, name it")
					return exitUsage
				}
				if e.opts.has("available") {
					if e.opts.has("package") {
						e.errorf("alternatives: --package is an installed one; not with --available")
						return exitUsage
					}
					return availableAlternatives(e, strings.Join(a, ""))
				}
				args := []string{"-l"}
				switch {
				case e.opts.has("package") && len(a) > 0:
					e.errorf("alternatives: a group or --package, not both")
					return exitUsage
				case e.opts.has("package"):
					// The tool says nothing of a package that is not
					// installed.
					pkg := e.opts.last("package", "")
					if !e.installed(pkg) {
						return e.notInstalled(pkg)
					}
					args = append(args, "--", pkg)
				case len(a) > 0:
					args = append(args, "-g", a[0])
				}
				// JSON writes what a package brought in its own way.
				if e.opts.has("json") {
					return jsonAlternatives(e, strings.Join(a, ""), e.opts.last("package", ""))
				}
				return e.forTerminal(false, func(out io.Writer) int {
					return e.run("xbps-alternatives", e.toolArgs("xbps-alternatives", args...), out)
				})
			}
			if len(a) > 0 || e.opts.has("package") || e.opts.has("available") {
				e.errorf("alternatives: with --set the group is given with --group, and not --package or --available")
				return exitUsage
			}
			if e.opts.has("json") {
				e.errorf("alternatives: --json lists; not with --set")
				return exitUsage
			}
			if noDryRun(e, "alternatives") {
				return exitUsage
			}
			args := []string{"-s", e.opts.last("set", "")}
			if e.opts.has("group") {
				args = append(args, "-g", e.opts.last("group", ""))
			}
			return e.run("xbps-alternatives", e.toolArgs("xbps-alternatives", args...), nil)
		},
	})
}

// availableAlternatives is alternatives --available: the groups that the
// packages of the repositories have, or the one named.
func availableAlternatives(e *env, group string) int {
	if !e.opts.has("json") {
		args := []string{"-l", "-R"}
		if e.opts.has("ignore-conf-repos") {
			args = append(args, "-i")
		}
		for _, url := range e.opts["repository"] {
			args = append(args, "--repository="+url)
		}
		if group != "" {
			args = append(args, "-g", group)
		}
		return e.forTerminal(false, func(out io.Writer) int {
			return e.run("xbps-alternatives", e.toolArgs("xbps-alternatives", args...), out)
		})
	}
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	current := alternativeGroups(h.Pkgdb())
	groups := map[string]*jsonAlternative{}
	seen := map[string]bool{}
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		if r.Idx == nil {
			return 0
		}
		for _, name := range r.Idx.Keys() {
			d := r.Idx.GetDict(name)
			alts, pkgver := d.GetDict("alternatives"), d.Str("pkgver")
			// A version that two repositories have is that of the first.
			if alts == nil || seen[pkgver] {
				continue
			}
			seen[pkgver] = true
			for _, g := range alts.Keys() {
				if group != "" && g != group {
					continue
				}
				if groups[g] == nil {
					groups[g] = &jsonAlternative{Group: g}
					if c := current[g]; len(c) > 0 {
						groups[g].Current = c[0]
					}
				}
				groups[g].Packages = append(groups[g].Packages, jsonAltPackage{Package: name, Pkgver: pkgver, Links: altLinks(alts, g)})
			}
		}
		return 0
	})
	list := []jsonAlternative{}
	for _, g := range slices.Sorted(maps.Keys(groups)) {
		list = append(list, *groups[g])
	}
	status := exitOK
	if len(list) == 0 {
		// As the tool has it without --json, in its words.
		e.errorf("no alternatives groups found")
		status = exitFailure
	}
	return e.jsonFound(list, status)
}

// altLinks are the links of a group in the alternatives of a package.
func altLinks(alts *plist.Dict, group string) []jsonAltLink {
	links := []jsonAltLink{}
	for _, l := range alts.GetArray(group).Strings() {
		link, target, _ := strings.Cut(l, ":")
		links = append(links, jsonAltLink{link, target})
	}
	return links
}

// installed says whether the package database has pkg, by name or
// pkgver; one that cannot be read has nothing.
func (e *env) installed(pkg string) bool {
	h, err := e.handle()
	return err == nil && h.PkgdbGetPkg(pkg) != nil
}

// jsonAlternative is a group of alternatives: the installed package its
// links lead to, and those that are in it.
type jsonAlternative struct {
	Group    string           `json:"group"`
	Current  string           `json:"current"`
	Packages []jsonAltPackage `json:"packages"`
}

type jsonAltPackage struct {
	Package string        `json:"package"`
	Pkgver  string        `json:"pkgver,omitempty"` // with --available
	Links   []jsonAltLink `json:"links"`
}

// jsonAltLink is a symbolic link of a group and the file of the package
// it leads to when that is the current one.
type jsonAltLink struct {
	Link   string `json:"link"`
	Target string `json:"target"`
}

// jsonAlternatives is alternatives --json: the groups, by name, or the
// one named, or those of the package pkg with it alone, as the package
// database has them.
func jsonAlternatives(e *env, group, pkg string) int {
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if d := h.PkgdbGetPkg(pkg); pkg != "" && d != nil {
		pkg, _ = xbps.PkgName(d.Str("pkgver"))
	}
	groups := alternativeGroups(h.Pkgdb())
	list := []jsonAlternative{}
	for _, g := range slices.Sorted(maps.Keys(groups)) {
		if (group != "" && g != group) || (pkg != "" && !slices.Contains(groups[g], pkg)) {
			continue
		}
		a := jsonAlternative{Group: g, Current: groups[g][0], Packages: []jsonAltPackage{}}
		for _, name := range groups[g] {
			if pkg != "" && name != pkg {
				continue
			}
			a.Packages = append(a.Packages, jsonAltPackage{Package: name, Links: altLinks(h.PkgdbGetPkg(name).GetDict("alternatives"), g)})
		}
		list = append(list, a)
	}
	return e.jsonOut(list)
}
