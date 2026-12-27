package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// capture runs a tool and returns what it wrote to standard output.
func (e *env) capture(tool string, args []string) (string, int) {
	var b bytes.Buffer
	rv := e.run(tool, args, &b)
	return b.String(), rv
}

// noPackage says that info found no package of that name where it was
// to look.
func (e *env) noPackage(pkg string) {
	if from := e.opts["from"]; len(from) > 0 {
		where := "repository"
		if len(from) > 1 {
			where = "repositories"
		}
		e.errorf("no package %s in the %s %s", pkg, where, strings.Join(redact(from), ", "))
		return
	}
	e.errorf("no package %s, installed or in the repositories", pkg)
}

// upgrades asks xbps-install what an upgrade would do. Its dry run
// prints a line for each package: pkgver, action, architecture,
// repository, installed size, download size.
func upgrades(e *env) ([][]string, int) {
	if e.opts.has("sync") && e.opts.has("dry-run") {
		e.dryRunFetchesNothing()
	} else if e.opts.has("sync") {
		// A run of its own: xbps-install does not fetch the indexes in
		// a dry run, whatever -S says, and would list what the old ones
		// have. What it prints is not part of the list and goes to
		// standard error, where a question about a new key is seen.
		if rv := e.run("xbps-install", e.toolArgs("xbps-install", "-S"), e.stderr); rv != 0 {
			return nil, rv
		}
	}
	args := e.toolArgs("xbps-install", "-u", "-n")
	out, rv := e.capture("xbps-install", args)
	if rv == int(syscall.EBUSY) {
		// The xbps package comes first and alone; show that.
		out, rv = e.capture("xbps-install", append(args, "xbps"))
	}
	// Other lines come on standard output too, the one that says a
	// repository is being updated among them.
	lines, _ := planLines(out)
	return lines, rv
}

