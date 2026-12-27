// xbps-digest prints SHA-256 digests of files. Port of bin/xbps-digest.
package main

import (
	"fmt"
	"os"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-digest [options] [file] [file+N]\n"+
			"\n"+
			"OPTIONS\n"+
			" -h, --help           Show usage\n"+
			" -m, --mode <sha256>  Selects the digest mode, sha256 (default)\n"+
			" -V, --version        Show XBPS version\n"+
			"\nNOTES\n"+
			" If [file] not set, reads from stdin\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

func main() {
	ccrash.LikeC()
	progname := os.Args[0]
	p := getopt.New(os.Args, "m:hV", []getopt.Option{
		{Name: "mode", HasArg: true, Val: 'm'},
		{Name: "help", Val: 'h'},
		{Name: "version", Val: 'V'},
	})
	mode := "sha256"
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'h':
			usage(false)
		case 'm':
			mode = arg
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		default:
			usage(true)
		}
	}
	if mode != "sha256" {
		xbps.Errorf("%s: unsupported digest mode\n", progname)
		cstdio.Exit(1)
	}
	args := p.Args()
	if len(args) == 0 {
		sum, err := xbps.FileSHA256("/dev/stdin")
		if err != nil {
			cstdio.Exit(1)
		}
		cstdio.Printf("%s\n", sum)
		cstdio.Exit(0)
	}
	for _, f := range args {
		sum, err := xbps.FileSHA256(f)
		if err != nil {
			xbps.Errorf("%s: couldn't get hash for %s (%s)\n",
				progname, f, xbps.Strerror(xbps.Errno(err)))
			cstdio.Exit(1)
		}
		cstdio.Printf("%s\n", sum)
	}
	cstdio.Exit(0)
}
