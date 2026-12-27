package xbps

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"runtime"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// The size that a script of a package claims is not allocated before
// its bytes are there.
func TestScriptSizeIsNotTrusted(t *testing.T) {
	saved := Stderr
	Stderr = io.Discard
	defer func() { Stderr = saved }()
	var pkg bytes.Buffer
	tw := tar.NewWriter(&pkg)
	tw.WriteHeader(&tar.Header{Name: "./INSTALL", Mode: 0o755, Size: maxPlistEntry})
	// The rest of the block, and nothing of what is claimed behind it.
	tw.Write(make([]byte, 512))
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a-1_1.noarch.xbps", pkg.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgd := plist.NewDict()
	pkgd.SetString("pkgver", "a-1_1")
	pkgd.SetString("architecture", "noarch")
	pkgd.SetString("repository", dir)
	h := &Handle{}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rv, _, _ := h.internalizeBinpkgKey(pkgd)
	runtime.ReadMemStats(&after)
	if rv != -int(syscall.EIO) {
		t.Errorf("a truncated script: %d", rv)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 2*maxPreallocate {
		t.Errorf("%d bytes allocated for a script of 512 bytes", n)
	}
}
