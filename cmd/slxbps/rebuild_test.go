package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// listedRoot is a root whose packages have lists of files, with the
// hash of each in the database, and of which slxbps has a copy. It
// returns the root, the path of the database and what is in it.
func listedRoot(t *testing.T, pkgs ...string) (r, db string, data []byte) {
	t.Helper()
	r = root(t, pkgs...)
	db = filepath.Join(r, "var/db/xbps", xbps.PkgdbFile)
	d, err := plist.DictFromFile(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range d.Keys() {
		list := filepath.Join(filepath.Dir(db), "."+name+"-files.plist")
		os.WriteFile(list, []byte("the files of "+name+"\n"), 0o644)
		sum, err := xbps.FileSHA256(list)
		if err != nil {
			t.Fatal(err)
		}
		d.GetDict(name).SetString("metafile-sha256", sum)
	}
	if err := plist.WriteFile(db, d); err != nil {
		t.Fatal(err)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatalf("--snapshot: status %d, %q", rv, stderr)
	}
	if data, err = os.ReadFile(db); err != nil {
		t.Fatal(err)
	}
	return r, db, data
}

func TestRebuildDB(t *testing.T) {
	for name, damage := range map[string]func(db string, data []byte) error{
		"missing":   func(db string, _ []byte) error { return os.Remove(db) },
		"empty":     func(db string, _ []byte) error { return os.WriteFile(db, nil, 0o644) },
		"cut short": func(db string, data []byte) error { return os.WriteFile(db, data[:len(data)/2], 0o644) },
		"no version": func(db string, data []byte) error {
			return os.WriteFile(db, []byte(strings.Replace(string(data), "a-1.0_1", "a", 1)), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, db, data := listedRoot(t, "a-1.0_1", "b-1.0_1 +auto a")
			if err := damage(db, data); err != nil {
				t.Fatal(err)
			}
			was, _ := os.ReadFile(db)
			same := func() bool {
				now, _ := os.ReadFile(db)
				return string(now) == string(was)
			}
			out, _, rv := slx(t, &fake{}, "-r", r, "-n", "-y", "rebuild-db")
			if rv != 0 || !same() || !strings.Contains(out, "with 2 packages.\nIt agrees with the lists of files on the disk.\nNothing was changed.") {
				t.Fatalf("dry run: status %d\n%s", rv, out)
			}
			// No answer is no.
			if out, stderr, rv := slx(t, &fake{}, "-r", r, "rebuild-db"); rv != 0 || !same() || !strings.Contains(stderr, "Do you want to put the copy back? [y/N]") || !strings.Contains(out, "Nothing was changed.") {
				t.Fatalf("unanswered: status %d, %q\n%s", rv, stderr, out)
			}
			out, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rdb")
			now, _ := os.ReadFile(db)
			if rv != 0 || string(now) != string(data) {
				t.Fatalf("status %d, %q\n%s\nthe database is\n%s", rv, stderr, out, now)
			}
			kept, err := os.ReadFile(filepath.Join(r, "var/db/slxbps/pkgdb.broken"))
			if name == "missing" && !os.IsNotExist(err) || name != "missing" && string(kept) != string(was) {
				t.Errorf("the damaged one: %v, %q", err, kept)
			}
			if ids, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/history")); len(ids) != 1 {
				t.Errorf("%d entries in the history, for no change", len(ids))
			}
		})
	}
}

