// xbps-fetch downloads files. Port of bin/xbps-fetch and of the
// progress display it shares with xbps-install (fetch_cb.c).
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(os.Stdout,
		"Usage: xbps-fetch [options] <url> <url+N>\n\n"+
			"OPTIONS\n"+
			" -d, --debug       Enable debug messages to stderr\n"+
			" -h, --help        Show usage\n"+
			" -o, --out <file>  Rename downloaded file to <file>\n"+
			" -s, --sha256      Output sha256sums of the files\n"+
			" -v, --verbose     Enable verbose output\n"+
			" -V, --version     Show XBPS version\n")
	if fail {
		os.Exit(1)
	}
	os.Exit(0)
}

// fname is fname(): the local name for a URL, the part after the last
// '/', or what follows a '>' ("url>name"), which is then cut off the
// URL. ok is false when the URL has neither.
func fname(url string) (rest, name string, ok bool) {
	if i := strings.LastIndexByte(url, '>'); i >= 0 {
		return url[:i], url[i+1:], true
	}
	if i := strings.LastIndexByte(url, '/'); i >= 0 {
		return url, url[i+1:], true
	}
	return url, "", false
}

// xferstat is struct xferstat: when the transfer started and when the
// display was last updated.
type xferstat struct {
	start, last time.Time
	tty         bool
}

func (x *xferstat) eta(d xbps.FetchCbData) string {
	if d.FileSize == -1 {
		return "unknown"
	}
	elapsed := x.last.Unix() - x.start.Unix()
	received := d.FileDloaded - d.FileOffset
	expected := d.FileSize - d.FileDloaded
	if received == 0 {
		return "unknown"
	}
	eta := int64(float64(elapsed) * float64(expected) / float64(received))
	if eta > 3600 {
		return fmt.Sprintf("%02dh%02dm", eta/3600, (eta%3600)/60)
	}
	return fmt.Sprintf("%02dm%02ds", eta/60, eta%60)
}

func (x *xferstat) bps(d xbps.FetchCbData) string {
	delta := x.last.Sub(x.start).Seconds()
	if delta-0.00001 < 0.0001 && delta+0.00001 > 0.0001 {
		return "-- stalled --"
	}
	return xbps.HumanizeNumber(int64(float64(d.FileDloaded-d.FileOffset)/delta)) + "/s"
}

func progress(d xbps.FetchCbData) string {
	return fmt.Sprintf("[%2d%%]", int(float64(d.FileDloaded)/float64(d.FileSize)*100))
}

// callback is fetch_file_progress_cb(): one line per second while the
// transfer runs and a summary at the end; on a terminal the running
// line is on stderr and overwrites itself.
func (x *xferstat) callback(d xbps.FetchCbData) {
	switch {
	case d.Start:
		x.tty = term.IsTTY(os.Stdout)
		x.start = time.Now()
		x.last = time.Time{}
	case d.Update:
		now := time.Now()
		if !x.last.IsZero() && now.Unix() <= x.last.Unix() {
			return
		}
		x.last = now
		totsize, percentage := "0B", 0
		if d.FileSize != -1 {
			percentage = int(100.0 * float64(d.FileDloaded) / float64(d.FileSize))
			totsize = xbps.HumanizeNumber(d.FileSize)
		}
		if x.tty {
			fmt.Fprintf(os.Stderr, "%s %s: [%s %d%%] %s ETA: %s\033[K\r",
				progress(d), d.Name, totsize, percentage, x.bps(d), x.eta(d))
		} else {
			fmt.Printf("%s: [%s %d%%] %s ETA: %s\n", d.Name, totsize, percentage, x.bps(d), x.eta(d))
		}
	case d.End:
		size := xbps.HumanizeNumber(d.FileDloaded)
		if x.tty {
			fmt.Fprintf(os.Stderr, "%s: %s [avg rate: %s]\033[K\n", d.Name, size, x.bps(d))
		} else {
			fmt.Printf("%s: %s [avg rate: %s]\n", d.Name, size, x.bps(d))
		}
	}
}

func main() {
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
			fmt.Println(xbps.Relver())
			os.Exit(0)
		default:
			usage(true)
		}
	}
	args := p.Args()
	if len(args) == 0 {
		usage(true)
	}

	var xfer xferstat
	h := &xbps.Handle{Flags: flags, FetchCb: xfer.callback}
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("%s: failed to initialize libxbps: %s\n", progname, xbps.Strerror(rv))
		os.Exit(1)
	}

	failure := false
	for i, arg := range args {
		url := arg
		ok := true
		if i > 0 || !hasFilename {
			url, filename, ok = fname(arg)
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
			fmt.Printf("%s  %s\n", hex.EncodeToString(digest[:]), filename)
		}
	}
	h.End()
	if failure {
		os.Exit(1)
	}
}
