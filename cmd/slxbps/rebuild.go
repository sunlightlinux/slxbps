package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/statefile"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// pkgdbCopyPath is, under the root directory, the package database as
// it was after the last operation of slxbps, byte for byte. XBPS has
// what is installed, at which version, from where and with which marks
// in that one file, and in no other: once it is gone or cut short,
// nothing on the disk says it again.
const pkgdbCopyPath = statePath + "/pkgdb.plist"

// pkgdbBrokenPath has what stood in place of the database when
// rebuild-db replaced it; with ".1", ".2" and so on after it when there
// is one of an earlier time.
const pkgdbBrokenPath = statePath + "/pkgdb.broken"

// maxPkgdb is the most that is read of the copy: the database of a
// system of 3000 packages has 10 MB.
const maxPkgdb = 256 << 20

// registerAgain says what brings the package database and the disk
// together for a package on which they disagree.
const registerAgain = "\"slxbps install --force PACKAGE\" registers a package again, and \"slxbps remove PACKAGE\" lets go of one that is no longer there"

func init() {
	register(&command{
		dry:  true,
		name: "rebuild-db", alias: "rdb", group: "Maintenance",
		summary: "Put back a package database that is lost or damaged",
		long: "XBPS has what is installed in one file, var/db/xbps/pkgdb-0.38.plist, and\n" +
			"nothing on the disk says it again. slxbps keeps a copy of it after each\n" +
			"operation that changes the packages. When the database is missing or\n" +
			"cannot be read, this puts the copy back, after a question.\n" +
			"\n" +
			"The copy is held against the lists of files that XBPS keeps of each\n" +
			"package beside the database. Where they disagree, xbps-install or\n" +
			"xbps-remove ran since without slxbps: the packages are named and nothing\n" +
			"is changed, but with --force; \"install --force\" then has XBPS register\n" +
			"such a package again. Nothing is made up: without a copy the database\n" +
			"cannot be rebuilt.\n" +
			"\n" +
			"A database that can be read is left as it is, and held against those\n" +
			"lists. \"check\" checks the packages themselves.",
		flags: []flag{
			{"force", 'f', "", "Put the copy back though the files of some packages disagree with it"},
		},
		run: runRebuildDB,
	})
}

// readPkgdb reads a package database as the library does (PkgdbInit),
// and says why the tools cannot: what they read, whatever they make of
// it, is a database.
func readPkgdb(data []byte) (*plist.Dict, error) {
	db, err := plist.InternalizeDict(data)
	if err != nil {
		return nil, err
	}
	for _, name := range db.Keys() {
		if strings.HasPrefix(name, "_XBPS_") {
			continue
		}
		pkgver, has := db.GetDict(name).GetString("pkgver")
		if _, ok := xbps.PkgName(pkgver); has && !ok {
			return nil, fmt.Errorf("%q, of the entry %q, is no version of a package", pkgver, name)
		}
	}
	return db, nil
}

// packagesOf counts the packages of a package database.
func packagesOf(db *plist.Dict) int {
	n := 0
	xbps.DictForeach(db, func(*plist.Dict, string, *bool) int { n++; return 0 })
	return n
}

// listsDiffer holds a package database against the lists of files in
// the directory it is in. changed are the packages whose list is not
// the one the database has the hash of, gone those whose list is not
// there, more those with a list that the database does not have.
func listsDiffer(db *plist.Dict, metadir string) (changed, gone, more []string, err error) {
	ents, err := os.ReadDir(metadir)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, de := range ents {
		if name, ok := listedPackage(de.Name()); ok && db.GetDict(name) == nil {
			more = append(more, name)
		}
	}
	xbps.DictForeach(db, func(d *plist.Dict, name string, _ *bool) int {
		want := d.Str("metafile-sha256")
		if want == "" {
			return 0
		}
		switch sum, err := xbps.FileSHA256(filepath.Join(metadir, "."+name+"-files.plist")); {
		case errors.Is(err, fs.ErrNotExist):
			gone = append(gone, name)
		case err != nil || !strings.EqualFold(sum, want):
			changed = append(changed, name)
		}
		return 0
	})
	sort.Strings(changed)
	sort.Strings(gone)
	sort.Strings(more)
	return changed, gone, more, nil
}

