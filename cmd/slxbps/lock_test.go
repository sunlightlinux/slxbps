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

// whileLocked holds the lock of the root r as another slxbps would,
// makes a change after a while and lets the lock go.
func whileLocked(t *testing.T, r string, change func()) (wait func()) {
	t.Helper()
	path := filepath.Join(r, "var/db/slxbps/lock")
	os.MkdirAll(filepath.Dir(path), 0o755)
	held, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	fd := int(held.Fd())
	if err := syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(200 * time.Millisecond)
		change()
		held.Close()
	}()
	return func() { <-done }
}

// What changes the packages or the record starts from the state as
// it is once the lock is had, not as it was when the command began
// and another slxbps was still at work.
func TestStateIsReadUnderTheLock(t *testing.T) {
	// Going back: the other one installed b meanwhile, and the state
	// of operation 1 is without it.
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	for _, how := range []string{"--takeback=1", "--undo"} {
		setPkgdb(t, r, "a-1.0_1")
		wait := whileLocked(t, r, func() { setPkgdb(t, r, "a-1.0_1", "b-1.0_1") })
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "-y", "--no-history", "history", how)
		wait()
		if rv != 0 || len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "xbps-remove ") || !strings.HasSuffix(f.calls[0], " b") {
			t.Errorf("%s: status %d, ran %q, stderr %q", how, rv, f.calls, stderr)
		}
	}
	// A snapshot is of what the other one left.
	r = root(t, "a-1.0_1")
	wait := whileLocked(t, r, func() { setPkgdb(t, r, "a-1.0_1", "b-1.0_1") })
	out, _, _ := slx(t, &fake{}, "-r", r, "history", "-s")
	wait()
	if !strings.Contains(out, "operation 1: 2 packages") {
		t.Errorf("snapshot: %q", out)
	}
	// Cleaning: the other one installed c from a file and kept it.
	r = root(t, "a-1.0_1")
	kept := filepath.Join(r, "var/db/slxbps/files/c-1_1.noarch.xbps")
	os.MkdirAll(filepath.Dir(kept), 0o755)
	os.WriteFile(kept, []byte("package"), 0o644)
	wait = whileLocked(t, r, func() { setPkgdb(t, r, "a-1.0_1", "c-1_1") })
	out, stderr, rv := slx(t, &fake{}, "-r", r, "delete-cache")
	wait()
	if rv != 0 || !exists(kept) {
		t.Errorf("delete-cache: status %d, kept %v: %q %q", rv, exists(kept), out, stderr)
	}
}

// saysWaiting is a standard error that tells when the command waits.
type saysWaiting struct{ waits chan bool }

func (s saysWaiting) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "waiting for it") {
		s.waits <- true
	}
	return len(p), nil
}

// A change of the repositories reads a file and writes it again: two
// at once would each undo the other's, so the second waits.
func TestRepoChangeWaits(t *testing.T) {
	r := root(t)
	file := filepath.Join(r, "etc/xbps.d/50-repository-x.conf")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("repository=/srv/a\nrepository=/srv/b\n"), 0o644)
	first := &env{stdout: io.Discard, stderr: io.Discard}
	unlock, _ := first.lock(r)
	if !first.lockHeld {
		t.Skip("no locks here")
	}
	waits, done := make(chan bool, 1), make(chan int, 1)
	go func() {
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: saysWaiting{waits}, run: (&fake{}).run}
		done <- dispatch(e, []string{"-r", r, "disable-repo", "x"})
	}()
	select {
	case <-waits:
	case rv := <-done:
		unlock()
		t.Fatalf("disable-repo went on with the lock held by another: status %d", rv)
	}
	// What the first one writes before it ends is there for the second.
	os.WriteFile(file, []byte("repository=/srv/a\n#slxbps-disabled repository=/srv/b\n"), 0o644)
	unlock()
	if rv := <-done; rv != exitOK {
		t.Fatalf("status %d", rv)
	}
	if b, _ := os.ReadFile(file); string(b) != "#slxbps-disabled repository=/srv/a\n#slxbps-disabled repository=/srv/b\n" {
		t.Errorf("a change was lost: %q", b)
	}
}

// A downgrade too: the other slxbps removed the package meanwhile, and
// what is not installed is not put back at an older version.
func TestDowngradeReadsTheStateUnderTheLock(t *testing.T) {
	r := versionsRoot(t)
	wait := whileLocked(t, r, func() { setPkgdb(t, r, "c-1_1") })
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: noRepos(f)}
	rv := dispatch(e, []string{"-r", r, "-y", "downgrade", "a"})
	wait()
	if rv != int(syscall.ENOENT) || len(f.calls) != 0 || !strings.Contains(errb.String(), "a is not installed") {
		t.Errorf("status %d, ran %q, stderr %q", rv, f.calls, errb.String())
	}
}

// With -r DIR and DIR/var a link out of DIR, a change of the
// repositories, which writes under DIR/etc alone, makes no lock in the
// directory the link leads to.
func TestRepoChangeLockStaysInRoot(t *testing.T) {
	r, host := root(t), t.TempDir()
	if err := os.Rename(filepath.Join(r, "var"), filepath.Join(r, "var.real")); err != nil {
		t.Fatal(err)
	}
	os.Symlink(host, filepath.Join(r, "var"))
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "add-repo", "x", "/srv/x"); rv != exitOK {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	if ents, _ := os.ReadDir(host); len(ents) != 0 {
		t.Errorf("made out of the root directory: %v", ents)
	}
	// Through a link that stays in DIR the lock is taken as ever.
	os.Remove(filepath.Join(r, "var"))
	os.Symlink("var.real", filepath.Join(r, "var"))
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "add-repo", "y", "/srv/y"); rv != exitOK {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	if _, err := os.Stat(filepath.Join(r, "var.real", "db/slxbps/lock")); err != nil {
		t.Errorf("no lock through a link within the root directory: %v", err)
	}
}