// What the tools changed without slxbps is not in the copy: that is
// seen by the lists of files, said, and nothing is changed without
// --force.
func TestRebuildDBDisagrees(t *testing.T) {
	r, db, data := listedRoot(t, "a-1.0_1", "b-1.0_1", "c-1.0_1")
	meta := filepath.Dir(db)
	os.Remove(db)
	os.WriteFile(filepath.Join(meta, ".a-files.plist"), []byte("those of a-1.1_1\n"), 0o644)
	os.Remove(filepath.Join(meta, ".b-files.plist"))
	os.WriteFile(filepath.Join(meta, ".new-files.plist"), []byte("those of new\n"), 0o644)
	for _, args := range [][]string{{"-y"}, {"-n"}} {
		_, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "rebuild-db"}, args...)...)
		if _, err := os.Lstat(db); rv != exitFailure || !os.IsNotExist(err) ||
			!strings.Contains(stderr, "is not of the version or build on the disk for:\n  a\n") ||
			!strings.Contains(stderr, "has packages whose list of files is gone:\n  b\n") ||
			!strings.Contains(stderr, "lacks packages whose list of files is on the disk:\n  new\n") {
			t.Fatalf("%q: status %d, %v, %q", args, rv, err, stderr)
		}
	}
	_, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rebuild-db", "--force")
	if now, _ := os.ReadFile(db); rv != 0 || string(now) != string(data) {
		t.Fatalf("--force: status %d, %q\n%s", rv, stderr, now)
	}
	// The database can be read now, and still disagrees.
	out, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rebuild-db", "--force")
	if now, _ := os.ReadFile(db); rv != exitFailure || string(now) != string(data) || !strings.Contains(out, "can be read: 3 packages. It is left as it is.") || !strings.Contains(stderr, "the package database is not of the version") {
		t.Fatalf("a database that can be read: status %d, %q\n%s", rv, stderr, out)
	}
}

// What is readable is what the tools read, an entry under another name
// or without a version too: that is theirs to judge, and no reason to
// put an older database in its place.
func TestRebuildDBReadsAsTheTools(t *testing.T) {
	for name, change := range map[string][2]string{
		"another name": {"<string>a-1.0_1</string>", "<string>z-1.0_1</string>"},
		"no pkgver":    {"<key>pkgver</key>\n\t\t<string>a-1.0_1</string>\n", ""},
	} {
		r, db, data := listedRoot(t, "a-1.0_1", "b-1.0_1")
		changed := strings.Replace(string(data), change[0], change[1], 1)
		if changed == string(data) {
			t.Fatalf("%s: nothing to change in\n%s", name, data)
		}
		os.WriteFile(db, []byte(changed), 0o644)
		h := &xbps.Handle{Rootdir: r}
		if rv := h.Init(); rv != 0 || h.PkgdbInit() != 0 {
			t.Fatalf("%s: the library does not read it", name)
		}
		out, stderr, _ := slx(t, &fake{}, "-r", r, "-y", "rebuild-db", "--force")
		if now, _ := os.ReadFile(db); string(now) != changed || !strings.Contains(out, "can be read") {
			t.Errorf("%s: %q\n%s", name, stderr, out)
		}
	}
}

// A damaged database of an earlier time is not lost to the next.
func TestRebuildDBKeepsEachDamagedOne(t *testing.T) {
	r, db, _ := listedRoot(t, "a-1.0_1")
	for i, name := range []string{"pkgdb.broken", "pkgdb.broken.1", "pkgdb.broken.2"} {
		what := strings.Repeat("x", i+1)
		os.WriteFile(db, []byte(what), 0o644)
		out, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rebuild-db")
		if got, _ := os.ReadFile(filepath.Join(r, "var/db/slxbps", name)); rv != 0 || string(got) != what || !strings.Contains(out, name+".\n") {
			t.Fatalf("%s has %q, want %q: status %d, %q\n%s", name, got, what, rv, stderr, out)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(r, "var/db/slxbps/pkgdb.broken")); string(got) != "x" {
		t.Errorf("the first is now %q", got)
	}
}

// The one copy there is does not give way to what cannot be read.
func TestPkgdbCopyIsReadable(t *testing.T) {
	r, db, data := listedRoot(t, "a-1.0_1")
	copied := filepath.Join(r, "var/db/slxbps/pkgdb.plist")
	os.WriteFile(db, data[:len(data)/2], 0o644)
	h := &xbps.Handle{Rootdir: r}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	var stderr strings.Builder
	(&env{stderr: &stderr}).keepPkgdb(h)
	if got, _ := os.ReadFile(copied); string(got) != string(data) || !strings.Contains(stderr.String(), "is left as it was") {
		t.Errorf("%q, the copy is\n%s", stderr.String(), got)
	}
}

// Without a copy, or with one that cannot be read, nothing is made up.
func TestRebuildDBWithoutACopy(t *testing.T) {
	r, db, data := listedRoot(t, "a-1.0_1")
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "rebuild-db"); rv != 0 || stderr != "" || !strings.Contains(out, "can be read: 1 package.") {
		t.Fatalf("nothing is wrong: status %d, %q\n%s", rv, stderr, out)
	}
	os.Remove(db)
	copied := filepath.Join(r, "var/db/slxbps/pkgdb.plist")
	os.WriteFile(copied, data[:len(data)/2], 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rebuild-db", "--force"); rv != exitFailure || !strings.Contains(stderr, "the copy of it cannot be read either") {
		t.Errorf("a damaged copy: status %d, %q", rv, stderr)
	}
	os.Remove(copied)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "rebuild-db", "--force"); rv != exitFailure || !strings.Contains(stderr, "there is no copy of it") {
		t.Errorf("no copy: status %d, %q", rv, stderr)
	}
	if _, err := os.Lstat(db); !os.IsNotExist(err) {
		t.Errorf("a database was made: %v", err)
	}
}

