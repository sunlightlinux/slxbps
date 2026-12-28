package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// passSwitches appends the tool's option for each switch of this
// command that was given.
func passSwitches(e *env, args []string, pairs ...string) []string {
	for i := 0; i+1 < len(pairs); i += 2 {
		if e.opts.has(pairs[i]) {
			args = append(args, pairs[i+1])
		}
	}
	return args
}

func init() {
	register(&command{
		dry:       true,
		downloads: true,
		name:      "install", alias: "it", group: "Packages", operand: "PACKAGE...",
		summary: "Install packages, with what they depend on",
		long: "Installs the packages named and their dependencies. A package may be a\n" +
			"name, a name with a version (foo-1.0_1) or a pattern (\"foo>=1.0\").\n" +
			"The repository indexes are used as they were last fetched; --sync fetches\n" +
			"them first.\n" +
			"\n" +
			"A name that ends in .xbps is a package file. It is installed as the\n" +
			"packages of a local repository are: no signature is asked of it, so it\n" +
			"is as trustworthy as where it came from. What it depends on comes from\n" +
			"the repositories. An installed package that is newer than the file is\n" +
			"left alone unless --force is given. A copy of what was installed is kept\n" +
			"for the history to go back with; \"delete-cache\" removes those no longer\n" +
			"needed.",
		runs: "xbps-install PACKAGE...; for files, xbps-rindex -a on links to them, then xbps-install --repository=THAT PKGVER...",
		flags: []flag{
			{"sync", 'S', "", "Fetch the repository indexes first"},
			{"force", 'f', "", "Install again what is installed; twice, also unpack its configuration files again"},
			{"automatic", 'A', "", "Mark the packages as installed automatically, as dependencies are"},
			{"download-only", 0, "", "Download the packages to the cache and install nothing"},
			{"ignore-file-conflicts", 0, "", "Go on when two packages bring the same file"},
			{"unpack-only", 0, "", "Unpack the packages and do not configure them; \"configure-pending\" does that later"},
			{"staging", 0, "", "Use the staged packages of the repositories too"},
			{"reproducible", 0, "", "Leave out of the package database what differs from run to run: dates, repositories"},
			{"repack", 0, "", "Keep a package file of each version that is replaced or removed, where there is none"},
			{"no-repack", 0, "", "Do not, though the settings say to repack"},
			ignoreSafetyInstallFlag,
		},
		min: 1, max: -1,
		run: runInstall,
	})

	removeFlags := []flag{
		{"force", 'f', "", "Remove files even when they were changed since the package was installed"},
		{"force-revdeps", 'F', "", "Remove even when installed packages depend on these"},
		{"repack", 0, "", "Keep a package file of each version that is removed, where there is none"},
		{"no-repack", 0, "", "Do not, though the settings say to repack"},
		purgeFlag,
		ignoreSafetyFlag,
	}
	register(&command{
		dry:  true,
		name: "remove", alias: "rm", group: "Packages", operand: "PACKAGE...",
		summary: "Remove packages",
		long: "Removes the packages named. Their dependencies stay; \"autoremove\" takes\n" +
			"those that nothing else needs along, and \"remove-orphans\" cleans up later.",
		runs:  "xbps-remove PACKAGE...",
		flags: removeFlags,
		min:   1, max: -1,
		run: func(e *env, pkgs []string) int { return runRemove(e, "remove", pkgs) },
	}, &command{
		dry:  true,
		name: "autoremove", alias: "rmf", group: "Packages", operand: "PACKAGE...",
		summary: "Remove packages and the dependencies only they needed",
		long: "Removes the packages named and, with them, every package that was\n" +
			"installed as a dependency and that nothing else needs once they are gone.",
		runs:  "xbps-remove -R PACKAGE...",
		flags: removeFlags,
		min:   1, max: -1,
		run: func(e *env, pkgs []string) int { return runRemove(e, "autoremove", pkgs, "-R") },
	}, &command{
		dry:  true,
		name: "remove-orphans", alias: "rmo", group: "Packages",
		summary: "Remove dependencies that nothing needs any more",
		long: "Removes every package that was installed as a dependency and that no\n" +
			"installed package depends on.",
		runs: "xbps-remove -o",
		flags: []flag{
			{"repack", 0, "", "Keep a package file of each version that is removed, where there is none"},
			{"no-repack", 0, "", "Do not, though the settings say to repack"},
			purgeFlag,
			ignoreSafetyFlag,
		},
		run: func(e *env, pkgs []string) int {
			return e.orSayNothing(func() int { return runRemove(e, "remove-orphans", pkgs, "-o") }, func() string {
				gone, _, rv := planRemoved(e, append(e.toolArgs("xbps-remove", "-o"), dryRunOf(e)...))
				if rv != 0 || len(gone) > 0 {
					return ""
				}
				return "No package is an orphan: every dependency that is installed is needed."
			})
		},
	})

	register(&command{
		dry:       true,
		downloads: true,
		name:      "upgrade", alias: "up", group: "Packages", operand: "[PACKAGE...]",
		summary: "Update every package, or the ones named",
		long: "Fetches the repository indexes and updates every installed package that\n" +
			"has a newer version, or only the packages named. Packages on hold stay.\n" +
			"When the xbps package itself has an update, or the slxbps package that is\n" +
			"there in its place, XBPS wants it installed alone and first; that is done,\n" +
			"and the upgrade goes on. \"slxbps upgrade xbps\" updates the one of them that\n" +
			"is installed; \"slxbps install xbps\" puts xbps in the place of slxbps.\n" +
			"\n" +
			"--exclude leaves packages at their version for this upgrade: they are put\n" +
			"on hold for the run and released after it, however it ends (by the next\n" +
			"operation, when the run was killed). A package that needs a newer version\n" +
			"of an excluded one stops the upgrade, as a package on hold does. A dry\n" +
			"run holds nothing, and shows what the upgrade without them would do.\n" +
			"exclude=PATTERN... in /etc/slxbps.conf does it for every upgrade, but for\n" +
			"a package named: \"upgrade linux6.6\" is asked for.\n" +
			"\n" +
			"--repack makes, before the upgrade, a package file of every installed\n" +
			"version it is about to replace or remove that neither a kept file nor a\n" +
			"signed package of the cache has, as \"repack\" does: \"history --undo\" can\n" +
			"then go back whatever the repositories have by then. A package whose\n" +
			"files were changed cannot be repacked; that is said, and the upgrade\n" +
			"goes on.\n" +
			"\n" +
			"--from upgrades to what one repository has and leaves the others out, as\n" +
			"eopkg's \"upgrade --repository\": a package it does not have stays as it\n" +
			"is, and what a new version needs and is not installed has to be in that\n" +
			"repository too, or XBPS stops and says what is missing. Given several\n" +
			"times, it is those repositories, the first asked first.",
		runs: "xbps-install -Su [-i --repository=URL] [PACKAGE...]; with --exclude, xbps-pkgdb -m hold before and -m unhold after",
		flags: []flag{
			{"no-sync", 0, "", "Use the repository indexes as they were last fetched"},
			{"from", 0, "REPOSITORY", "Upgrade from this repository only, by its name in list-repo or its URL; may be repeated"},
			{"exclude", 'x', "PACKAGE", "Leave this installed package at its version; may be repeated"},
			{"exclude-from", 0, "FILE", "Leave the installed packages that match a line of FILE at their version"},
			{"download-only", 0, "", "Download the packages to the cache and install nothing"},
			{"ignore-file-conflicts", 0, "", "Go on when two packages bring the same file"},
			{"unpack-only", 0, "", "Unpack the packages and do not configure them; \"configure-pending\" does that later"},
			{"staging", 0, "", "Use the staged packages of the repositories too"},
			{"reproducible", 0, "", "Leave out of the package database what differs from run to run: dates, repositories"},
			{"repack", 0, "", "Keep a package file of each version that is replaced or removed, where there is none"},
			{"no-repack", 0, "", "Do not, though the settings say to repack"},
			ignoreSafetyInstallFlag,
		},
		max: -1,
		run: func(e *env, pkgs []string) int {
			// Of the packages named XBPS says it itself, and what was
			// only downloaded is not up to date.
			if len(pkgs) > 0 || e.opts.has("download-only") {
				return runUpgrade(e, pkgs)
			}
			return e.orSayNothing(func() int { return runUpgrade(e, pkgs) }, e.nothingToUpgrade)
		},
	})

	register(&command{
		name: "hold", group: "Packages", operand: "PACKAGE...",
		summary: "Keep packages at their version when upgrading",
		long:    "Puts the packages on hold: \"upgrade\" leaves them at the version they have\nuntil \"unhold\".",
		runs:    "xbps-pkgdb -m hold PACKAGE...",
		min:     1, max: -1,
		run: func(e *env, pkgs []string) int { return e.recordedMode("hold", "hold", pkgs) },
	}, &command{
		name: "unhold", group: "Packages", operand: "PACKAGE...",
		summary: "Let packages on hold be upgraded again",
		long:    "Takes the packages off hold.",
		runs:    "xbps-pkgdb -m unhold PACKAGE...",
		min:     1, max: -1,
		run: func(e *env, pkgs []string) int { return e.recordedMode("unhold", "unhold", pkgs) },
	})

	register(&command{
		dry:       true,
		downloads: true,
		name:      "fetch", alias: "fc", group: "Packages", operand: "PACKAGE...",
		summary: "Download packages without installing them",
		long: "Downloads the packages named, and all that they depend on, installed here\n" +
			"or not, into a directory: the current one, or the one given. Their\n" +
			"signatures are verified as for an installation. With --from, from that\n" +
			"repository alone, as eopkg's \"fetch --repo\", or those named when it is\n" +
			"given again, the first asked first: what they do not have is not found.\n" +
			"The packages of a repository that is a directory are copied,\n" +
			"once they are found to be what its index has.\n" +
			"\n" +
			"With --no-deps, the packages named and nothing else, as eopkg's \"fetch\".",
		runs: "xbps-install -D -y -c DIR [-i --repository=URL...] PACKAGE...; with --no-deps, -C of a copy of the configuration with ignorepkg=DEPENDENCY lines",
		flags: []flag{
			{"output", 'o', "DIR", "Directory for the packages (default: the current one)"},
			{"no-deps", 0, "", "Only the packages named, without what they depend on"},
			{"from", 0, "REPOSITORY", "Download from this repository only, by its name in list-repo or its URL; may be repeated"},
		},
		min: 1, max: -1,
		run: runFetch,
	})
}

