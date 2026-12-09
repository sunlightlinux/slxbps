package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// exportRoot is a root with packages asked for, dependencies (one on
// hold), a locked one, and two alternatives groups: vi has a choice,
// awk none.
func exportRoot(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	db := filepath.Join(r, "var/db/xbps")
	os.MkdirAll(db, 0o755)
	pkg := func(name, ver, marks string) string {
		return "<key>" + name + "</key><dict>" + marks + "<key>pkgver</key><string>" + name + "-" + ver + "</string><key>state</key><string>installed</string></dict>"
	}
	auto := "<key>automatic-install</key><true/>"
	data := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>` +
		`<key>_XBPS_ALTERNATIVES_</key><dict><key>awk</key><array><string>gawk</string></array>` +
		`<key>vi</key><array><string>nvi</string><string>vim</string></array></dict>` +
		pkg("firefox", "1.0_1", "") + pkg("gawk", "5_1", auto) + pkg("libfoo", "1_1", auto) +
		pkg("mesa", "25_1", auto+"<key>hold</key><true/>") + pkg("nvi", "1_1", "") +
		pkg("vim", "9_1", "<key>repolock</key><true/>") + "</dict></plist>\n"
	if err := os.WriteFile(filepath.Join(db, "pkgdb-0.38.plist"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestExport(t *testing.T) {
	r := exportRoot(t)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "-R", "https://u:secret@e.org/r", "-R", "/local/repo", "export")
	if rv != 0 || stderr != "" {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	lines := strings.SplitN(out, "\n", 3)
	if !strings.HasPrefix(lines[0], "# slxbps export, ") || !strings.HasSuffix(lines[0], ": 3 packages asked for.") {
		t.Errorf("first line %q", lines[0])
	}
	want := "repository https://***@e.org/r\n" +
		"repository /local/repo\n" +
		"package firefox\n" +
		"package mesa hold automatic\n" +
		"package nvi\n" +
		"package vim repolock\n" +
		"alternative vi nvi\n"
	if lines[2] != want {
		t.Errorf("got\n%s\nwant\n%s", lines[2], want)
	}
	if strings.Contains(out, "secret") {
		t.Error("the password is written")
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "export"))
	wantJSON := `{"alternatives":[{"group":"vi","package":"nvi"}],"packages":[` +
		`{"automatic":false,"hold":false,"name":"firefox","repolock":false},` +
		`{"automatic":true,"hold":true,"name":"mesa","repolock":false},` +
		`{"automatic":false,"hold":false,"name":"nvi","repolock":false},` +
		`{"automatic":false,"hold":false,"name":"vim","repolock":true}],"repositories":[]}`
	if got != wantJSON {
		t.Errorf("json\n got %s\nwant %s", got, wantJSON)
	}
}

func TestParseSelection(t *testing.T) {
	sel, err := parseSelection(strings.NewReader(
		"# a comment\n\nrepository https://e.org/r  # where\npackage b hold\npackage a\npackage b repolock\n"+
			"package c automatic hold\nalternative vi nvi\n"), "f")
	if err != nil {
		t.Fatal(err)
	}
	want := &selection{
		Repositories: []string{"https://e.org/r"},
		Packages:     []selectedPkg{{Name: "a"}, {Name: "b", Hold: true, Repolock: true}, {Name: "c", Hold: true, Automatic: true}},
		Alternatives: []selectedAlt{{"vi", "nvi"}},
	}
	if !reflect.DeepEqual(sel, want) {
		t.Fatalf("got %+v", sel)
	}
	for _, c := range []struct{ in, err string }{
		{"pkg a\n", `f:1: unknown directive "pkg"`},
		{"\npackage\n", `f:2: "package" needs a name`},
		{"package -rf\n", `f:1: "-rf" is not a package name`},
		{"package a>=1\n", `"a>=1" is not a package name`},
		{"package ../a\n", `"../a" is not a package name`},
		{"package a held\n", `f:1: unknown mark "held"`},
		{"repository\n", `"repository" takes one URL or directory`},
		{"alternative vi\n", `"alternative" takes a group and a package name`},
		{"alternative vi nvi\nalternative vi vim\n", "f:2: group vi chosen twice"},
		{strings.Repeat("package a\n", maxSelection/10+1), "larger than 1048576 bytes"},
	} {
		if _, err := parseSelection(strings.NewReader(c.in), "f"); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%.30q: %v, want %q", c.in, err, c.err)
		}
	}
}

// import installs what is missing in one run, then sets the marks and
// the alternatives; what is here and not in the file stays.
func TestImport(t *testing.T) {
	src := exportRoot(t)
	file := filepath.Join(t.TempDir(), "sel")
	out, _, _ := slx(t, &fake{}, "-r", src, "export")
	os.WriteFile(file, []byte(out+"package gawk\n"), 0o644)

	// Here: nvi as a dependency, vim on hold already, and another
	// package of its own.
	r := root(t, "nvi-1_1 +auto", "vim-9_1", "mine-1_1")
	f := &fake{}
	var stdout, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &stdout, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		// The install installs.
		if tool == "xbps-install" {
			setPkgdb(t, r, "nvi-1_1 +auto", "vim-9_1", "mine-1_1", "firefox-1.0_1", "gawk-5_1", "mesa-25_1")
		}
		return f.run(tool, args, w)
	}}
	// The packages came, but vi is no group here after them: the
	// choice the file has cannot be made, which is said, and the
	// import ends with 1.
	if rv := dispatch(e, []string{"-r", r, "-y", "import", file}); rv != 1 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	want := []string{
		"xbps-install -r " + r + " -y -- firefox gawk mesa",
		"xbps-pkgdb -r " + r + " -m manual -- nvi",
		"xbps-pkgdb -r " + r + " -m auto -- mesa",
		"xbps-pkgdb -r " + r + " -m hold -- mesa",
		"xbps-pkgdb -r " + r + " -m repolock -- vim",
	}
	if !reflect.DeepEqual(f.calls, want) || errb.String() != "slxbps: import: no alternatives group vi here: nvi was not chosen\n" {
		t.Errorf("ran\n%q\nwant\n%q\nstderr %q", f.calls, want, errb.String())
	}
	// It is one operation of the history.
	hist, _, _ := slx(t, &fake{}, "-r", r, "history", "-l", "1")
	if !strings.Contains(hist, " import ") || !strings.Contains(hist, "+3 ~0 -0") {
		t.Errorf("history:\n%s", hist)
	}

	// A dry run shows the plan and asks the tool for its own.
	r = root(t, "nvi-1_1 +auto", "vim-9_1", "mine-1_1")
	f = &fake{}
	out, _, rv := slx(t, f, "-r", r, "-n", "import", file)
	if rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-install -r " + r + " -n -- firefox gawk mesa"}) {
		t.Errorf("dry run: status %d, ran %q", rv, f.calls)
	}
	for _, part := range []string{"From " + file + ", 5 packages:\n", "  install:                     firefox gawk mesa\n",
		"  mark as asked for:           nvi\n", "  lock to their repository:    vim\n"} {
		if !strings.Contains(out, part) {
			t.Errorf("dry run: no %q in\n%s", part, out)
		}
	}
}

// What is here already is not done again; an alternative is chosen
// where its group has another package; a repository the file names
// and this system has not is said.
func TestImportNothingToDo(t *testing.T) {
	src := exportRoot(t)
	file := filepath.Join(t.TempDir(), "sel")
	out, _, _ := slx(t, &fake{}, "-r", src, "-R", "https://e.org/other", "export")
	os.WriteFile(file, []byte(out), 0o644)

	// The same root, but vim the current vi.
	r := exportRoot(t)
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<string>nvi</string><string>vim</string>", "<string>vim</string><string>nvi</string>", 1)), 0o644)
	f := &fake{}
	stdout, stderr, rv := slx(t, f, "-r", r, "-y", "import", file)
	if rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-alternatives -r " + r + " -s nvi -g vi"}) {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
	if !strings.Contains(stderr, "the repository https://e.org/other is not configured here") {
		t.Errorf("stderr %q", stderr)
	}
	if !strings.Contains(stdout, "  choose the alternatives:     vi=nvi\n") {
		t.Errorf("stdout %q", stdout)
	}
	// With vi as the file has it, nothing is left to do.
	f = &fake{}
	stdout, _, rv = slx(t, f, "-r", src, "-R", "https://e.org/other", "-y", "import", file)
	if rv != 0 || len(f.calls) != 0 || stdout != "Every package of "+file+" is here, with its marks.\n" {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stdout)
	}
}

func TestImportRefused(t *testing.T) {
	r := root(t)
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, []byte("# nothing\n"), 0o644)
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("package a\npackage a;rm\n"), 0o644)
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"import", empty}, "names no package"},
		{[]string{"import", bad}, bad + `:2: "a;rm" is not a package name`},
		{[]string{"import", dir}, "not a regular file"},
		{[]string{"import", filepath.Join(dir, "none")}, "no such file"},
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "-y"}, c.args...)...); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, c.msg) {
			t.Errorf("%q: status %d, ran %q, %q", c.args, rv, f.calls, stderr)
		}
	}
	// From the standard input.
	f := &fake{}
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader("package a\n"), stdout: &out, stderr: &errb, run: f.run}
	if rv := dispatch(e, []string{"-r", r, "-y", "import", "-"}); rv != 0 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	if !reflect.DeepEqual(f.calls, []string{"xbps-install -r " + r + " -y -- a"}) {
		t.Errorf("stdin: ran %q", f.calls)
	}
}

// A repository is the same with its password written as export
// writes it, or with a slash more.
func TestBareURL(t *testing.T) {
	for _, c := range [][2]string{
		{"https://u:pw@e.org/r/", "https://e.org/r"},
		{"https://***@e.org/r", "https://e.org/r"},
		{"https://e.org/a@b", "https://e.org/a@b"},
		{"/local/repo/", "/local/repo"},
	} {
		if got := bareURL(c[0]); got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}

// An import never makes a dependency of the file a package asked for,
// nor one asked for here a dependency.
func TestImportKeepsWhyInstalled(t *testing.T) {
	r := root(t, "dep-1_1 +auto", "mine-1_1")
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package dep automatic hold\npackage mine automatic\n"), 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "import", file); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-pkgdb -r " + r + " -m hold -- dep"}) {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// An alternative whose package comes with the import is chosen after
// the install, as the package database then is: not again when it
// became the current one by coming.
func TestImportAlternativeComes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package nvi\npackage vim\nalternative vi nvi\n"), 0o644)
	for _, c := range []struct {
		order string
		want  []string
	}{
		{"<string>nvi</string><string>vim</string>", nil},
		{"<string>vim</string><string>nvi</string>", []string{"xbps-alternatives -r ROOT -s nvi -g vi"}},
	} {
		r := root(t)
		f := &fake{}
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" {
				setPkgdb(t, r, "nvi-1_1", "vim-9_1")
				db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
				data, _ := os.ReadFile(db)
				alts := "<key>_XBPS_ALTERNATIVES_</key><dict><key>vi</key><array>" + c.order + "</array></dict>"
				os.WriteFile(db, []byte(strings.Replace(string(data), "<dict>", "<dict>"+alts, 1)), 0o644)
			}
			return f.run(tool, args, w)
		}}
		if rv := dispatch(e, []string{"-r", r, "-y", "import", file}); rv != 0 {
			t.Fatalf("status %d, %q", rv, errb.String())
		}
		want := []string{"xbps-install -r " + r + " -y -- nvi vim"}
		for _, w := range c.want {
			want = append(want, strings.ReplaceAll(w, "ROOT", r))
		}
		if !reflect.DeepEqual(f.calls, want) {
			t.Errorf("%s: ran %q, want %q", c.order, f.calls, want)
		}
	}
}

// writeDB writes the package database of r from its XML entries.
func writeDB(t *testing.T, r, entries string) {
	t.Helper()
	data := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>` + entries + "</dict></plist>\n"
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A file is read whole and within the limit, whatever ends its
// lines; a line with a control character is refused; a FIFO is not
// waited on.
func TestImportFileChecks(t *testing.T) {
	big := strings.Repeat("package a\r\n", maxSelection/len("package a\r\n")) + "package firefox\r\n"
	if _, err := parseSelection(strings.NewReader(big), "f"); err == nil || !strings.Contains(err.Error(), "larger than 1048576 bytes") {
		t.Errorf("CRLF past the limit: %v", err)
	}
	sel, err := parseSelection(strings.NewReader("package a\r\npackage b hold\r\n"), "f")
	if err != nil || len(sel.Packages) != 2 || sel.Packages[1] != (selectedPkg{Name: "b", Hold: true}) {
		t.Errorf("CRLF: %+v, %v", sel, err)
	}
	if _, err := parseSelection(strings.NewReader("package a\nrepository https://e.org/\x1b[2J/r\n"), "f"); err == nil || err.Error() != "f:2: a control character (0x1b)" {
		t.Errorf("escape: %v", err)
	}
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan string, 1)
	go func() {
		_, stderr, _ := slx(t, &fake{}, "-r", root(t), "-y", "import", fifo)
		done <- stderr
	}()
	select {
	case stderr := <-done:
		if !strings.Contains(stderr, "not a regular file") {
			t.Errorf("fifo: %q", stderr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("import waits on a FIFO")
	}
}

// An alternative whose package comes as a dependency of one the file
// names is chosen after the install.
func TestImportAlternativeOfDependency(t *testing.T) {
	r := root(t)
	pkg := func(name, ver, more string) string {
		return "<key>" + name + "</key><dict>" + more + "<key>pkgver</key><string>" + name + "-" + ver + "</string><key>state</key><string>installed</string></dict>"
	}
	auto := "<key>automatic-install</key><true/>"
	// Here: G has only a.
	writeDB(t, r, `<key>_XBPS_ALTERNATIVES_</key><dict><key>G</key><array><string>a</string></array></dict>`+pkg("a", "1_1", ""))
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package x\nalternative G b\n"), 0o644)
	f := &fake{}
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			// x came, and b with it, which joins G.
			writeDB(t, r, `<key>_XBPS_ALTERNATIVES_</key><dict><key>G</key><array><string>a</string><string>b</string></array></dict>`+
				pkg("a", "1_1", "")+pkg("b", "1_1", auto)+pkg("x", "1_1", ""))
		}
		return f.run(tool, args, w)
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "import", file}); rv != 0 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	want := []string{"xbps-install -r " + r + " -y -- x", "xbps-alternatives -r " + r + " -s b -g G"}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("ran %q", f.calls)
	}
}

