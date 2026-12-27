package main

import (
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Two xbps-rindex at work on one repository, as an xbps-src with several
// builds has them.

func testHandle(t *testing.T) *xbps.Handle {
	t.Helper()
	t.Setenv("XBPS_ARCH", "x86_64")
	h := &xbps.Handle{Rootdir: t.TempDir()}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	return h
}

// writeIndex writes the repository data of dir with the given packages.
func writeIndex(t *testing.T, dir string, pkgvers ...string) {
	t.Helper()
	index := plist.NewDict()
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		d := plist.NewDict()
		d.SetString("architecture", "noarch")
		d.SetString("pkgver", pkgver)
		index.Set(name, d)
	}
	if r := repodataFlush(dir, "x86_64", index, nil, nil, "none"); r != 0 {
		t.Fatal(r)
	}
}

// waitSignal is a Stderr that tells of what is written to it.
type waitSignal chan struct{}

func (w waitSignal) Write(p []byte) (int, error) {
	select {
	case w <- struct{}{}:
	default:
	}
	return len(p), nil
}

// A package added while -s waits for the lock is in the signed index.
func TestSignRepoKeepsWhatWasAddedMeanwhile(t *testing.T) {
	h, dir := testHandle(t), t.TempDir()
	writeIndex(t, dir, "a-1_1")
	lock, e := xbps.RepoLock(dir, "x86_64")
	if e != 0 {
		t.Fatal(e)
	}
	privkey, signedby := keys+"rsa.pem", "me"
	waits := make(waitSignal, 1)
	defer func(old io.Writer) { xbps.Stderr = old }(xbps.Stderr)
	xbps.Stderr = waits
	done := make(chan int)
	go func() { done <- signRepo(h, dir, &privkey, &signedby, "none") }()
	// It says so when it waits, and has read the index by then.
	select {
	case <-waits:
	case rv := <-done:
		t.Fatalf("signRepo did not wait: %d", rv)
	}
	writeIndex(t, dir, "a-1_1", "b-1_1")
	xbps.RepoUnlock(dir, "x86_64", lock)
	lock.Close()
	if rv := <-done; rv != 0 {
		t.Fatalf("signRepo: %d", rv)
	}
	repo, e := h.RepoOpen(dir)
	if e != 0 {
		t.Fatal(e)
	}
	if !repo.IsSigned {
		t.Error("not signed")
	}
	if repo.Index.GetDict("b") == nil {
		t.Errorf("the package added meanwhile is gone: the index has %v", repo.Index.Keys())
	}
}

// A package that comes while -r reads the index is not obsolete.
func TestRemoveObsoletesLeavesWhatCameMeanwhile(t *testing.T) {
	h, dir, other := testHandle(t), t.TempDir(), t.TempDir()
	writeIndex(t, other, "a-1_1")
	index, err := os.ReadFile(other + "/x86_64-repodata")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"/a-1_1.noarch.xbps", "/a-0_1.noarch.xbps"} {
		if err := os.WriteFile(dir+f, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	// The index is a FIFO: it is being read for as long as we like.
	if err := unix.Mkfifo(dir+"/x86_64-repodata", 0644); err != nil {
		t.Fatal(err)
	}
	done := make(chan int)
	go func() { done <- removeObsoletes(h, dir) }()
	// This returns when the other end is opened.
	w, err := os.OpenFile(dir+"/x86_64-repodata", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/new-1_1.noarch.xbps", nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(index); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if rv := <-done; rv != 0 {
		t.Fatalf("removeObsoletes: %d", rv)
	}
	for f, want := range map[string]bool{"a-1_1": true, "a-0_1": false, "new-1_1": true} {
		_, err := os.Stat(dir + "/" + f + ".noarch.xbps")
		if got := err == nil; got != want {
			t.Errorf("%s is there: %v, want %v", f, got, want)
		}
	}
}
