package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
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

// installWithSelfUpdate runs xbps-install, and when it stops because
// the xbps package itself has an update (it refuses everything else
// until that is installed, with EBUSY), installs that update and runs
// it again. before, when there is one, is called with the arguments of
// each run that may change packages, ahead of it.
func installWithSelfUpdate(e *env, args []string, before func(args []string)) int {
	if before == nil {
		before = func([]string) {}
	}
	args, rv := safeToInstall(e, args)
	// A dry run of it that ended so says the run would: the xbps
	// package is then gone to straight, not after a run that says
	// so and stops.
	busy := rv == int(syscall.EBUSY)
	if rv != exitOK && !busy {
		return rv
	}
	if !busy || downloadOnly(args) {
		before(args)
		rv = runChange(e, "xbps-install", args)
		if rv != int(syscall.EBUSY) || e.opts.has("dry-run") {
			return rv
		}
	}
	// A run that only downloads is not stopped for the xbps package:
	// that status is then a download that failed, and nothing is to
	// be installed, the xbps package least of all.
	if downloadOnly(args) {
		return rv
	}
	// On hold, the xbps package is not updated, and XBPS does nothing
	// else until it is.
	if cur, _, err := e.snapshot(); err == nil && cur["xbps"].Hold {
		e.errorf("the xbps package has an update, which XBPS wants installed before anything else, and it is on hold or excluded: nothing was upgraded\n\"slxbps unhold xbps\", or an upgrade without --exclude xbps, lets it through.")
		return rv
	}
	// The tool ends with that status for other things too, a
	// signature that cannot be fetched among them: when the xbps
	// package has no update, what it said stands.
	// (What the question itself has to say, "is up to date" among
	// it, is not shown.)
	probe := append(selfUpdateArgs(e, args), "-n", "xbps")
	var out both
	e.run("xbps-install", probe, &out)
	has := false
	for _, l := range strings.Split(out.String(), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == "update" {
			if name, _ := xbps.PkgName(f[0]); name == "xbps" {
				has = true
			}
		}
	}
	if !has {
		// The dry run's word was not shown: the run says it.
		if busy {
			before(args)
			return runChange(e, "xbps-install", args)
		}
		return rv
	}
	e.printf("\nThe xbps package is updated first, then the rest.\n\n")
	self := append(selfUpdateArgs(e, args), "xbps")
	// A dry run that stops for xbps once more is not the last word:
	// the run says why it stops.
	if self, rv = safeToInstall(e, self); rv != exitOK && rv != int(syscall.EBUSY) {
		return rv
	}
	before(self)
	if rv := runTransaction(e, "xbps-install", self); rv != 0 {
		return rv
	}
	if args, rv = safeToInstall(e, args); rv != exitOK && rv != int(syscall.EBUSY) {
		return rv
	}
	before(args)
	return runTransaction(e, "xbps-install", args)
}

// purgeFlag is the option of the commands that remove packages to
// leave nothing of them: eopkg's --purge.
var purgeFlag = flag{"purge", 0, "", "Remove the files changed since installation too (-f), and the new configuration files XBPS left beside them"}

