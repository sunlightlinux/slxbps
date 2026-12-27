// xbps-fetch downloads files. Port of bin/xbps-fetch and of the
// progress display it shares with xbps-install (fetch_cb.c).
package main

import (
	"crypto/sha256"
	"encoding/hex"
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
		"Usage: xbps-fetch [options] <url> <url+N>\n\n"+
			"OPTIONS\n"+
			" -d, --debug       Enable debug messages to stderr\n"+
			" -h, --help        Show usage\n"+
			" -o, --out <file>  Rename downloaded file to <file>\n"+
			" -s, --sha256      Output sha256sums of the files\n"+
			" -v, --verbose     Enable verbose output\n"+
			" -V, --version     Show XBPS version\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

func main() {
	ccrash.LikeC()
	progname := os.Args[0]
	p := getopt.New(os.Args, "o:dhsVv", []getopt.Option{
		{Name: "out", HasArg: true, Val: 'o'},
		{Name: "debug", Val: 'd'},
		{Name: "help", Val: 'h'},
		{Name: "sha256", Val: 's'},
		{Name: "version", Val: 'V'},
		{Name: "verbose", Val: 'v'},
	})
	var flags xbps.Flags
	filename, hasFilename := "", false
	shasum := false
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'h':
			usage(false)
		case 'o':
			filename, hasFilename = arg, true
		case 'd':
			flags |= xbps.FlagDebug
		case 's':
			shasum = true
		case 'v':
			// Upstream passes this to libfetch, which traces the
			// connection on stderr. Accepted; there is no such trace
			// here (doc/divergences.md).
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		default:
			usage(true)
		}
	}
	args := p.Args()
	if len(args) == 0 {
		usage(true)
	}

	xfer := fetchcb.Xferstat{Out: cstdio.Out, Flush: cstdio.Flush}
	h := &xbps.Handle{Flags: flags, FetchCb: xfer.Callback}
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("%s: failed to initialize libxbps: %s\n", progname, xbps.Strerror(rv))
		cstdio.Exit(1)
	}

	failure := false
	for i, arg := range args {
		url := arg
		ok := true
		if i > 0 || !hasFilename {
			url, filename, ok = fetchcb.Fname(arg)
		}
		if !ok {
			// Upstream fails here with no fetch error set.
			xbps.Errorf("%s: failed to fetch: %s: %s\n", progname, arg, xbps.FetchErrorString(nil))
			failure = true
			continue
		}
		var digest [sha256.Size]byte
		rv, err := h.FetchFileDestSHA256(url, filename, &digest)
		switch rv {
		case xbps.FetchFailed:
			xbps.Errorf("%s: failed to fetch: %s: %s\n", progname, url, xbps.FetchErrorString(err))
			failure = true
			continue
		case xbps.FetchUnchanged:
			xbps.Warnf("%s: %s: file is identical with remote.\n", progname, url)
			if shasum {
				sum, err := xbps.FileSHA256(filename)
				if err != nil {
					xbps.Errorf("%s: failed to hash: %s: %s\n", progname, filename, xbps.Strerror(0))
					failure = true
					continue
				}
				hex.Decode(digest[:], []byte(sum))
			}
		}
		if shasum {
			cstdio.Printf("%s  %s\n", hex.EncodeToString(digest[:]), filename)
		}
	}
	h.End()
	if failure {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}
