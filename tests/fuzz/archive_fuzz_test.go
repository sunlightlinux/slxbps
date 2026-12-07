package fuzz

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"testing"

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