func runInstall(e *env, pkgs []string) int {
	// Before anything is copied or run.
	repacking, rv := e.wantRepack()
	if rv != exitOK {
		return rv
	}
	pkgs, files, rv := packageFiles(e, pkgs)
	if rv != exitOK {
		return rv
	}
	var args []string
	var kept []keptFile
	if len(files) > 0 {
		// A copy of each file is what gets installed, and is
		// kept when it was: the history can then go back to
		// that version. A dry run installs nothing and keeps
		// nothing. The copies have temporary names until
		// then, which only the holder of the lock makes and
		// clears.
		if !e.opts.has("dry-run") && !e.opts.has("download-only") {
			unlock, rv := e.lockForChange()
			if rv != exitOK {
				return rv
			}
			defer unlock()
			var ok bool
			kept, ok = keepFiles(e, files)
			defer func() {
				for _, k := range kept {
					os.Remove(k.tmp)
				}
			}()
			if !ok {
				return exitFailure
			}
		}
		// Before every other repository: it is these files
		// that were asked for.
		repo, err := linkRepository(e, files)
		if repo != "" {
			defer os.RemoveAll(repo)
		}
		if err != nil {
			return e.noRepository(err)
		}
		args = append(args, "--repository="+repo)
	}
	repacking = repacking && !e.opts.has("download-only") && !e.opts.has("dry-run")
	syncFirst := repacking && e.opts.has("sync")
	args = append(args, e.toolArgs("xbps-install")...)
	if !syncFirst {
		args = passSwitches(e, args, "sync", "-S")
	}
	args = passSwitches(e, args, "automatic", "-A", "download-only", "-D", "ignore-file-conflicts", "-I",
		"unpack-only", "-U", "staging", "--staging", "reproducible", "--reproducible")
	for range e.opts["force"] {
		args = append(args, "-f")
	}
	args = append(append(args, "--"), pkgs...)
	if e.opts.has("sync") {
		e.dryRunFetchesNothing()
	}
	rv = e.recorded("install", func() int {
		return installRepacking(e, args, repacking, syncFirst)
	})
	// Also when it failed: a package whose script failed is
	// in the database and in the record all the same.
	settleKept(e, kept)
	if rv == int(syscall.ENOENT) {
		e.didYouMean(pkgs, false)
	}
	return rv
}

