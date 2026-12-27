package xbps

import (
	"archive/tar"
	"bytes"
	"io"
	"runtime"
	"syscall"
	"testing"
)

// The size a member claims is not allocated before its bytes are
// there: a repository index of a few hundred bytes may claim 1 GiB,
// which ends a 32-bit process.
func TestReadEntryDoesNotTrustTheSize(t *testing.T) {
	saved := Stderr
	Stderr = io.Discard
	defer func() { Stderr = saved }()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := readEntry(bytes.NewReader([]byte("x")), &tar.Header{Name: "index.plist", Size: maxPlistEntry})
	runtime.ReadMemStats(&after)
	if err != syscall.EINVAL {
		t.Errorf("a truncated member: %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 2*maxPreallocate {
		t.Errorf("%d bytes allocated for a member of one byte", n)
	}
}