func init() {
	register(&command{
		name: "search", alias: "sr", group: "Queries", operand: "PATTERN...",
		summary: "Search packages by name and description",
		long: "Lists the packages of the repositories whose name or description has the\n" +
			"pattern; \"[*]\" marks the installed ones. A version that two\n" +
			"repositories have is listed once. With --installed only the installed\n" +
			"packages are searched. The pattern is a piece of text, a shell pattern,\n" +
			"or with --regex an extended regular expression. --property\n" +
			"searches one property of the packages in place of name and description,\n" +
			"and prints its value: \"search -p maintainer @example.org\". --name takes a\n" +
			"piece of text and lists the packages that have it in their name or\n" +
			"version, not those found by their description or by what they provide.\n" +
			"\n" +
			"With several patterns, as with eopkg, only the packages that each of them\n" +
			"finds are listed: \"search font mono\". Each is looked for as alone.",
		runs: "xbps-query -Rs PATTERN [--regex] [-p PROPERTY], once a pattern",
		flags: []flag{
			{"installed", 'i', "", "Search the installed packages, not the repositories"},
			{"regex", 'e', "", "The pattern is an extended regular expression"},
			{"property", 'p', "PROPERTY", "Search this property instead, one a run (run_depends, maintainer, license, ...)"},
			{"name", 0, "", "Only the packages that have the text in their name or version"},
			{"from", 0, "REPOSITORY", "Search only this repository, by its name in list-repo or its URL; may be repeated"},
		},
		json: true,
		min:  1, max: -1,
		run: func(e *env, a []string) int {
			if e.opts.has("from") {
				if e.opts.has("installed") {
					e.errorf("search: --from is a repository; not with --installed")
					return exitUsage
				}
				if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
					return rv
				}
			}
			// The tool also finds a package by a pattern its name and
			// version match ("foo>=1.0", "fo*"): the text is not in the
			// name then, and --name would leave out what was found.
			for _, p := range a {
				if e.opts.has("name") && (e.opts.has("regex") || e.opts.has("property") || strings.ContainsAny(p, "*?[]<>")) {
					e.errorf("search: --name takes a piece of text: not with --regex or --property, nor a pattern")
					return exitUsage
				}
			}
			if len(a) > 1 && e.opts.has("property") {
				e.errorf("search: --property takes one pattern")
				return exitUsage
			}
			if len(e.opts["property"]) > 1 {
				e.errorf("search: --property takes one property: the values of one are searched and shown at a time")
				return exitUsage
			}
			if e.opts.has("json") && e.opts.has("property") {
				e.errorf("search: --json gives the packages found; not with --property")
				return exitUsage
			}
			mode := []string{"-Rs"}
			if e.opts.has("installed") {
				mode[0] = "-s"
			}
			mode = passSwitches(e, mode, "regex", "--regex")
			if e.opts.has("property") {
				mode = append(mode, "--property="+e.opts.last("property", ""))
			}
			if len(a) > 1 {
				return searchEach(e, mode, a)
			}
			// The pattern after "--": it may begin with a dash.
			args := e.toolArgs("xbps-query", append(mode, "--", a[0])...)
			if e.opts.has("json") {
				out, rv := e.capture("xbps-query", args)
				if rv != 0 {
					return rv
				}
				list := []jsonFound{}
				for _, p := range parseFound(out) {
					if !e.opts.has("name") || strings.Contains(strings.ToLower(p.Pkgver), strings.ToLower(a[0])) {
						list = append(list, p)
					}
				}
				return e.jsonOut(list)
			}
			colored := e.colored(e.stdout) && !e.opts.has("property")
			if e.opts.has("property") && !colored {
				return e.run("xbps-query", args, nil)
			}
			// The tool looks in the descriptions too, and for a short
			// word most of what it finds is there. Its lines are
			// "[*] pkgver description": with --name those whose
			// pkgver has the text stay, letters compared as the tool
			// compares them. On a terminal the lines are cut to its
			// width here, the tool writing to no terminal.
			// The tool lists a package of each repository that has it: the
			// same version in two is listed once, in the first, from
			// which XBPS installs it. Other versions stay.
			out, rv := e.capture("xbps-query", args)
			want := strings.ToLower(a[0])
			re := matcher(a, e.opts.has("regex"))
			seen := map[string]bool{}
			for _, l := range strings.SplitAfter(out, "\n") {
				f := strings.Fields(l)
				if e.opts.has("name") && (len(f) < 2 || !strings.Contains(strings.ToLower(f[1]), want)) {
					continue
				}
				if len(f) >= 2 && (f[0] == "[*]" || f[0] == "[-]") {
					if seen[f[1]] {
						continue
					}
					seen[f[1]] = true
				}
				if text, ok := strings.CutSuffix(l, "\n"); ok && text != "" {
					e.printf("%s\n", e.foundLine(text, re))
				} else {
					e.printf("%s", l)
				}
			}
			return rv
		},
	}, &command{
		name: "search-file", alias: "sf", group: "Queries", operand: "PATH|PATTERN...",
		summary: "Find the package a file belongs to",
		long: "Lists the installed packages that have the file: a full path, or a shell\n" +
			"pattern (\"*/bin/tar\"), or with --regex an extended regular expression.\n" +
			"With --available the packages of the repositories are searched, which\n" +
			"reads the file list of every one and takes long with a remote repository.\n" +
			"Several paths are looked for in turn, as eopkg does; one that no package\n" +
			"has is said, and the status is then ENOENT (2).",
		runs: "xbps-query [-R] [--regex] -o PATH, once a path",
		flags: []flag{
			{"available", 'a', "", "Search the packages of the repositories"},
			{"regex", 'e', "", "The pattern is an extended regular expression"},
			{"quiet", 'q', "", "Only the names of the packages, once each"},
		},
		min: 1, max: -1,
		json: true,
		run:  runSearchFile,
	}, &command{
		name: "info", group: "Queries", operand: "PACKAGE...",
		summary: "Show what is known about packages",
		long: "Shows the properties of each package: of the installed one, or of the one\n" +
			"in the repositories when it is not installed or --available is given.\n" +
			"With --property only the properties named, one value a line. On a\n" +
			"terminal, an installed package ends with what the repositories have of\n" +
			"it: an update, the same version, an older one, or nothing.\n" +
			"With --from, the package as that repository has it, installed or not and\n" +
			"whichever repository it would be installed from, as eopkg's \"info --repo\".\n" +
			"\n" +
			"A package file (./foo-1.0_1.x86_64.xbps) can be given in place of a name,\n" +
			"here and to \"files\", \"depends\" and \"show-file\": what is shown is the\n" +
			"package in the file.",
		runs: "xbps-query [-R [-i --repository=URL]] [-f|-x|-X|-p PROPERTIES] PACKAGE",
		flags: []flag{
			{"available", 'a', "", "Show the package of the repositories, installed or not"},
			{"property", 'p', "PROP[,PROP...]", "Show these properties only (pkgver, short_desc, installed_size, ...); may be repeated"},
			{"files", 'f', "", "List its files instead"},
			{"deps", 'x', "", "List what it depends on instead"},
			{"revdeps", 'X', "", "List what depends on it instead"},
			{"short", 's', "", "One line a package: its version and description, as eopkg's --short"},
			{"from", 0, "REPOSITORY", "Show the package of this repository, by its name in list-repo or its URL; may be repeated"},
		},
		min: 1, max: -1,
		json: true,
		run: func(e *env, pkgs []string) int {
			if e.opts.has("from") {
				for _, p := range pkgs {
					if strings.HasSuffix(p, ".xbps") {
						e.errorf("info: --from asks a repository; %s is a package file", p)
						return exitUsage
					}
				}
				if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
					return rv
				}
				e.opts["available"] = []string{""}
			}
			pkgs, done, rv := e.queryFiles(pkgs)
			defer done()
			if rv != exitOK {
				return rv
			}
			var mode []string
			mode = passSwitches(e, mode, "files", "-f", "deps", "-x", "revdeps", "-X")
			if len(mode) > 1 || (len(mode) == 1 && e.opts.has("property")) {
				e.errorf("info: only one of --files, --deps, --revdeps and --property")
				return exitUsage
			}
			if e.opts.has("short") {
				if len(mode) > 0 || e.opts.has("property") || e.opts.has("json") {
					e.errorf("info: --short is one line a package; not with --files, --deps, --revdeps, --property or --json")
					return exitUsage
				}
				mode = []string{"-p", "pkgver,short_desc"}
			}
			if e.opts.has("property") && !e.opts.has("json") {
				mode = []string{"-p", strings.Join(e.opts["property"], ",")}
			}
			if e.opts.has("json") {
				if len(mode) > 0 {
					e.errorf("info: --json gives the properties; not with --files, --deps or --revdeps")
					return exitUsage
				}
				return jsonInfoRun(e, pkgs)
			}
			status := 0
			// --short asks the tool for two properties, a line each,
			// and makes of them one line: "pkgver - description".
			run := e.run
			if e.opts.has("short") {
				run = func(tool string, args []string, out io.Writer) int {
					got, rv := e.capture(tool, args)
					if rv != 0 {
						io.WriteString(e.stdout, got)
					} else {
						line, desc, _ := strings.Cut(strings.TrimSuffix(got, "\n"), "\n")
						if desc != "" {
							line += " - " + desc
						}
						if out == nil {
							e.printf("%s\n", e.shown(line))
						} else {
							io.WriteString(out, e.shown(line)+"\n")
						}
					}
					return rv
				}
			}
			// The tool prints the repository of a package with the password
			// its URL may have: where it prints that property, its output is
			// taken and shown with the password hidden. The lists of files
			// and of dependencies go as they come.
			props := strings.Split(strings.Join(e.opts["property"], ","), ",")
			if len(mode) == 0 || (!e.opts.has("short") && e.opts.has("property") && slices.Contains(props, "repository")) {
				run = func(tool string, args []string, out io.Writer) int {
					var got strings.Builder
					rv := e.run(tool, args, &got)
					text := hideRepositoryPassword(got.String(), len(mode) > 0)
					if out == nil {
						e.printf("%s", text)
					} else {
						io.WriteString(out, text)
					}
					return rv
				}
			}
			for i, pkg := range pkgs {
				if i > 0 && len(mode) == 0 {
					e.printf("\n")
				}
				rv := int(syscall.ENOENT)
				if !e.available(pkg) {
					rv = run("xbps-query", e.toolArgs("xbps-query", append(mode, "--", pkg)...), nil)
					if rv == 0 && len(mode) == 0 && !e.opts.has("short") && e.fromFile[pkg] == "" {
						e.repositoryNote(pkg)
					}
				}
				if file := e.fromFile[pkg]; file != "" {
					// Where it comes from is the file, not the
					// repository made of it for this run.
					var out strings.Builder
					rv = run("xbps-query", e.toolArgs("xbps-query", append(append([]string{"-R"}, mode...), "--", pkg)...), &out)
					e.printf("%s", strings.ReplaceAll(out.String(), e.fileRepo, file))
				} else if rv == int(syscall.ENOENT) {
					args := append([]string{"-R"}, mode...)
					rv = run("xbps-query", e.toolArgs("xbps-query", append(args, "--", pkg)...), nil)
				}
				rv = e.askProvider(run, pkg, mode, rv, nil)
				if rv == int(syscall.ENOENT) {
					e.sayNoPackage(pkg, mode)
				}
				if rv != 0 {
					status = rv
				}
			}
			return status
		},
	}, &command{
		name: "blame", alias: "bl", group: "Queries", operand: "PACKAGE...",
		summary: "Show who maintains a package and where it comes from",
		long: "Shows, for each package, its maintainer, the revision of the sources it\n" +
			"was built from, the repository it came from, when it was installed, its\n" +
			"home page and where its changes are listed.",
		runs: "xbps-query [-R] -p maintainer,... PACKAGE",
		flags: []flag{
			{"available", 'a', "", "Show the package of the repositories, installed or not"},
		},
		min: 1, max: -1,
		run: func(e *env, pkgs []string) int {
			props := [][2]string{
				{"pkgver", "Package"}, {"maintainer", "Maintainer"}, {"install-date", "Installed"},
				{"source-revisions", "Sources"}, {"repository", "Repository"},
				{"homepage", "Home page"}, {"changelog", "Changes"},
			}
			status := 0
			for i, pkg := range pkgs {
				query := func(repo bool, prop string) (string, int) {
					args := []string{"-p", prop, "--", pkg}
					if repo {
						args = append([]string{"-R"}, args...)
					}
					out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", args...))
					return strings.TrimSpace(out), rv
				}
				repo := e.opts.has("available")
				if !repo {
					if _, rv := query(false, "pkgver"); rv != 0 {
						repo = true
					}
				}
				if _, rv := query(repo, "pkgver"); rv != 0 {
					e.errorf("no package %s, installed or in the repositories", pkg)
					e.didYouMean([]string{pkg}, false)
					status = int(syscall.ENOENT)
					continue
				}
				if i > 0 {
					e.printf("\n")
				}
				for _, p := range props {
					if v, _ := query(repo, p[0]); v != "" {
						if p[0] == "repository" {
							v = redactURL(v)
						}
						lines := strings.Split(v, "\n")
						for i := range lines {
							lines[i] = e.shown(lines[i])
						}
						e.printf("%-11s %s\n", p[1]+":", strings.Join(lines, "\n            "))
					}
				}
			}
			return status
		},
	})

	register(&command{
		name: "list-installed", alias: "li", group: "Queries",
		summary: "List the installed packages",
		long: "Lists the installed packages with their state (\"ii\" is installed) and\n" +
			"description, or one of the subsets below, by name and version. With\n" +
			"--size, the packages or the subset with the space each takes, as its\n" +
			"package says, the largest first, and the sum. With --date, with the time\n" +
			"each was installed or last updated, the latest first. With --needed-by,\n" +
			"as eopkg's \"list-installed --automatic\" names the parent of each: a\n" +
			"package installed on request that needs it, the nearest one, and the\n" +
			"dependencies between them; \"why\" shows them all. With --long, each is\n" +
			"described: what it is, its homepage, and where its changes are told.",
		runs: "xbps-query -l",
		flags: []flag{
			{"manual", 'm', "", "Packages installed on request, not as dependencies"},
			{"automatic", 'a', "", "Packages installed as dependencies"},
			{"hold", 'H', "", "Packages on hold"},
			{"orphans", 'o', "", "Dependencies that nothing needs any more"},
			{"repolocked", 0, "", "Packages locked to the repository they came from"},
			{"size", 's', "", "With the space each takes when installed, the largest first"},
			{"date", 0, "", "With when each was installed or last updated, the latest first"},
			{"needed-by", 0, "", "With a package installed on request that needs each, and through what"},
			{"long", 'l', "", "Describe each package: what it is, its homepage, its changes"},
			{"install-info", 'i', "", "A table of version, why installed, hold and lock, date and repository, as eopkg's --install-info"},
		},
		json: true,
		run: func(e *env, _ []string) int {
			// "auto" is no option of xbps-query: that subset is read
			// from the package database here.
			mode := passSwitches(e, nil, "manual", "-m", "automatic", "auto", "hold", "-H", "orphans", "-O", "repolocked", "--list-repolock-pkgs")
			switch len(mode) {
			case 0:
				mode = []string{"-l"}
			case 1:
			default:
				e.errorf("list-installed: only one of --manual, --automatic, --hold, --orphans and --repolocked")
				return exitUsage
			}
			n := 0
			for _, o := range []string{"size", "date", "needed-by", "long", "install-info"} {
				if e.opts.has(o) {
					n++
				}
			}
			if n > 1 {
				e.errorf("list-installed: only one of --size, --date and --install-info, or --needed-by, or --long")
				return exitUsage
			}
			if e.opts.has("install-info") {
				return installedInfo(e, mode[0])
			}
			if e.opts.has("size") {
				return installedBySize(e, mode[0])
			}
			if e.opts.has("needed-by") {
				return installedNeededBy(e, mode[0])
			}
			if e.opts.has("long") {
				return installedLong(e, mode[0])
			}
			if e.opts.has("date") {
				return installedByDate(e, mode[0])
			}
			if mode[0] == "auto" && !e.opts.has("json") {
				list, rv := installedSubset(e, mode[0])
				for _, p := range list {
					e.printf("%s\n", p.Pkgver)
				}
				return rv
			}
			if e.opts.has("json") {
				return jsonInstalled(e, mode[0])
			}
			return e.run("xbps-query", e.toolArgs("xbps-query", mode...), nil)
		},
	}, &command{
		name: "list-available", alias: "la", group: "Queries", operand: "[REPOSITORY...]",
		summary: "List the packages of the repositories",
		long: "Lists every package of the repositories; \"[*]\" marks the ones installed\n" +
			"at that version. With --uninstalled, only the others. With repositories,\n" +
			"by their names in \"list-repo\" or their URLs, only their packages, as\n" +
			"eopkg's \"list-available REPO...\". With --long, each is described from the\n" +
			"index: what it is, its homepage, and where its changes are told.",
		runs: "xbps-query -Rs \"\" [-i --repository=URL...]",
		flags: []flag{
			{"uninstalled", 'U', "", "Only the packages that are not installed at that version"},
			{"long", 'l', "", "Describe each package: what it is, its homepage, its changes"},
		},
		json: true,
		max:  -1,
		run: func(e *env, a []string) int {
			if len(a) > 0 {
				if rv := e.onlyRepository(a...); rv != exitOK {
					return rv
				}
			}
			if e.opts.has("long") {
				return availableLong(e)
			}
			if e.opts.has("json") {
				out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-Rs", ""))
				if rv != 0 {
					return rv
				}
				list := []jsonFound{}
				for _, p := range parseFound(out) {
					if !e.opts.has("uninstalled") || !p.Installed {
						list = append(list, p)
					}
				}
				return e.jsonOut(list)
			}
			if !e.opts.has("uninstalled") {
				return e.run("xbps-query", e.toolArgs("xbps-query", "-Rs", ""), nil)
			}
			out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-Rs", ""))
			for _, l := range strings.SplitAfter(out, "\n") {
				if !strings.HasPrefix(l, "[*]") {
					text, end := strings.CutSuffix(l, "\n")
					e.printf("%s", e.shown(text))
					if end {
						e.printf("\n")
					}
				}
			}
			return rv
		},
	}, &command{
		name: "list-upgrades", alias: "lu", group: "Queries",
		summary: "List the packages an upgrade would change",
		long: "Lists what \"upgrade\" would do, and changes nothing: each package with the\n" +
			"version installed and the new one. The repository indexes are used as\n" +
			"they were last fetched; --sync fetches them first. With --long, each\n" +
			"package is described after the table, from the repository index: what\n" +
			"it is, its homepage, and where its changes are told, as eopkg's\n" +
			"\"list-upgrades --long\". With --install-info, each package with what the\n" +
			"package database says of the version installed: why it was installed,\n" +
			"hold and lock, when, and from which repository, as eopkg's\n" +
			"\"list-upgrades --install-info\". With --from, what \"upgrade --from\" of\n" +
			"that repository would do.",
		runs: "xbps-install -un [-i --repository=URL], after xbps-install -S with --sync",
		flags: []flag{
			{"sync", 'S', "", "Fetch the repository indexes first"},
			{"long", 'l', "", "Describe each package: what it is, its homepage, its changes"},
			{"install-info", 'i', "", "With why, when and from where the version installed came, as eopkg's --install-info"},
			{"from", 0, "REPOSITORY", "What this repository alone has, by its name in list-repo or its URL; may be repeated"},
		},
		json: true,
		run: func(e *env, _ []string) int {
			if e.opts.has("long") && e.opts.has("install-info") {
				e.errorf("list-upgrades: only one of --long and --install-info")
				return exitUsage
			}
			if e.opts.has("from") {
				if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
					return rv
				}
			}
			if e.noRepositories() {
				return exitFailure
			}
			lines, rv := upgrades(e)
			if rv != 0 {
				return rv
			}
			if len(lines) == 0 && !e.opts.has("json") {
				e.printf("Every package is up to date.\n")
				return exitOK
			}
			rows, list, sum, rv := plan(e, lines, false)
			if rv != exitOK {
				return rv
			}
			if e.opts.has("long") {
				if rv := describeUpgrades(e, list); rv != exitOK {
					return rv
				}
			}
			if e.opts.has("install-info") {
				if rv := upgradesInstallInfo(e, list); rv != exitOK {
					return rv
				}
			}
			if e.opts.has("json") {
				return e.jsonOut(list)
			}
			if e.opts.has("install-info") {
				e.table(upgradeInfoHeader, upgradeInfoRows(list))
				e.printf("\n%s\n", sum)
				return exitOK
			}
			e.table(planHeader, rows)
			e.printf("\n%s\n", sum)
			if e.opts.has("long") {
				for _, u := range list {
					if u.ShortDesc == "" && u.Homepage == "" && u.Changelog == "" {
						continue
					}
					e.printf("\n")
					e.printDescribed(u.Name+" "+u.New, u.ShortDesc, u.Homepage, u.Changelog)
				}
			}
			return exitOK
		},
	}, &command{
		name: "list-pending", alias: "lp", group: "Queries",
		summary: "List packages whose installation or removal did not finish",
		long: "Lists the packages that are not in the installed state: unpacked and not\n" +
			"configured, or half removed. \"configure-pending\" configures the first.",
		json: true,
		run: func(e *env, _ []string) int {
			cur, _, err := e.snapshot()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			var rows [][]string
			list := []jsonPkg{}
			for _, name := range cur.Names() {
				if p := cur[name]; p.State != "installed" {
					rows = append(rows, []string{p.Pkgver, p.State})
					list = append(list, toJSONPkg(name, p))
				}
			}
			if e.opts.has("json") {
				return e.jsonOut(list)
			}
			if len(rows) == 0 {
				e.printf("No package is pending.\n")
				return exitOK
			}
			e.table([]string{"PACKAGE", "STATE"}, rows)
			return exitOK
		},
	})

	register(&command{
		name: "update-repo", alias: "ur", group: "Repositories", operand: "[REPOSITORY...]",
		summary: "Fetch the indexes of the repositories",
		long: "Fetches the index of every repository that changed. A repository whose key\n" +
			"is not known yet shows its fingerprint and asks whether to trust it.\n" +
			"With repositories named, by their names in \"list-repo\" or their URLs, only\n" +
			"theirs are fetched, as eopkg's \"update-repo REPO\", a disabled one too.\n" +
			"\n" +
			"XBPS fetches an index only when the server has one newer than the copy\n" +
			"here. With --force every index is fetched whole again, which mends a copy\n" +
			"that was damaged; one that cannot be fetched keeps the copy it had.\n" +
			"\n" +
			"\"history\" lists it when an index changed; --no-history leaves it out.",
		runs: "xbps-install -S [-i --repository=URL...]",
		flags: []flag{
			{"force", 'f', "", "Fetch every index again, changed or not"},
		},
		max: -1,
		run: func(e *env, repos []string) int {
			if len(repos) > 0 {
				if rv := e.onlyRepository(repos...); rv != exitOK {
					return rv
				}
			}
			if e.noRepositories() {
				return exitFailure
			}
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			if rv := e.writable(h.Metadir); rv != exitOK {
				return rv
			}
			return e.recordedUpdate(h, func() int {
				if e.opts.has("force") && !e.opts.has("memory-sync") {
					restore := dateIndexesToEpoch(e, h)
					rv := e.run("xbps-install", e.toolArgs("xbps-install", "-S"), nil)
					restore(rv)
					return rv
				}
				return e.run("xbps-install", e.toolArgs("xbps-install", "-S"), nil)
			})
		},
	})

	register(&command{
		reads:     true,
		dry:       true,
		downloads: true,
		name:      "check", group: "Maintenance", operand: "[PACKAGE...]",
		summary: "Verify the files of installed packages",
		long: "Checks the packages named, or all of them: that their files are there\n" +
			"with the contents the package had, that their dependencies are installed,\n" +
			"that their alternatives point where they should. Says nothing when all\n" +
			"is well. --only runs some of these checks: \"--only dependencies\" is\n" +
			"quick, where the files of every package take a while.\n" +
			"\n" +
			"With --conf-files it lists instead the configuration files that are not\n" +
			"as their package brought them: changed, or missing. That is no fault:\n" +
			"XBPS keeps a changed configuration file through upgrades. It is what\n" +
			"was configured on this system, and the packages \"repack\" refuses.\n" +
			"\n" +
			"With --reinstall the packages whose files are missing or not what the\n" +
			"package had are installed again, at the version and in the build they\n" +
			"have, from where \"history --undo\" takes versions: the repositories, a\n" +
			"signed package of the cache, a file slxbps kept. They are checked again\n" +
			"afterwards. Changed configuration files are left as they are.\n" +
			"\n" +
			"With --cache it checks the downloaded packages instead, which \"history\n" +
			"--undo\" and \"--takeback\" install from: each against the signature\n" +
			"beside it, made with an accepted key of a configured repository, or\n" +
			"else against the SHA-256 an index has for that version. Those that\n" +
			"nothing vouches for are listed, with --verbose all; a file whose\n" +
			"signature does not stand fails the check, as XBPS would refuse it.",
		runs: "xbps-pkgdb -a | xbps-pkgdb PACKAGE... [--checks CHECKS]; with --reinstall, then xbps-install -f PKGVER... and the check again",
		flags: []flag{
			{"conf-files", 0, "", "List the configuration files changed since they were installed"},
			{"reinstall", 0, "", "Install again the packages whose files fail the check"},
			{"unverified", 0, "", "With --reinstall: accept cached packages that have no valid signature"},
			{"cache", 0, "", "Check the downloaded packages against their signatures and the indexes"},
			{"only", 0, "CHECKS", "Run only these checks, by a comma: files, dependencies, alternatives, pkgdb"},
		},
		json: true,
		max:  -1,
		run: func(e *env, pkgs []string) int {
			if e.opts.has("only") && (e.opts.has("cache") || e.opts.has("conf-files") || e.opts.has("reinstall")) {
				e.errorf("check: --only chooses among the checks of the packages; not with --cache, --conf-files or --reinstall")
				return exitUsage
			}
			if e.opts.has("cache") {
				if len(pkgs) > 0 || e.opts.has("conf-files") || e.opts.has("reinstall") || e.opts.has("unverified") || e.opts.has("dry-run") {
					e.errorf("check: --cache checks the whole cache: it takes no package and none of the other options of check")
					return exitUsage
				}
				return checkCache(e)
			}
			if e.opts.has("conf-files") {
				return checkConfFiles(e, pkgs)
			}
			if e.opts.has("json") {
				e.errorf("check: --json is for --conf-files and --cache")
				return exitUsage
			}
			if e.opts.has("reinstall") {
				return checkReinstall(e, pkgs)
			}
			if e.opts.has("dry-run") || e.opts.has("unverified") {
				e.errorf("check: --dry-run and --unverified are for --reinstall")
				return exitUsage
			}
			var only []string
			if e.opts.has("only") {
				checks, ok := parseChecks(e, e.opts["only"])
				if !ok {
					return exitUsage
				}
				only = []string{"--checks", checks}
			}
			if len(pkgs) == 0 {
				return e.run("xbps-pkgdb", e.toolArgs("xbps-pkgdb", append(only, "-a")...), nil)
			}
			return e.run("xbps-pkgdb", append(e.toolArgs("xbps-pkgdb", append(only, "--")...), pkgs...), nil)
		},
	}, &command{
		name: "configure-pending", alias: "cp", group: "Maintenance",
		summary: "Configure packages that were unpacked and not configured",
		long: "Runs the configuration step of every package that still needs it; with\n" +
			"--force, of every installed package. With packages named, of those only:\n" +
			"\"configure-pending --force PACKAGE\" runs the configuration of one\n" +
			"package again, which is how the effect of its INSTALL script is redone.\n" +
			"--deps configures what the packages named depend on too, first; --ignore\n" +
			"leaves a package out when all are configured.",
		runs:    "xbps-reconfigure -a [-i PACKAGE...], or xbps-reconfigure [-x] PACKAGE...",
		operand: "[PACKAGE...]",
		flags: []flag{
			{"force", 'f', "", "Configure again what is configured already"},
			{"deps", 'x', "", "With packages named: their dependencies too"},
			{"ignore", 'i', "PACKAGE", "Without packages named: leave this one out; may be repeated"},
		},
		max: -1,
		run: func(e *env, pkgs []string) int {
			var args []string
			if len(pkgs) == 0 {
				if e.opts.has("deps") {
					e.errorf("configure-pending: --deps is for the packages named")
					return exitUsage
				}
				args = passSwitches(e, e.toolArgs("xbps-reconfigure", "-a"), "force", "-f")
				for _, p := range e.opts["ignore"] {
					args = append(args, "-i", p)
				}
			} else {
				if e.opts.has("ignore") {
					e.errorf("configure-pending: --ignore is for all the packages, with none named")
					return exitUsage
				}
				args = passSwitches(e, e.toolArgs("xbps-reconfigure"), "force", "-f", "deps", "-x")
				args = append(append(args, "--"), pkgs...)
			}
			return e.recorded("configure-pending", func() int { return e.run("xbps-reconfigure", args, nil) })
		},
	})
}