// A virtual name gets its marks on the package that provides it, and
// once that one is there, it is not installed again.
func TestImportVirtualName(t *testing.T) {
	gawk := func(more string) string {
		return "<key>gawk</key><dict>" + more + "<key>pkgver</key><string>gawk-5_1</string>" +
			"<key>provides</key><array><string>awk-0_1</string></array><key>state</key><string>installed</string></dict>"
	}
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package awk hold\n"), 0o644)
	r := root(t)
	f := &fake{}
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			writeDB(t, r, gawk(""))
		}
		return f.run(tool, args, w)
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "import", file}); rv != 0 {
		t.Fatalf("status %d, %q", rv, errb.String())
	}
	if want := []string{"xbps-install -r " + r + " -y -- awk", "xbps-pkgdb -r " + r + " -m hold -- gawk"}; !reflect.DeepEqual(f.calls, want) {
		t.Errorf("ran %q", f.calls)
	}
	writeDB(t, r, gawk("<key>hold</key><true/>"))
	f = &fake{}
	stdout, stderr, rv := slx(t, f, "-r", r, "-y", "import", file)
	if rv != 0 || len(f.calls) != 0 || !strings.Contains(stdout, "is here, with its marks") {
		t.Errorf("again: status %d, ran %q, %q %q", rv, f.calls, stdout, stderr)
	}
}

