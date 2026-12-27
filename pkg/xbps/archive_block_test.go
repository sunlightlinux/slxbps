package xbps

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"math/rand"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// A block is given when it is full or the last one, and nothing of the
// one that has the error in it.
func TestBlockReader(t *testing.T) {
	for _, c := range []struct {
		in   string
		err  error
		want string
		end  error
	}{
		{"12345678", nil, "12345678", nil},
		{"123456789", nil, "123456789", nil},
		{"", nil, "", nil},
		{"", syscall.EIO, "", syscall.EIO},
		{"1234567", syscall.EIO, "", syscall.EIO},
		{"12345678", errors.New("damaged"), "12345678", syscall.EINVAL},
		{"1234567890", io.ErrUnexpectedEOF, "12345678", syscall.EINVAL},
	} {
		var src io.Reader = strings.NewReader(c.in)
		if c.err != nil {
			src = io.MultiReader(src, iotest.ErrReader(c.err))
		}
		got, err := io.ReadAll(newBlockReader(iotest.HalfReader(src), 8))
		if string(got) != c.want || err != c.end {
			t.Errorf("%q, %v: %q, %v; want %q, %v", c.in, c.err, got, err, c.want, c.end)
		}
	}
}

// An archive of several blocks with something wrong behind the end of
// the tar archive in it: the last block, which its last member is in as
// well, is not there for libarchive.
func TestArchiveDamagedBehindTheEnd(t *testing.T) {
	var plain bytes.Buffer
	tw := tar.NewWriter(&plain)
	noise := make([]byte, 400000)
	rand.New(rand.NewSource(1)).Read(noise)
	if err := tw.WriteHeader(&tar.Header{Name: "./x", Mode: 0o644, Size: int64(len(noise))}); err != nil {
		t.Fatal(err)
	}
	tw.Write(noise)
	tw.Close()
	pack := func(w io.WriteCloser, err error) {
		if err != nil {
			t.Fatal(err)
		}
		w.Write(plain.Bytes())
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var xzb, zs bytes.Buffer
	xw, err := xz.NewWriter(&xzb)
	pack(xw, err)
	zw, err := zstd.NewWriter(&zs)
	pack(zw, err)
	for name, b := range map[string][]byte{"xz": xzb.Bytes(), "zstd": zs.Bytes()} {
		for _, tail := range []string{"", "x", "junk behind the end"} {
			a, err := NewArchive(strings.NewReader(string(b) + tail))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Next(); err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, a)
			if tail == "" && (n != int64(len(noise)) || err != nil) || tail != "" && errno(err) != syscall.EINVAL {
				t.Errorf("%s, then %q: %d bytes, %v", name, tail, n, err)
			}
			a.Close()

			// Passed over, the member is not said to be there in part.
			if a, err = NewArchive(strings.NewReader(string(b) + tail)); err != nil {
				t.Fatal(err)
			}
			a.Next()
			_, err = a.Next()
			want := "EOF"
			if tail != "" {
				want = "Truncated input file (needed 400384 bytes, only 0 available)"
			}
			if err == nil || err.Error() != want {
				t.Errorf("%s, then %q: %v at the end, want %q", name, tail, err, want)
			}
			a.Close()
		}
	}
}
