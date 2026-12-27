package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// checkRoot is a root directory with n installed packages of files each;
// some files are missing, some changed, and some files lists are not
// the ones the database knows.
func checkRoot(t testing.TB, n, files int) string {
	t.Helper()
	r := t.TempDir()
	meta := filepath.Join(r, "var/db/xbps")
	for _, d := range []string{meta, filepath.Join(r, "f")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) string {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		sum, err := xbps.FileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	db := plist.NewDict()
	for i := range n {
		name := fmt.Sprintf("p%04d", i)
		list := plist.NewArray()
		for j := range files {
			file := fmt.Sprintf("/f/%s-%d", name, j)
			e := plist.NewDict()
			e.SetString("file", file)
			e.SetString("sha256", write(r+file, fmt.Sprintf("%s %d\n", name, j)))
			list.Add(e)
			switch (i*files + j) % 11 {
			case 3:
				write(r+file, "changed\n")
			case 7:
				os.Remove(r + file)
			}
		}
		fd := plist.NewDict()
		fd.Set("files", list)
		metafile := filepath.Join(meta, "."+name+"-files.plist")
		if err := plist.WriteFile(metafile, fd); err != nil {
			t.Fatal(err)
		}
		sum, err := xbps.FileSHA256(metafile)
		if err != nil {
			t.Fatal(err)
		}
		d := plist.NewDict()
		d.SetString("pkgver", name+"-1.0_1")
		d.SetString("state", "installed")
		switch i % 13 {
		case 5:
			sum = "0"
		case 9:
			os.Remove(metafile)
		}
		if i%17 != 4 {
			d.SetString("metafile-sha256", sum)
		}
		db.Set(name, d)
	}
	if err := plist.WriteFile(filepath.Join(meta, xbps.PkgdbFile), db); err != nil {
		t.Fatal(err)
	}
	return r
}

func openRoot(t testing.TB, r string) *xbps.Handle {
	t.Helper()
	h := &xbps.Handle{Rootdir: r, Confdir: filepath.Join(r, "none")}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	return h
}

// The files are hashed on several processors ahead of the walk, a few
// packages at a time; what is said is that of a check of one package
// after the other.
func TestCheckAllAsOneByOne(t *testing.T) {
	r := checkRoot(t, 300, 4)
	defer func() { xbps.Stderr = os.Stderr }()
	var one, all bytes.Buffer

	xbps.Stderr = &one
	h := openRoot(t, r)
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		checkPkg(h, pkgd, key, ^uint(0), nil)
		return 0
	})

	xbps.Stderr = &all
	if rv := checkAll(openRoot(t, r), ^uint(0)); rv != -1 {
		t.Errorf("checkAll is %d, want -1", rv)
	}
	if one.Len() == 0 || !bytes.Equal(one.Bytes(), all.Bytes()) {
		t.Errorf("one by one:\n%s\nall:\n%s", one.Bytes(), all.Bytes())
	}
}

// The workers wait for the walk when they are a window ahead of it.
func TestHashAheadWaits(t *testing.T) {
	const window = 10
	h := openRoot(t, checkRoot(t, 60, 1))
	var started atomic.Int32
	next := hashAhead(h, window, func(*xbps.Handle, string) checked {
		started.Add(1)
		return nil
	})
	walked := int32(0)
	h.PkgdbForeach(func(pkgd *plist.Dict, key string, done *bool) int {
		if walked%20 == 0 {
			// Time for more, if nothing held them.
			time.Sleep(50 * time.Millisecond)
		}
		if got := started.Load(); got > walked+window {
			t.Errorf("%d packages begun with %d walked, want at most %d ahead", got, walked, window)
		}
		next(key)
		walked++
		return 0
	})
	if n := started.Load(); n < 50 {
		t.Errorf("%d packages begun of 60", n)
	}
}

// A worker that panics ends the tool; the walk does not wait for it.
func TestHashAheadPanic(t *testing.T) {
	if r := os.Getenv("SLXBPS_TEST_PANIC"); r != "" {
		hashAhead(openRoot(t, r), 10, func(*xbps.Handle, string) checked { panic("a worker") })("p0000")
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHashAheadPanic$")
	cmd.Env = append(os.Environ(), "SLXBPS_TEST_PANIC="+checkRoot(t, 5, 1))
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !bytes.Contains(out, []byte("panic: a worker")) {
		t.Errorf("%v, %v: %s", err, ctx.Err(), out)
	}
}

func BenchmarkCheckAll(b *testing.B) {
	r := checkRoot(b, 300, 20)
	defer func() { xbps.Stderr = os.Stderr }()
	xbps.Stderr = &bytes.Buffer{}
	b.ReportAllocs()
	for b.Loop() {
		checkAll(openRoot(b, r), ^uint(0))
	}
}
