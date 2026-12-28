package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/statefile"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// setMode sets a mark of installed packages, or takes one off: mode is
// one of the modes of xbps-pkgdb -m. Without a name there is nothing to
// do, and the tool, which would call that a usage error, is not run.
//
// Its status 0 is not taken for the mark: xbps-pkgdb, the C one and the
// Go one, ends with it when the database could not be written, on a full
// disk, and says nothing. The marks are read again.
func (e *env) setMode(mode string, names []string) int {
	if len(names) == 0 {
		return exitOK
	}
	if rv := e.run("xbps-pkgdb", append(e.toolArgs("xbps-pkgdb", "-m", mode, "--"), names...), nil); rv != 0 {
		return rv
	}
	return modeSet(e, mode, names)
}

// restoreMode is setMode for a mark that is put back as it was: also when
// a signal has ended the tool before.
func (e *env) restoreMode(mode string, names []string) int {
	defer restoreMarks()()
	return e.setMode(mode, names)
}

// modeSet is readMarks, which looks whether the packages are marked as setMode was to mark
// them, and says which are not. The tests that have a stand-in for
// xbps-pkgdb, which marks nothing, replace it.
var modeSet = readMarks

func readMarks(e *env, mode string, names []string) int {
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	var not []string
	for _, n := range names {
		// (By name, pattern or what it provides, as the tool finds it,
		// whose status says when there is none.)
		if d := h.PkgdbGetPkg(n); d != nil && !modeIs(d, mode) {
			not = append(not, n)
		}
	}
	if len(not) == 0 {
		return exitOK
	}
	e.errorf("xbps-pkgdb -m %s changed nothing for %s: %s was not written (is the disk full?)",
		mode, strings.Join(not, " "), filepath.Join(h.Metadir, xbps.PkgdbFile))
	return exitFailure
}

// modeIs says whether an installed package has the mark that a mode of
// xbps-pkgdb sets, or has it no more.
func modeIs(d *plist.Dict, mode string) bool {
	key, want := mode, true
	switch mode {
	case "auto", "manual":
		key, want = "automatic-install", mode == "auto"
	case "unhold", "repounlock":
		key, want = strings.Replace(mode, "un", "", 1), false
	}
	set, _ := d.GetBool(key)
	return set == want
}

// recordedMode is setMode as a command of its own. It changes the
// package database, and is recorded as an operation of the kind given.
func (e *env) recordedMode(kind, mode string, names []string) int {
	return e.recorded(kind, func() int { return e.setMode(mode, names) })
}

// holdFor puts the installed packages named on hold, those that are
// not already, and returns what releases them again. A name that is
// not an installed package is an error before anything is held.
func holdFor(e *env, names []string) (release func() int, rv int) {
	release = func() int { return exitOK }
	if len(names) == 0 {
		return release, exitOK
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return release, exitFailure
	}
	var held []string
	for _, n := range names {
		p, ok := cur[n]
		if !ok {
			return release, e.excludesNoPackage(n)
		}
		if !p.Hold {
			held = append(held, n)
		}
	}
	if len(held) == 0 {
		return release, exitOK
	}
	// Written down first: a run that is killed before it releases
	// them leaves the note, and the next operation releases them.
	// A note that is there has names an earlier run could not
	// release: they stay in it.
	note, left := "", []string(nil)
	if h, err := e.handle(); err == nil {
		note = filepath.Join(h.Rootdir, heldNotePath)
		left = notedNames(note)
		if err := writeNote(note, append(append([]string{}, left...), held...)); err != nil {
			e.errorf("upgrade: exclude: %v; nothing was changed", err)
			return release, exitFailure
		}
	}
	unhold := func() int {
		rv := e.restoreMode("unhold", held)
		if rv == 0 && note != "" {
			e.settleNote(note, left)
		}
		return rv
	}
	if rv := e.setMode("hold", held); rv != 0 {
		// Some may be on hold now.
		unhold()
		return release, rv
	}
	return func() int {
		rv := unhold()
		if rv != 0 {
			e.errorf("these packages are still on hold, from an exclude: %s\n\"slxbps unhold\" releases them.", strings.Join(held, " "))
		}
		return rv
	}, exitOK
}

// excludesNoPackage says that a name of --exclude is no installed
// package, and returns the status for it.
func (e *env) excludesNoPackage(name string) int {
	e.errorf("%s: --exclude %s: no such installed package; nothing was changed", e.name, name)
	e.didYouMean([]string{name}, true)
	return int(syscall.ENOENT)
}

// heldNotePath is, under the root directory, the list of the packages
// an "upgrade --exclude" has put on hold and not yet released.
const heldNotePath = statePath + "/held-for-upgrade"

