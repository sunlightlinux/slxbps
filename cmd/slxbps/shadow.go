package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/cproc"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// asIfHeld has the tools and this command look, until back is called, at
// a system that is this one with the packages named on hold: what an
// upgrade that leaves them out would do is then what a dry run says,
// with nothing changed. XBPS knows no other way to leave a package at
// its version than its mark in the package database.
//
// That system is a directory with a package database of its own and
// links to all else a dry run reads: the indexes and the lists of files
// beside the database, and /usr with its xbps.d. The configuration and
// the cache are named to the tools where they are.
func (e *env) asIfHeld(names []string) (back func(), rv int) {
	back = func() {}
	if len(names) == 0 {
		return back, exitOK
	}
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return back, exitFailure
	}
	root, remove, err := guarded(func() (string, error) { return shadowRoot(h, names) })
	if err != nil {
		remove()
		e.errorf("%v", err)
		return back, exitFailure
	}
	// What is asked of the repositories there is not of the handle of
	// this system, nor the other way round.
	opts, repos := e.opts, e.repos
	e.repos = nil
	e.opts = options{}
	for k, v := range opts {
		e.opts[k] = v
	}
	e.opts["rootdir"], e.opts["config"], e.opts["cachedir"] = []string{root}, []string{h.Confdir}, []string{h.Cachedir}
	back = func() {
		e.opts, e.repos = opts, repos
		remove()
	}
	// A "rootdir" in the configuration goes before the option: the
	// tools would then look at the system itself.
	if s, err := e.handle(); err != nil || s.Rootdir != root {
		back()
		e.errorf("the configuration names the root directory: what an upgrade without some packages would do cannot be shown there")
		return func() {}, exitFailure
	}
	return back, exitOK
}

// tempDir makes a new directory, for this run, where temporary files go:
// in $TMPDIR, or else /tmp.
func tempDir(pattern string) (string, error) { return tempDirIn(os.TempDir(), pattern) }

// tempDirIn makes a new directory in dir. Root makes none where another
// user could put something else in its place while root writes there: in
// a TMPDIR that came with the environment of a user, say. In /tmp, with
// its sticky bit, nobody can.
func tempDirIn(dir, pattern string) (string, error) {
	if asRoot() {
		real, err := rootsPath(dir)
		if err != nil {
			return "", fmt.Errorf("no temporary directory is made in %s: %w; TMPDIR names another place for it", dir, err)
		}
		dir = real
	}
	return os.MkdirTemp(dir, pattern)
}

// dieBy ends this command by a signal, as it would have without a
// handler; tests replace it.
var dieBy = cproc.DieBySignal

// guarded has make make a directory, and gives it with what removes it.
// A signal that would end this command in between removes it first. While
// a tool runs the signal is the tool's, as runTool has it, and this
// command goes on to its end and removes it there.
func guarded(create func() (string, error)) (dir string, remove func(), err error) {
	sigs, done := make(chan os.Signal, 4), make(chan struct{})
	notifyStop(sigs)
	// Held while the directory is made or removed: what is half made
	// is removed when it is whole.
	var mu sync.Mutex
	gone := func() {
		mu.Lock()
		defer mu.Unlock()
		if dir != "" {
			os.RemoveAll(dir)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	go func() {
		for {
			select {
			case s := <-sigs:
				if toolsRunning.Load() == 0 {
					gone()
					dieBy(s.(syscall.Signal))
				}
			case <-done:
				return
			}
		}
	}()
	remove = sync.OnceFunc(func() {
		leaveStop(sigs)
		close(done)
		gone()
	})
	dir, err = create()
	return dir, remove, err
}

// shadowPrefix begins the names of those directories, as runName has them.
const shadowPrefix = "slxbps-dry-run-"

// removeLeft removes from dir, where one was just made, the directories
// named with prefix, as runName has it, that a run killed outright
// (SIGKILL, a power cut) left: directories of this user, of a process
// that is no longer there, a day old at the least. The process may be
// one of a container that shares dir, which cannot be seen from here; no
// dry run takes a day, nor does an installation of package files or the
// reading of an index.
func removeLeft(dir, prefix string) {
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		if !strings.HasPrefix(de.Name(), prefix) || !de.IsDir() {
			continue
		}
		fi, err := de.Info()
		if err != nil || time.Since(fi.ModTime()) < 24*time.Hour {
			continue
		}
		if isOurs(fi) && runGone(de.Name(), prefix) {
			os.RemoveAll(filepath.Join(dir, de.Name()))
		}
	}
}

// isOurs says whether a file is this user's.
func isOurs(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// shadowRoot makes the directory of asIfHeld, and returns it when it was
// made, with an error or none.
func shadowRoot(h *xbps.Handle, names []string) (root string, err error) {
	// On the disk of the system where that can be: XBPS asks how much
	// room there is where the root directory is.
	name := runName(shadowPrefix)
	if root, err = tempDirIn(filepath.Join(h.Rootdir, "var/tmp"), name); err != nil {
		if root, err = tempDir(name); err != nil {
			return "", err
		}
	}
	removeLeft(filepath.Dir(root), shadowPrefix)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	meta := filepath.Join(root, "var/db/xbps")
	if err := os.MkdirAll(meta, 0o700); err != nil {
		return root, err
	}
	ents, err := os.ReadDir(h.Metadir)
	if err != nil && !os.IsNotExist(err) {
		return root, err
	}
	for _, de := range ents {
		// (The lock is of the database beside it: what took it here
		// would hold up the system.)
		if de.Name() == xbps.PkgdbFile || de.Name() == "lock" {
			continue
		}
		if err := os.Symlink(filepath.Join(h.Metadir, de.Name()), filepath.Join(meta, de.Name())); err != nil {
			return root, err
		}
	}
	if err := os.Symlink(filepath.Join(h.Rootdir, "usr"), filepath.Join(root, "usr")); err != nil {
		return root, err
	}
	db := h.Pkgdb()
	if db == nil {
		return root, fmt.Errorf("cannot read the package database")
	}
	db = db.Copy()
	for _, n := range names {
		if d, ok := db.Get(n).(*plist.Dict); ok {
			d = d.Copy()
			d.SetBool("hold", true)
			db.Set(n, d)
		}
	}
	return root, plist.WriteFile(filepath.Join(meta, xbps.PkgdbFile), db)
}

// excluded are the installed packages that --exclude names and those
// that match a line of the files of --exclude-from. A name that is no
// installed package is an error.
func (e *env) excluded() (names []string, rv int) {
	names = append(names, e.opts["exclude"]...)
	var patterns []string
	for _, file := range e.opts["exclude-from"] {
		p, err := readExcludes(file)
		if err != nil {
			e.errorf("%s: --exclude-from: %v; nothing was changed", e.name, err)
			return nil, exitFailure
		}
		patterns = append(patterns, p...)
	}
	if len(names)+len(patterns) == 0 {
		return nil, exitOK
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	for _, n := range names {
		if _, ok := cur[n]; !ok {
			return nil, e.excludesNoPackage(n)
		}
	}
	return append(names, matching(cur, patterns, names)...), exitOK
}