// Each operation leaves the copy as the database is after it, and none
// begins on a root that lost its database: the first package installed
// would be all there is in a new one, and in the copy.
func TestPkgdbCopy(t *testing.T) {
	r, db, data := listedRoot(t, "a-1.0_1")
	copied := filepath.Join(r, "var/db/slxbps/pkgdb.plist")
	if got, _ := os.ReadFile(copied); string(got) != string(data) {
		t.Fatalf("after --snapshot the copy is\n%s", got)
	}
	// What was changed without slxbps is in it after the next
	// operation, one that itself changes nothing.
	changed := strings.Replace(string(data), "a-1.0_1", "a-1.1_1", 1)
	os.WriteFile(db, []byte(changed), 0o644)
	slx(t, &fake{}, "-r", r, "-n", "-y", "install", "x")
	if got, _ := os.ReadFile(copied); string(got) != string(data) {
		t.Fatal("a dry run wrote the copy")
	}
	slx(t, &fake{}, "-r", r, "-y", "install", "x")
	if got, _ := os.ReadFile(copied); string(got) != changed {
		t.Fatalf("after an operation the copy is\n%s", got)
	}
	// Who may not read the database may not read the copy.
	os.Chmod(db, 0o600)
	slx(t, &fake{}, "-r", r, "-y", "install", "x")
	if fi, err := os.Stat(copied); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the copy of a database of mode 600: %v, %v", fi.Mode(), err)
	}
	os.WriteFile(db, []byte(changed), 0o600)
	slx(t, &fake{}, "-r", r, "-y", "install", "x")
	os.WriteFile(db, []byte(changed[:len(changed)/2]), 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "install", "x"); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "\"slxbps rebuild-db\" can put back the copy") {
		t.Errorf("damaged: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	os.Remove(db)
	for _, args := range [][]string{{"install", "x"}, {"--no-history", "install", "x"}} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "-y"}, args...)...); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "\"slxbps rebuild-db\" puts back the copy of it") {
			t.Errorf("missing, %q: status %d, ran %q, %q", args, rv, f.calls, stderr)
		}
	}
	if got, _ := os.ReadFile(copied); string(got) != changed {
		t.Errorf("the copy is now\n%s", got)
	}
	// Without the copy the root is begun anew, as the message says.
	if _, stderr, _ := slx(t, &fake{}, "-r", r, "-y", "install", "x"); !strings.Contains(stderr, "remove the copy: "+copied+"\n") {
		t.Errorf("no way out in %q", stderr)
	}
	os.Remove(copied)
	f = &fake{}
	if _, stderr, _ := slx(t, f, "-r", r, "-y", "install", "x"); len(f.calls) == 0 {
		t.Errorf("a root begun anew: ran nothing, %q", stderr)
	}
}