// changeLines formats a difference between two states for printing.
func changeLines(c *history.Changes) []string {
	var out []string
	add := func(verb string, list []history.Change, f func(history.Change) string) {
		for _, ch := range list {
			out = append(out, fmt.Sprintf("  %-10s %s", verb, f(ch)))
		}
	}
	arrow := func(ch history.Change) string {
		ov, _ := xbps.PkgVersion(ch.Old)
		nv, _ := xbps.PkgVersion(ch.New)
		return fmt.Sprintf("%s %s -> %s", ch.Name, ov, nv)
	}
	add("installed", c.Installed, func(ch history.Change) string { return ch.New })
	add("upgraded", c.Upgraded, arrow)
	add("downgraded", c.Downgraded, arrow)
	add("rebuilt", c.Rebuilt, func(ch history.Change) string { return ch.New })
	add("removed", c.Removed, func(ch history.Change) string { return ch.Old })
	add("marked", c.Marked, func(ch history.Change) string { return ch.New })
	return out
}

func toJSONPkg(name string, p history.Pkg) jsonPkg {
	version, _ := xbps.PkgVersion(p.Pkgver)
	return jsonPkg{name, version, p.Pkgver, p.State, p.Auto, p.Hold, p.Repolock}
}

// jsonInstalled is list-installed --json: the packages of the package
// database, or the subset that mode, an option of xbps-query, names.
func jsonInstalled(e *env, mode string) int {
	list, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	return e.jsonOut(list)
}

