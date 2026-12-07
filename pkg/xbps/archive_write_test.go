package xbps

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The testdata/create-*.tar files are packages made by the C
// xbps-create 0.60.7 (libarchive 3.8.11) without compression, from the
// destdirs of tests/container/fixtures/create-destdir.sh. Each is read,
// its entries are given to the writer, and what the writer makes has to
// be the same file.
func TestArchiveWriterReproducesLibarchive(t *testing.T) {
	for _, name := range []string{"long", "owners", "times", "utf8"} {
		t.Run(name, func(t *testing.T) {
			golden, err := os.ReadFile("testdata/create-" + name + ".tar")
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			w, err := NewArchiveWriter(f, "none")
			if err != nil {
				t.Fatal(err)
			}
			w.LocaleUTF8 = name == "utf8"

			tr := tar.NewReader(bytes.NewReader(golden))
			entries := 0
			for {
				hdr, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				e := &ArchiveEntry{
					Pathname:  hdr.Name,
					Perm:      uint32(hdr.Mode) & 07777,
					UID:       int64(hdr.Uid),
					GID:       int64(hdr.Gid),
					Uname:     hdr.Uname,
					Gname:     hdr.Gname,
					Size:      hdr.Size,
					Mtime:     hdr.ModTime.Unix(),
					MtimeNsec: int64(hdr.ModTime.Nanosecond()),
					RdevMajor: hdr.Devmajor,
					RdevMinor: hdr.Devminor,
				}
				switch hdr.Typeflag {
				case tar.TypeReg:
					e.Filetype = AEIFREG
				case tar.TypeDir:
					e.Filetype = AEIFDIR
					e.Pathname = strings.TrimSuffix(e.Pathname, "/")
				case tar.TypeSymlink:
					e.Filetype = AEIFLNK
					e.Symlink = hdr.Linkname
				case tar.TypeLink:
					e.Filetype = AEIFREG
					e.Hardlink = hdr.Linkname
				case tar.TypeChar:
					e.Filetype = AEIFCHR
				case tar.TypeBlock:
					e.Filetype = AEIFBLK
				case tar.TypeFifo:
					e.Filetype = AEIFIFO
				default:
					t.Fatalf("%s: type %q", hdr.Name, hdr.Typeflag)
				}
				if r := w.WriteHeader(e); r != ArchiveOK {
					msg, _ := w.ErrorString()
					t.Fatalf("%s: WriteHeader = %d: %s", hdr.Name, r, msg)
				}
				if _, err := io.Copy(w, tr); err != nil {
					t.Fatalf("%s: %v", hdr.Name, err)
				}
				if r := w.FinishEntry(); r != ArchiveOK {
					t.Fatalf("%s: FinishEntry = %d", hdr.Name, r)
				}
				entries++
			}
			if r := w.Close(); r != ArchiveOK {
				t.Fatalf("Close = %d", r)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if entries < 3 {
				t.Fatalf("only %d entries read from the fixture", entries)
			}
			if !bytes.Equal(got, golden) {
				at := 0
				for at < len(got) && at < len(golden) && got[at] == golden[at] {
					at++
				}
				t.Fatalf("archive differs from libarchive's at byte %d (block %d, offset %d): %d bytes, want %d",
					at, at/512, at%512, len(got), len(golden))
			}
		})
	}
}

// What a ustar header cannot hold goes into a pax header, and only
// then: the fixtures above have both kinds, this says which is which.
func TestArchiveWriterPaxOnlyWhenNeeded(t *testing.T) {
	long := strings.Repeat("d", 60) + "/" + strings.Repeat("e", 60) + "/f"
	cases := []struct {
		e   ArchiveEntry
		pax bool
	}{
		{ArchiveEntry{Pathname: "./short", Filetype: AEIFREG}, false},
		{ArchiveEntry{Pathname: "./" + long, Filetype: AEIFREG}, false},
		{ArchiveEntry{Pathname: "./" + strings.Repeat("n", 101), Filetype: AEIFREG}, true},
		{ArchiveEntry{Pathname: "./l", Filetype: AEIFLNK, Symlink: strings.Repeat("t", 100)}, false},
		{ArchiveEntry{Pathname: "./l", Filetype: AEIFLNK, Symlink: strings.Repeat("t", 101)}, true},
		{ArchiveEntry{Pathname: "./u", Filetype: AEIFREG, UID: 1<<18 - 1}, false},
		{ArchiveEntry{Pathname: "./u", Filetype: AEIFREG, UID: 1 << 18}, true},
		{ArchiveEntry{Pathname: "./g", Filetype: AEIFREG, GID: 1 << 18}, true},
		{ArchiveEntry{Pathname: "./t", Filetype: AEIFREG, Mtime: 1700000000, MtimeNsec: 5}, false},
		{ArchiveEntry{Pathname: "./t", Filetype: AEIFREG, Mtime: -1}, true},
		{ArchiveEntry{Pathname: "./t", Filetype: AEIFREG, Mtime: ustarMaxMtime}, true},
	}
	for _, c := range cases {
		out := filepath.Join(t.TempDir(), "out")
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		w, err := NewArchiveWriter(f, "none")
		if err != nil {
			t.Fatal(err)
		}
		if r := w.WriteHeader(&c.e); r != ArchiveOK {
			t.Fatalf("%s: WriteHeader = %d", c.e.Pathname, r)
		}
		w.FinishEntry()
		w.Close()
		f.Close()
		got, _ := os.ReadFile(out)
		// A header, two blocks of zeros at the end, and the pax header
		// with its one block of attributes in front when there is one.
		want := 512 + 1024
		if c.pax {
			want += 1024
		}
		if len(got) != want {
			t.Errorf("%s (uid %d, mtime %d): %d bytes, want %d", c.e.Pathname, c.e.UID, c.e.Mtime, len(got), want)
			continue
		}
		if !bytes.Equal(got[len(got)-1024:], make([]byte, 1024)) {
			t.Errorf("%s: no end of archive", c.e.Pathname)
		}
		if isPax := got[156] == 'x'; isPax != c.pax {
			t.Errorf("%s: pax header %v, want %v", c.e.Pathname, isPax, c.pax)
		}
		if string(got[257:265]) != "ustar\x0000" {
			t.Errorf("%s: magic %q", c.e.Pathname, got[257:265])
		}
	}
}

// In the C locale a name that is not ASCII cannot be written, and a
// socket never can.
func TestArchiveWriterRefuses(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w, err := NewArchiveWriter(f, "none")
	if err != nil {
		t.Fatal(err)
	}
	if r := w.WriteHeader(&ArchiveEntry{Pathname: "./caf\xc3\xa9", Filetype: AEIFREG}); r != ArchiveWarn {
		t.Errorf("non-ASCII name in the C locale: %d, want ArchiveWarn", r)
	}
	if msg, _ := w.ErrorString(); msg != "Can't translate pathname './caf\xc3\xa9' to UTF-8" {
		t.Errorf("message %q", msg)
	}
	if r := w.WriteHeader(&ArchiveEntry{Pathname: "./sock", Filetype: AEIFSOCK}); r != ArchiveWarn && r != ArchiveFailed {
		t.Errorf("socket: %d", r)
	}
	if msg, _ := w.ErrorString(); !strings.Contains(msg, "socket") {
		t.Errorf("message %q", msg)
	}
}

// Every filter writes something NewArchive reads back, and a name that
// is no filter is refused.
func TestArchiveWriterCompression(t *testing.T) {
	magic := map[string]string{
		"":      "\x28\xb5\x2f\xfd",
		"zstd":  "\x28\xb5\x2f\xfd",
		"gzip":  "\x1f\x8b",
		"bzip2": "BZh",
		"xz":    "\xfd7zXZ\x00",
		"lz4":   "\x04\x22\x4d\x18",
		"none":  "./props.plist",
	}
	body := bytes.Repeat([]byte("property list\n"), 5000)
	for comp, want := range magic {
		out := filepath.Join(t.TempDir(), "out")
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		w, err := NewArchiveWriter(f, comp)
		if err != nil {
			t.Fatalf("%q: %v", comp, err)
		}
		ArchiveAppendBuf(w, body, "./props.plist", 0644, "root", "root")
		ArchiveAppendBuf(w, nil, "./files.plist", 0644, "root", "root")
		if r := w.Close(); r != ArchiveOK {
			t.Fatalf("%q: Close = %d", comp, r)
		}
		f.Close()
		raw, _ := os.ReadFile(out)
		if !bytes.HasPrefix(raw, []byte(want)) {
			t.Errorf("%q: starts with %q", comp, raw[:8])
		}
		got, err := ArchiveFetchFile(out, "/props.plist")
		if err != nil || !bytes.Equal(got, body) {
			t.Errorf("%q: read back %d bytes, %v", comp, len(got), err)
		}
		a, err := OpenArchive(out)
		if err != nil {
			t.Fatalf("%q: %v", comp, err)
		}
		var names []string
		for {
			hdr, err := a.Next()
			if err != nil {
				break
			}
			names = append(names, hdr.Name)
			if hdr.Uname != "root" || hdr.Gname != "root" || hdr.Mode != 0644 || !hdr.ModTime.Equal(hdr.ModTime.Truncate(1)) || hdr.ModTime.Unix() != 0 {
				t.Errorf("%q: %s: %+v", comp, hdr.Name, hdr)
			}
		}
		a.Close()
		if strings.Join(names, " ") != "./props.plist ./files.plist" {
			t.Errorf("%q: members %q", comp, names)
		}
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := NewArchiveWriter(f, "lzma"); err == nil {
		t.Error("lzma accepted")
	}
}

// The first of several links to a file is the file, the others point
// at it and carry nothing; directories never do.
func TestArchiveLinkResolver(t *testing.T) {
	res := NewArchiveLinkResolver()
	a := &ArchiveEntry{Pathname: "./a", Filetype: AEIFREG, Size: 5, Dev: 1, Ino: 2, Nlink: 2}
	b := &ArchiveEntry{Pathname: "./b", Filetype: AEIFREG, Size: 5, Dev: 1, Ino: 2, Nlink: 2}
	c := &ArchiveEntry{Pathname: "./c", Filetype: AEIFREG, Size: 5, Dev: 1, Ino: 3, Nlink: 1}
	d := &ArchiveEntry{Pathname: "./d", Filetype: AEIFDIR, Dev: 1, Ino: 2, Nlink: 2}
	l := &ArchiveEntry{Pathname: "./l", Filetype: AEIFLNK, Symlink: "t", Dev: 1, Ino: 9, Nlink: 2}
	m := &ArchiveEntry{Pathname: "./m", Filetype: AEIFLNK, Symlink: "t", Dev: 1, Ino: 9, Nlink: 2}
	for _, e := range []*ArchiveEntry{a, b, c, d, l, m} {
		res.Linkify(e)
	}
	if a.Hardlink != "" || a.Size != 5 {
		t.Errorf("first link: %+v", a)
	}
	if b.Hardlink != "./a" || b.Size != 0 {
		t.Errorf("second link: %+v", b)
	}
	if c.Hardlink != "" || d.Hardlink != "" {
		t.Errorf("single link %q, directory %q", c.Hardlink, d.Hardlink)
	}
	if l.Hardlink != "" || m.Hardlink != "./l" || m.Symlink != "" {
		t.Errorf("symbolic links: %+v %+v", l, m)
	}
}