// listedPackage is the package that a file of the metadir is the list
// of files of, ".NAME-files.plist".
func listedPackage(file string) (string, bool) {
	name, ok := strings.CutPrefix(file, ".")
	if !ok {
		return "", false
	}
	name, ok = strings.CutSuffix(name, "-files.plist")
	return name, ok && plainName(name)
}

// sayDiffer names the packages of listsDiffer, on standard error.
func (e *env) sayDiffer(what string, changed, gone, more []string) {
	for _, l := range []struct {
		names []string
		says  string
	}{
		{changed, "is not of the version or build on the disk for"},
		{gone, "has packages whose list of files is gone"},
		{more, "lacks packages whose list of files is on the disk"},
	} {
		if len(l.names) > 0 {
			e.errorf("%s %s:\n  %s", what, l.says, strings.Join(l.names, "\n  "))
		}
	}
}

func runRebuildDB(e *env, _ []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if !e.opts.has("dry-run") {
		if rv := e.writable(h.Metadir); rv != exitOK {
			return rv
		}
		unlock, rv := e.lock(h.Rootdir)
		if rv != exitOK {
			return rv
		}
		defer unlock()
		// And no tool writes the database from here on.
		if h.PkgdbLock() != nil {
			return exitFailure
		}
		defer h.PkgdbUnlock()
	}
	path := filepath.Join(h.Metadir, xbps.PkgdbFile)
	broken, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		// Not a database that is damaged: a disk that is, or the
		// rights of this user.
		e.errorf("cannot read the package database: %v", err)
		return exitFailure
	}
	if !missing {
		db, err := readPkgdb(broken)
		if err == nil {
			return e.pkgdbIsThere(db, h.Metadir)
		}
		e.printf("The package database cannot be read (%v).\n", err)
	} else {
		e.printf("The package database is missing (%s).\n", path)
	}

	copied := filepath.Join(h.Rootdir, pkgdbCopyPath)
	data, err := statefile.Read(copied, maxPkgdb)
	if errors.Is(err, fs.ErrNotExist) {
		e.errorf("there is no copy of it: slxbps keeps one, %s, when it changes the packages\nWithout one it cannot be rebuilt. Nothing was changed.", copied)
		return exitFailure
	}
	var db *plist.Dict
	if err == nil {
		db, err = readPkgdb(data)
	}
	if err != nil {
		e.errorf("the copy of it cannot be read either: %v\nNothing was changed.", err)
		return exitFailure
	}
	when := ""
	if fi, err := os.Stat(copied); err == nil {
		when = " of " + fi.ModTime().Local().Format("2006-01-02 15:04")
	}
	e.printf("There is a copy%s, with %s.\n", when, plural(packagesOf(db), "package"))
	changed, gone, more, err := listsDiffer(db, h.Metadir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.errorf("%v", err)
		return exitFailure
	}
	differ := len(changed)+len(gone)+len(more) > 0
	if differ {
		e.sayDiffer("the copy", changed, gone, more)
		if !e.opts.has("force") {
			e.errorf("the packages were changed since the copy was made. With --force it is put back all the same;\n%s.\nNothing was changed.", registerAgain)
			return exitFailure
		}
	} else {
		e.printf("It agrees with the lists of files on the disk.\n")
	}
	if e.opts.has("dry-run") {
		e.printf("Nothing was changed.\n")
		return exitOK
	}
	if !confirm(e, "Do you want to put the copy back?") {
		e.printf("Nothing was changed.\n")
		return exitOK
	}
	if !missing {
		// What was there may be worth a look, and is nowhere else.
		kept := unusedName(filepath.Join(h.Rootdir, pkgdbBrokenPath))
		if err := writeState(kept, broken, readersOf(path)); err != nil {
			e.errorf("cannot keep the damaged database: %v\nNothing was changed.", err)
			return exitFailure
		}
		e.printf("The damaged one is kept as %s.\n", kept)
	}
	old := syscall.Umask(0o022)
	err = plist.WriteFile(path, db)
	syscall.Umask(old)
	if err != nil {
		e.errorf("cannot write the package database: %v", err)
		return exitFailure
	}
	syncDir(h.Metadir)
	e.printf("The package database is back.\n")
	if !e.opts.has("no-history") {
		// Marks and versions are those of the last operation, unless
		// the copy is older than it.
		if err := catchUp(history.Open(h.Rootdir), history.FromPkgdb(db)); err != nil {
			e.errorf("history: %v", err)
		}
	}
	return exitOK
}