// jsonSized is a package of list-installed --size.
type jsonSized struct {
	jsonPkg
	InstalledSize int64 `json:"installed_size"`
}

// installedBySize is list-installed --size: the subset with the
// installed size of each, as the package database has it from the
// package, the largest first.
func installedBySize(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonSized{}
	var total int64
	for _, p := range pkgs {
		var n int64
		if d := h.PkgdbGetPkg(p.Name); d != nil {
			if num, ok := d.GetNumber("installed_size"); ok {
				n = num.Int64()
			}
		}
		list = append(list, jsonSized{p, n})
		total += n
	}
	// Names are in byte order already: that is the order among equals.
	sort.SliceStable(list, func(i, j int) bool { return list[i].InstalledSize > list[j].InstalledSize })
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		rows = append(rows, []string{p.Pkgver, size(p.InstalledSize)})
	}
	e.table([]string{"PACKAGE", "SIZE"}, rows)
	e.printf("\n%s, %s\n", plural(len(list), "package"), size(total))
	return exitOK
}

// jsonNeeded is a package of list-installed --needed-by.
type jsonNeeded struct {
	jsonPkg
	// NeededBy goes from a package installed on request to what needs
	// this one directly; empty when no such package needs it.
	NeededBy []string `json:"needed_by"`
}

