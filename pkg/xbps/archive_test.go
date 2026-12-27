package xbps

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"syscall"
	"testing"

	"github.com/klauspost/compress/zstd"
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

// failingReader gives b and then an error that is not the end.
type failingReader struct {
	b   []byte
	err error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if len(f.b) == 0 {
		return 0, f.err
	}
	n := copy(p, f.b)
	f.b = f.b[n:]
	return n, nil
}

// A stage.plist that cannot be read for another reason than the end of
// the file fails with EIO, which is also what the end of an index
// without a stage.plist is told by: the index must not pass for one.
func TestRepoReadStageError(t *testing.T) {
	const idx = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict></dict></plist>`
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range [][2]string{{"index.plist", idx}, {"index-meta.plist", ""}, {"stage.plist", idx}} {
		h := &tar.Header{Name: m[0], Mode: 0o644, Size: int64(len(m[1])), Format: tar.FormatPAX}
		if m[0] == "stage.plist" {
			h.Size = 100000
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(m[1]))
	}
	a, err := NewArchive(&failingReader{buf.Bytes(), syscall.ENXIO})
	if err != nil {
		t.Fatal(err)
	}
	r := &Repo{h: &Handle{}, URI: "/repo"}
	var rv syscall.Errno
	said := captureStderr(t, func() { rv = r.read(a) })
	if rv != syscall.EIO || r.Stage != nil {
		t.Errorf("read: %d, stage %v; want EIO and no stage", int(rv), r.Stage)
	}
	if want := "ERROR: failed to read archive entry: stage.plist: could not read enough data: Input/output error\n" +
		"ERROR: failed to open repository: /repo: reading stage: Input/output error\n"; said != want {
		t.Errorf("printed %q\n   want %q", said, want)
	}
}

// A repository index whose member cannot be read whole is not a
// repository: upstream says which part failed, after the line of
// xbps_archive_get_file(), and fails. That holds for stage.plist too,
// where EIO from the end of the archive means an index without one.
func TestRepoReadShortMember(t *testing.T) {
	const idx = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict></dict></plist>`
	const big = `<plist version="1.0"><dict><key>n</key><integer>99999999999999999999</integer></dict></plist>`
	for _, c := range []struct {
		name    string
		size    int64
		members [][2]string
		want    syscall.Errno
		said    string
	}{
		{"index", 100000, [][2]string{{"index.plist", idx}}, syscall.EINVAL,
			"ERROR: failed to read archive entry: index.plist: " + truncatedTar + "\n" +
				"ERROR: failed to open repository: /repo: failed to read index: Invalid argument\n"},
		{"metadata", 100000, [][2]string{{"index.plist", idx}, {"index-meta.plist", idx}}, syscall.EINVAL,
			"ERROR: failed to read archive entry: index-meta.plist: " + truncatedTar + "\n" +
				"ERROR: failed to read repository metadata: /repo: failed to read metadata: Invalid argument\n"},
		{"stage", 100000, [][2]string{{"index.plist", idx}, {"index-meta.plist", ""}, {"stage.plist", idx}}, syscall.EIO,
			"ERROR: failed to read archive entry: stage.plist: " + truncatedTar + "\n" +
				"ERROR: failed to open repository: /repo: reading stage: " + truncatedTar + "\n"},
		// Whole, and no property lists. The archive has no error to
		// print then, and upstream prints that.
		{"stage is no list", 1, [][2]string{{"index.plist", idx}, {"index-meta.plist", ""}, {"stage.plist", "x"}}, syscall.EIO,
			"ERROR: failed to open repository: /repo: reading stage: (null)\n"},
		{"index with a number too large", int64(len(big)), [][2]string{{"index.plist", big}}, syscall.ERANGE,
			"ERROR: failed to open repository: /repo: failed to parse index: Numerical result out of range\n"},
		{"metadata with a number too large", int64(len(big)), [][2]string{{"index.plist", idx}, {"index-meta.plist", big}}, syscall.ERANGE,
			"ERROR: failed to read repository metadata: /repo: failed to parse metadata: Numerical result out of range\n"},
		// An index without a stage.plist, as old xbps-rindex wrote.
		{"no stage", 0, [][2]string{{"index.plist", idx}, {"index-meta.plist", ""}}, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := shortArchive(t, c.size, c.members...)
			r := &Repo{h: &Handle{}, URI: "/repo"}
			var rv syscall.Errno
			said := captureStderr(t, func() { rv = r.read(a) })
			if rv != c.want {
				t.Errorf("read: %v (%d), want %d", rv, int(rv), int(c.want))
			}
			if said != c.said {
				t.Errorf("printed %q\n   want %q", said, c.said)
			}
			if c.want == 0 && (r.Index == nil || r.Stage == nil) {
				t.Errorf("index %v, stage %v", r.Index, r.Stage)
			}
		})
	}
}

