package xbps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// The buffers of an archive serve the next one after its Close: archives
// open at the same time, closed in the middle and closed twice, on
// several goroutines, each give their own content, and a closed one
// gives nothing.
func TestArchivesDoNotShareABuffer(t *testing.T) {
	pack := func(fill byte, filter string) []byte {
		var tb bytes.Buffer
		tw := tar.NewWriter(&tb)
		for _, name := range []string{"./a", "./b"} {
			tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 300 << 10})
			tw.Write(bytes.Repeat([]byte{fill, fill + 1, fill + 2}, 100<<10))
		}
		tw.Close()
		var out bytes.Buffer
		var w io.WriteCloser
		switch filter {
		case "gzip":
			w = gzip.NewWriter(&out)
		case "zstd":
			zw, err := zstd.NewWriter(&out)
			if err != nil {
				t.Fatal(err)
			}
			w = zw
		default:
			return tb.Bytes()
		}
		w.Write(tb.Bytes())
		w.Close()
		return out.Bytes()
	}
	type packed struct {
		fill byte
		data []byte
	}
	var all []packed
	for i, filter := range []string{"none", "gzip", "zstd", "none", "gzip", "zstd"} {
		fill := byte(10 * (i + 1))
		all = append(all, packed{fill, pack(fill, filter)})
	}
	read := func(p packed, members int) error {
		a, err := NewArchive(bytes.NewReader(p.data))
		if err != nil {
			return err
		}
		defer a.Close()
		want := bytes.Repeat([]byte{p.fill, p.fill + 1, p.fill + 2}, 100<<10)
		for range members {
			if _, err := a.Next(); err != nil {
				return err
			}
			got, err := io.ReadAll(a)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want) {
				return errors.New("a member has the content of another archive")
			}
		}
		// Closed with a member not read, and once more.
		a.Next()
		a.Read(make([]byte, 1000))
		a.Close()
		if n, err := a.Read(make([]byte, 1000)); n != 0 || !errors.Is(err, errArchiveClosed) {
			return errors.New("a closed archive is read")
		}
		return a.Close()
	}
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 30 {
				if err := read(all[(g+i)%len(all)], 1+i%2); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()

	// The block of a filter is given back once, and not read afterwards.
	b := newBlockReader(bytes.NewReader(make([]byte, 100)), 64<<10)
	b.release()
	b.release()
	if n, err := b.Read(make([]byte, 10)); n != 0 || !errors.Is(err, errArchiveClosed) {
		t.Errorf("read of a block given back: %d bytes, %v", n, err)
	}
}
