// xbps-uhelper is the scripting helper of XBPS: version comparison,
// pkgver and pattern dissection, installed-version queries. Port of
// bin/xbps-uhelper.
package main

import (
	"fmt"
	"os"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/fetchcb"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-uhelper [OPTIONS] [MODE] [ARGUMENTS]\n\n"+
			"OPTIONS\n"+
			" -C --config <dir>                    Path to confdir (xbps.d)\n"+
			" -d --debug                           Debug mode shown to stderr\n"+
			" -r --rootdir <dir>                   Full path to rootdir\n"+
			" -v --verbose                         Verbose messages\n"+
			" -V --version                         Show XBPS version\n"+
			"\n"+
			"MODE\n"+
			" arch                                 Prints the configured XBPS architecture\n"+
			" binpkgarch <binpkg...>               Prints the architecture of binpkg names\n"+
			" binpkgver <binpkg...>                Prints the pkgver of binpkg names\n"+
			" cmpver <version> <version>           Compare two version strings\n"+
			" getname <pkgver|dep...>              Prints pkgname from pkgvers or dependencies\n"+
			" getpkgdepname <dep...>               Prints pkgname from dependencies\n"+
			" getpkgdepversion <dep...>            Prints version constraint from dependencies\n"+
			" getpkgname <pkgver...>               Prints pkgname from pkgvers\n"+
			" getpkgrevision <pkgver...>           Prints revision from pkgvers\n"+
			" getpkgversion <pkgver...>            Prints version from pkgvers\n"+
			" getversion <pkgver|dep...>           Prints version from patterns or pkgvers\n"+
			" pkgmatch <pkgver> <dep>              Match pkgver against dependency\n"+
			" real-version <pkgname...>            Prints version of installed real packages\n"+
			" version <pkgname...>                 Prints version of installed packages\n"+
			" getsystemdir                         Prints the system xbps.d directory\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

const (
	errPkgver  = "Invalid string '%s', expected <string>-<version>_<revision>\n"
	errDep     = "Invalid string '%s', expected <string><comparator><version>\n"
	errEither  = "Invalid string '%s', expected <string><comparator><version> or <string>-<version>_<revision>\n"
	errBinpkg  = "Invalid string '%s', expected <pkgname>-<version>_<revision>.<arch>.xbps\n"
	errNotFind = "Could not find package '%s'\n"
)

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "C:dr:vV", []getopt.Option{
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "debug", Val: 'd'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
	})
	var h xbps.Handle
	xfer := fetchcb.Xferstat{Out: cstdio.Out, Flush: cstdio.Flush}
	h.FetchCb = xfer.Callback
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'C':
			h.Confdir = arg
		case 'r':
			h.Rootdir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			fmt.Fprintln(cstdio.Out, xbps.Relver())
			cstdio.Exit(0)
		default:
			usage(true)
		}
	}
	args := p.Args()
	if len(args) < 1 {
		usage(true)
	}
	mode, rest := args[0], args[1:]
	verbose := h.Flags&xbps.FlagVerbose != 0

	switch mode {
	case "version", "real-version", "arch", "fetch", "getsystemdir":
		if rv := h.Init(); rv != 0 {
			xbps.Errorf("xbps-uhelper: failed to initialize libxbps: %s.\n", xbps.Strerror(rv))
			cstdio.Exit(1)
		}
	}

	// each runs f over the operands, printing its result or the error
	// message; any failure makes the exit status 1.
	rv := 0
	each := func(f func(string) (string, bool), errfmt string) {
		if len(rest) < 1 {
			usage(true)
		}
		for _, a := range rest {
			if s, ok := f(a); ok {
				fmt.Fprintln(cstdio.Out, s)
			} else {
				if errfmt != "" {
					xbps.Errorf(errfmt, a)
				}
				rv = 1
			}
		}
	}

	switch mode {
	case "version":
		each(func(a string) (string, bool) {
			d := h.PkgdbGetPkg(a)
			if d == nil {
				if d = h.PkgdbGetVirtualpkg(a); d == nil {
					return "", false
				}
			}
			return xbps.PkgVersion(d.Str("pkgver"))
		}, errNotFind)
	case "real-version":
		each(func(a string) (string, bool) {
			d := h.PkgdbGetPkg(a)
			if d == nil {
				return "", false
			}
			return xbps.PkgVersion(d.Str("pkgver"))
		}, errNotFind)
	case "getpkgversion":
		each(xbps.PkgVersion, errPkgver)
	case "getpkgname":
		each(xbps.PkgName, errPkgver)
	case "getpkgrevision":
		// Upstream looks at the first operand on every iteration and
		// prints no diagnostic; scripts only ever pass one.
		each(func(string) (string, bool) { return xbps.PkgRevision(rest[0]) }, "")
	case "getpkgdepname":
		each(xbps.PkgPatternName, errDep)
	case "getpkgdepversion":
		each(xbps.PkgPatternVersion, errDep)
	case "getname":
		each(xbps.AnyName, errEither)
	case "getversion":
		each(func(a string) (string, bool) {
			if v, ok := xbps.PkgPatternVersion(a); ok {
				return v, true
			}
			return xbps.PkgVersion(a)
		}, errEither)
	case "binpkgver":
		each(xbps.BinpkgPkgver, errBinpkg)
	case "binpkgarch":
		each(xbps.BinpkgArch, errBinpkg)
	case "pkgmatch":
		if len(rest) != 2 {
			usage(true)
		}
		r := xbps.PkgPatternMatch(rest[0], rest[1])
		if verbose {
			if r >= 0 {
				word := "does not match"
				if r == 1 {
					word = "matches"
				}
				fmt.Fprintf(os.Stderr, "%s %s %s\n", rest[0], word, rest[1])
			} else {
				xbps.Errorf("%s: not a pattern\n", rest[1])
			}
		}
		cstdio.Exit(r & 0xff)
	case "cmpver":
		if len(rest) != 2 {
			usage(true)
		}
		r := xbps.Cmpver(rest[0], rest[1])
		if verbose {
			sign := "<"
			if r == 1 {
				sign = ">"
			} else if r == 0 {
				sign = "="
			}
			fmt.Fprintf(os.Stderr, "%s %s %s\n", rest[0], sign, rest[1])
		}
		cstdio.Exit(r & 0xff)
	case "arch":
		if len(rest) != 0 {
			usage(true)
		}
		fmt.Fprintln(cstdio.Out, h.Arch())
	case "getsystemdir":
		if len(rest) != 0 {
			usage(true)
		}
		fmt.Fprintln(cstdio.Out, xbps.SysdefconfPath)
	case "digest":
		if len(rest) < 1 {
			usage(true)
		}
		for _, f := range rest {
			sum, err := xbps.FileSHA256(f)
			if err != nil {
				xbps.Errorf("couldn't get hash for %s (%s)\n", f, xbps.Strerror(xbps.Errno(err)))
				cstdio.Exit(1)
			}
			fmt.Fprintln(cstdio.Out, sum)
		}
	case "fetch":
		if len(rest) < 1 {
			usage(true)
		}
		// Upstream asks libfetch for its connection trace here ("v");
		// there is none in slxbps (doc/divergences.md).
		for _, arg := range rest {
			url, filename, ok := fetchcb.Fname(arg)
			frv, err := xbps.FetchFailed, error(nil)
			if ok {
				frv, err = h.FetchFileDest(url, filename)
			}
			switch frv {
			case xbps.FetchFailed:
				xbps.Errorf("%s: %s\n", url, xbps.FetchErrorString(err))
				rv = 1
			case xbps.FetchUnchanged:
				cstdio.Printf("%s: file is identical with remote.\n", url)
				rv = 0
			default:
				rv = 0
			}
		}
	default:
		usage(true)
	}
	cstdio.Exit(rv)
}