// A member whose header gives more than maxPlistEntry is refused before
// anything is allocated for it (doc/divergences.md).
func TestRepoReadOversizedMember(t *testing.T) {
	a := shortArchive(t, 3000000000, [2]string{"index.plist", "<plist>"})
	r := &Repo{h: &Handle{}, URI: "/repo"}
	var rv syscall.Errno
	said := captureStderr(t, func() { rv = r.read(a) })
	if rv != syscall.EOVERFLOW {
		t.Errorf("read: %d, want EOVERFLOW", int(rv))
	}
	if want := "ERROR: failed to open repository: /repo: failed to read index: Value too large for defined data type\n"; said != want {
		t.Errorf("printed %q\n   want %q", said, want)
	}
}

// A zstd decoder is used again for the next archive: whatever became of
// the one before, closed in the middle, damaged or closed twice, the
// next is read whole, and two open at a time do not share one.
func TestArchivesDoNotShareADecoder(t *testing.T) {
	// Not to be made small: half of it is still some blocks.
	body := make([]byte, 300<<10)
	x := uint32(1)
	for i := range body {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		body[i] = byte(x)
	}
	pack := func(add byte) []byte {
		var tb bytes.Buffer
		tw := tar.NewWriter(&tb)
		mine := bytes.Clone(body)
		for i := range mine {
			mine[i] += add
		}
		tw.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0o644, Size: int64(len(body))})
		tw.Write(mine)
		tw.Close()
		var zb bytes.Buffer
		zw, err := zstd.NewWriter(&zb)
		if err != nil {
			t.Fatal(err)
		}
		zw.Write(tb.Bytes())
		zw.Close()
		return zb.Bytes()
	}
	open := func(b []byte) *Archive {
		t.Helper()
		a, err := NewArchive(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Next(); err != nil {
			t.Fatal(err)
		}
		return a
	}
	whole := func(a *Archive, add byte) {
		t.Helper()
		b, err := io.ReadAll(a)
		if err != nil || len(b) != len(body) {
			t.Fatalf("%d bytes, %v", len(b), err)
		}
		for i, c := range b {
			if c != body[i]+add {
				t.Fatalf("byte %d is of another archive", i)
			}
		}
	}
	one, two := pack(1), pack(2)
	damaged := one[:len(one)/2]
	for i := 0; i < 4; i++ {
		// Closed in the middle, and twice.
		a := open(one)
		io.CopyN(io.Discard, a, 1000)
		a.Close()
		a.Close()

		a, b := open(one), open(two)
		io.CopyN(io.Discard, a, 5)
		whole(b, 2)
		b.Close()
		c := open(two)
		if _, err := io.Copy(io.Discard, a); err != nil {
			t.Fatal(err)
		}
		a.Close()
		whole(c, 2)
		c.Close()

		// What is read of a closed archive is not the next one's, which
		// has the decoder now, and takes nothing from it.
		a = open(one)
		io.CopyN(io.Discard, a, 5)
		a.Close()
		b = open(two)
		if n, err := a.Read(make([]byte, 64<<10)); n != 0 || !errors.Is(err, errArchiveClosed) {
			t.Fatalf("read of a closed archive: %d bytes, %v", n, err)
		}
		if hdr, err := a.Next(); hdr != nil || !errors.Is(err, errArchiveClosed) {
			t.Fatalf("next member of a closed archive: %v, %v", hdr, err)
		}
		if err := a.Close(); err != nil {
			t.Fatalf("closed again: %v", err)
		}
		whole(b, 2)
		b.Close()

		d := open(damaged)
		if _, err := io.Copy(io.Discard, d); err == nil {
			t.Fatal("half an archive is read as a whole one")
		}
		d.Close()
	}
}