// runRemove is remove, autoremove and remove-orphans, recorded as kind:
// more are the options of xbps-remove that tell them apart.
func runRemove(e *env, kind string, pkgs []string, more ...string) int {
	repacking, rv := e.wantRepack()
	if rv != exitOK {
		return rv
	}
	// --purge removes the changed files too, as --force does,
	// and what XBPS left beside configuration files.
	purge := e.opts.has("purge")
	if purge {
		e.opts["force"] = []string{""}
	}
	toolArgs := func(more ...string) []string {
		args := e.toolArgs("xbps-remove", more...)
		args = passSwitches(e, args, "force", "-f", "force-revdeps", "-F")
		if len(pkgs) > 0 {
			args = append(append(args, "--"), pkgs...)
		}
		return args
	}
	args := toolArgs(more...)
	rv = e.recorded(kind, func() int {
		var said []string
		var leftover map[string][]string
		// What goes is what a dry run of the same says, asked
		// before anything is changed: none of what the system
		// needs to work, and with --purge what else goes.
		// A root without any such package (a new one, a
		// container's) is not asked.
		h, err := e.database()
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		dryArgs := func() []string {
			dry := append([]string{}, more...)
			if !e.opts.has("dry-run") {
				dry = append(dry, "-n")
			}
			return toolArgs(dry...)
		}
		// Nor is a package taken away that another one needs, because
		// one that goes replaces it. An orphan that would is left, and
		// the others are removed by name.
		if takes := takenAway(h); len(takes) > 0 && !e.opts.has("force-revdeps") {
			plan := func() ([]string, int) {
				gone, out, rv := planRemoved(e, dryArgs())
				// It would fail the same way: what it said is the
				// answer, said once.
				if rv != 0 {
					e.sayf("%s", e.hide(out))
				}
				return gone, rv
			}
			gone, rv := plan()
			if rv != 0 {
				return rv
			}
			if kind != "remove-orphans" {
				if left := neededReplaced(h, takes, gone, installedNames(h, pkgs)); len(left) > 0 {
					return e.refuseReplaced(h, left, gone, kind+" "+strings.Join(pkgs, " "))
				}
			} else if len(neededReplaced(h, takes, gone, nil)) > 0 {
				names, left, rv := orphansToGo(h, takes, gone, func(names []string) ([]string, int) {
					pkgs, more = names, nil
					return plan()
				})
				for _, r := range left {
					e.errorf("%s: left as it is", r)
				}
				if rv != exitOK {
					return rv
				}
				if len(names) == 0 {
					return exitOK
				}
				pkgs, more = names, nil
				args = toolArgs()
			}
		}
		var p protection
		if !e.opts.has("ignore-safety") {
			p = protected(e, h)
		}
		var gone []string
		if purge || len(p.why) > 0 {
			var out string
			var rv int
			gone, out, rv = planRemoved(e, dryArgs())
			// It would fail the same way: what it said is the
			// answer, said once.
			if rv != 0 {
				e.sayf("%s", e.hide(out))
				return rv
			}
		}
		if rv := refuseProtected(e, p, gone); rv != exitOK {
			return rv
		}
		if purge {
			var changed []string
			changed, leftover = purgeTargets(e, gone)
			for _, f := range changed {
				said = append(said, "With --purge, also "+f+", changed since it was installed")
			}
			names := make([]string, 0, len(leftover))
			for name := range leftover {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				for _, f := range leftover[name] {
					said = append(said, "With --purge, also "+f)
				}
			}
		}
		if repacking && !e.opts.has("dry-run") {
			repackBefore(e, "xbps-remove", args)
		}
		rv := runChange(e, "xbps-remove", args, said...)
		if purge && !e.opts.has("dry-run") && rv == 0 {
			rv = purgeLeftover(e, leftover)
		}
		return rv
	})
	if rv == int(syscall.ENOENT) {
		e.didYouMean(pkgs, true)
	}
	return rv
}

