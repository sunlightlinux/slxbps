package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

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
// it again.
func installWithSelfUpdate(e *env, args []string) int {
	rv := e.run("xbps-install", args, nil)
	if rv != int(syscall.EBUSY) || e.opts.has("dry-run") {
		return rv
	}
	e.printf("\nThe xbps package is updated first, then the rest.\n\n")
	if rv := e.run("xbps-install", e.toolArgs("xbps-install", "-u", "xbps"), nil); rv != 0 {
		return rv
	}
	return e.run("xbps-install", args, nil)
}

func init() {
	register(&command{
		dry:  true,
		name: "install", alias: "it", group: "Packages", operand: "PACKAGE...",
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
		},
		min: 1, max: -1,
		run: func(e *env, pkgs []string) int {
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
						defer e.lock(h.Rootdir)()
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
			args = append(args, e.toolArgs("xbps-install")...)
			args = passSwitches(e, args, "sync", "-S", "automatic", "-A", "download-only", "-D")
			for range e.opts["force"] {
				args = append(args, "-f")
			}
			args = append(append(args, "--"), pkgs...)
			if e.opts.has("sync") {
				e.dryRunFetchesNothing()
			}
			rv = e.recorded("install", func() int { return installWithSelfUpdate(e, args) })
			// Also when it failed: a package whose script failed is
			// in the database and in the record all the same.
			settleKept(e, kept)
			return rv
		},
	})

	removeFlags := []flag{
		{"force", 'f', "", "Remove files even when they were changed since the package was installed"},
		{"force-revdeps", 'F', "", "Remove even when installed packages depend on these"},
	}
	remove := func(kind string, more ...string) func(e *env, pkgs []string) int {
		return func(e *env, pkgs []string) int {
			args := e.toolArgs("xbps-remove", more...)
			args = passSwitches(e, args, "force", "-f", "force-revdeps", "-F")
			if len(pkgs) > 0 {
				args = append(append(args, "--"), pkgs...)
			}
			return e.recorded(kind, func() int { return e.run("xbps-remove", args, nil) })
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
		run:  remove("remove-orphans", "-o"),
	})

	register(&command{
		dry:  true,
		name: "upgrade", alias: "up", group: "Packages", operand: "[PACKAGE...]",
		summary: "Update every package, or the ones named",
		long: "Fetches the repository indexes and updates every installed package that\n" +
			"has a newer version, or only the packages named. Packages on hold stay.\n" +
			"When the xbps package itself has an update, XBPS wants it installed alone\n" +
			"and first; that is done, and the upgrade goes on.",
		runs: "xbps-install -Su [PACKAGE...]",
		flags: []flag{
			{"no-sync", 0, "", "Use the repository indexes as they were last fetched"},
		},
		max: -1,
		run: func(e *env, pkgs []string) int {
			args := e.toolArgs("xbps-install", "-u")
			if !e.opts.has("no-sync") {
				args = append(args, "-S")
			}
			if len(pkgs) > 0 {
				args = append(append(args, "--"), pkgs...)
			}
			if e.noRepositories() {
				return exitFailure
			}
			if !e.opts.has("no-sync") {
				e.dryRunFetchesNothing()
			}
			return e.recorded("upgrade", func() int { return installWithSelfUpdate(e, args) })
		},
	})

	mode := func(m string) func(e *env, pkgs []string) int {
		return func(e *env, pkgs []string) int {
			args := append(e.toolArgs("xbps-pkgdb", "-m", m, "--"), pkgs...)
			return e.recorded(m, func() int { return e.run("xbps-pkgdb", args, nil) })
		}
	}
	register(&command{
		name: "hold", group: "Packages", operand: "PACKAGE...",
		summary: "Keep packages at their version when upgrading",
		long:    "Puts the packages on hold: \"upgrade\" leaves them at the version they have\nuntil \"unhold\".",
		runs:    "xbps-pkgdb -m hold PACKAGE...",
		min:     1, max: -1,
		run: mode("hold"),
	}, &command{
		name: "unhold", group: "Packages", operand: "PACKAGE...",
		summary: "Let packages on hold be upgraded again",
		long:    "Takes the packages off hold.",
		runs:    "xbps-pkgdb -m unhold PACKAGE...",
		min:     1, max: -1,
		run: mode("unhold"),
	})

	register(&command{
		dry:  true,
		name: "fetch", alias: "fc", group: "Packages", operand: "PACKAGE...",
		summary: "Download packages without installing them",
		long: "Downloads the packages named, and what they depend on that is not\n" +
			"installed, into a directory: the current one, or the one given. Their\n" +
			"signatures are verified as for an installation.",
		runs: "xbps-install -D -y -c DIR PACKAGE...",
		flags: []flag{
			{"output", 'o', "DIR", "Directory for the packages (default: the current one)"},
		},
		min: 1, max: -1,
		run: func(e *env, pkgs []string) int {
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
			return e.run("xbps-install", args, nil)
		},
	})
}