// purgeTargets says what --purge removes besides what xbps-remove
// does without -f, for the packages a dry run of the tool says go
// (gone, their pkgvers). changed are the files and configuration files of theirs
// changed since they were installed, which the tool removes with -f
// (so does it links pointed elsewhere, which are not listed).
// leftover are, by package, the files "<file>.new-<version>" XBPS
// left beside a configuration file at an upgrade, which belong to
// no package and which nothing removes: only those whose version is
// one the package could have had, no newer than the installed one,
// so that a file of the administrator's ("pg.conf.new-mine") stays.
// Paths are as the system has them, under the root directory.
func purgeTargets(e *env, gone []string) (changed []string, leftover map[string][]string) {
	leftover = map[string][]string{}
	h, err := e.handle()
	if err != nil {
		return nil, leftover
	}
	for _, pkgver := range gone {
		name, _ := xbps.PkgName(pkgver)
		version, _ := xbps.PkgVersion(pkgver)
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			continue
		}
		for _, key := range []string{"files", "conf_files"} {
			for _, o := range filesd.GetArray(key).Items() {
				fd, _ := o.(*plist.Dict)
				if fd == nil {
					continue
				}
				file := fd.Str("file")
				// A path of the package database is absolute and
				// has no "..": one that climbs out of the root
				// directory is no file of the package.
				if !strings.HasPrefix(file, "/") || filepath.Clean(file) != file {
					continue
				}
				path := filepath.Join(h.Rootdir, file)
				if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() &&
					xbps.FileSHA256Check(path, fd.Str("sha256")) == syscall.ERANGE {
					changed = append(changed, path)
				}
				if key != "conf_files" {
					continue
				}
				for _, n := range waitingNew(path, file) {
					v := n[strings.LastIndex(n, ".new-")+len(".new-"):]
					if pv, ok := xbps.PkgVersion(name + "-" + v); !ok || pv != v || strings.ContainsAny(v, "/-") || xbps.Cmpver(v, version) > 0 {
						continue
					}
					leftover[name] = append(leftover[name], filepath.Join(h.Rootdir, n))
				}
			}
		}
	}
	sort.Strings(changed)
	for _, l := range leftover {
		sort.Strings(l)
	}
	return changed, leftover
}

// purgeLeftover removes the files purgeTargets found beside the
// configuration files of the packages that are gone (the tool exits
// 0 also when it was told not to go on), those that are still
// regular files. It fails when one could not be removed.
func purgeLeftover(e *env, leftover map[string][]string) int {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("--purge: %v", err)
		return exitFailure
	}
	names := make([]string, 0, len(leftover))
	for name := range leftover {
		names = append(names, name)
	}
	sort.Strings(names)
	n, rv := 0, exitOK
	for _, name := range names {
		if _, ok := cur[name]; ok {
			continue
		}
		for _, f := range leftover[name] {
			if fi, err := os.Lstat(f); err != nil || !fi.Mode().IsRegular() || !inRoot(e, f) {
				continue
			}
			if err := os.Remove(f); err != nil {
				e.errorf("--purge: %v", err)
				rv = exitFailure
				continue
			}
			n++
		}
	}
	if n > 0 {
		e.printf("Removed %s left beside configuration files.\n", plural(n, "file"))
	}
	return rv
}

// downloadOnly says whether the arguments of xbps-install have the
// option to download and install nothing.
func downloadOnly(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "-D" {
			return true
		}
	}
	return false
}

// runChange runs a tool that installs or removes packages. In a dry
// run the tool prints a line a package, for a program to read; what
// it would do is shown here as "list-upgrades" shows it, with what is
// to be downloaded and what the disk gains or loses. Whatever else
// the tool printed is passed on first.
//
// more are lines said of the plan after its sum.
//
// What xbps-install would install anew that has a notice (see
// showNotices) is said too: in a dry run after the plan, otherwise
// before the tool runs and asks.
func runChange(e *env, tool string, args []string, more ...string) int {
	if !e.opts.has("dry-run") {
		if tool == "xbps-install" && !downloadOnly(args) {
			showNotices(e, args)
		}
		return runTransaction(e, tool, args)
	}
	out, rv := e.capture(tool, args)
	lines, rest := planLines(out)
	for _, l := range rest {
		e.printf("%s\n", l)
	}
	if len(lines) == 0 {
		return rv
	}
	rows, _, sum, prv := plan(e, lines, downloadOnly(args))
	if prv != exitOK {
		return prv
	}
	e.table(planHeader, rows)
	e.printf("\n%s\n", sum)
	for _, l := range more {
		e.printf("%s\n", l)
	}
	if tool == "xbps-install" && !downloadOnly(args) {
		if h, err := e.handle(); err == nil {
			for _, n := range notices(e, h.Rootdir, lines) {
				e.printf("\n%s\n", n)
			}
		}
	}
	e.printf("Nothing was changed: this was a dry run.\n")
	return rv
}