// A choice that fails does not keep the others from being made; the
// status is that of the first that failed.
func TestImportAlternativesGoOn(t *testing.T) {
	r := root(t, "a-1_1", "b-1_1", "c-1_1", "d-1_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<dict>", "<dict><key>_XBPS_ALTERNATIVES_</key><dict>"+
		"<key>F</key><array><string>a</string><string>b</string></array>"+
		"<key>G</key><array><string>c</string><string>d</string></array></dict>", 1)), 0o644)
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package a\npackage b\npackage c\npackage d\nalternative F b\nalternative G d\n"), 0o644)
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-alternatives -r " + r + " -s b -g F": {rv: 5}}}
	_, stderr, rv := slx(t, f, "-r", r, "-y", "import", file)
	want := []string{"xbps-alternatives -r " + r + " -s b -g F", "xbps-alternatives -r " + r + " -s d -g G"}
	if rv != 5 || !reflect.DeepEqual(f.calls, want) {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// Every package here and an alternative that cannot be chosen: it is
// said, and the status is not 0, as when packages came.
func TestImportAlternativeNowhere(t *testing.T) {
	r := root(t, "a-1_1")
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("package a\nalternative vi nvi\n"), 0o644)
	f := &fake{}
	_, stderr, rv := slx(t, f, "-r", r, "-y", "import", file)
	if rv != 1 || len(f.calls) != 0 || !strings.Contains(stderr, "no alternatives group vi") {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
}
