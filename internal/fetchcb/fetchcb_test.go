package fetchcb

import (
	"bytes"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func TestFname(t *testing.T) {
	for _, c := range []struct {
		in, url, name string
		ok            bool
	}{
		{"https://host/dir/file.tar.gz", "https://host/dir/file.tar.gz", "file.tar.gz", true},
		{"https://host/dir/file>local", "https://host/dir/file", "local", true},
		{"https://host/a>b>c", "https://host/a>b", "c", true}, // the last '>' counts
		{"https://host/dir/", "https://host/dir/", "", true},  // an empty name is upstream's too
		{"nourl", "nourl", "", false},
	} {
		url, name, ok := Fname(c.in)
		if url != c.url || name != c.name || ok != c.ok {
			t.Errorf("Fname(%q) = %q, %q, %v; want %q, %q, %v", c.in, url, name, ok, c.url, c.name, c.ok)
		}
	}
}

// The texts of the running line, with the clock held still.
func TestStats(t *testing.T) {
	start := unix.Timeval{Sec: 1000}
	x := &Xferstat{start: start, last: unix.Timeval{Sec: 1010}}
	d := xbps.FetchCbData{FileSize: 4000, FileOffset: 1000, FileDloaded: 2000}
	// 1000 bytes in 10 s; 2000 to go.
	if got := x.bps(d); got != "100B/s" {
		t.Errorf("bps = %q", got)
	}
	if got := x.eta(d); got != "00m20s" {
		t.Errorf("eta = %q", got)
	}
	if got := x.progress(d); got != "[50%]" {
		t.Errorf("progress = %q", got)
	}
	x.last.Sec = 1000 + 2*3600
	if got := x.eta(xbps.FetchCbData{FileSize: 3000, FileDloaded: 1000}); got != "04h00m" {
		t.Errorf("long eta = %q", got)
	}
	if got := x.eta(xbps.FetchCbData{FileSize: -1, FileDloaded: 1000}); got != "unknown" {
		t.Errorf("eta without a size = %q", got)
	}
	// Nothing received yet: upstream divides by zero here.
	if got := x.eta(xbps.FetchCbData{FileSize: 3000}); got != "unknown" {
		t.Errorf("eta with nothing received = %q", got)
	}
}

// Without a terminal every line is written out at once: whoever reads
// the pipe sees the progress when it happens, and before the error of a
// transfer that is cut.
func TestCallbackFlushes(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func(f *os.File) { os.Stdout = f; null.Close() }(os.Stdout)
	os.Stdout = null

	var buf bytes.Buffer
	flushes := 0
	flushed := 0 // the lines a reader has
	x := &Xferstat{Out: &buf, Flush: func() {
		flushes++
		flushed = bytes.Count(buf.Bytes(), []byte("\n"))
	}}
	d := xbps.FetchCbData{Name: "f", FileSize: 4000, FileDloaded: 1000}
	step := func(set func(*xbps.FetchCbData), lines int) {
		t.Helper()
		c := d
		set(&c)
		x.Callback(c)
		if got := bytes.Count(buf.Bytes(), []byte("\n")); got != lines || flushed != lines || flushes != lines {
			t.Errorf("%d lines printed, %d written out in %d flushes; want %d", got, flushed, flushes, lines)
		}
	}
	update := func(c *xbps.FetchCbData) { c.Update = true }
	step(func(c *xbps.FetchCbData) { c.Start = true }, 0)
	step(update, 1)
	x.last.Sec -= 2 // the next second
	step(update, 2)
	step(func(c *xbps.FetchCbData) { c.End = true }, 3)
}

// The percentage of the running line is of all that the transaction
// downloads, with the files that are done; outside of one it is of the
// file. The numbers of the C tool, which casts to int whatever it gets.
func TestProgress(t *testing.T) {
	var transd *plist.Dict
	x := &Xferstat{Transd: func() *plist.Dict { return transd }}
	step := func(d xbps.FetchCbData, want string) {
		t.Helper()
		if got := x.progress(d); got != want {
			t.Errorf("progress(%+v) = %q, want %q", d, got, want)
		}
	}
	step(xbps.FetchCbData{FileSize: 200, FileDloaded: 50}, "[25%]")
	step(xbps.FetchCbData{FileSize: 200, FileDloaded: 200, End: true}, "[100%]")
	step(xbps.FetchCbData{FileSize: -1, FileDloaded: 200}, "[ 0%]")
	transd = plist.NewDict()
	transd.Set("total-download-size", plist.Uint(1000))
	step(xbps.FetchCbData{FileSize: 200, FileDloaded: 50}, "[ 5%]")
	step(xbps.FetchCbData{FileSize: 200, FileDloaded: 200, End: true}, "[20%]")
	step(xbps.FetchCbData{FileSize: 800, FileDloaded: 400}, "[60%]")
	transd.Set("total-download-size", plist.Uint(0))
	step(xbps.FetchCbData{FileSize: 800, FileDloaded: 400}, "[-2147483648%]")
}
