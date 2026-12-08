package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// An operation that changes the packages waits for another slxbps to
// finish, and says that it waits. A dry run and a query do not.
func TestLock(t *testing.T) {
	r := root(t, "a-1.0_1")
	path := filepath.Join(r, "var/db/slxbps/lock")
	os.MkdirAll(filepath.Dir(path), 0o755)
	held, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	fd := int(held.Fd())
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	// These do not ask for the lock: they would hang here.
	for _, line := range []string{"-n install foo", "list-installed", "status", "history"} {
		slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...)
	}

	var released atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(300 * time.Millisecond)
		released.Store(true)
		syscall.Flock(fd, syscall.LOCK_UN)
	}()
	var ranAfterRelease atomic.Bool
	f := &fake{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		ranAfterRelease.Store(released.Load())
		return f.run(tool, args, w)
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "install", "foo"}); rv != 0 {
		t.Fatalf("status %d: %s", rv, errb.String())
	}
	<-done
	if !ranAfterRelease.Load() || len(f.calls) != 1 || !strings.Contains(errb.String(), "another slxbps is changing the packages; waiting") {
		t.Fatalf("ran after the release: %v; ran %q; stderr %q", ranAfterRelease.Load(), f.calls, errb.String())
	}
	// Free again: no waiting, nothing said, --no-history included.
	for _, line := range []string{"-y install foo", "--no-history -y remove foo"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || stderr != "" {
			t.Fatalf("%s: status %d, stderr %q", line, rv, stderr)
		}
	}
	// And it is free while nothing runs: this would fail otherwise.
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("the lock was left held: %v", err)
	}
}
