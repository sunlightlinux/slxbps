// xbps-rindex manages a local repository: its index, its signature and
// the signatures of its packages. Port of bin/xbps-rindex.
//
// OpenSSL signs with a key of any size, and so does this:
//
//go:debug rsa1024min=0
package main

import (
	"fmt"
	"os"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const progname = "xbps-rindex"

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-rindex [OPTIONS] MODE ARGUMENTS\n\n"+
			"OPTIONS\n"+
			" -d, --debug                        Debug mode shown to stderr\n"+
			" -f, --force                        Force mode to overwrite entry in add mode\n"+
			" -h, --help                         Show usage\n"+
			" -v, --verbose                      Verbose messages\n"+
			" -V, --version                      Show XBPS version\n"+
			" -C, --hashcheck                    Consider file hashes for cleaning up packages\n"+
			"     --compression <fmt>            Compression format: none, gzip, bzip2, lz4, xz, zstd (default)\n"+
			"     --privkey <key>                Path to the private key for signing\n"+
			"     --signedby <string>            Signature details, i.e \"name <email>\"\n\n"+
			"MODE\n"+
			" -a, --add <repodir/file.xbps> ...  Add package(s) to repository index\n"+
			" -c, --clean <repodir>              Clean repository index\n"+
			" -r, --remove-obsoletes <repodir>   Removes obsolete packages from repository\n"+
			" -s, --sign <repodir>               Initialize repository metadata signature\n"+
			" -S, --sign-pkg <file.xbps> ...     Sign binary package archive\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "acdfhrsCSVv", []getopt.Option{
		{Name: "add", Val: 'a'},
		{Name: "clean", Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "force", Val: 'f'},
		{Name: "help", Val: 'h'},
		{Name: "remove-obsoletes", Val: 'r'},
		{Name: "version", Val: 'V'},
		{Name: "verbose", Val: 'v'},
		{Name: "privkey", HasArg: true, Val: 0},
		{Name: "signedby", HasArg: true, Val: 1},
		{Name: "sign", Val: 's'},
		{Name: "sign-pkg", Val: 'S'},
		{Name: "hashcheck", Val: 'C'},
		{Name: "compression", HasArg: true, Val: 2},
	})
	var h xbps.Handle
	// The three options with an argument can be given empty, which is
	// not the same as not given.
	var compression, privkey, signedby *string
	var addMode, cleanMode, rmMode, signMode, signPkgMode, force, hashcheck bool
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 0:
			privkey = &arg
		case 1:
			signedby = &arg
		case 2:
			compression = &arg
		case 'a':
			addMode = true
		case 'c':
			cleanMode = true
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'f':
			force = true
		case 'h':
			usage(false)
		case 'r':
			rmMode = true
		case 's':
			signMode = true
		case 'C':
			hashcheck = true
		case 'S':
			signPkgMode = true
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
	modes := 0
	for _, m := range []bool{addMode, cleanMode, rmMode, signMode, signPkgMode} {
		if m {
			modes++
		}
	}
	if len(args) == 0 || modes == 0 {
		usage(true)
	} else if modes > 1 {
		xbps.Errorf("Only one mode can be specified: add, clean, " +
			"remove-obsoletes, sign or sign-pkg.\n")
		cstdio.Exit(1)
	}

	if rv := h.Init(); rv != 0 {
		xbps.Errorf("failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		cstdio.Exit(1)
	}

	// The compression format is looked at when the repository data is
	// written, so "zstd" stands for "not given" from here on.
	comp := "zstd"
	if compression != nil {
		comp = *compression
		if comp == "" {
			comp = "\x00" // an empty name is not a format
		}
	}

	rv := 0
	switch {
	case addMode:
		rv = indexAdd(&h, args, force, comp)
	case cleanMode:
		rv = indexClean(&h, args[0], hashcheck, comp)
	case rmMode:
		rv = removeObsoletes(&h, args[0])
	case signMode:
		rv = signRepo(&h, args[0], privkey, signedby, comp)
	case signPkgMode:
		rv = signPkgs(&h, args, privkey, force)
	}
	// exit(3) keeps the low eight bits of a negative status.
	cstdio.Exit(rv & 0xff)
}