// installedNeededBy is list-installed --needed-by: the subset, each
// with the nearest package installed on request that needs it, and the
// dependencies on the way, as "why" finds them.
func installedNeededBy(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonNeeded{}
	rows := make([][]string, 0, len(pkgs))
	for _, p := range pkgs {
		chain, cell := []string{}, "-"
		if c := requesters(h, p.Pkgver, true); len(c) > 0 {
			// The chain ends with the package itself.
			chain = c[0][:len(c[0])-1]
			cell = strings.Join(chain, " -> ")
		}
		list = append(list, jsonNeeded{p, chain})
		rows = append(rows, []string{p.Pkgver, cell})
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	e.table([]string{"PACKAGE", "NEEDED BY"}, rows)
	return exitOK
}

// printDescribed is a package as the --long lists show it: what it is,
// and where its homepage and its changes are, when it says.
func (e *env) printDescribed(name, desc, homepage, changelog string) {
	if desc != "" {
		name += ": " + desc
	}
	e.printf("%s\n", e.paint(e.stdout, sgrBold, e.shown(name)))
	if homepage != "" {
		e.printf("  Homepage:  %s\n", e.shown(homepage))
	}
	if changelog != "" {
		e.printf("  Changes:   %s\n", e.shown(changelog))
	}
}

// jsonDescribed is a package of list-installed --long.
type jsonDescribed struct {
	jsonPkg
	ShortDesc string `json:"short_desc,omitempty"`
	Homepage  string `json:"homepage,omitempty"`
	Changelog string `json:"changelog,omitempty"`
}

// installedLong is list-installed --long: the subset, each described
// from the package database.
func installedLong(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonDescribed{}
	for _, p := range pkgs {
		d := h.PkgdbGetPkg(p.Name)
		list = append(list, jsonDescribed{p, d.Str("short_desc"), d.Str("homepage"), d.Str("changelog")})
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	for i, p := range list {
		if i > 0 {
			e.printf("\n")
		}
		e.printDescribed(p.Pkgver, p.ShortDesc, p.Homepage, p.Changelog)
	}
	return exitOK
}

// availableLong is list-available --long: the packages the tool lists,
// each described from the index of the first repository that has it.
func availableLong(e *env) int {
	out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-Rs", ""))
	if rv != 0 {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	var repos []*xbps.Repo
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		repos = append(repos, r)
		return 0
	})
	list := []jsonFound{}
	for _, p := range parseFound(out) {
		if e.opts.has("uninstalled") && p.Installed {
			continue
		}
		for _, r := range repos {
			if d, _ := r.GetPkg(p.Pkgver); d != nil {
				p.Homepage, p.Changelog = d.Str("homepage"), d.Str("changelog")
				break
			}
		}
		list = append(list, p)
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	for i, p := range list {
		if i > 0 {
			e.printf("\n")
		}
		mark := "[-] "
		if p.Installed {
			mark = "[*] "
		}
		e.printDescribed(mark+p.Pkgver, p.Description, p.Homepage, p.Changelog)
	}
	return exitOK
}

// planHeader heads the table of what a transaction would do.
var planHeader = []string{"PACKAGE", "INSTALLED", "NEW", "ACTION", "REPOSITORY"}

// planLines takes, out of what a tool printed in a dry run, the lines
// that say what it would do, "pkgver action arch repository
// installed-size download-size", and gives back the others.
func planLines(out string) (lines [][]string, rest []string) {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 {
			if _, ok := xbps.PkgName(f[0]); ok {
				lines = append(lines, f)
				continue
			}
		}
		if l != "" {
			rest = append(rest, l)
		}
	}
	return lines, rest
}

// plan makes of such lines the rows of a table, the same as a
// document, and the sentence that sums them up.
//
// With fetchOnly the packages are downloaded and not installed: the
// disk of the system gains nothing.
func plan(e *env, lines [][]string, fetchOnly bool) (rows [][]string, list []jsonUpgrade, sum string, rv int) {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, "", exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, "", exitFailure
	}
	list = []jsonUpgrade{}
	// What is fetched, and what the disk has more (or less)
	// afterwards: the new sizes less those of the versions
	// that go.
	var download, disk int64
	for _, f := range lines {
		name, _ := xbps.PkgName(f[0])
		ver, _ := xbps.PkgVersion(f[0])
		old, installed := "-", ""
		if p, ok := cur[name]; ok {
			old, _ = xbps.PkgVersion(p.Pkgver)
			installed = old
		}
		// The line is "pkgver action arch repository
		// installed-size download-size".
		var isize, dsize int64
		if len(f) >= 6 {
			isize, _ = strconv.ParseInt(f[4], 10, 64)
			dsize, _ = strconv.ParseInt(f[5], 10, 64)
		}
		if isize < 0 || dsize < 0 {
			isize, dsize = 0, 0
		}
		var was int64
		if d := h.PkgdbGetPkg(name); d != nil {
			if n, ok := d.GetNumber("installed_size"); ok {
				was = n.Int64()
			}
		}
		switch f[1] {
		case "install", "update", "downgrade", "reinstall":
			// Fetched is what comes from a remote repository
			// and is not in the cache already.
			// (In the cache with its signature: the tool
			// fetches again one that has none.)
			if !xbps.IsRemote(f[3]) {
				dsize = 0
			} else if c := cachedPackage(h, f[0]); c != "" {
				if _, err := os.Stat(c + ".sig2"); err == nil {
					dsize = 0
				}
			}
			download += dsize
			disk += isize - was
		case "remove":
			disk -= was
		}
		// In the table: a package that goes has no new version, one
		// that is only fetched is not installed, and a repository
		// made for this run of package files is no place to name.
		action, newver, from := f[1], ver, redactURL(f[3])
		if action == "remove" {
			newver = "-"
		}
		if fetchOnly && action != "hold" {
			action = "download"
		}
		for _, t := range e.tempRepos {
			if from == t {
				from = "(package file)"
			}
		}
		rows = append(rows, []string{name, old, newver, action, from})
		list = append(list, jsonUpgrade{Name: name, Installed: installed, New: ver, Action: f[1], Repository: redactURL(f[3]), DownloadSize: dsize, InstalledSize: isize})
	}
	sum = plural(len(rows), "package") + "; " + size(download) + " to download"
	switch {
	case fetchOnly:
	case disk > 0:
		sum += "; " + size(disk) + " more on disk afterwards"
	case disk < 0:
		sum += "; " + size(-disk) + " less on disk afterwards"
	}
	return rows, list, sum, exitOK
}

