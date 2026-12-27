package main

import (
	"testing"
	"time"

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

// A package added while -s waits for the lock is in the signed index.
func TestSignRepoKeepsWhatWasAddedMeanwhile(t *testing.T) {
	h, dir := testHandle(t), t.TempDir()
	writeIndex(t, dir, "a-1_1")
	lock, e := xbps.RepoLock(dir, "x86_64")
	if e != 0 {
		t.Fatal(e)
	}
	privkey, signedby := keys+"rsa.pem", "me"
	done := make(chan int)
	go func() { done <- signRepo(h, dir, &privkey, &signedby, "none") }()
	// By now it has read the index and waits.
	time.Sleep(500 * time.Millisecond)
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