// unusedName is path, or the first of path.1, path.2 and so on, that
// nothing has yet.
func unusedName(path string) string {
	name := path
	for n := 1; ; n++ {
		if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) || n > 1000 {
			return name
		}
		name = fmt.Sprintf("%s.%d", path, n)
	}
}

// pkgdbIsThere is rebuild-db with a database that can be read.
func (e *env) pkgdbIsThere(db *plist.Dict, metadir string) int {
	e.printf("The package database can be read: %s. It is left as it is.\n", plural(packagesOf(db), "package"))
	changed, gone, more, err := listsDiffer(db, metadir)
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if len(changed)+len(gone)+len(more) == 0 {
		return exitOK
	}
	e.sayDiffer("the package database", changed, gone, more)
	e.errorf("%s", registerAgain)
	return exitFailure
}

// keepPkgdb brings the copy of the package database up to date. That
// it cannot is said and fails nothing: the operation is over. There is
// one copy: one that could not be put back does not take its place.
func (e *env) keepPkgdb(h *xbps.Handle) {
	db := filepath.Join(h.Metadir, xbps.PkgdbFile)
	data, err := os.ReadFile(db)
	if err != nil {
		return
	}
	path := filepath.Join(h.Rootdir, pkgdbCopyPath)
	mode := readersOf(db)
	if had, err := statefile.Read(path, maxPkgdb); err == nil && bytes.Equal(had, data) {
		if fi, err := os.Lstat(path); err == nil && fi.Mode().Perm() == mode {
			return
		}
	}
	if _, err := readPkgdb(data); err != nil {
		e.errorf("the package database cannot be read (%v): the copy of it is left as it was", err)
		return
	}
	if err := writeState(path, data, mode); err != nil {
		e.errorf("cannot keep a copy of the package database: %v", err)
	}
}

// readersOf is the mode for a copy of the package database db: read by
// nobody whom an administrator does not let read that.
func readersOf(db string) os.FileMode {
	fi, err := os.Stat(db)
	if err != nil {
		return 0o600
	}
	return fi.Mode().Perm() & 0o644
}

// pkgdbLost refuses to change the packages of a root whose database is
// missing while its packages are there and slxbps has a copy of it: to
// XBPS nothing is installed then, and the first package installed would
// be the whole of a new database, and of the next copy.
func (e *env) pkgdbLost(h *xbps.Handle) int {
	if _, err := os.Lstat(filepath.Join(h.Metadir, xbps.PkgdbFile)); !errors.Is(err, fs.ErrNotExist) {
		return exitOK
	}
	if _, err := os.Lstat(filepath.Join(h.Rootdir, pkgdbCopyPath)); err != nil {
		return exitOK
	}
	ents, _ := os.ReadDir(h.Metadir)
	for _, de := range ents {
		if _, ok := listedPackage(de.Name()); ok {
			e.errorf("the package database is missing (%s), and there are packages: \"slxbps rebuild-db\" puts back the copy of it.\n"+
				"To begin anew, with none of them registered, remove the copy: %s\nNothing was changed.",
				filepath.Join(h.Metadir, xbps.PkgdbFile), filepath.Join(h.Rootdir, pkgdbCopyPath))
			return exitFailure
		}
	}
	return exitOK
}
