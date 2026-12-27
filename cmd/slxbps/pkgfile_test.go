package main

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// What takes the place of a package file of a cache that another user
// may write, a FIFO or a link, is no package and nothing to wait on.
func TestPackageFileSwapped(t *testing.T) {
	r := root(t)
	h, err := (&env{opts: options{"rootdir": {r}}}).handle()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good := binpkg(t, filepath.Join(dir, "good"), "p-1.0_1", "noarch")
	fifo, link := filepath.Join(dir, "p-1.0_1.noarch.xbps"), filepath.Join(dir, "q-1.0_1.noarch.xbps")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Symlink(good, link)
	for _, f := range []string{fifo, link} {
		os.WriteFile(f+".sig2", []byte("signature"), 0o644)
	}
	h.RepoStore(dir)
	for name, look := range map[string]func(string) bool{
		"readWhole":          func(f string) bool { return readWhole(f) == nil },
		"buildOf":            func(f string) bool { return buildOf(f) != "" },
		"signedByTrustedKey": func(f string) bool { return signedByTrustedKey(h, f) },
	} {
		for _, f := range []string{fifo, link} {
			done := make(chan bool, 1)
			go func() { done <- look(f) }()
			select {
			case ok := <-done:
				if ok {
					t.Errorf("%s: %s is taken for a package", name, filepath.Base(f))
				}
			case <-time.After(3 * time.Second):
				t.Errorf("%s: %s is waited on", name, filepath.Base(f))
			}
		}
	}
	if err := readWhole(good); err != nil {
		t.Errorf("a good one: %v", err)
	}
}

// A file is read once, until it is another: also one of the same size
// and time.
func TestPackageFileRemembered(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p")
	os.WriteFile(file, []byte("one"), 0o644)
	fi, _ := os.Stat(file)
	var seen sync.Map
	reads := 0
	look := func() string {
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		s, err := remembered(&seen, f, func(r io.Reader) string { reads++; b, _ := io.ReadAll(r); return string(b) })
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if a, b := look(), look(); a != "one" || b != "one" || reads != 1 {
		t.Errorf("%q, %q, read %d times", a, b, reads)
	}
	time.Sleep(20 * time.Millisecond)
	os.WriteFile(file, []byte("two"), 0o644)
	os.Chtimes(file, fi.ModTime(), fi.ModTime())
	if s := look(); s != "two" || reads != 2 {
		t.Errorf("changed: %q, read %d times", s, reads)
	}
}
