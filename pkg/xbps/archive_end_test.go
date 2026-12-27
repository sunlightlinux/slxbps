package xbps

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"syscall"
	"testing"
)

// Where an archive that is cut short ends, as libarchive sees it. The
// texts are those of xbps 0.60.7 with a repository index made with
// "--compression none" and cut.
func TestArchiveEnd(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range []string{"first", "second"} {
		if err := tw.WriteHeader(&tar.Header{Name: m, Mode: 0o644, Size: 600, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(bytes.Repeat([]byte("x"), 600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	whole := buf.Bytes() // two members of 512+1024, two blocks of zeros
	junk := append(bytes.Clone(whole[:3072+512]), bytes.Repeat([]byte("j"), 512)...)

	for _, c := range []struct {
		name    string
		in      []byte
		members int
		err     string
	}{
		{"whole", whole, 2, "EOF"},
		{"no blocks of zeros", whole[:3072], 2, "EOF"},
		{"one block of zeros", whole[:3072+512], 2, "EOF"},
		{"cut in the second block of zeros", whole[:3072+600], 2, "EOF"},
		{"something after a block of zeros", junk, 2, "EOF"},
		{"cut in the padding", whole[:3072-100], 2,
			"Truncated input file (needed 1024 bytes, only 924 available)"},
		{"cut where the padding starts", whole[:3072-424], 2,
			"Truncated input file (needed 1024 bytes, only 600 available)"},
		{"cut in the data", whole[:2048+100], 2,
			"Truncated input file (needed 1024 bytes, only 100 available)"},
		{"cut in a header", whole[:1536+100], 1,
			"Truncated tar archive detected while reading next header"},
		{"cut in the first block of zeros", whole[:3072+100], 2,
			"Truncated tar archive detected while reading next header"},
	} {
		for _, read := range []bool{false, true} {
			a, err := NewArchive(bytes.NewReader(c.in))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			n := 0
			for {
				if _, err = a.Next(); err != nil {
					break
				}
				n++
				if read {
					_, err := io.Copy(io.Discard, a)
					// The member that is not whole is the last.
					if cut := strings.HasPrefix(c.err, "Truncated input") && n == 2; (err != nil) != cut {
						t.Errorf("%s: reading member %d: %v", c.name, n, err)
					}
				}
			}
			if n != c.members || err.Error() != c.err {
				t.Errorf("%s (read %v): %d members, then %q; want %d, then %q",
					c.name, read, n, err, c.members, c.err)
			}
			want := syscall.EINVAL
			if strings.HasSuffix(c.err, "reading next header") {
				want = syscall.EILSEQ // ARCHIVE_ERRNO_FILE_FORMAT
			}
			if err != io.EOF && errno(err) != want {
				t.Errorf("%s: errno %d, want %d", c.name, errno(err), want)
			}
			a.Close()
		}
	}
}

// A repository index that ends in the padding behind index-meta.plist
// was taken for one of an old xbps-rindex, which has no stage.plist: the
// staged packages were gone once it was written again.
func TestRepoIndexCutBeforeStage(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range [][2]string{
		{RepodataIndex, ""},
		{RepodataMeta, "DEADBEEF"},
		{RepodataStage, ""},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: m[0], Mode: 0o644, Size: int64(len(m[1])), Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, m[1]); err != nil {
			t.Fatal(err)
		}
	}
	a, err := NewArchive(strings.NewReader(buf.String()[:512+512+300]))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r := &Repo{URI: "/repo"}
	var rv syscall.Errno
	out := captureStderr(t, func() { rv = r.read(a) })
	const want = "ERROR: failed to read repository: /repo: Truncated input file (needed 512 bytes, only 300 available)\n"
	if rv != syscall.EINVAL || out != want {
		t.Errorf("read: %d, %q; want EINVAL, %q", rv, out, want)
	}
}

// Extended headers belong to the member behind them: an archive cannot
// end there. A global header may be the last thing in one.
func TestArchiveEndBehindExtendedHeader(t *testing.T) {
	long := strings.Repeat("n", 150)
	write := func(format tar.Format, hdrs ...*tar.Header) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, h := range hdrs {
			if h.Typeflag != tar.TypeXGlobalHeader {
				h.Mode, h.Size, h.Format = 0o644, 600, format
			}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			tw.Write(bytes.Repeat([]byte("x"), int(h.Size)))
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	pax := write(tar.FormatPAX, &tar.Header{Name: "a"}, &tar.Header{Name: long})
	gnu := write(tar.FormatGNU, &tar.Header{Name: "a"}, &tar.Header{Name: long})
	global := write(tar.FormatPAX, &tar.Header{Name: "a"},
		&tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "c"}}, &tar.Header{Name: "b"})
	const (
		at     = 1536 // where the second header is
		header = "Truncated tar archive detected while reading next header"
		text   = "Truncated tar archive detected while reading pax attribute name"
		none   = "Damaged tar archive (end-of-archive within a sequence of headers)"
	)
	for _, c := range []struct {
		name string
		in   []byte
		cut  int
		err  string
	}{
		{"pax header", pax, 100, header},
		{"pax text", pax, 512, text},
		{"pax text", pax, 600, text},
		{"pax padding", pax, 1023, "Truncated input file (needed 352 bytes, only 0 available)"},
		{"pax and nothing", pax, 1024, none},
		{"pax and a piece of a header", pax, 1100, header},
		{"gnu header", gnu, 100, header},
		{"gnu text", gnu, 600, "Truncated input file (needed 361 bytes, only 88 available)"},
		{"gnu padding", gnu, 1000, "Truncated input file (needed 512 bytes, only 0 available)"},
		{"gnu and nothing", gnu, 1024, none},
		{"gnu and a piece of a header", gnu, 1100, header},
		{"global header", global, 100, header},
		{"global text", global, 520, text},
		{"global padding", global, 1000, "Truncated input file (needed 499 bytes, only 0 available)"},
		{"global and nothing", global, 1024, "EOF"},
		{"global and a piece of a header", global, 1100, header},
	} {
		a, err := NewArchive(bytes.NewReader(c.in[:at+c.cut]))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Next(); err != nil {
			t.Fatal(err)
		}
		if h, err := a.Next(); err == nil || err.Error() != c.err {
			t.Errorf("%s, cut at %d: %v, %v; want %q", c.name, c.cut, h, err, c.err)
		}
	}
	for name, in := range map[string][]byte{"pax": pax, "gnu": gnu, "global": global} {
		a, err := NewArchive(bytes.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if _, err := a.Next(); err != nil {
				t.Errorf("%s: member %d: %v", name, i, err)
			}
		}
		if _, err := a.Next(); err != io.EOF {
			t.Errorf("%s: %v at the end", name, err)
		}
	}
}
