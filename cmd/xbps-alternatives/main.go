// xbps-alternatives lists the alternatives groups and sets which
// package provides them. Port of bin/xbps-alternatives.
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
		"Usage: xbps-alternatives [OPTIONS] MODE\n\n"+
			"OPTIONS\n"+
			" -C --config <dir>        Path to confdir (xbps.d)\n"+
			" -d --debug               Debug mode shown to stderr\n"+
			" -g --group <name>        Group of alternatives to match\n"+
			" -h --help                Show usage\n"+
			" -i, --ignore-conf-repos  Ignore repositories defined in xbps.d\n"+
			" -R, --repository         Enable repository mode. This mode explicitly\n"+
			"                          looks for packages in repositories\n"+
			"     --repository=<url>   Enable repository mode and add repository\n"+
			"                          to the top of the list. This option can be\n"+
			"                          specified multiple times\n"+
			" -r --rootdir <dir>       Full path to rootdir\n"+
			" -v --verbose             Verbose messages\n"+
			" -V --version             Show XBPS version\n"+
			"MODE\n"+
			" -l --list [PKG]          List all alternatives or from PKG\n"+
			" -s --set PKG             Set alternatives for PKG\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// listPkgAlternatives is list_pkg_alternatives(). group is nil for
// every group.
func listPkgAlternatives(pkgd *plist.Dict, group *string, printKey bool) {
	pkgAlternatives := pkgd.GetDict("alternatives")
	for _, keyname := range pkgAlternatives.Keys() {
		if group != nil && *group != keyname {
			continue
		}
		if printKey {
			cstdio.Printf("%s\n", keyname)
		}
		for _, str := range pkgAlternatives.GetArray(keyname).Strings() {
			cstdio.Printf("  - %s\n", str)
		}
	}
}

// printAlternatives is print_alternatives().
func printAlternatives(h *xbps.Handle, alternatives *plist.Dict, grp *string, repoMode bool) {
	for _, keyname := range alternatives.Keys() {
		if grp != nil && *grp != keyname {
			continue
		}
		cstdio.Printf("%s\n", keyname)
		for x, str := range alternatives.GetArray(keyname).Strings() {
			current := ""
			if !repoMode && x == 0 {
				current = " (current)"
			}
			cstdio.Printf(" - %s%s\n", str, current)
			pkgd := h.PkgdbGetPkg(str)
			if pkgd == nil && repoMode {
				pkgd, _ = h.RpoolGetPkg(str)
			}
			listPkgAlternatives(pkgd, &keyname, false)
		}
	}
}

// listAlternatives is list_alternatives(). It returns a negative errno
// when there is nothing to list.
func listAlternatives(h *xbps.Handle, pkgname *string, grp *string) int {
	if pkgname != nil {
		pkgd := h.PkgdbGetPkg(*pkgname)
		if pkgd == nil {
			return -int(syscall.ENOENT)
		}
		listPkgAlternatives(pkgd, nil, true)
		return 0
	}
	alternatives := h.Pkgdb().GetDict("_XBPS_ALTERNATIVES_")
	if alternatives == nil {
		return -int(syscall.ENOENT)
	}
	printAlternatives(h, alternatives, grp, false)
	return 0
}

// searchRepo is search_repo_cb() with search_array_cb(): add every
// group the repository's packages provide to result, a package version
// once.
func searchRepo(r *xbps.Repo, group *string, result *plist.Dict) {
	if r.Idx == nil {
		return
	}
	for _, key := range r.Idx.Keys() {
		obj := r.Idx.GetDict(key)
		pkgver, ok := obj.GetString("pkgver")
		if !ok {
			continue
		}
		for _, g := range obj.GetDict("alternatives").Keys() {
			if group != nil && *group != g {
				continue
			}
			grouparr := result.GetArray(g)
			if grouparr == nil {
				grouparr = plist.NewArray()
				result.Set(g, grouparr)
			} else if xbps.MatchStringInArray(grouparr, pkgver) {
				// The same version in more than one repository.
				continue
			}
			grouparr.AddString(pkgver)
		}
	}
}

// strerror is strerror() for what xbps_alternatives_set() returns,
// which is an errno or -1.
func strerror(rv int) string {
	if rv < 0 {
		return fmt.Sprintf("Unknown error %d", rv)
	}
	return xbps.Strerror(syscall.Errno(rv))
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "C:dg:hils:Rr:Vv", []getopt.Option{
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "debug", Val: 'd'},
		{Name: "group", HasArg: true, Val: 'g'},
		{Name: "help", Val: 'h'},
		{Name: "ignore-conf-repos", Val: 'i'},
		{Name: "list", Val: 'l'},
		{Name: "set", HasArg: true, Val: 's'},
		{Name: "repository", OptArg: true, Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
	})
	var h xbps.Handle
	var group, pkg *string
	listMode, setMode, repoMode := false, false, false
	// state_cb(): what the library did, for the user and for the log.
	h.StateCb = func(d xbps.StateCbData) int {
		if d.Desc != "" {
			cstdio.Printf("%s\n", d.Desc)
			if h.Flags&xbps.FlagDisableSyslog == 0 {
				csyslog.Notice("xbps-alternatives", d.Desc)
			}
		}
		return 0
	}
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'C':
			h.Confdir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'g':
			group = &arg
		case 'h':
			usage(false)
		case 'i':
			h.Flags |= xbps.FlagIgnoreConfRepos
		case 'l':
			listMode = true
		case 's':
			setMode = true
			pkg = &arg
		case 'R':
			if arg != "" {
				h.RepoStore(arg)
			}
			repoMode = true
		case 'r':
			h.Rootdir = arg
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		default:
			usage(true)
		}
	}
	args := p.Args()
	if !listMode && !setMode {
		usage(true)
	} else if len(args) > 0 && listMode {
		// As upstream: with -s too, the operand replaces its package.
		pkg = &args[0]
		if len(args) > 1 {
			usage(true)
		}
	}
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("Failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		cstdio.Exit(1)
	}

	rv := 0
	switch {
	case setMode:
		h.Pkgdb()
		// The database is locked to set, and written on success.
		if h.PkgdbLock() != nil {
			h.End()
			cstdio.Exit(1)
		}
		if rv = h.AlternativesSet(*pkg, group); rv == 0 {
			rv = int(h.PkgdbWrite())
		} else {
			xbps.Errorf("failed to update alternatives group: %s\n", strerror(rv))
		}
	case repoMode:
		result := plist.NewDict()
		rv = h.RpoolForeach(func(r *xbps.Repo, done *bool) int {
			searchRepo(r, group, result)
			return 0
		})
		if rv != 0 && rv != int(syscall.ENOTSUP) {
			cstdio.Flush()
			fmt.Fprintf(os.Stderr, "Failed to initialize rpool: %s\n", strerror(rv))
			h.End()
			cstdio.Exit(1)
		}
		if result.Len() == 0 {
			xbps.Errorf("no alternatives groups found\n")
			h.End()
			cstdio.Exit(1)
		}
		printAlternatives(&h, result, group, true)
	default:
		// Upstream compares the negative errno it gets with ENOENT, so
		// its "no alternatives groups found" is never printed: the
		// exit status is all there is.
		rv = listAlternatives(&h, pkg, group)
	}
	h.End()
	if rv != 0 {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}
