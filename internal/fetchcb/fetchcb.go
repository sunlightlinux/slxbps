// Package fetchcb is what the tools that download share: the progress
// display (bin/xbps-install/fetch_cb.c upstream, linked into xbps-fetch
// and xbps-uhelper too) and the rule that names the local file.
package fetchcb

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/term"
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
	start, last time.Time
	tty         bool

	// Out is where the lines go when standard output is not a
	// terminal: standard output itself when nil. A tool that buffers
	// its standard output as C does gives that buffer.
	Out io.Writer
	// Flush, when set, is called after each of those lines, where
	// upstream calls fflush(stdout).
	Flush func()
}

func (x *Xferstat) eta(d xbps.FetchCbData) string {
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

func (x *Xferstat) bps(d xbps.FetchCbData) string {
	delta := x.last.Sub(x.start).Seconds()
	if delta-0.00001 < 0.0001 && delta+0.00001 > 0.0001 {
		return "-- stalled --"
	}
	return xbps.HumanizeNumber(int64(float64(d.FileDloaded-d.FileOffset)/delta)) + "/s"
}

func progress(d xbps.FetchCbData) string {
	return fmt.Sprintf("[%2d%%]", int(float64(d.FileDloaded)/float64(d.FileSize)*100))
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
			fmt.Fprintf(x.out(), "%s: [%s %d%%] %s ETA: %s\n", d.Name, totsize, percentage, x.bps(d), x.eta(d))
			if x.Flush != nil {
				x.Flush()
			}
		}
	case d.End:
		size := xbps.HumanizeNumber(d.FileDloaded)
		if x.tty {
			fmt.Fprintf(os.Stderr, "%s: %s [avg rate: %s]\033[K\n", d.Name, size, x.bps(d))
		} else {
			fmt.Fprintf(x.out(), "%s: %s [avg rate: %s]\n", d.Name, size, x.bps(d))
			if x.Flush != nil {
				x.Flush()
			}
		}
	}
}
