package xbps

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
)

// copyData copies what io.Copy does, and on an error what was read
// before it.
func TestCopyData(t *testing.T) {
	broken := errors.New("broken")
	for _, n := range []int{0, 1, 64<<10 - 1, 64 << 10, 64<<10 + 1, 200000} {
		data := bytes.Repeat([]byte("0123456789abcde"), n/15+1)[:n]
		for _, end := range []error{nil, broken} {
			var r io.Reader = bytes.NewReader(data)
			if end != nil {
				r = io.MultiReader(r, iotest.ErrReader(end))
			}
			var w bytes.Buffer
			got, err := copyData(&w, r)
			if got != int64(n) || err != end || !bytes.Equal(w.Bytes(), data) {
				t.Errorf("%d bytes, then %v: %d copied, %d there, %v", n, end, got, w.Len(), err)
			}
		}
	}
	// A file opened for reading only cannot be written.
	name := filepath.Join(t.TempDir(), "f")
	os.WriteFile(name, nil, 0o644)
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := copyData(f, bytes.NewReader([]byte("x"))); err == nil {
		t.Error("written to a file opened for reading")
	}
}

// What comes in pieces is written whole.
func TestCopyDataWrites(t *testing.T) {
	var w writes
	n, err := copyData(&w, iotest.OneByteReader(bytes.NewReader(make([]byte, 5000))))
	if n != 5000 || err != nil || len(w) != 1 || w[0] != 5000 {
		t.Errorf("%d copied, %v, in writes of %v", n, err, w)
	}
}

// A write that says it wrote less, and no error, is one.
func TestCopyDataShortWrite(t *testing.T) {
	n, err := copyData(shortWriter{}, bytes.NewReader(make([]byte, 5000)))
	if n != 4999 || err != io.ErrShortWrite {
		t.Errorf("%d copied, %v, want 4999, %v", n, err, io.ErrShortWrite)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

// writes are the sizes of what was written.
type writes []int

func (w *writes) Write(p []byte) (int, error) {
	*w = append(*w, len(p))
	return len(p), nil
}

// BenchmarkFileSHA256 hashes a small file, as most of a system are.
func BenchmarkFileSHA256(b *testing.B) {
	name := filepath.Join(b.TempDir(), "f")
	if err := os.WriteFile(name, make([]byte, 3000), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := FileSHA256(name); err != nil {
			b.Fatal(err)
		}
	}
}
