package xbps

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

// What libarchive leaves of a file whose data ends too early: the size,
// the mode and the time of the member, with zeros for what is missing.
func TestExtractShortMember(t *testing.T) {
	a := shortArchive(t, 5000, [2]string{"./f", strings.Repeat("x", 700)})
	hdr, err := a.Next()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	hdr.Mode = 0o751
	if e := extractEntry(hdr, a, "./f", false, &idCache{}); e != syscall.EINVAL {
		t.Errorf("extractEntry: %v, want EINVAL", e)
	}
	b, err := os.ReadFile("f")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != strings.Repeat("x", 700)+strings.Repeat("\x00", 4300) {
		t.Errorf("%d bytes are there, %d of the data; want 5000 and 700", len(b), strings.Count(string(b), "x"))
	}
	st, err := os.Stat("f")
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode() != 0o751 || !st.ModTime().Equal(hdr.ModTime) {
		t.Errorf("mode %v, time %v; want 0751, %v", st.Mode(), st.ModTime(), hdr.ModTime)
	}
}