// releaseLeftHeld releases the packages that an upgrade --exclude put
// on hold and, having been killed, never released. The caller holds
// the lock, so no such upgrade is running.
func (e *env) releaseLeftHeld(rootdir string) {
	note := filepath.Join(rootdir, heldNotePath)
	if _, err := os.Lstat(note); err != nil {
		return
	}
	names := notedNames(note)
	cur, _, err := e.snapshot()
	if err != nil {
		return
	}
	// One at a time: xbps-pkgdb stops at the first name it cannot
	// mark, and a package removed since has no hold to release.
	var released, left []string
	for _, n := range names {
		if _, ok := cur[n]; !ok {
			continue
		}
		if len(released)+len(left) == 0 {
			e.errorf("releasing the packages an interrupted upgrade with an exclude left on hold: %s", strings.Join(names, " "))
		}
		if rv := e.restoreMode("unhold", []string{n}); rv != 0 {
			left = append(left, n)
		} else {
			released = append(released, n)
		}
	}
	if len(left) > 0 {
		e.errorf("these packages are still on hold, from an exclude: %s\n\"slxbps unhold\" releases them.", strings.Join(left, " "))
	}
	e.settleNote(note, left)
}

// liftedNotes are, under the root directory, the lists of the packages
// whose hold and whose repository lock a command has taken off for its
// run and not yet put back: a way back of the history, a downgrade, a
// check that installs again. mode is the xbps-pkgdb mode that puts the
// mark back.
var liftedNotes = [2]struct{ mode, path, what string }{
	{"hold", statePath + "/hold-lifted", "hold"},
	{"repolock", statePath + "/repolock-lifted", "repository lock"},
}

// liftMarks takes the hold off the packages held and the repository
// lock off those locked, for the runs of the tools that XBPS would
// refuse otherwise. The names are written down first, as holdFor
// writes its own: a slxbps that is killed before it puts the marks
// back (a signal it cannot catch, no memory, no power) leaves the
// notes, and the next operation puts them back. putBack sets the marks
// again; done says they need not be, the command having set those it
// was going to.
func liftMarks(e *env, rootdir string, held, locked []string) (putBack func() (hrv, lrv int), done func(), rv int) {
	names := [2][]string{held, locked}
	var notes [2]string
	var left [2][]string
	clear := func(i int) {
		if len(names[i]) > 0 {
			e.settleNote(notes[i], left[i])
		}
	}
	done = func() { clear(0); clear(1) }
	putBack = func() (int, int) {
		var rvs [2]int
		for i, m := range liftedNotes {
			if rvs[i] = e.restoreMode(m.mode, names[i]); rvs[i] == 0 {
				clear(i)
			}
		}
		return rvs[0], rvs[1]
	}
	for i, m := range liftedNotes {
		notes[i] = filepath.Join(rootdir, m.path)
		if len(names[i]) == 0 {
			continue
		}
		// A note that is there has names an earlier run could not
		// mark again: they stay in it.
		left[i] = notedNames(notes[i])
		if err := writeNote(notes[i], append(append([]string{}, left[i]...), names[i]...)); err != nil {
			e.errorf("%v; nothing was changed", err)
			if i > 0 {
				clear(0)
			}
			return putBack, done, exitFailure
		}
	}
	if rv := e.setMode("unhold", held); rv != 0 {
		// Some may be off now; no lock was touched.
		if e.restoreMode("hold", held) == 0 {
			clear(0)
		}
		clear(1)
		return putBack, done, rv
	}
	if rv := e.setMode("repounlock", locked); rv != 0 {
		putBack()
		return putBack, done, rv
	}
	return putBack, done, exitOK
}

// putBackLifted sets the marks again that a command took off for its
// run and, having been killed, never put back: see liftMarks. The
// caller holds the lock, so no such command is running.
func (e *env) putBackLifted(rootdir string) {
	for _, m := range liftedNotes {
		note := filepath.Join(rootdir, m.path)
		if _, err := os.Lstat(note); err != nil {
			continue
		}
		cur, _, err := e.snapshot()
		if err != nil {
			return
		}
		// A package removed since has no mark to get back.
		var names, left []string
		for _, n := range notedNames(note) {
			if _, ok := cur[n]; ok {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			e.errorf("putting back the %s that an interrupted slxbps had taken off for its run: %s", m.what, strings.Join(names, " "))
		}
		// One at a time, as the held are released.
		for _, n := range names {
			if rv := e.restoreMode(m.mode, []string{n}); rv != 0 {
				left = append(left, n)
			}
		}
		if len(left) > 0 {
			e.errorf("these packages are still without their %s: %s\n\"xbps-pkgdb -m %s\" sets it.", m.what, strings.Join(left, " "), m.mode)
		}
		e.settleNote(note, left)
	}
}

// noteUnsettled remembers, when an interrupted slxbps left a note, the
// packages as it left them: the marks that are put right are no change of
// somebody's, and the operation it was is still the last one.
func (e *env) noteUnsettled(rootdir string) {
	for _, p := range []string{heldNotePath, liftedNotes[0].path, liftedNotes[1].path, marksNotePath} {
		if _, err := os.Lstat(filepath.Join(rootdir, p)); err == nil {
			e.unsettled, _, _ = e.snapshot()
			return
		}
	}
}

// marksNotePath is, under the root directory, the list of the marks that
// the packages a way back installs are to have: a line for each, its
// pkgver and which of automatic, hold and repolock. They are set after
// the last step, and a slxbps that is killed before leaves the note.
const marksNotePath = statePath + "/marks-to-set"

// noteMarks writes down the marks target has for those of pkgvers that
// are not installed in that version in cur.
func noteMarks(rootdir string, cur, target history.State, pkgvers []string) error {
	var lines []string
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		if t, ok := target[name]; ok && cur[name].Pkgver != pkgver {
			line := pkgver
			for _, m := range []struct {
				on   bool
				word string
			}{{t.Auto, "automatic"}, {t.Hold, "hold"}, {t.Repolock, "repolock"}} {
				if m.on {
					line += " " + m.word
				}
			}
			lines = append(lines, line)
		}
	}
	return writeNote(filepath.Join(rootdir, marksNotePath), lines)
}