// Where the lock cannot be taken and the operation could still change
// the packages, it is not run as if there were no lock: it stops and
// says why. Somebody who is not root and may not write the file goes
// on, as do the commands that take no lock.
func TestLockThatCannotBeTaken(t *testing.T) {
	oldRoot := asRoot
	t.Cleanup(func() { asRoot = oldRoot })
	change := [][]string{
		{"-y", "install", "foo"}, {"--no-history", "-y", "remove", "a"}, {"hold", "a"},
		{"history", "--snapshot"}, {"-y", "delete-cache"}, {"repack", "a"}, {"disable-repo", "x"},
	}

	// The file is a symbolic link: it is not followed. (Root is told
	// of a link another user made before any command runs, see
	// TestStateLinks; a link of root's own is met in the front-end
	// suite, which runs as root.)
	asRoot = func() bool { return false }
	for _, line := range change {
		r := root(t, "a-1.0_1")
		lock, aim := filepath.Join(r, lockPath), filepath.Join(r, "elsewhere")
		os.MkdirAll(filepath.Dir(lock), 0o755)
		if err := os.Symlink(aim, lock); err != nil {
			t.Fatal(err)
		}
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, line...)...)
		if rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, lock+" is a symbolic link") || exists(aim) {
			t.Errorf("%q through a link: status %d, ran %q, stderr %q, made the file: %v", line, rv, f.calls, stderr, exists(aim))
		}
		// What takes no lock is not stopped by it.
		for _, read := range []string{"-n install foo", "list-installed", "history"} {
			if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(read)...)...); rv != 0 {
				t.Errorf("%s: status %d: %s", read, rv, stderr)
			}
		}
	}
	if os.Geteuid() == 0 {
		return
	}

	// A directory the file cannot be made in.
	for _, isRoot := range []bool{false, true} {
		asRoot = func() bool { return isRoot }
		r := root(t, "a-1.0_1")
		dir := filepath.Dir(filepath.Join(r, lockPath))
		os.MkdirAll(dir, 0o755)
		os.Chmod(dir, 0o555)
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "--no-history", "-y", "install", "foo")
		if isRoot && (rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "cannot take the lock of the root directory") || !strings.Contains(stderr, "permission denied")) {
			t.Errorf("as root: status %d, ran %q, stderr %q", rv, f.calls, stderr)
		}
		if !isRoot && (rv != 0 || len(f.calls) != 1 || stderr != "") {
			t.Errorf("as a user: status %d, ran %q, stderr %q", rv, f.calls, stderr)
		}
	}
}

// A root directory that does not exist yet is made by add-repo: the
// lock is taken in it as in one that is there, so that the first two
// runs at once do not both write the file.
func TestRepoChangeLocksInNewRoot(t *testing.T) {
	r := filepath.Join(t.TempDir(), "new/root")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "add-repo", "x", "/srv/x"); rv != exitOK {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	if _, err := os.Stat(filepath.Join(r, lockPath)); err != nil {
		t.Errorf("add-repo in a new root directory took no lock: %v", err)
	}
	for path, want := range map[string]string{"/": "/", "/nowhere-e2/b": "/nowhere-e2/b"} {
		if got, err := realWay(path); err != nil || got != want {
			t.Errorf("realWay(%q) = %q, %v", path, got, err)
		}
	}
}

// Whoever may read the lock file may lock it: flock asks for no more
// than a descriptor, read-only too. Readable by all, any user could
// have root's slxbps wait for ever; so it is its owner's alone, and one
// made readable by a version before is closed by the next operation.
func TestLockIsNotForOtherUsers(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o022))
	r := root(t, "a-1.0_1")
	path := filepath.Join(r, lockPath)
	for _, before := range []string{"", "made by a version before"} {
		if before != "" {
			os.Chmod(path, 0o644)
		}
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "install", "foo"); rv != 0 {
			t.Fatalf("status %d: %s", rv, stderr)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		// Another user, not in the group either, opens it when the
		// mode lets others read; this test, the owner, does it then in
		// that user's place.
		if fi.Mode().Perm()&0o044 == 0 {
			continue
		}
		held, err := os.OpenFile(path, os.O_RDONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		waits, done := make(chan bool, 1), make(chan int, 1)
		go func() {
			e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: saysWaiting{waits}, run: (&fake{}).run}
			done <- dispatch(e, []string{"-r", r, "-y", "install", "foo"})
		}()
		select {
		case <-waits:
			t.Errorf("lock file %v %s: a user who can only read it has slxbps wait", fi.Mode(), before)
			held.Close()
			<-done
		case <-done:
			held.Close()
		}
	}
	// A second name of the file is another file's name: its mode is not
	// slxbps's to change.
	other := filepath.Join(r, "other")
	os.Remove(path)
	os.WriteFile(other, nil, 0o644)
	if err := os.Link(other, path); err != nil {
		t.Skip(err)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "install", "foo"); rv != 0 {
		t.Fatalf("status %d: %s", rv, stderr)
	}
	if fi, _ := os.Stat(other); fi.Mode().Perm() != 0o644 {
		t.Errorf("a file linked to as the lock is now %v", fi.Mode())
	}
}