// jsonDated is a package of list-installed --date.
type jsonDated struct {
	jsonPkg
	InstallDate string `json:"install_date"`
}

// installDateLayout is how the tools write a package's install-date,
// in the time of the system that installed it.
// ("2006-01-02 15:04 MST"); installDateStamp is its date and hour.
const installDateStamp = "2006-01-02 15:04"

// installedByDate lists the packages, or a subset of them, with the
// time the package database has for each: when that version was
// installed. The latest first; those without a time (a database
// written with --reproducible has none) last.
func installedByDate(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonDated{}
	when := map[string]time.Time{}
	for _, p := range pkgs {
		date := ""
		if d := h.PkgdbGetPkg(p.Name); d != nil {
			date, _ = d.GetString("install-date")
		}
		// A time that cannot be read is shown and sorts as none. The
		// zone is a name ("EET") or an offset ("+0330") and tells
		// little here: times are compared as written, date and hour,
		// which is their order on a system that kept its zone.
		if len(date) >= len(installDateStamp) {
			if t, err := time.Parse(installDateStamp, date[:len(installDateStamp)]); err == nil {
				when[p.Name] = t
			}
		}
		list = append(list, jsonDated{p, date})
	}
	// Names are in byte order already: that is the order among equals.
	sort.SliceStable(list, func(i, j int) bool { return when[list[i].Name].After(when[list[j].Name]) })
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		date := p.InstallDate
		if date == "" {
			date = "-"
		}
		rows = append(rows, []string{p.Pkgver, date})
	}
	e.table([]string{"PACKAGE", "INSTALLED"}, rows)
	return exitOK
}