func runUpgrade(e *env, pkgs []string) int {
	if e.opts.has("from") {
		if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
			return rv
		}
	}
	repacking, rv := e.wantRepack()
	if rv != exitOK {
		return rv
	}
	repacking = repacking && !e.opts.has("download-only") && !e.opts.has("dry-run")
	syncFirst := repacking && !e.opts.has("no-sync")
	if e.noRepositories() {
		return exitFailure
	}
	pkgs = e.managerByName(pkgs)
	args := upgradeArgs(e, pkgs, !e.opts.has("no-sync") && !syncFirst)
	if !e.opts.has("no-sync") {
		e.dryRunFetchesNothing()
	}
	if e.opts.has("dry-run") {
		names, rv := e.excluded(pkgs)
		if rv != exitOK {
			return rv
		}
		if len(names) > 0 {
			back, rv := e.asIfHeld(names)
			if rv != exitOK {
				return rv
			}
			defer back()
			return installRepacking(e, upgradeArgs(e, pkgs, false), false, false)
		}
	}
	return e.recorded("upgrade", func() int {
		exclude, rv := e.excluded(pkgs)
		if rv != exitOK {
			return rv
		}
		release, rv := holdFor(e, exclude)
		if rv != exitOK {
			return rv
		}
		rv = installRepacking(e, args, repacking, syncFirst)
		e.beforeMarks(rv)
		if hrv := release(); rv == 0 {
			rv = hrv
		}
		return rv
	})
}

