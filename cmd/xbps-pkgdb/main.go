// xbps-pkgdb checks installed packages against the package database
// and changes their mode. Port of bin/xbps-pkgdb.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(status int) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-pkgdb [OPTIONS] [PKGNAME...]\n\n"+
			"OPTIONS\n"+
			" -a, --all                               Process all packages\n"+
			" --checks <files,dependencies,alternatives,pkgdb>\n"+
			"                                         Choose checks to run\n"+
			" -C, --config <dir>                      Path to confdir (xbps.d)\n"+
			" -d, --debug                             Debug mode shown to stderr\n"+
			" -h, --help                              Show usage\n"+
			" -m, --mode <auto|manual|hold|unhold|repolock|repounlock>\n"+
			"                                         Change PKGNAME to this mode\n"+
			" -r, --rootdir <dir>                     Full path to rootdir\n"+
			" -u, --update                            Update pkgdb to the latest format\n"+
			" -v, --verbose                           Verbose messages\n"+
			" -V, --version                           Show XBPS version\n")
	cstdio.Exit(status)
}

// changePkgMode is change_pkg_mode(). The mode is looked at only once
// the package is found, so an unknown mode for a package that is not
// installed reports the package.
func changePkgMode(h *xbps.Handle, pkgname, mode string) bool {
	pkgd := h.PkgdbGetPkg(pkgname)
	if pkgd == nil {
		return false
	}
	switch mode {
	case "auto":
		pkgd.SetBool("automatic-install", true)
	case "manual":
		pkgd.SetBool("automatic-install", false)
	case "hold":
		pkgd.SetBool("hold", true)
	case "unhold":
		pkgd.Remove("hold")
	case "repolock":
		pkgd.SetBool("repolock", true)
	case "repounlock":
		pkgd.Remove("repolock")
	default:
		xbps.Errorf("unknown mode: '%s'\n", mode)
		usage(1)
	}
	return true
}

func parseChecks(s string) uint {
	var checks uint
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimLeft(p, " ")
		// Upstream trims trailing blanks but leaves the first
		// character alone.
		for len(p) > 1 && p[len(p)-1] == ' ' {
			p = p[:len(p)-1]
		}
		switch p {
		case "":
			continue
		case "files":
			checks |= checkFiles
		case "dependencies":
			checks |= checkDependencies
		case "alternatives":
			checks |= checkAlternatives
		case "pkgdb":
			checks |= checkPkgdb
		default:
			xbps.Errorf("unknown check: '%s'\n", p)
			usage(1)
		}
	}
	if checks == 0 {
		xbps.Errorf("no checks to run\n")
		usage(1)
	}
	return checks
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "aC:dhm:r:uVv", []getopt.Option{
		{Name: "all", Val: 'a'},
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "debug", Val: 'd'},
		{Name: "help", Val: 'h'},
		{Name: "mode", HasArg: true, Val: 'm'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "update", Val: 'u'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "checks", HasArg: true, Val: 0},
	})
	var h xbps.Handle
	instmode, hasMode := "", false
	checks := ^uint(0) // every check, unless --checks says otherwise
	updateFormat, all := false, false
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
		case 'h':
			usage(0)
		case 'm':
			instmode, hasMode = arg, true
		case 'r':
			h.Rootdir = arg
		case 'u':
			updateFormat = true
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case 0:
			checks = parseChecks(arg)
		default:
			usage(1)
		}
	}
	args := p.Args()
	if !updateFormat && !all && len(args) == 0 {
		usage(1)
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
	switch {
	case updateFormat:
		// Nothing to do: taking the lock is what converts an old
		// database.
	case hasMode:
		if len(args) == 0 {
			xbps.Errorf("xbps-pkgdb: missing PKGNAME argument\n")
			h.End()
			cstdio.Exit(1)
		}
		for _, name := range args {
			if !changePkgMode(&h, name, instmode) {
				xbps.Errorf("xbps-pkgdb: failed to change to %s mode to %s: %s\n",
					instmode, name, xbps.Strerror(notFound(&h)))
				h.End()
				cstdio.Exit(1)
			}
		}
	case all:
		rv = checkAll(&h, checks)
	default:
		// The exit status is that of the last package, as upstream.
		for _, name := range args {
			rv = checkPkg(&h, nil, name, checks, nil)
			if rv != 0 {
				fmt.Fprintf(os.Stderr, "Failed to check `%s'\n", name)
			}
		}
	}
	if rv == 0 {
		// As upstream, which drops what xbps_pkgdb_update() returns:
		// a database that cannot be written stays as it was, and the
		// status is 0. pkgdb.cases has it.
		h.PkgdbWrite()
	}
	h.End()
	if rv != 0 {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}
