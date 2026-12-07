package xbps

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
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