// upgradeArgs are the arguments of xbps-install for an upgrade of pkgs,
// or of all: with sync it fetches the indexes first.
func upgradeArgs(e *env, pkgs []string, sync bool) []string {
	args := e.toolArgs("xbps-install", "-u")
	if sync {
		args = append(args, "-S")
	}
	args = passSwitches(e, args, "download-only", "-D", "ignore-file-conflicts", "-I",
		"unpack-only", "-U", "staging", "--staging", "reproducible", "--reproducible")
	if len(pkgs) > 0 {
		args = append(append(args, "--"), pkgs...)
	}
	return args
}

func runFetch(e *env, pkgs []string) int {
	if e.opts.has("from") {
		if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
			return rv
		}
	}
	// The directory takes the cache's place for this run.
	dir, err := filepath.Abs(e.opts.last("output", "."))
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	e.opts["cachedir"] = []string{dir}
	if e.opts.has("no-deps") {
		back, rv := e.withoutDeps(pkgs)
		if rv != exitOK {
			return rv
		}
		defer back()
	}
	// Nothing is installed: the question xbps-install asks, which
	// speaks of installing, is answered here.
	e.opts["yes"] = []string{""}
	args := append(e.toolArgs("xbps-install", "-D", "--"), pkgs...)
	if rv := runChange(e, "xbps-install", args); rv != exitOK || e.opts.has("dry-run") {
		return rv
	}
	return copyLocal(e, dir, args)
}

