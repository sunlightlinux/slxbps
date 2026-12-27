package xbps

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A package database with a pkgver that is none is refused at the first
// look only: the second finds it loaded, as "xbps-remove -Oo" does
// after the cache is cleaned. The search for orphans then ends, with
// the package in it once. Upstream adds it for ever.
func TestOrphansOfAPkgverThatIsNone(t *testing.T) {
	saved := Stderr
	Stderr = io.Discard
	defer func() { Stderr = saved }()
	db := filepath.Join(t.TempDir(), "pkgdb.plist")
	const pkgd = `<key>c</key><dict><key>automatic-install</key><true/><key>pkgver</key><string>c-1_x</string></dict>`
	if err := os.WriteFile(db, []byte(`<plist version="1.0"><dict>`+pkgd+`</dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &Handle{pkgdbPlist: db}
	if rv := h.PkgdbInit(); rv != syscall.EINVAL {
		t.Fatalf("the first look: %v", rv)
	}
	done := make(chan int, 1)
	go func() { done <- h.FindPkgOrphans(nil).Len() }()
	select {
	case n := <-done:
		if n != 1 {
			t.Errorf("%d orphans, want 1", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the search for orphans does not end")
	}
}