// installedInfo is list-installed --install-info: for each package
// of the subset, by name, its version, whether it was asked for or
// came as a dependency, whether it is on hold or locked to its
// repository, when it was installed or last updated, and the
// repository it came from, all as the package database has them.
func installedInfo(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonInstallInfo{}
	for _, p := range pkgs {
		list = append(list, installInfo(h, p))
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		reason, flags, date, repo := installInfoCells(&p)
		rows = append(rows, []string{p.Name, p.Version, reason, flags, date, repo})
	}
	e.table([]string{"PACKAGE", "VERSION", "REASON", "FLAGS", "INSTALLED", "REPOSITORY"}, rows)
	return exitOK
}

// installInfo is p with when it was installed or last updated and
// the repository it came from, as the package database has them.
func installInfo(h *xbps.Handle, p jsonPkg) jsonInstallInfo {
	i := jsonInstallInfo{jsonPkg: p}
	if d := h.PkgdbGetPkg(p.Name); d != nil {
		i.InstallDate, _ = d.GetString("install-date")
		i.Repository = redactURL(d.Str("repository"))
	}
	return i
}

// installInfoCells are the cells of a table of --install-info for p:
// why it was installed, its hold and lock, when, and from where; "-"
// for each when p is nil, a package not installed.
func installInfoCells(p *jsonInstallInfo) (reason, flags, date, repo string) {
	if p == nil {
		return "-", "-", "-", "-"
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	reason = "manual"
	if p.Automatic {
		reason = "auto"
	}
	var f []string
	if p.Hold {
		f = append(f, "hold")
	}
	if p.Repolock {
		f = append(f, "repolock")
	}
	return reason, dash(strings.Join(f, ",")), dash(p.InstallDate), dash(p.Repository)
}

// upgradeInfoHeader is the table of list-upgrades --install-info.
var upgradeInfoHeader = []string{"PACKAGE", "INSTALLED", "NEW", "ACTION", "REASON", "FLAGS", "DATE", "FROM"}

// upgradesInstallInfo gives each package of list that is installed
// what list-installed --install-info says of it.
func upgradesInstallInfo(e *env, list []jsonUpgrade) int {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	for i, u := range list {
		if p, ok := cur[u.Name]; ok {
			info := installInfo(h, toJSONPkg(u.Name, p))
			list[i].InstallInfo = &info
		}
	}
	return exitOK
}

// upgradeInfoRows are the rows of list-upgrades --install-info.
func upgradeInfoRows(list []jsonUpgrade) [][]string {
	rows := make([][]string, 0, len(list))
	for _, u := range list {
		reason, flags, date, repo := installInfoCells(u.InstallInfo)
		installed := u.Installed
		if installed == "" {
			installed = "-"
		}
		rows = append(rows, []string{u.Name, installed, u.New, u.Action, reason, flags, date, repo})
	}
	return rows
}

// installedSubset is the packages of the package database, or the
// subset that mode, an option of xbps-query, names; by name.
func installedSubset(e *env, mode string) ([]jsonPkg, int) {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	// What an orphan is, is xbps-query's to say.
	orphans := map[string]bool{}
	if mode == "-O" {
		out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-O"))
		if rv != 0 {
			return nil, rv
		}
		for _, pkgver := range strings.Fields(out) {
			orphans[pkgver] = true
		}
	}
	list := []jsonPkg{}
	for _, name := range cur.Names() {
		p := cur[name]
		keep := true
		switch mode {
		case "-m":
			keep = !p.Auto
		case "auto":
			keep = p.Auto
		case "-H":
			keep = p.Hold
		case "-O":
			keep = orphans[p.Pkgver]
		case "--list-repolock-pkgs":
			keep = p.Repolock
		}
		if keep {
			list = append(list, toJSONPkg(name, p))
		}
	}
	return list, exitOK
}

// searchEach is search with several patterns: the tool is asked
// once for each, as it would be for that pattern alone, and the
// packages every answer has are listed, in the order of the first,
// as the tool lists them: "[*] pkgver description", the versions
// padded to the longest. --name keeps of each answer the packages
// whose name or version has the text.
func searchEach(e *env, mode, patterns []string) int {
	var kept []jsonFound
	// The descriptions as the tool has them, leading spaces kept:
	// they follow the versions padded to the longest of the answer.
	desc := map[string]string{}
	for i, p := range patterns {
		out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", append(append([]string{}, mode...), "--", p)...))
		if rv != 0 {
			return rv
		}
		found := map[string]bool{}
		list := parseFound(out)
		if i == 0 {
			pad := 0
			for _, f := range list {
				pad = max(pad, len(f.Pkgver))
			}
			for _, l := range strings.Split(out, "\n") {
				if len(l) > 4 && (l[:4] == "[*] " || l[:4] == "[-] ") {
					pkgver, _, _ := strings.Cut(l[4:], " ")
					// Of the first repository that has it, as parseFound.
					if _, ok := desc[pkgver]; !ok {
						desc[pkgver] = ""
						if len(l) > 4+pad+1 {
							desc[pkgver] = l[4+pad+1:]
						}
					}
				}
			}
		}
		for _, f := range list {
			if !e.opts.has("name") || strings.Contains(strings.ToLower(f.Pkgver), strings.ToLower(p)) {
				found[f.Pkgver] = true
				if i == 0 {
					kept = append(kept, f)
				}
			}
		}
		k := kept[:0]
		for _, f := range kept {
			if found[f.Pkgver] {
				k = append(k, f)
			}
		}
		kept = k
	}
	if kept == nil {
		kept = []jsonFound{}
	}
	if e.opts.has("json") {
		return e.jsonOut(kept)
	}
	align := 0
	for _, f := range kept {
		align = max(align, len(f.Pkgver))
	}
	re := matcher(patterns, e.opts.has("regex"))
	for _, f := range kept {
		mark := "-"
		if f.Installed {
			mark = "*"
		}
		e.printf("%s\n", e.foundLine(fmt.Sprintf("[%s] %-*s %s", mark, align, f.Pkgver, desc[f.Pkgver]), re))
	}
	return exitOK
}

// checkNames are the checks of xbps-pkgdb --checks.
var checkNames = []string{"files", "dependencies", "alternatives", "pkgdb"}

// parseChecks makes of the values of --only the argument of
// xbps-pkgdb --checks, each name once; "deps" is "dependencies".
func parseChecks(e *env, values []string) (string, bool) {
	seen := map[string]bool{}
	var list []string
	for _, v := range values {
		for _, c := range strings.Split(v, ",") {
			c = strings.TrimSpace(c)
			if c == "deps" {
				c = "dependencies"
			}
			if c == "" || seen[c] {
				continue
			}
			known := false
			for _, n := range checkNames {
				known = known || n == c
			}
			if !known {
				e.errorf("check: no check %q: there are %s", c, strings.Join(checkNames, ", "))
				return "", false
			}
			seen[c] = true
			list = append(list, c)
		}
	}
	if len(list) == 0 {
		e.errorf("check: --only names no check: there are %s", strings.Join(checkNames, ", "))
		return "", false
	}
	return strings.Join(list, ","), true
}

// dateIndexesToEpoch dates the copies of the indexes of the remote
// repositories to the epoch, so that the next fetch takes each whole
// whatever the date of the server's (XBPS fetches when the server's
// is newer, and asks nothing of a file of the epoch), and returns what
// ends that, given the status of the fetch: when it failed, a copy
// still of the epoch, not fetched, gets its date back. One fetched is
// of the epoch too when its server gives no date, as XBPS leaves it, and
// a fetch that went well restores nothing. Each copy
// stays where it is meanwhile, for whatever else reads it; one that a
// killed run left of the epoch is fetched whole next time, no more.
func dateIndexesToEpoch(e *env, h *xbps.Handle) func(rv int) {
	type dated struct {
		path         string
		atime, mtime time.Time
	}
	var list []dated
	epoch := time.Unix(0, 0)
	for _, uri := range h.Repositories {
		if !xbps.IsRemote(uri) {
			continue
		}
		path := repodataPath(h, uri)
		if path == "" {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil {
			if !os.IsNotExist(err) {
				e.errorf("%v", err)
			}
			continue
		}
		atime := fi.ModTime()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			atime = time.Unix(st.Atim.Unix())
		}
		if err := os.Chtimes(path, epoch, epoch); err != nil {
			e.errorf("%v", err)
			continue
		}
		list = append(list, dated{path, atime, fi.ModTime()})
	}
	return func(rv int) {
		if rv == 0 {
			return
		}
		for _, d := range list {
			if fi, err := os.Stat(d.path); err == nil && fi.ModTime().Equal(epoch) {
				os.Chtimes(d.path, d.atime, d.mtime)
			}
		}
	}
}

// repositoryNote says, on a terminal, under what info shows of an
// installed package, what the repositories have of it: as eopkg shows
// the installed package and the one of the repositories. In a pipe
// the output is the tool's alone.
func (e *env) repositoryNote(pkg string) {
	if !isTerminal(e.stdout) {
		return
	}
	installed, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-p", "pkgver", "--", pkg))
	installed = strings.TrimSpace(installed)
	if rv != 0 || installed == "" {
		return
	}
	name, _ := xbps.PkgName(installed)
	there, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-R", "-p", "pkgver", "--", name))
	there = strings.TrimSpace(there)
	var what string
	switch {
	case rv != 0 || there == "":
		what = "In the repositories: not there."
	case xbps.Cmpver(there, installed) > 0:
		what = fmt.Sprintf("In the repositories: %s, an update (\"slxbps upgrade %s\").", there, name)
	case xbps.Cmpver(there, installed) < 0:
		what = fmt.Sprintf("In the repositories: %s, older than this one.", there)
	default:
		what = "In the repositories: the same version."
	}
	e.printf("%s\n", e.paint(e.stdout, sgrFaint, what))
}

// hideRepositoryPassword is what xbps-query printed of a package with
// the password of its repository's URL as "***": in the line
// "repository: URL" of all its properties, or, of the values of the
// properties asked for, in every line.
func hideRepositoryPassword(text string, values bool) string {
	lines := strings.SplitAfter(text, "\n")
	for i, l := range lines {
		if values || strings.HasPrefix(l, "repository: ") {
			lines[i] = redactURL(l)
		}
	}
	return strings.Join(lines, "")
}

// describeUpgrades fills in, for each package that comes, what the
// index of its repository says of it: the very package the tool
// planned, by its version and its repository. One that goes has
// nothing to tell.
func describeUpgrades(e *env, list []jsonUpgrade) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// The repositories are opened as they are gone through: one the
	// tool named is found among them.
	repos := map[string]*xbps.Repo{}
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		repos[redactURL(r.URI)] = r
		return 0
	})
	for i, u := range list {
		if u.Action == "remove" || u.Action == "hold" {
			continue
		}
		d, _ := repos[u.Repository].GetPkg(u.Name + "-" + u.New)
		if d == nil {
			continue
		}
		list[i].ShortDesc, list[i].Homepage, list[i].Changelog = d.Str("short_desc"), d.Str("homepage"), d.Str("changelog")
	}
	return exitOK
}

