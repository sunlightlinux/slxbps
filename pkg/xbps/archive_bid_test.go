package xbps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// What is not a tar archive is refused when it is opened, with the
// errno libarchive has for it; an archive with nothing in it is one.
func TestOpenArchiveRefusesWhatIsNoArchive(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	golden, err := os.ReadFile("testdata/create-owners.tar")
	if err != nil {
		t.Fatal(err)
	}
	damaged := append([]byte{}, golden[:512]...)
	damaged[0] ^= 1
	for _, c := range []struct {
		path string
		want syscall.Errno
	}{
		{write("empty", nil), syscall.EILSEQ},
		{write("garbage", []byte("garbage\n")), syscall.EILSEQ},
		{write("short", golden[:511]), syscall.EILSEQ},
		{write("checksum", damaged), syscall.EILSEQ},
		{dir, syscall.EISDIR},
		{filepath.Join(dir, "missing"), syscall.ENOENT},
		{write("end", make([]byte, 1024)), 0},
		{write("whole", golden), 0},
	} {
		a, err := OpenArchive(c.path)
		if a != nil {
			a.Close()
		}
		if got := errno(err); got != c.want {
			t.Errorf("%s: %v, want %v", filepath.Base(c.path), err, c.want)
		}
	}
}

// A compressed package that is damaged after the member that is looked
// for: libarchive has decompressed all of a small one before it says
// that the archive is open.
func TestOpenArchiveDamagedAtTheEnd(t *testing.T) {
	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	noise := make([]byte, 30000)
	rand.New(rand.NewSource(1)).Read(noise)
	for _, m := range []struct {
		name string
		data []byte
	}{{"./props.plist", []byte("<plist version=\"1.0\"><dict/></plist>")}, {"./x", noise}} {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0644, Size: int64(len(m.data))}); err != nil {
			t.Fatal(err)
		}
		tw.Write(m.data)
	}
	tw.Close()
	pack := func(w io.WriteCloser, err error) {
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(tb.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var gz, xzb, zs bytes.Buffer
	pack(gzip.NewWriter(&gz), nil)
	xw, err := xz.NewWriter(&xzb)
	pack(xw, err)
	zw, err := zstd.NewWriter(&zs)
	pack(zw, err)
	junk := []byte("junk after the end")
	dir := t.TempDir()
	for _, c := range []struct {
		name string
		b    []byte
		junk syscall.Errno // when something follows the stream
	}{{"gzip", gz.Bytes(), 0}, {"xz", xzb.Bytes(), syscall.EINVAL}, {"zstd", zs.Bytes(), syscall.EINVAL}} {
		bad := bytes.Clone(c.b)
		bad[len(bad)-1000] ^= 0x55
		for _, v := range []struct {
			what string
			b    []byte
			want syscall.Errno
		}{
			{"whole", c.b, 0},
			{"twice", append(bytes.Clone(c.b), c.b...), 0},
			{"cut", c.b[:len(c.b)-1000], syscall.EINVAL},
			{"changed", bad, syscall.EINVAL},
			{"junk", append(bytes.Clone(c.b), junk...), c.junk},
		} {
			p := filepath.Join(dir, c.name+"-"+v.what)
			if err := os.WriteFile(p, v.b, 0644); err != nil {
				t.Fatal(err)
			}
			a, err := OpenArchive(p)
			if got := errno(err); got != v.want {
				t.Errorf("%s: opened with %v, want %v", filepath.Base(p), err, v.want)
			}
			if a == nil {
				continue
			}
			for _, name := range []string{"./props.plist", "./x"} {
				if hdr, err := a.Next(); err != nil || hdr.Name != name {
					t.Errorf("%s: %v, %v; want %s", filepath.Base(p), hdr, err, name)
				}
			}
			if got, err := io.ReadAll(a.tr); err != nil || !bytes.Equal(got, noise) {
				t.Errorf("%s: %d bytes of x, %v", filepath.Base(p), len(got), err)
			}
			a.Close()
		}
	}
}