// setNotedMarks gives the packages that an interrupted way back had
// installed the marks they were to have. One that is not at the version
// noted was not got to, or was changed since, and is left. The caller
// holds the lock, so no such command is running.
func (e *env) setNotedMarks(rootdir string) {
	note := filepath.Join(rootdir, marksNotePath)
	if _, err := os.Lstat(note); err != nil {
		return
	}
	cur, _, err := e.snapshot()
	if err != nil {
		return
	}
	data, _ := statefile.Read(note, maxNote)
	is, want := history.State{}, history.State{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !plainName(f[0]) {
			continue
		}
		name, ok := xbps.PkgName(f[0])
		p, there := cur[name]
		if !ok || !there || p.Pkgver != f[0] {
			continue
		}
		is[name] = p
		p.Auto, p.Hold, p.Repolock = slices.Contains(f, "automatic"), slices.Contains(f, "hold"), slices.Contains(f, "repolock")
		want[name] = p
	}
	if c := history.Diff(is, want); len(c.Marked) > 0 {
		var names []string
		for _, ch := range c.Marked {
			names = append(names, ch.Name)
		}
		e.errorf("setting the marks that an interrupted slxbps was to set: %s", strings.Join(names, " "))
		modes := history.MakePlan(is, want).Modes
		for _, m := range modeOrder {
			if rv := e.restoreMode(m, modes[m]); rv != 0 {
				// The note stays for the next operation.
				e.errorf("setting the marks failed with %d; the next operation tries again", rv)
				return
			}
		}
	}
	e.settleNote(note, nil)
}

// maxNote is the most that is read of a note: a name a line, and never
// more of them than there are packages.
const maxNote = 16 << 20

// notedNames reads the note of held packages: the names in it that
// are package names. The file is slxbps's own; all the same, what
// goes from it to a tool is a name.
func notedNames(note string) []string {
	data, _ := statefile.Read(note, maxNote)
	var names []string
	for _, n := range strings.Fields(string(data)) {
		if plainName(n) {
			names = append(names, n)
		}
	}
	return names
}

// writeNote leaves names in the note, or no note when there are none.
func writeNote(note string, names []string) error {
	if len(names) == 0 {
		// The marks are as they should be: after a power loss the note
		// must not be there again, to change them once more.
		if err := os.Remove(note); err == nil {
			syncDir(filepath.Dir(note))
		} else if !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	// Not through a link: under a root directory another user may
	// write, it could point at any file root has.
	if fi, err := os.Lstat(note); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is no regular file", note)
	}
	// The note that is there stays until the new one is whole and on
	// the disk: the names in it are of packages whose marks an earlier
	// run could not set, and on a full disk nothing would be left of
	// them. The mark is changed next, and the note is for the run that
	// a power loss ends.
	tmp, err := os.CreateTemp(filepath.Dir(note), noteTemp+"*")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(strings.Join(names, "\n") + "\n")
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), note)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	syncDir(filepath.Dir(note))
	return nil
}

// noteTemp begins the name of a note that is being written. What a run
// that was killed left goes when the lock is taken (lockForChange), and
// not here: without the lock, it may be another's that is written now.
const noteTemp = ".note-"

// syncDir is replaced by the tests.
var syncDir = statefile.SyncDir

// settleNote leaves in the note the names that are still to be done,
// after a run. One that cannot be written is said: with the names of
// this run in it, the next operation would change marks that may have
// been set since on purpose.
func (e *env) settleNote(note string, left []string) {
	if err := writeNote(note, left); err != nil {
		e.errorf("%v\nThe next operation will change the marks of the packages in %s again; remove the file to prevent it.", err, note)
	}
}
