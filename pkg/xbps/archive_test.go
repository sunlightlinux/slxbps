package xbps

import (
	"archive/tar"
	"bytes"
	"syscall"
	"testing"
)

// shortArchive is a tar archive whose members are those given, in
// order; the last one says it has size bytes and the archive ends
// after the data it has.
func shortArchive(t *testing.T, size int64, members ...[2]string) *Archive {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i, m := range members {
		h := &tar.Header{Name: m[0], Mode: 0o644, Size: int64(len(m[1])), Format: tar.FormatPAX}
		if i == len(members)-1 {
			h.Size = size
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m[1])); err != nil {
			t.Fatal(err)
		}
	}
	// Not closed: the archive ends here.
	a, err := NewArchive(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// captureStderr gives what the library prints while fn runs.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	var out bytes.Buffer
	old := Stderr
	Stderr = &out
	defer func() { Stderr = old }()
	fn()
	return out.String()
}

// A member that ends before the size its header gives: libarchive calls
// the archive truncated, and xbps_archive_get_file() prints that and
// fails with EINVAL (seen with xbps 0.60.7: xbps-query -f of such a
// package ends "Unexpected error: Invalid argument", status 22).
func TestReadEntryShortMember(t *testing.T) {
	a := shortArchive(t, 1000, [2]string{"./files.plist", "<plist>"})
	hdr, err := a.Next()
	if err != nil {
		t.Fatal(err)
	}
	var rerr error
	said := captureStderr(t, func() { _, rerr = readEntry(a, hdr) })
	if rerr != syscall.EINVAL {
		t.Errorf("error %v, want EINVAL", rerr)
	}
	if want := "ERROR: failed to read archive entry: ./files.plist: Truncated tar archive detected while reading data\n"; said != want {
		t.Errorf("printed %q\n   want %q", said, want)
	}
}