// copyLocal copies into dir the packages that xbps-install -D, run with
// args, did not download: those of repositories that are directories,
// which XBPS takes from where they are. Each is copied with its
// signature, where it has one, and is what the index says or no copy
// is left.
func copyLocal(e *env, dir string, args []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if !slices.ContainsFunc(h.Repositories, func(uri string) bool { return !xbps.IsRemote(uri) }) {
		return exitOK
	}
	out, rv := e.capture("xbps-install", append([]string{"-n"}, args...))
	if rv != 0 {
		return rv
	}
	lines, _ := planLines(out)
	for _, l := range lines {
		d, _ := h.RpoolGetPkg(l[0])
		if d == nil || xbps.IsRemote(d.Str("repository")) {
			continue
		}
		repo := d.Str("repository")
		name := l[0] + "." + d.Str("architecture") + ".xbps"
		src, dest := filepath.Join(repo, name), filepath.Join(dir, name)
		isIt := func(file string) bool {
			sum, err := xbps.FileSHA256(file)
			return err == nil && sum == d.Str("filename-sha256")
		}
		if isIt(dest) {
			e.printf("already there: %s\n", e.shown(name))
			continue
		}
		tmp, err := copyInto(dir, src)
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		if !isIt(tmp) {
			os.Remove(tmp)
			e.errorf("%s is not the file its repository's index has: not copied", src)
			return exitFailure
		}
		if _, serr := os.Stat(src + ".sig2"); serr == nil {
			err = copyAs(dir, src+".sig2", dest+".sig2", os.Open)
		}
		if err == nil {
			err = os.Rename(tmp, dest)
		}
		if err != nil {
			os.Remove(tmp)
			e.errorf("%v", err)
			return exitFailure
		}
		e.printf("copied: %s (%s)\n", e.shown(name), repo)
	}
	return exitOK
}

// maxExcludes is how large a file of --exclude-from may be.
const maxExcludes = 1 << 20

// readExcludes reads the patterns of a file for --exclude-from.
func readExcludes(file string) ([]string, error) {
	// Opened without waiting, as a FIFO would have it wait for a
	// writer, and then asked what it is: what is read is what was
	// asked about.
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", file)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxExcludes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxExcludes {
		return nil, fmt.Errorf("%s: larger than %d bytes", file, maxExcludes)
	}
	patterns, err := parseExcludes(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", file, err)
	}
	return patterns, nil
}

// parseExcludes takes the patterns out of the text of such a file:
// one to a line, as the shell matches file names (* ? [a-z]); empty
// lines and lines that begin with # say nothing. A pattern that
// cannot be matched is an error, with the number of its line.
func parseExcludes(text string) ([]string, error) {
	var patterns []string
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !fnmatch.Valid(line) {
			return nil, fmt.Errorf("line %d: %q is not a pattern", i+1, line)
		}
		patterns = append(patterns, line)
	}
	return patterns, nil
}

// matching lists, in order, the installed packages whose name
// matches one of the patterns and that are not among those already
// named. A pattern that matches none says nothing: one file serves
// systems that do not have the same packages.
func matching(cur history.State, patterns, named []string) []string {
	has := map[string]bool{}
	for _, n := range named {
		has[n] = true
	}
	var names []string
	for name := range cur {
		if has[name] {
			continue
		}
		for _, p := range patterns {
			if fnmatch.Match(p, name, 0) {
				names = append(names, name)
				break
			}
		}
	}
	sort.Strings(names)
	return names
}
