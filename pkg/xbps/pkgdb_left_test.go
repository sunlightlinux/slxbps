package xbps

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// What a killed tool left of the file it was writing goes with the next
// lock of the package database, and nothing else does.
func TestLockRemovesLeftPlists(t *testing.T) {
	h := &Handle{Rootdir: t.TempDir()}
	h.Metadir = filepath.Join(h.Rootdir, "var/db/xbps")
	os.MkdirAll(filepath.Join(h.Metadir, ".plist.42"), 0o755)
	kept := []string{
		".plist.42", // a directory
		".A-files.plist", ".plist-files.plist", ".plist.1-files.plist", ".plist123-files.plist",
		".plist", ".plist.", ".plist.12x", ".plistabcde", ".plistabcdefg", ".plistab-de", "plist.123", "pkgdb-0.38.plist",
	}
	for _, name := range append([]string{".plist.3026980438", ".plist.7", ".plistbav04f", ".plistXaWbBK"}, kept[1:]...) {
		if err := os.WriteFile(filepath.Join(h.Metadir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.PkgdbLock(); err != nil {
		t.Fatal(err)
	}
	defer h.PkgdbUnlock()
	got := []string{}
	ents, _ := os.ReadDir(h.Metadir)
	for _, de := range ents {
		got = append(got, de.Name())
	}
	want := append(kept, "lock")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("left %q\nwant %q", got, want)
	}
}
