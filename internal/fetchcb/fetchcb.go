// Package fetchcb is what the tools that download share: the progress
// display (bin/xbps-install/fetch_cb.c upstream, linked into xbps-fetch
// and xbps-uhelper too) and the rule that names the local file.
package fetchcb

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Fname is fname() of xbps-fetch and xbps-uhelper: the local name for a URL, the part after the last
// '/', or what follows a '>' ("url>name"), which is then cut off the
// URL. ok is false when the URL has neither.
func Fname(url string) (rest, name string, ok bool) {
	if i := strings.LastIndexByte(url, '>'); i >= 0 {
		return url[:i], url[i+1:], true
	}
	if i := strings.LastIndexByte(url, '/'); i >= 0 {
		return url, url[i+1:], true
	}
	return url, "", false
}

// Xferstat is struct xferstat: when the transfer started and when the
// display was last updated.
type Xferstat struct {
	start, last unix.Timeval
	tty         bool
	// The sizes of the files of the transaction that were downloaded.
	dlsize uint64

	// Transd, for a tool that runs transactions, is the transaction:
	// it has the size of all that is downloaded.
	Transd func() *plist.Dict
	// Out is where the lines go when standard output is not a
	// terminal: standard output itself when nil. A tool that buffers
	// its standard output as C does gives that buffer.
	Out io.Writer
	// Flush, when set, is called after each of those lines, where
	// upstream calls fflush(stdout).
	Flush func()
}

// now is get_time(): the monotonic clock, which nobody sets, in
// microseconds. A variable for the tests.
var now = func() unix.Timeval {
	var ts unix.Timespec
	unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return unix.NsecToTimeval(ts.Nano())
}

func seconds(t unix.Timeval) float64 { return float64(t.Sec) + float64(t.Usec)/1e6 }

func (x *Xferstat) eta(d xbps.FetchCbData) string {
	if d.FileSize == -1 {
		return "unknown"
	}
	elapsed := int64(x.last.Sec) - int64(x.start.Sec)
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

func (x *Xferstat) bps(d xbps.FetchCbData) string {
	delta := seconds(x.last) - seconds(x.start)
	if delta-0.00001 < 0.0001 && delta+0.00001 > 0.0001 {
		return "-- stalled --"
	}
	return xbps.HumanizeNumber(int64(float64(d.FileDloaded-d.FileOffset)/delta)) + "/s"
}

// progress is stat_progress(): how much there is of all that the
// transaction downloads, or of this file outside of one.
func (x *Xferstat) progress(d xbps.FetchCbData) string {
	total, exists := uint64(d.FileSize), false
	if x.Transd != nil {
		if n, ok := x.Transd().GetNumber("total-download-size"); ok {
			total, exists = n.Uint64(), true
		}
	}
	ratio := float64(x.dlsize+uint64(d.FileDloaded)) / float64(total) * 100
	// What does not fit in an int: a signature is downloaded, and the
	// packages, all in the cache, make 0 bytes.
	percent := int32(math.MinInt32)
	if ratio > math.MinInt32-1 && ratio < math.MaxInt32+1 {
		percent = int32(ratio)
	}
	if d.End && exists {
		x.dlsize += uint64(d.FileSize)
	}
	return fmt.Sprintf("[%2d%%]", percent)
}

func (x *Xferstat) out() io.Writer {
	if x.Out != nil {
		return x.Out
	}
	return os.Stdout
}

// Callback is fetch_file_progress_cb(): one line per second while the
// transfer runs and a summary at the end; on a terminal the running
// line is on stderr and overwrites itself.
func (x *Xferstat) Callback(d xbps.FetchCbData) {
	switch {
	case d.Start:
		x.tty = term.IsTTY(os.Stdout)
		x.start = now()
		x.last = unix.Timeval{}
	case d.Update:
		t := now()
		if t.Sec <= x.last.Sec {
			return
		}
		x.last = t
		totsize, percentage := "0B", 0
		if d.FileSize != -1 {
			percentage = int(100.0 * float64(d.FileDloaded) / float64(d.FileSize))
			totsize = xbps.HumanizeNumber(d.FileSize)
		}
		if x.tty {
			fmt.Fprintf(os.Stderr, "%s %s: [%s %d%%] %s ETA: %s\033[K\r",
				x.progress(d), d.Name, totsize, percentage, x.bps(d), x.eta(d))
		} else {
			fmt.Fprintf(x.out(), "%s: [%s %d%%] %s ETA: %s\n", d.Name, totsize, percentage, x.bps(d), x.eta(d))
			if x.Flush != nil {
				x.Flush()
			}
		}
	case d.End:
		size := xbps.HumanizeNumber(d.FileDloaded)
		if x.tty {
			x.progress(d) // counts the file
			fmt.Fprintf(os.Stderr, "%s: %s [avg rate: %s]\033[K\n", d.Name, size, x.bps(d))
		} else {
			fmt.Fprintf(x.out(), "%s: %s [avg rate: %s]\n", d.Name, size, x.bps(d))
			if x.Flush != nil {
				x.Flush()
			}
		}
	}
}
