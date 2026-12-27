// xbps-reconfigure runs the post-install action of installed packages
// again. Port of bin/xbps-reconfigure.
package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/csyslog"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-reconfigure [OPTIONS] [PKGNAME...]\n\n"+
			"OPTIONS\n"+
			" -a, --all            Process all packages\n"+
			" -C, --config <dir>   Path to confdir (xbps.d)\n"+
			" -d, --debug          Debug mode shown to stderr\n"+
			" -f, --force          Force reconfiguration\n"+
			"     --fulldeptree    Full dependency tree for -x/--deps\n"+
			" -h, --help           Show usage\n"+
			" -i, --ignore PKG     Ignore PKG with -a/--all\n"+
			" -r, --rootdir <dir>  Full path to rootdir\n"+
			" -x, --deps           Also process dependencies for each package\n"+
			" -v, --verbose        Verbose messages\n"+
			" -V, --version        Show XBPS version\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// strerror is strerror() of what configuring returns: an errno, the
// exit status of a script, or -1.
func strerror(rv int) string {
	if rv < 0 {
		return fmt.Sprintf("Unknown error %d", rv)
	}
	return xbps.Strerror(syscall.Errno(rv))
}

// findPkgDeps is find_pkg_deps(): the dependencies of an installed
// package, direct (as patterns) or the whole tree (as versions). On
// failure deps is left as it was.
func findPkgDeps(h *xbps.Handle, pkgname string, full bool, deps **plist.Array) int {
	pkgd := h.PkgdbGetPkg(pkgname)
	if pkgd == nil {
		return int(syscall.ENOENT)
	}
	if full {
		a, rv := h.GetPkgFulldeptree(pkgname, false)
		if a == nil {
			return int(rv)
		}
		*deps = a
	} else {
		*deps = pkgd.GetArray("run_depends")
	}
	return 0
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "aC:dfhi:r:xVv", []getopt.Option{
		{Name: "all", Val: 'a'},
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "debug", Val: 'd'},
		{Name: "force", Val: 'f'},
		{Name: "help", Val: 'h'},
		{Name: "ignore", HasArg: true, Val: 'i'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "deps", Val: 'x'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "fulldeptree", Val: 1},
	})
	var h xbps.Handle
	all, rdeps, fulldeptree := false, false, false
	var ignpkgs *plist.Array
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'a':
			all = true
		case 'C':
			h.Confdir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'f':
			h.Flags |= xbps.FlagForceConfigure
		case 'h':
			usage(false)
		case 'i':
			if ignpkgs == nil {
				ignpkgs = plist.NewArray()
			}
			ignpkgs.AddString(arg)
		case 'r':
			h.Rootdir = arg
		case 'x':
			rdeps = true
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case 1:
			fulldeptree = true
		default:
			usage(true)
		}
	}
	args := p.Args()
	if !all && len(args) == 0 {
		usage(true)
	}
	// state_cb(): progress to stdout, failures to stderr, both to the
	// system log.
	h.StateCb = func(d xbps.StateCbData) int {
		slog := h.Flags&xbps.FlagDisableSyslog == 0
		switch d.State {
		case xbps.CbStateConfigure:
			cstdio.Printf("%s: configuring ...\n", d.Arg)
			if slog {
				csyslog.Notice("xbps-reconfigure", d.Arg+": configuring ...")
			}
		case xbps.CbStateConfigureDone:
			cstdio.Printf("%s: configured successfully.\n", d.Arg)
			if slog {
				csyslog.Notice("xbps-reconfigure", d.Arg+": configured successfully.")
			}
		case xbps.CbStateConfigureFail:
			xbps.Errorf("%s\n", d.Desc)
			if slog {
				csyslog.Err("xbps-reconfigure", d.Desc)
			}
		}
		return 0
	}
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("Failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		cstdio.Exit(1)
	}
	if h.PkgdbLock() != nil {
		h.End()
		cstdio.Exit(1)
	}

	rv := 0
	if all {
		rv = h.ConfigurePackages(ignpkgs)
	} else {
		// As upstream: the list of dependencies outlives the package
		// it was collected for, and the exit status is that of the
		// last package.
		var deps *plist.Array
		for _, pkg := range args {
			if rdeps {
				if rv = findPkgDeps(&h, pkg, fulldeptree, &deps); rv != 0 {
					xbps.Errorf("failed to collect dependencies for `%s': %s\n", pkg, strerror(rv))
				}
				for _, pkgdep := range deps.Strings() {
					var pkgname string
					var ok bool
					if fulldeptree {
						pkgname, ok = xbps.PkgName(pkgdep)
					} else {
						pkgname, ok = xbps.PkgPatternName(pkgdep)
					}
					if !ok {
						xbps.Errorf("unable to get package name for dependency `%s'\n", pkgdep)
						cstdio.Exit(1)
					}
					if rv = h.ConfigurePkg(pkgname, true, false); rv != 0 {
						xbps.Errorf("failed to reconfigure `%s': %s\n", pkgname, strerror(rv))
					}
				}
			}
			if rv = h.ConfigurePkg(pkg, true, false); rv != 0 {
				xbps.Errorf("failed to reconfigure `%s': %s\n", pkg, strerror(rv))
			}
		}
	}
	if rv == 0 {
		// What it returns is dropped, as upstream does: see
		// reconfigure.cases.
		h.PkgdbWrite()
	}
	h.End()
	if rv != 0 {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}
