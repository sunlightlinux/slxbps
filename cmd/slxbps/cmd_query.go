package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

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
			"version, not those found by their description or by what they provide,\n" +
			"and --description those that have it in their description.\n" +
			"\n" +
			"With several patterns, as with eopkg, only the packages that each of them\n" +
			"finds are listed: \"search font mono\". Each is looked for as alone.",
		runs: "xbps-query -Rs PATTERN [--regex] [-p PROPERTY], once a pattern; with --description also with -p short_desc",
		flags: []flag{
			{"installed", 'i', "", "Search the installed packages, not the repositories"},
			{"regex", 'e', "", "The pattern is an extended regular expression"},
			{"property", 'p', "PROPERTY", "Search this property instead, one a run (run_depends, maintainer, license, ...)"},
			{"name", 0, "", "Only the packages that have the text in their name or version"},
			{"description", 0, "", "Only the packages that have it in their description"},
			{"from", 0, "REPOSITORY", "Search only this repository, by its name in list-repo or its URL; may be repeated"},
		},
		json: true,
		min:  1, max: -1,
		run: runSearch,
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
		run:  runInfo,
	}, &command{
		name: "blame", alias: "bl", group: "Queries", operand: "PACKAGE...",
		summary: "Show who maintains a package and where it comes from",
		long: "Shows, for each package, its maintainer, when it was built and from what\n" +
			"revision of the sources, when it was installed and from which\n" +
			"repository, its home page and where its changes are listed.",
		json: true,
		runs: "xbps-query [-R] -p maintainer,... PACKAGE",
		flags: []flag{
			{"available", 'a', "", "Show the package of the repositories, installed or not"},
		},
		min: 1, max: -1,
		run: runBlame,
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
			"described: what it is, its homepage, and where its changes are told.\n" +
			"\n" +
			"--from and --unavailable go with any subset and any of these: what came\n" +
			"from a repository, and what no repository has any more, or never had,\n" +
			"which no upgrade will bring a newer version of.",
		runs: "xbps-query -l",
		flags: []flag{
			{"manual", 'm', "", "Packages installed on request, not as dependencies"},
			{"automatic", 'a', "", "Packages installed as dependencies"},
			{"hold", 'H', "", "Packages on hold"},
			{"orphans", 'o', "", "Dependencies that nothing needs any more"},
			{"repolocked", 0, "", "Packages locked to the repository they came from"},
			{"from", 0, "REPOSITORY", "Packages that came from this repository, by its name in list-repo or its URL; may be repeated"},
			{"unavailable", 0, "", "Packages that no repository has, at any version"},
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
			if (mode[0] == "auto" || e.opts.has("from") || e.opts.has("unavailable")) && !e.opts.has("json") {
				list, rv := installedSubset(e, mode[0])
				for _, p := range list {
					e.printf("%s\n", e.shown(p.Pkgver))
				}
				return rv
			}
			if e.opts.has("json") {
				return jsonInstalled(e, mode[0])
			}
			return e.query(e.toolArgs("xbps-query", mode...), mode[0] == "-l")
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
				return e.query(e.toolArgs("xbps-query", "-Rs", ""), true)
			}
			out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-Rs", ""))
			for _, l := range strings.SplitAfter(e.hide(out), "\n") {
				if !strings.HasPrefix(l, "[*]") {
					text, end := strings.CutSuffix(l, "\n")
					e.printf("%s", cutToTerminal(e.shown(text)))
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
			"that repository would do, and with --exclude or --exclude-from what\n" +
			"\"upgrade\" with them would do. What exclude= in /etc/slxbps.conf leaves\n" +
			"out of every upgrade is left out here too.",
		runs: "xbps-install -un [-i --repository=URL], after xbps-install -S with --sync",
		flags: []flag{
			{"sync", 'S', "", "Fetch the repository indexes first"},
			{"long", 'l', "", "Describe each package: what it is, its homepage, its changes"},
			{"install-info", 'i', "", "With why, when and from where the version installed came, as eopkg's --install-info"},
			{"from", 0, "REPOSITORY", "What this repository alone has, by its name in list-repo or its URL; may be repeated"},
			{"exclude", 'x', "PACKAGE", "As if this installed package stayed at its version; may be repeated"},
			{"exclude-from", 0, "FILE", "As if the installed packages that match a line of FILE stayed"},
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
			// What only reads goes on.
			if _, err := e.settingsQuiet(); err != nil {
				e.errorf("%v; what its exclude would leave out is listed too", err)
			}
			lines, rv := upgrades(e)
			if rv != 0 {
				if len(e.needed) > 0 && e.opts.has("json") {
					e.jsonOut(jsonLeftOut{"the upgrade needs packages that are left out of it", e.needed})
				}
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
					rv := e.fetchIndexes(nil)
					restore(rv)
					return rv
				}
				return e.fetchIndexes(nil)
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
			"signature does not stand fails the check, as XBPS would refuse it.\n" +
			"\n" +
			"--json gives what is found as a list, for a monitoring check: of the\n" +
			"packages, of --conf-files and of --cache.",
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
			// xbps-pkgdb 0.60.7 checks nothing over a package database
			// that cannot be read, may write an empty one over it, and
			// ends with 0.
			if _, err := e.database(); err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			if e.opts.has("reinstall") {
				if e.opts.has("json") {
					e.errorf("check: --json gives what the check finds; not with --reinstall")
					return exitUsage
				}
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
			args, status := e.toolArgs("xbps-pkgdb", append(only, "-a")...), exitOK
			named := 0
			if len(pkgs) > 0 {
				var names []string
				if names, status = e.checkable(pkgs); len(names) == 0 {
					if e.opts.has("json") {
						return e.jsonFound([]jsonFault{}, status)
					}
					return status
				}
				named = len(names)
				args = append(e.toolArgs("xbps-pkgdb", append(only, "--")...), names...)
			}
			var rv int
			if e.opts.has("json") {
				rv = jsonCheck(e, args)
			} else {
				rv = e.run("xbps-pkgdb", args, nil)
			}
			if rv != 0 {
				return rv
			}
			// (The tool goes on past some of what it warns of.)
			if status == exitOK && stopped() == nil && isTerminal(e.stdout) && !e.opts.has("json") {
				if cur, _, err := e.snapshot(); err == nil {
					n := len(cur)
					if len(pkgs) > 0 {
						n = named
					}
					e.printf("Checked %s: no error was found.\n", plural(n, "package"))
				}
			}
			return status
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
			configure := func() int {
				return e.recorded("configure-pending", func() int {
					if rv := e.run("xbps-reconfigure", args, nil); rv != 0 {
						return rv
					}
					return e.configured(pkgs)
				})
			}
			// Of packages named the tool says that they are configured,
			// and with --force it configures them again; one left out
			// may be pending.
			if len(pkgs) > 0 || e.opts.has("force") || e.opts.has("ignore") {
				return configure()
			}
			return e.orSayNothing(configure, func() string {
				// One whose removal did not finish is not configured.
				cur, _, err := e.snapshot()
				if err != nil {
					return ""
				}
				for _, p := range cur {
					if p.State != "installed" {
						return ""
					}
				}
				return "No package is pending."
			})
		},
	})
}

// configured looks whether the packages, all without a name, are
// configured after xbps-reconfigure ended with status 0, and says which
// are not. It is the status of the last one named, and says nothing of a
// database that could not be written, on a full disk.
func (e *env) configured(pkgs []string) int {
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	ignored := plist.NewArray()
	for _, i := range e.opts["ignore"] {
		ignored.AddString(i)
	}
	names := pkgs
	if len(pkgs) == 0 {
		names = h.Pkgdb().Keys()
	}
	var not []string
	for _, n := range names {
		d := h.PkgdbGetPkg(n)
		pkgver := d.Str("pkgver")
		if d == nil || xbps.PkgState(d) != xbps.StateUnpacked || xbps.MatchStringInArray(ignored, pkgver) || xbps.MatchPkgverInArray(ignored, pkgver) {
			continue
		}
		not = append(not, n)
	}
	if len(not) == 0 {
		return exitOK
	}
	e.errorf("configure-pending: still not configured: %s\nWhen the tool says no reason, %s was not written (is the disk full?).",
		strings.Join(not, " "), filepath.Join(h.Metadir, xbps.PkgdbFile))
	return exitFailure
}

func runSearch(e *env, a []string) int {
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
	if e.opts.has("description") && (e.opts.has("name") || e.opts.has("property")) {
		e.errorf("search: only one of --name, --description and --property")
		return exitUsage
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
		wanted, rv := e.foundWhere(mode, a[0])
		if rv != exitOK {
			return rv
		}
		list := []jsonFound{}
		for _, p := range parseFound(out) {
			if wanted(p.Pkgver) {
				list = append(list, p)
			}
		}
		return e.jsonOut(list)
	}
	colored := e.colored(e.stdout) && !e.opts.has("property")
	if e.opts.has("property") && !colored {
		return e.query(args, false)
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
	wanted := func(string) bool { return true }
	if rv == 0 && !e.opts.has("property") {
		if wanted, rv = e.foundWhere(mode, a[0]); rv != exitOK {
			return rv
		}
	}
	re := matcher(a, e.opts.has("regex"))
	seen := map[string]bool{}
	for _, l := range strings.SplitAfter(e.hide(out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && (f[0] == "[*]" || f[0] == "[-]") {
			if seen[f[1]] || !wanted(f[1]) {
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
}

// foundWhere says which of the packages that a search, xbps-query with
// mode, finds by a pattern have it where --name or --description wants
// it: by pkgver. Without either all have. What is in a description is
// the tool's to say, a regular expression is one of the C library: it
// is asked again, for that property alone.
func (e *env) foundWhere(mode []string, pattern string) (wanted func(pkgver string) bool, rv int) {
	switch {
	case e.opts.has("name"):
		text := strings.ToLower(pattern)
		return func(pkgver string) bool { return strings.Contains(strings.ToLower(pkgver), text) }, exitOK
	case !e.opts.has("description"):
		return func(string) bool { return true }, exitOK
	}
	args := append(slices.Clone(mode), "--property=short_desc", "--", pattern)
	out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", args...))
	has := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if pkgver, _, ok := strings.Cut(l, ": "); ok {
			has[pkgver] = true
		}
	}
	return func(pkgver string) bool { return has[pkgver] }, rv
}

func runInfo(e *env, pkgs []string) int {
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
				io.WriteString(e.out(), e.hide(got))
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
			text := e.plainOut(hideRepositoryPassword(got.String(), len(mode) > 0))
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
		var rv int
		if file := e.fromFile[pkg]; file != "" {
			// Where it comes from is the file, not the
			// repository made of it for this run.
			var out strings.Builder
			rv = run("xbps-query", e.toolArgs("xbps-query", append(append([]string{"-R"}, mode...), "--", pkg)...), &out)
			e.printf("%s", e.plainOut(strings.ReplaceAll(out.String(), e.fileRepo, file)))
		} else {
			var installed string
			rv = e.forTerminal(false, func(out io.Writer) (rv int) {
				rv, installed = e.askQuery(run, pkg, mode, out)
				return rv
			})
			if rv == 0 && installed != "" && len(mode) == 0 {
				e.repositoryNote(installed)
			}
		}
		if rv == int(syscall.ENOENT) {
			e.sayNoPackage(pkg, mode)
		}
		if rv != 0 {
			status = rv
		}
		if rv := stoppedStatus(); rv != exitOK {
			return rv
		}
	}
	return status
}

// jsonBlame is what blame says of a package. Source is where that is
// from: the package installed, or the one of the repositories.
type jsonBlame struct {
	Pkgver          string `json:"pkgver"`
	Source          string `json:"source"`
	Maintainer      string `json:"maintainer,omitempty"`
	BuildDate       string `json:"build_date,omitempty"`
	InstallDate     string `json:"install_date,omitempty"`
	SourceRevisions string `json:"source_revisions,omitempty"`
	Repository      string `json:"repository,omitempty"`
	Homepage        string `json:"homepage,omitempty"`
	Changelog       string `json:"changelog,omitempty"`
}

func runBlame(e *env, pkgs []string) int {
	props := [][2]string{
		{"pkgver", "Package"}, {"maintainer", "Maintainer"}, {"build-date", "Built"}, {"install-date", "Installed"},
		{"source-revisions", "Sources"}, {"repository", "Repository"},
		{"homepage", "Home page"}, {"changelog", "Changes"},
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	status := 0
	list := []jsonBlame{}
	for i, pkg := range pkgs {
		d, installed, virtual := e.packageOf(h, pkg)
		of := pkg
		if virtual {
			of = d.Str("pkgver")
		}
		query := func(prop string) (string, int) {
			args := []string{"-p", prop, "--", of}
			if !installed {
				args = append([]string{"-R"}, args...)
			}
			out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", args...))
			return strings.TrimSpace(out), rv
		}
		if _, rv := query("pkgver"); rv != 0 {
			if stopped() != nil {
				return rv
			}
			status = e.noPackage(pkg)
			continue
		}
		if e.opts.has("json") {
			value := func(prop string) string { v, _ := query(prop); return v }
			source := "repository"
			if installed {
				source = "installed"
			}
			list = append(list, jsonBlame{Pkgver: value("pkgver"), Source: source, Maintainer: value("maintainer"),
				BuildDate: value("build-date"), InstallDate: value("install-date"), SourceRevisions: value("source-revisions"),
				Repository: redactURL(value("repository")), Homepage: value("homepage"), Changelog: value("changelog")})
			continue
		}
		if i > 0 {
			e.printf("\n")
		}
		for _, p := range props {
			if v, _ := query(p[0]); v != "" {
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
	// What was not asked for is not left out as if there were none.
	if rv := stoppedStatus(); rv != exitOK {
		return rv
	}
	if e.opts.has("json") {
		return e.jsonFound(list, status)
	}
	return status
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
	add("configured", c.Configured, func(ch history.Change) string { return ch.New })
	add("marked", c.Marked, func(ch history.Change) string { return ch.New })
	return out
}

func toJSONPkg(name string, p history.Pkg) jsonPkg {
	version, _ := xbps.PkgVersion(p.Pkgver)
	return jsonPkg{name, version, p.Pkgver, p.State, p.Auto, p.Hold, p.Repolock}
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

// searchEach is search with several patterns: the tool is asked
// once for each, as it would be for that pattern alone, and the
// packages every answer has are listed, in the order of the first,
// as the tool lists them: "[*] pkgver description", the versions
// padded to the longest. --name and --description keep of each answer
// the packages that have the pattern there.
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
		wanted, rv := e.foundWhere(mode, p)
		if rv != exitOK {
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
			if wanted(f.Pkgver) {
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
	if stopped() != nil {
		return
	}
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
			r = e.forTerminal(false, func(out io.Writer) int {
				terminal := out != nil
				if !terminal {
					out = e.out()
				}
				c := &countLines{w: out}
				out = c
				if terminal {
					out = live{c}
				}
				rv := e.run("xbps-query", args, out)
				found = c.n
				return rv
			})
		}
		fail(r)
		// The tool ends with that and says nothing.
		if r == int(syscall.EINVAL) && e.opts.has("regex") {
			e.errorf("search-file: %s is not a regular expression", p)
		}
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