// packageFiles takes the package files out of the operands of
// "install": it returns the operands with each file replaced by the
// pkgver the file says it has, and for each file the name it gets in
// a repository and its path. What a file is comes from its
// properties, not from its name. Nothing is changed when one of them
// cannot be installed.
func packageFiles(e *env, operands []string) (pkgs []string, files [][2]string, rv int) {
	any := false
	for _, o := range operands {
		any = any || strings.HasSuffix(o, ".xbps")
	}
	if !any {
		return operands, nil, exitOK
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, exitFailure
	}
	seen := map[string]string{}
	for _, o := range operands {
		if !strings.HasSuffix(o, ".xbps") {
			pkgs = append(pkgs, o)
			continue
		}
		path, err := filepath.Abs(o)
		if err != nil {
			e.errorf("%v", err)
			return nil, nil, exitFailure
		}
		if fi, err := os.Stat(path); err != nil {
			e.errorf("%v", err)
			return nil, nil, exitFailure
		} else if !fi.Mode().IsRegular() {
			e.errorf("%s is not a file", o)
			return nil, nil, exitFailure
		}
		props, err := xbps.ArchiveFetchPlist(path, "/props.plist")
		if err != nil {
			e.errorf("%s is not a package of XBPS", o)
			return nil, nil, exitFailure
		}
		pkgver, arch := props.Str("pkgver"), props.Str("architecture")
		name, ok := xbps.PkgName(pkgver)
		// Both become part of a file name, and are printed.
		if !ok || !plainName(pkgver) || !plainName(arch) {
			e.errorf("%s: its properties do not name a package", o)
			return nil, nil, exitFailure
		}
		if arch != h.Arch() && arch != "noarch" {
			e.errorf("%s is a package for %s; this system is %s", o, arch, h.Arch())
			return nil, nil, exitFailure
		}
		if other, dup := seen[name]; dup {
			e.errorf("%s and %s are both the package %s", other, o, name)
			return nil, nil, exitFailure
		}
		seen[name] = o
		if d := h.PkgdbGetPkg(name); d != nil && !e.opts.has("force") && xbps.Cmpver(d.Str("pkgver"), pkgver) == 1 {
			e.errorf("%s is installed, which is newer than %s (%s); --force installs the older one",
				d.Str("pkgver"), o, pkgver)
			return nil, nil, exitFailure
		}
		pkgs = append(pkgs, pkgver)
		files = append(files, [2]string{pkgver + "." + arch + ".xbps", path})
	}
	return pkgs, files, exitOK
}

// plainName reports whether s, a pkgver or an architecture read from
// a file somebody gave, is made of what such names are made of:
// letters, digits, and ". _ + -" after the first character. That
// leaves out what means something to a shell, a terminal, a file
// system or the option parser of a tool.
func plainName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '+' || c == '-'):
		default:
			return false
		}
	}
	return s != ""
}
