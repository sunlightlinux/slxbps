package fuzz

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/dsnet/compress/bzip2"
	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/ulikunitz/xz"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// FuzzArchive: any bytes may come as a package or a repository index.
// Opening them and walking the members must end, with an error or
// without, and never panic.
func FuzzArchive(f *testing.F) {
	var plain bytes.Buffer
	tw := tar.NewWriter(&plain)
	tw.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0o644, Size: 2})
	tw.Write([]byte("hi"))
	tw.WriteHeader(&tar.Header{Name: "./l", Typeflag: tar.TypeSymlink, Linkname: "x"})
	tw.Close()
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	zw.Write(plain.Bytes())
	zw.Close()
	f.Add(plain.Bytes())
	f.Add(zipped.Bytes())
	f.Add([]byte("\x28\xb5\x2f\xfd"))
	f.Add([]byte{})
	for _, wrap := range []func(io.Writer) (io.WriteCloser, error){
		func(w io.Writer) (io.WriteCloser, error) { return zstd.NewWriter(w) },
		func(w io.Writer) (io.WriteCloser, error) { return xz.NewWriter(w) },
		func(w io.Writer) (io.WriteCloser, error) { return lz4.NewWriter(w), nil },
		func(w io.Writer) (io.WriteCloser, error) { return bzip2.NewWriter(w, nil) },
	} {
		var out bytes.Buffer
		c, err := wrap(&out)
		if err != nil {
			f.Fatal(err)
		}
		c.Write(plain.Bytes())
		c.Close()
		f.Add(out.Bytes())
	}
	// What the reader does itself beside archive/tar and the
	// decompressors: the headers that are not members, streams one
	// after another with something behind them, and an end that is cut.
	var long bytes.Buffer
	tw = tar.NewWriter(&long)
	name := "./" + strings.Repeat("n", 150)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "c"}})
	for _, format := range []tar.Format{tar.FormatPAX, tar.FormatGNU} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 700, Format: format})
		tw.Write(bytes.Repeat([]byte("x"), 700))
	}
	tw.Close()
	f.Add(long.Bytes())
	for _, cut := range []int{600, 1700, 2900} {
		f.Add(long.Bytes()[:cut])
	}
	for _, wrap := range []func(io.Writer) (io.WriteCloser, error){
		func(w io.Writer) (io.WriteCloser, error) { return gzip.NewWriter(w), nil },
		func(w io.Writer) (io.WriteCloser, error) { return bzip2.NewWriter(w, nil) },
	} {
		stream := func(b []byte) []byte {
			var out bytes.Buffer
			c, err := wrap(&out)
			if err != nil {
				f.Fatal(err)
			}
			c.Write(b)
			c.Close()
			return out.Bytes()
		}
		two := slices.Concat(stream(plain.Bytes()[:700]), stream(nil), stream(plain.Bytes()[700:]))
		f.Add(two)
		f.Add(slices.Concat(two, []byte("junk behind the last stream")))
		f.Add(two[:len(two)-20])
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		ar, err := xbps.NewArchive(bytes.NewReader(in))
		if err != nil {
			return
		}
		defer ar.Close()
		for i := 0; i < 64; i++ {
			if _, err := ar.Next(); err != nil {
				return
			}
			io.Copy(io.Discard, io.LimitReader(ar, 1<<20))
		}
	})
}