// runTransaction runs a tool that installs or removes packages, as
// e.run does, and then says more of what XBPS said too briefly.
//
// "the RSA signature is not valid!" of a package that was in the cache
// is most often not an attack: a copy of the same version from another
// repository (Void's, from before the repository in use had a build of
// its own) is checked against the key of the one in use. XBPS removed
// that file; the others like it wait in the cache.
func runTransaction(e *env, tool string, args []string) int {
	retries := e.downloadRetries()
	var w teeErr
	rv := e.run(tool, args, &w)
	// XBPS downloads every package of a transaction, and checks it,
	// before it unpacks one: a run that a download stopped changed
	// nothing, and is run again. What was downloaded whole stays in
	// the cache and is not fetched again. The question was answered
	// yes, or there would have been no download: it is not asked again,
	// of a standard input the first run may have read to its end.
	for try := 1; rv != 0 && try <= retries && downloadFailed(w.String()); try++ {
		wait := retryWait(try)
		e.errorf("a download failed; trying again in %s (%d of %d)", wait, try, retries)
		sleep(wait)
		w = teeErr{}
		if try == 1 && !slices.Contains(args, "-y") {
			args = append([]string{"-y"}, args...)
		}
		rv = e.run(tool, args, &w)
	}
	if rv == 0 {
		return rv
	}
	var bad []string
	for _, l := range strings.Split(w.String(), "\n") {
		l = strings.TrimPrefix(l, "ERROR: ")
		if pkgver, ok := strings.CutSuffix(l, ": the RSA signature is not valid!"); ok {
			bad = append(bad, pkgver)
		}
	}
	if len(bad) > 0 {
		e.errorf("the signature of %s did not verify with the key of its repository, and XBPS removed the file.\n"+
			"Most often the cache had a copy of the same version from another repository (Void's, from before\n"+
			"the repository in use had a build of its own): \"slxbps delete-cache\" removes such copies. Run this\n"+
			"again, and it is downloaded anew; if a new download fails the same way, the repository's package\n"+
			"or its signature is wrong: do not install it.", strings.Join(bad, ", "))
	}
	return rv
}

