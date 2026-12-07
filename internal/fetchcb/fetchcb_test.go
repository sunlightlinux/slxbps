package fetchcb

import (
	"testing"
	"time"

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
	start := time.Unix(1000, 0)
	x := &Xferstat{start: start, last: start.Add(10 * time.Second)}
	d := xbps.FetchCbData{FileSize: 4000, FileOffset: 1000, FileDloaded: 2000}
	// 1000 bytes in 10 s; 2000 to go.
	if got := x.bps(d); got != "100B/s" {
		t.Errorf("bps = %q", got)
	}
	if got := x.eta(d); got != "00m20s" {
		t.Errorf("eta = %q", got)
	}
	if got := progress(d); got != "[50%]" {
		t.Errorf("progress = %q", got)
	}
	x.last = start.Add(2 * time.Hour)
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