// An ownedFile is a line of xbps-query -o: "pkgver: path (type)", a
// link with " -> target" after its path.
type ownedFile struct {
	Pattern string `json:"pattern"`
	Package string `json:"package"`
	Pkgver  string `json:"pkgver"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Target  string `json:"target,omitempty"`
}

// ownedTypes are the kinds xbps-query names, and the words of the JSON.
var ownedTypes = []struct{ suffix, word string }{
	{" (regular file)", "file"}, {" (link)", "link"}, {" (configuration file)", "configuration"},
}

// parseOwned reads the lines of xbps-query -o; a line it does not know
// is left out.
func parseOwned(pattern, out string) []ownedFile {
	var files []ownedFile
	for _, l := range strings.Split(out, "\n") {
		pkgver, rest, ok := strings.Cut(l, ": ")
		name, nok := xbps.PkgName(pkgver)
		if !ok || !nok {
			continue
		}
		for _, t := range ownedTypes {
			if path, ok := strings.CutSuffix(rest, t.suffix); ok {
				f := ownedFile{Pattern: pattern, Package: name, Pkgver: pkgver, Path: path, Type: t.word}
				if t.word == "link" {
					f.Path, f.Target, _ = strings.Cut(path, " -> ")
				}
				files = append(files, f)
				break
			}
		}
	}
	return files
}

// countLines passes what is written on, and counts the lines.
type countLines struct {
	w io.Writer
	n int
}

func (c *countLines) Write(p []byte) (int, error) {
	c.n += bytes.Count(p, []byte("\n"))
	return c.w.Write(p)
}

func runSearchFile(e *env, a []string) int {
	if e.opts.has("quiet") && e.opts.has("json") {
		e.errorf("search-file: --quiet or --json, not both")
		return exitUsage
	}
	mode := []string{"-o"}
	where := "installed package"
	if e.opts.has("available") {
		mode[0] = "-Ro"
		where = "package of the repositories"
	}
	mode = passSwitches(e, mode, "regex", "--regex")
	// Each in turn; the status is the first that is not 0, and the
	// others are looked for all the same.
	rv := exitOK
	fail := func(r int) {
		if r != 0 && rv == exitOK {
			rv = r
		}
	}
	all := []ownedFile{}
	seen := map[string]bool{}
	for _, p := range a {
		args := e.toolArgs("xbps-query", append(append([]string{}, mode...), "--", p)...)
		var found int
		var r int
		if e.opts.has("quiet") || e.opts.has("json") {
			var out string
			out, r = e.capture("xbps-query", args)
			files := parseOwned(p, out)
			found = len(files)
			all = append(all, files...)
			for _, f := range files {
				if e.opts.has("quiet") && !seen[f.Package] {
					seen[f.Package] = true
					e.printf("%s\n", f.Package)
				}
			}
		} else {
			// As it comes: from the repositories it comes slowly.
			c := &countLines{w: e.stdout}
			r = e.run("xbps-query", args, c)
			found = c.n
		}
		fail(r)
		if r == 0 && found == 0 {
			e.errorf("no %s has %s", where, p)
			fail(int(syscall.ENOENT))
		}
	}
	if e.opts.has("json") {
		if jrv := e.jsonOut(all); jrv != exitOK {
			return jrv
		}
	}
	return rv
}