// selfUpdateArgs starts the arguments of the run that updates the
// xbps package ahead of a run with args: what that run was told about
// how packages are installed holds for this one.
func selfUpdateArgs(e *env, args []string) []string {
	self := e.toolArgs("xbps-install", "-u")
	for _, a := range args {
		if a == "--" {
			break
		}
		switch a {
		case "-I", "-U", "--staging", "--reproducible":
			self = append(self, a)
		}
	}
	return self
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
		run: func(e *env, pkgs []string) int {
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
					if h, err := e.handle(); err == nil {
						unlock, rv := e.lock(h.Rootdir)
						if rv != exitOK {
							return rv
						}
						defer unlock()
					}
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
					e.errorf("%v", err)
					return exitFailure
				}
				args = append(args, "--repository="+repo)
			}
			// As for an upgrade: the dry run that tells what to repack
			// fetches no index, so they are fetched first.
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
				var before func([]string)
				if repacking {
					before = func(args []string) { repackBefore(e, "xbps-install", args) }
				}
				if syncFirst {
					if rv := e.run("xbps-install", e.toolArgs("xbps-install", "-S"), nil); rv != 0 {
						return rv
					}
				}
				return installWithSelfUpdate(e, args, before)
			})
			// Also when it failed: a package whose script failed is
			// in the database and in the record all the same.
			settleKept(e, kept)
			if rv == int(syscall.ENOENT) {
				e.didYouMean(pkgs, false)
			}
			return rv
		},
	})

	removeFlags := []flag{
		{"force", 'f', "", "Remove files even when they were changed since the package was installed"},
		{"force-revdeps", 'F', "", "Remove even when installed packages depend on these"},
		{"repack", 0, "", "Keep a package file of each version that is removed, where there is none"},
		{"no-repack", 0, "", "Do not, though the settings say to repack"},
		purgeFlag,
		ignoreSafetyFlag,
	}
	remove := func(kind string, more ...string) func(e *env, pkgs []string) int {
		return func(e *env, pkgs []string) int {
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
				var p protection
				if !e.opts.has("ignore-safety") {
					h, err := e.handle()
					if err != nil {
						e.errorf("%v", err)
						return exitFailure
					}
					p = protected(e, h)
				}
				var gone []string
				if purge || len(p.why) > 0 {
					dry := append([]string{}, more...)
					if !e.opts.has("dry-run") {
						dry = append(dry, "-n")
					}
					var out string
					var rv int
					gone, out, rv = planRemoved(e, toolArgs(dry...))
					// It would fail the same way: what it said is the
					// answer, said once.
					if rv != 0 {
						io.WriteString(e.stdout, out)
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
		run: remove("remove"),
	}, &command{
		dry:  true,
		name: "autoremove", alias: "rmf", group: "Packages", operand: "PACKAGE...",
		summary: "Remove packages and the dependencies only they needed",
		long: "Removes the packages named and, with them, every package that was\n" +
			"installed as a dependency and that nothing else needs once they are gone.",
		runs:  "xbps-remove -R PACKAGE...",
		flags: removeFlags,
		min:   1, max: -1,
		run: remove("autoremove", "-R"),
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
		run: remove("remove-orphans", "-o"),
	})

	register(&command{
		dry:       true,
		downloads: true,
		name:      "upgrade", alias: "up", group: "Packages", operand: "[PACKAGE...]",
		summary: "Update every package, or the ones named",
		long: "Fetches the repository indexes and updates every installed package that\n" +
			"has a newer version, or only the packages named. Packages on hold stay.\n" +
			"When the xbps package itself has an update, XBPS wants it installed alone\n" +
			"and first; that is done, and the upgrade goes on.\n" +
			"\n" +
			"--exclude leaves packages at their version for this upgrade: they are put\n" +
			"on hold for the run and released after it, however it ends (by the next\n" +
			"operation, when the run was killed). A package that needs a newer version\n" +
			"of an excluded one stops the upgrade, as a package on hold does.\n" +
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
			if e.opts.has("from") {
				if rv := e.onlyRepository(e.opts["from"]...); rv != exitOK {
					return rv
				}
			}
			// What is to be repacked is told by a dry run, and a dry
			// run fetches no index: with --repack they are fetched by
			// a run of their own, first.
			repacking, rv := e.wantRepack()
			if rv != exitOK {
				return rv
			}
			repacking = repacking && !e.opts.has("download-only") && !e.opts.has("dry-run")
			syncFirst := repacking && !e.opts.has("no-sync")
			args := e.toolArgs("xbps-install", "-u")
			if !e.opts.has("no-sync") && !syncFirst {
				args = append(args, "-S")
			}
			args = passSwitches(e, args, "download-only", "-D", "ignore-file-conflicts", "-I",
				"unpack-only", "-U", "staging", "--staging", "reproducible", "--reproducible")
			if len(pkgs) > 0 {
				args = append(append(args, "--"), pkgs...)
			}
			if e.noRepositories() {
				return exitFailure
			}
			exclude := e.opts["exclude"]
			var patterns []string
			for _, file := range e.opts["exclude-from"] {
				p, err := readExcludes(file)
				if err != nil {
					e.errorf("upgrade: --exclude-from: %v; nothing was changed", err)
					return exitFailure
				}
				patterns = append(patterns, p...)
			}
			if (len(exclude) > 0 || e.opts.has("exclude-from")) && e.opts.has("dry-run") {
				e.errorf("upgrade: --exclude puts packages on hold for the run, which a dry run does not do; nothing was changed")
				return exitUsage
			}
			if !e.opts.has("no-sync") {
				e.dryRunFetchesNothing()
			}
			return e.recorded("upgrade", func() int {
				if len(patterns) > 0 {
					cur, _, err := e.snapshot()
					if err != nil {
						e.errorf("%v", err)
						return exitFailure
					}
					exclude = append(append([]string{}, exclude...), matching(cur, patterns, exclude)...)
				}
				release, rv := holdFor(e, exclude)
				if rv != exitOK {
					return rv
				}
				var before func([]string)
				if repacking {
					before = func(args []string) { repackBefore(e, "xbps-install", args) }
				}
				if syncFirst {
					if rv = e.run("xbps-install", e.toolArgs("xbps-install", "-S"), nil); rv != 0 {
						release()
						return rv
					}
				}
				rv = installWithSelfUpdate(e, args, before)
				if hrv := release(); rv == 0 {
					rv = hrv
				}
				return rv
			})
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
		long: "Downloads the packages named, and what they depend on that is not\n" +
			"installed, into a directory: the current one, or the one given. Their\n" +
			"signatures are verified as for an installation. With --from, from that\n" +
			"repository alone, as eopkg's \"fetch --repo\", or those named when it is\n" +
			"given again, the first asked first: what they do not have is not found.\n" +
			"The packages of a repository that is a directory are copied,\n" +
			"once they are found to be what its index has.",
		runs: "xbps-install -D -y -c DIR [-i --repository=URL...] PACKAGE...",
		flags: []flag{
			{"output", 'o', "DIR", "Directory for the packages (default: the current one)"},
			{"from", 0, "REPOSITORY", "Download from this repository only, by its name in list-repo or its URL; may be repeated"},
		},
		min: 1, max: -1,
		run: func(e *env, pkgs []string) int {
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
			// Nothing is installed: the question xbps-install asks, which
			// speaks of installing, is answered here.
			e.opts["yes"] = []string{""}
			args := append(e.toolArgs("xbps-install", "-D", "--"), pkgs...)
			if rv := runChange(e, "xbps-install", args); rv != exitOK || e.opts.has("dry-run") {
				return rv
			}
			return copyLocal(e, dir, args)
		},
	})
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
			err = copyAs(dir, src+".sig2", dest+".sig2")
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

// setMode sets a mark of installed packages, or takes one off: mode is
// one of the modes of xbps-pkgdb -m. Without a name there is nothing to
// do, and the tool, which would call that a usage error, is not run.
func (e *env) setMode(mode string, names []string) int {
	if len(names) == 0 {
		return exitOK
	}
	return e.run("xbps-pkgdb", append(e.toolArgs("xbps-pkgdb", "-m", mode, "--"), names...), nil)
}

// recordedMode is setMode as a command of its own. It changes the
// package database, and is recorded as an operation of the kind given.
func (e *env) recordedMode(kind, mode string, names []string) int {
	return e.recorded(kind, func() int { return e.setMode(mode, names) })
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
		if _, err := path.Match(line, ""); err != nil {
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
			if ok, _ := path.Match(p, name); ok {
				names = append(names, name)
				break
			}
		}
	}
	sort.Strings(names)
	return names
}

// holdFor puts the installed packages named on hold, those that are
// not already, and returns what releases them again. A name that is
// not an installed package is an error before anything is held.
func holdFor(e *env, names []string) (release func() int, rv int) {
	release = func() int { return exitOK }
	if len(names) == 0 {
		return release, exitOK
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return release, exitFailure
	}
	var held []string
	for _, n := range names {
		p, ok := cur[n]
		if !ok {
			e.errorf("upgrade: --exclude %s: no such installed package; nothing was changed", n)
			return release, int(syscall.ENOENT)
		}
		if !p.Hold {
			held = append(held, n)
		}
	}
	if len(held) == 0 {
		return release, exitOK
	}
	// Written down first: a run that is killed before it releases
	// them leaves the note, and the next operation releases them.
	// A note that is there has names an earlier run could not
	// release: they stay in it.
	note, left := "", []string(nil)
	if h, err := e.handle(); err == nil {
		note = filepath.Join(h.Rootdir, heldNotePath)
		left = notedNames(note)
		if err := writeNote(note, append(append([]string{}, left...), held...)); err != nil {
			e.errorf("upgrade: --exclude: %v; nothing was changed", err)
			return release, exitFailure
		}
	}
	unhold := func() int {
		rv := e.setMode("unhold", held)
		if rv == 0 && note != "" {
			writeNote(note, left)
		}
		return rv
	}
	if rv := e.setMode("hold", held); rv != 0 {
		// Some may be on hold now.
		unhold()
		return release, rv
	}
	return func() int {
		rv := unhold()
		if rv != 0 {
			e.errorf("these packages are still on hold, from --exclude: %s\n\"slxbps unhold\" releases them.", strings.Join(held, " "))
		}
		return rv
	}, exitOK
}

// heldNotePath is, under the root directory, the list of the packages
// an "upgrade --exclude" has put on hold and not yet released.
const heldNotePath = "var/db/slxbps/held-for-upgrade"

// releaseLeftHeld releases the packages that an upgrade --exclude put
// on hold and, having been killed, never released. The caller holds
// the lock, so no such upgrade is running.
func (e *env) releaseLeftHeld(rootdir string) {
	note := filepath.Join(rootdir, heldNotePath)
	if _, err := os.Lstat(note); err != nil {
		return
	}
	names := notedNames(note)
	cur, _, err := e.snapshot()
	if err != nil {
		return
	}
	// One at a time: xbps-pkgdb stops at the first name it cannot
	// mark, and a package removed since has no hold to release.
	var released, left []string
	for _, n := range names {
		if _, ok := cur[n]; !ok {
			continue
		}
		if len(released)+len(left) == 0 {
			e.errorf("releasing the packages an interrupted \"upgrade --exclude\" left on hold: %s", strings.Join(names, " "))
		}
		if rv := e.setMode("unhold", []string{n}); rv != 0 {
			left = append(left, n)
		} else {
			released = append(released, n)
		}
	}
	if len(left) > 0 {
		e.errorf("these packages are still on hold, from --exclude: %s\n\"slxbps unhold\" releases them.", strings.Join(left, " "))
	}
	writeNote(note, left)
}

// liftedNotes are, under the root directory, the lists of the packages
// whose hold and whose repository lock a command has taken off for its
// run and not yet put back: a way back of the history, a downgrade, a
// check that installs again. mode is the xbps-pkgdb mode that puts the
// mark back.
var liftedNotes = [2]struct{ mode, path, what string }{
	{"hold", "var/db/slxbps/hold-lifted", "hold"},
	{"repolock", "var/db/slxbps/repolock-lifted", "repository lock"},
}

// liftMarks takes the hold off the packages held and the repository
// lock off those locked, for the runs of the tools that XBPS would
// refuse otherwise. The names are written down first, as holdFor
// writes its own: a slxbps that is killed before it puts the marks
// back (a signal it cannot catch, no memory, no power) leaves the
// notes, and the next operation puts them back. putBack sets the marks
// again; done says they need not be, the command having set those it
// was going to.
func liftMarks(e *env, rootdir string, held, locked []string) (putBack func() (hrv, lrv int), done func(), rv int) {
	names := [2][]string{held, locked}
	var notes [2]string
	var left [2][]string
	clear := func(i int) {
		if len(names[i]) > 0 {
			writeNote(notes[i], left[i])
		}
	}
	done = func() { clear(0); clear(1) }
	putBack = func() (int, int) {
		var rvs [2]int
		for i, m := range liftedNotes {
			if rvs[i] = e.setMode(m.mode, names[i]); rvs[i] == 0 {
				clear(i)
			}
		}
		return rvs[0], rvs[1]
	}
	for i, m := range liftedNotes {
		notes[i] = filepath.Join(rootdir, m.path)
		if len(names[i]) == 0 {
			continue
		}
		// A note that is there has names an earlier run could not
		// mark again: they stay in it.
		left[i] = notedNames(notes[i])
		if err := writeNote(notes[i], append(append([]string{}, left[i]...), names[i]...)); err != nil {
			e.errorf("%v; nothing was changed", err)
			if i > 0 {
				clear(0)
			}
			return putBack, done, exitFailure
		}
	}
	if rv := e.setMode("unhold", held); rv != 0 {
		// Some may be off now; no lock was touched.
		if e.setMode("hold", held) == 0 {
			clear(0)
		}
		clear(1)
		return putBack, done, rv
	}
	if rv := e.setMode("repounlock", locked); rv != 0 {
		putBack()
		return putBack, done, rv
	}
	return putBack, done, exitOK
}

// putBackLifted sets the marks again that a command took off for its
// run and, having been killed, never put back: see liftMarks. The
// caller holds the lock, so no such command is running.
func (e *env) putBackLifted(rootdir string) {
	for _, m := range liftedNotes {
		note := filepath.Join(rootdir, m.path)
		if _, err := os.Lstat(note); err != nil {
			continue
		}
		cur, _, err := e.snapshot()
		if err != nil {
			return
		}
		// A package removed since has no mark to get back.
		var names, left []string
		for _, n := range notedNames(note) {
			if _, ok := cur[n]; ok {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			e.errorf("putting back the %s that an interrupted slxbps had taken off for its run: %s", m.what, strings.Join(names, " "))
		}
		// One at a time, as the held are released.
		for _, n := range names {
			if rv := e.setMode(m.mode, []string{n}); rv != 0 {
				left = append(left, n)
			}
		}
		if len(left) > 0 {
			e.errorf("these packages are still without their %s: %s\n\"xbps-pkgdb -m %s\" sets it.", m.what, strings.Join(left, " "), m.mode)
		}
		writeNote(note, left)
	}
}

// notedNames reads the note of held packages: the names in it that
// are package names. The file is slxbps's own; all the same, what
// goes from it to a tool is a name.
func notedNames(note string) []string {
	data, _ := os.ReadFile(note)
	var names []string
	for _, n := range strings.Fields(string(data)) {
		if plainName(n) {
			names = append(names, n)
		}
	}
	return names
}

// writeNote leaves names in the note, or no note when there are none.
func writeNote(note string, names []string) error {
	if len(names) == 0 {
		if err := os.Remove(note); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	// Not through a link: under a root directory another user may
	// write, it could point at any file root has.
	f, err := os.OpenFile(note, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strings.Join(names, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// inRoot says whether path, its directories' links resolved, is under
// the root directory of this command: a directory of the root that is
// a link out of it does not take a removal elsewhere.
func inRoot(e *env, path string) bool {
	h, err := e.handle()
	if err != nil {
		return false
	}
	root, err := filepath.EvalSymlinks(h.Rootdir)
	if err != nil {
		return false
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	return root == "/" || dir == root || strings.HasPrefix(dir, root+"/")
}

// sleep waits; tests replace it.
var sleep = time.Sleep

// retryWait is how long the try-th try again waits: 2 s, doubled each
// time, at most a minute.
func retryWait(try int) time.Duration {
	if try > 5 {
		return time.Minute
	}
	return min(time.Minute, 2*time.Second<<(try-1))
}

// downloadFailed says whether what a tool wrote on standard error has
// a package or its signature that could not be downloaded:
// "[trans] failed to download `foo-1.0_1' package from `URL': ...".
func downloadFailed(stderr string) bool {
	for _, l := range strings.Split(stderr, "\n") {
		if strings.Contains(l, "[trans] failed to download `") {
			return true
		}
	}
	return false
}

// downloadRetries is how many times a run a download stopped is run
// again: --retry, else the setting download-retries. Settings that
// cannot be read are said by what reads them first; here they are
// none.
func (e *env) downloadRetries() int {
	if e.opts.has("retry") {
		n, _ := strconv.Atoi(e.opts.last("retry", ""))
		return n
	}
	s, err := e.settingsQuiet()
	if err != nil {
		return 0
	}
	return s.DownloadRetries
}
