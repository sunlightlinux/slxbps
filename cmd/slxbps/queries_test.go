package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"unicode/utf8"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A package on hold with a newer version is in the dry run of the
// tool, as "hold", and an upgrade does not change it.
func TestStatusDoesNotCountHeld(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	run := "xbps-install -r " + r + " --repository=/repo -u -n"
	f := &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\nb-1.1_1 update noarch /repo 4 559\n"}}}
	out, _, rv := slx(t, f, "-r", r, "-R", "/repo", "status")
	if rv != 0 || !strings.Contains(out, "Upgrades:      1 package would change") {
		t.Errorf("status %d:\n%s", rv, out)
	}
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "status")); !strings.Contains(got, `"upgrades":1`) {
		t.Errorf("json: %s", got)
	}
	f = &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\n"}}}
	if out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "status"); !strings.Contains(out, "Upgrades:      none, ") {
		t.Errorf("only one on hold:\n%s", out)
	}
}

// A version two repositories have is listed as the first describes
// it, with several patterns as with one, and as --json has it.
func TestSearchEachDescribesFromTheFirst(t *testing.T) {
	found := "[-] font-mono-1_1 a mono font\n[-] font-mono-1_1 rebuilt elsewhere, mono font\n"
	f := &fake{answers: answers{"xbps-query -Rs -- font": {out: found}, "xbps-query -Rs -- mono": {out: found}}}
	if out, _, rv := slx(t, f, "search", "font", "mono"); rv != 0 || out != "[-] font-mono-1_1 a mono font\n" {
		t.Errorf("status %d: %q", rv, out)
	}
}

// The width of a terminal is in letters, not bytes: a line is cut
// between two of them, and one that fits is not cut.
func TestSearchCutBetweenLetters(t *testing.T) {
	onTerminal(t, 20)
	f := &fake{answers: answers{"xbps-query -Rs -- zz": {out: "[-] a-1_1 01234éééééééé\n[-] b-1_1 ééééééééé\n"}}}
	out, _, _ := slx(t, f, "--no-color", "search", "zz")
	if !utf8.ValidString(out) {
		t.Errorf("a letter was cut in two: %q", out)
	}
	if want := "[-] a-1_1 01234é...\n[-] b-1_1 ééééééééé\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// endingProc is a proc file system where the process pid ends as soon
// as its maps were read.
type endingProc struct {
	fstest.MapFS
	pid string
}

func (p endingProc) ReadFile(name string) ([]byte, error) {
	data, err := p.MapFS.ReadFile(name)
	if name == p.pid+"/maps" {
		for n := range p.MapFS {
			if strings.HasPrefix(n, p.pid+"/") {
				delete(p.MapFS, n)
			}
		}
	}
	return data, err
}

// A process that ends while it is looked at runs nothing any more: it
// is not listed, without a name and as of user -1.
func TestStaleProcsEnded(t *testing.T) {
	stale := []byte("7f00-7f01 r-xp 00000000 08:04 1 /usr/lib/libssl.so.3 (deleted)\n")
	proc := endingProc{fstest.MapFS{
		"self/maps": {}, "7/maps": {Data: stale}, "7/comm": {Data: []byte("ends\n")},
		"9/maps": {Data: stale}, "9/comm": {Data: []byte("stays\n")},
	}, "7"}
	list, partial, elsewhere := staleProcs(proc)
	if len(list) != 1 || list[0].PID != 9 || partial || elsewhere != 0 {
		t.Errorf("%+v, partial %v, elsewhere %d", list, partial, elsewhere)
	}
}

// Without a proc file system, in a chroot say, no process was looked
// at: that is not "nothing to restart".
func TestStaleProcsWithoutProc(t *testing.T) {
	if list, partial, _ := staleProcs(fstest.MapFS{}); !partial || len(list) != 0 {
		t.Errorf("partial %v, %v", partial, list)
	}
}

// A package whose list of files cannot be read is not one whose
// configuration files are as it brought them.
func TestCheckConfFilesListGone(t *testing.T) {
	r := root(t, "p-1.0_1", "q-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>pkgver</key><string>p-1.0_1", "<key>conf_files</key><array><string>/etc/p.conf</string></array><key>pkgver</key><string>p-1.0_1", 1)
	if s == string(data) {
		t.Fatal("the database was not changed: the test tests nothing")
	}
	os.WriteFile(db, []byte(s), 0o644)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "check", "--conf-files")
	if rv != exitFailure || strings.Contains(out, "Every configuration file") || !strings.Contains(stderr, "the list of files of p cannot be read") {
		t.Errorf("status %d, %q, %q", rv, out, stderr)
	}
	jsonOf(t, &fake{}, exitFailure, "-r", r, "check", "--conf-files")
	// One that has no configuration files is not asked for a list.
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "check", "--conf-files", "q"); rv != 0 || stderr != "" {
		t.Errorf("q: status %d, %q", rv, stderr)
	}
}

// What a package or an index says of itself reaches a terminal with
// no control character of its own: an index is not signed, and one
// could move the cursor or rewrite what is on the screen. In a pipe
// the text is as it is.
func TestNoControlCharactersOnTerminal(t *testing.T) {
	const evil = "nice\x1b]0;pwned\x07\x1b[2J\u009b1m"
	r := root(t, "a-1.0_1 b\x1bc", "b\x1bc-1_1 +auto")
	repo := filepath.Join(t.TempDir(), "r\x1bc")
	tool := "xbps-query -r " + r + " "
	f := &fake{answers: answers{
		"xbps-query -Rs -- nice":      {out: "[-] a-1.1_1 " + evil + "\n"},
		"xbps-query -Rs -- a":         {out: "[-] a-1.1_1 " + evil + "\n"},
		"xbps-query -Rs ":             {out: "[-] a-1.1_1 " + evil + "\n"},
		tool + "-p pkgver -- a":       {out: "a-1.0_1\n"},
		tool + "-p homepage -- a":     {out: evil + "\n"},
		tool + "-p pkgver -- a-1.0_1": {out: "a-1.0_1\n"},
		"xbps-install -r " + r + " --repository=" + repo + " -u -n":   {out: "a-1.1_1 update noarch " + repo + " 1 2\n"},
		"xbps-query -Rs --regex --property=provides -- ^cmd:x-[^-]+$": {out: "p\x1bc-1_1: cmd:x-1_1 (/r)\n"},
		tool + "-p pkgver,short_desc -- a":                            {out: "a-1.0_1\n" + evil + "\n"},
	}}
	lines := [][]string{
		{"search", "nice"},
		{"search", "nice", "a"},
		{"list-available", "--uninstalled"},
		{"-r", r, "blame", "a"},
		{"-r", r, "info", "--short", "a"},
		{"-r", r, "-R", repo, "list-upgrades"},
		{"-r", r, "depends", "--tree", "a"},
		{"-r", r, "why", "b\x1bc"},
		{"provides", "--hint", "x"},
	}
	for _, l := range lines {
		if out, _, rv := slx(t, f, l...); rv != 0 || !strings.Contains(out, "\x1b") {
			t.Errorf("%q in a pipe: status %d, not the text as it is: %q", l, rv, out)
		}
	}
	onTerminal(t, 0)
	for _, l := range lines {
		out, _, rv := slx(t, f, append([]string{"--no-color"}, l...)...)
		if rv != 0 || strings.ContainsAny(out, "\x1b\x07\u009b") || !strings.Contains(out, "?") {
			t.Errorf("%q on a terminal: status %d, %q", l, rv, out)
		}
	}
}

// fullDisk takes nothing.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// A list that could not be written is not a list: a script that has
// it in a file is told by the status.
func TestWriteErrorFails(t *testing.T) {
	r := root(t, "a-1.0_1")
	for _, l := range [][]string{
		{"search", "a"}, {"-r", r, "list-installed", "--size"}, {"-r", r, "why", "a"},
		{"-r", r, "depends", "--tree", "a"}, {"-r", r, "status"}, {"-r", r, "info", "--short", "a"},
	} {
		f := &fake{answers: answers{
			"xbps-query -Rs -- a":                               {out: "[-] a-1.0_1 x\n"},
			"xbps-query -r " + r + " -p pkgver,short_desc -- a": {out: "a-1.0_1\nx\n"},
		}}
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: fullDisk{}, stderr: &errb, run: f.run}
		if rv := dispatch(e, l); rv != exitFailure || errb.String() != "slxbps: write error: no space left on device\n" {
			t.Errorf("%q: status %d, %q", l, rv, errb.String())
		}
	}
}

// So is any other command that only shows something, whatever else it
// can do; the change that was made and not told is no failure.
func TestWriteErrorOfEveryList(t *testing.T) {
	r := root(t, "a-1.0_1")
	run := func(l string, asRun func(string, []string, io.Writer) int) (int, string) {
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: fullDisk{}, stderr: &errb, run: asRun}
		rv := dispatch(e, append([]string{"-r", r}, strings.Fields(l)...))
		return rv, errb.String()
	}
	tool := func(_ string, args []string, w io.Writer) int {
		if w != nil && !slices.Contains(args, "-n") {
			if _, err := io.WriteString(w, "a-1.0_1: /x (regular file)\n"); err != nil {
				return 126
			}
		}
		return 0
	}
	if rv, errs := run("-y mark auto a", tool); rv != exitOK || errs != "" {
		t.Errorf("mark: status %d, %q", rv, errs)
	}
	for _, l := range []string{
		"help", "help install", "--help", "--version", "install --help", "install --version", "export",
		"search-file /x", "history", "history 1", "history --last 1", "history --package a", "history --since 1",
		"merge-conf", "delete-cache -n",
	} {
		if rv, errs := run(l, tool); rv != exitFailure || errs != "slxbps: write error: no space left on device\n" {
			t.Errorf("%s: status %d, %q", l, rv, errs)
		}
	}
}

// depends --full of a package with a dependency that no repository can
// satisfy fails, as the tool does, and says which: --tree draws it.
func TestDependsFullSaysWhatIsMissing(t *testing.T) {
	fixtureDepends = map[string][]string{"app-1_1": {"mid>=0", "gone>=1"}, "mid-1_1": {"lib>=2", "lib>=1"}}
	defer func() { fixtureDepends = nil }()
	r, repo := root(t), filepath.Join(t.TempDir(), "r")
	writeRepo(t, repo, "app-1_1", "mid-1_1", "lib-1_1")
	tool := "xbps-query -r " + r + " "
	f := &fake{answers: answers{
		tool + "--fulldeptree -x -- app":                              {rv: 2},
		tool + "--repository=" + repo + " -R --fulldeptree -x -- app": {rv: 19},
	}}
	want := "slxbps: mid-1_1 needs lib>=2, which nothing in the repositories satisfies\n" +
		"slxbps: app-1_1 needs gone>=1, which nothing in the repositories satisfies\n"
	for _, l := range [][]string{{"depends", "--full", "app"}, {"--json", "depends", "--full", "app"}} {
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", repo}, l...)...)
		if rv != 19 || out != "" || stderr != want {
			t.Errorf("%q: status %d, %q, %q", l, rv, out, stderr)
		}
	}
}

// A package that is known, and whose files cannot be read, is not one
// that does not exist: its file is gone from the repository, which the
// tool says, or its list of files from beside the package database,
// which it does not.
func TestFilesUnreadableIsNotNoPackage(t *testing.T) {
	r, repo := root(t, "inst-1_1"), filepath.Join(t.TempDir(), "r")
	writeRepo(t, repo, "foo-1_1")
	f := &fake{answers: answers{}}
	for _, p := range []string{"foo", "inst", "nope"} {
		f.answers["xbps-query -r "+r+" -f -- "+p] = struct {
			out string
			rv  int
		}{rv: 2}
		f.answers["xbps-query -r "+r+" --repository="+repo+" -R -f -- "+p] = struct {
			out string
			rv  int
		}{rv: 2}
	}
	for _, c := range [][]string{{"files"}, {"info", "-f"}, {"--json", "files"}} {
		for p, want := range map[string]string{
			"foo":  "slxbps: the files of foo cannot be read\n",
			"inst": "slxbps: the files of inst cannot be read\n",
			"nope": "slxbps: no package nope, installed or in the repositories\n",
		} {
			out, stderr, rv := slx(t, f, append(append([]string{"-r", r, "-R", repo}, c...), p)...)
			if rv != 2 || out != "" || stderr != want {
				t.Errorf("%q %s: status %d, %q, %q", c, p, rv, out, stderr)
			}
		}
	}
}

// files, show-file and info -f take a virtual package for the one that
// provides it, as info and depends do: the installed provider first. A
// package of that very name comes before a provider.
func TestFilesOfVirtualPackage(t *testing.T) {
	fixtureProvides = map[string][]string{"gawk-2_1": {"awk-2_1", "real-1_1"}, "mawk-1_1": {"pawk-1_1"}}
	defer func() { fixtureProvides = nil }()
	r, repo := root(t, "gawk-1_1"), filepath.Join(t.TempDir(), "r")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>state</key>", "<key>provides</key><array><string>awk-1_1</string></array><key>state</key>", 1)
	os.WriteFile(db, []byte(s), 0o644)
	writeRepo(t, repo, "gawk-2_1", "mawk-1_1", "real-1_1")
	tool := "xbps-query -r " + r + " "
	repos := tool + "--repository=" + repo + " -R "
	f := &fake{answers: answers{
		tool + "-f -- gawk-1_1": {out: "/usr/bin/gawk\n"}, repos + "-f -- gawk-2_1": {out: "/usr/bin/gawk2\n"},
		repos + "-f -- mawk-1_1": {out: "/usr/bin/mawk\n"}, repos + "-f -- real": {out: "/usr/bin/real\n"},
		tool + "--cat=/x -- gawk-1_1": {out: "text\n"},
	}}
	for _, p := range []string{"awk", "pawk", "real"} {
		for _, q := range []string{tool + "-f -- ", repos + "-f -- ", tool + "--cat=/x -- ", repos + "--cat=/x -- "} {
			if _, ok := f.answers[q+p]; !ok {
				a := f.answers[q+p]
				a.rv = 2
				f.answers[q+p] = a
			}
		}
	}
	// What the tool writes itself is looked at here.
	ask := func(args ...string) (string, string, int) {
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if w == nil {
				w = &out
			}
			return f.run(tool, args, w)
		}}
		rv := dispatch(e, append([]string{"-r", r}, args...))
		return out.String(), errb.String(), rv
	}
	for _, c := range []struct{ line, want string }{
		{"files awk", "/usr/bin/gawk\n"}, {"info -f awk", "/usr/bin/gawk\n"}, {"show-file awk /x", "text\n"},
		{"files -a awk", "/usr/bin/gawk2\n"}, {"files pawk", "/usr/bin/mawk\n"}, {"info -f pawk", "/usr/bin/mawk\n"},
		{"files real", "/usr/bin/real\n"},
	} {
		out, stderr, rv := ask(append([]string{"-R", repo}, strings.Fields(c.line)...)...)
		if rv != 0 || out != c.want || stderr != "" {
			t.Errorf("%s: status %d, %q, %q", c.line, rv, out, stderr)
		}
	}
	// Without a repository xbps-query ends with ENOTSUP.
	f.answers[tool+"-R -f -- awk"] = struct {
		out string
		rv  int
	}{rv: 95}
	if out, _, rv := ask("files", "awk"); rv != 0 || out != "/usr/bin/gawk\n" {
		t.Errorf("no repository: status %d, %q", rv, out)
	}
}

// why is asked of a virtual package as rdepends is: it is there for
// the reasons the package that provides it is.
func TestWhyVirtualPackage(t *testing.T) {
	r := root(t, "app-1_1 gawk", "gawk-1_1 +auto")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>pkgver</key><string>gawk-1_1</string>", "<key>pkgver</key><string>gawk-1_1</string><key>provides</key><array><string>awk-1_1</string></array>", 1)
	os.WriteFile(db, []byte(s), 0o644)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "why", "awk")
	if rv != 0 || out != "gawk-1_1 was installed as a dependency. It is needed by:\n  app-1_1 -> gawk-1_1\n" {
		t.Errorf("status %d, %q, %q", rv, out, stderr)
	}
}

// -p may be repeated, as check --only may: each is one more list of
// properties, and none is dropped.
func TestInfoPropertyRepeated(t *testing.T) {
	r := root(t, "a-1.0_1")
	f := &fake{}
	slx(t, f, "-r", r, "info", "-p", "pkgver", "-p", "state,license", "a")
	if want := "xbps-query -r " + r + " -p pkgver,state,license -- a"; len(f.calls) != 1 || f.calls[0] != want {
		t.Errorf("ran %q, want %q", f.calls, want)
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "info", "-p", "pkgver", "-p", "state", "a"))
	if !strings.Contains(got, `"properties":{"pkgver":"a-1.0_1","state":"installed"}`) {
		t.Errorf("json: %s", got)
	}
}

// A package named twice to check --conf-files is listed once.
func TestCheckConfFilesNamedTwice(t *testing.T) {
	r := root(t, "p-1.0_1")
	os.WriteFile(filepath.Join(r, "var/db/xbps/.p-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>conf_files</key><array><dict><key>file</key><string>/etc/p.conf</string><key>sha256</key><string>00</string></dict></array></dict></plist>
`), 0o644)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "check", "--conf-files", "p", "p")
	if rv != 0 || strings.Count(out, "/etc/p.conf") != 1 {
		t.Errorf("status %d, %q\n%s", rv, stderr, out)
	}
}

// The password of a repository is in no message: not in what the
// library says of an index it cannot read, nor in what import says of
// a repository of the file.
func TestNoPasswordInMessages(t *testing.T) {
	const url = "https://user:secret@example.org/r"
	r := root(t, "a-1.0_1")
	h := &xbps.Handle{Rootdir: r}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	index := repodataPath(h, url)
	os.MkdirAll(filepath.Dir(index), 0o755)
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: "no-index", Mode: 0o644})
	w.Close()
	os.WriteFile(index, b.Bytes(), 0o644)
	var said strings.Builder
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	xbps.Stderr = &said
	slx(t, &fake{}, "-r", r, "-R", url, "info", "--json", "a", "b")
	if !strings.Contains(said.String(), "https://***@example.org/r: ") || strings.Contains(said.String(), "secret") {
		t.Errorf("of an index that cannot be read: %q", said.String())
	}
	file := filepath.Join(t.TempDir(), "sel")
	os.WriteFile(file, []byte("repository "+url+"\npackage a\n"), 0o644)
	_, stderr, _ := slx(t, &fake{}, "-r", r, "-n", "import", file)
	if !strings.Contains(stderr, "the repository https://***@example.org/r is not configured here") {
		t.Errorf("import: %q", stderr)
	}
}

// --long of the lists describes each package: from the package
// database, and from the index of the first repository that has it.
func TestListsLong(t *testing.T) {
	r := root(t, "foo-1.0_1", "lib-1_1 +auto")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("<key>pkgver</key><string>foo-1.0_1</string>"),
		[]byte("<key>changelog</key><string>https://e.org/news</string><key>homepage</key><string>https://e.org</string>"+
			"<key>pkgver</key><string>foo-1.0_1</string><key>short_desc</key><string>a foo</string>"), 1)
	if err := os.WriteFile(db, b, 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	if out, stderr, rv := slx(t, f, "-r", r, "list-installed", "--long"); rv != 0 || stderr != "" || len(f.calls) != 0 ||
		out != "foo-1.0_1: a foo\n  Homepage:  https://e.org\n  Changes:   https://e.org/news\n\nlib-1_1\n" {
		t.Errorf("list-installed: status %d, ran %q, %q\n%s", rv, f.calls, stderr, out)
	}
	if out, _, _ := slx(t, f, "-r", r, "li", "-a", "-l"); out != "lib-1_1\n" {
		t.Errorf("list-installed -a:\n%s", out)
	}
	if got := compact(jsonOf(t, f, 0, "-r", r, "li", "-l")); !strings.Contains(got, `"changelog":"https://e.org/news","hold":false,"homepage":"https://e.org"`) || strings.Count(got, "short_desc") != 1 {
		t.Errorf("list-installed, json: %s", got)
	}

	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	fixtureHomepages = map[string]string{"foo-1.0_1": "https://first.org"}
	defer func() { fixtureHomepages = nil }()
	writeRepo(t, first, "foo-1.0_1")
	fixtureHomepages = map[string]string{"foo-1.0_1": "https://second.org", "bar-2_1": "https://bar.org"}
	writeRepo(t, second, "foo-1.0_1", "bar-2_1")
	f = &fake{answers: answers{
		"xbps-query -r " + r + " --repository=" + first + " --repository=" + second + " -Rs ": {out: "[*] foo-1.0_1 a package\n[-] bar-2_1   a package\n[*] foo-1.0_1 a package\n"},
	}}
	repos := []string{"-r", r, "-R", first, "-R", second, "list-available"}
	if out, stderr, rv := slx(t, f, append(repos, "--long")...); rv != 0 || stderr != "" ||
		out != "[*] foo-1.0_1: a package\n  Homepage:  https://first.org\n\n[-] bar-2_1: a package\n  Homepage:  https://bar.org\n" {
		t.Errorf("list-available: status %d, %q\n%s", rv, stderr, out)
	}
	if out, _, _ := slx(t, f, append(repos, "-l", "-U")...); out != "[-] bar-2_1: a package\n  Homepage:  https://bar.org\n" {
		t.Errorf("list-available -U:\n%s", out)
	}
	if got := compact(jsonOf(t, f, 0, append(repos, "--long")...)); strings.Count(got, `"homepage"`) != 2 {
		t.Errorf("list-available, json: %s", got)
	}
	if got := compact(jsonOf(t, f, 0, repos...)); strings.Contains(got, `"homepage"`) {
		t.Errorf("list-available without it, json: %s", got)
	}
}

// Without a repository the tool ends with ENOTSUP and says nothing,
// for a name that is not installed: that there is no such package is
// said, as with a repository that has none. And a virtual package that
// an installed one provides is that one, in every mode, though no
// repository has it.
func TestQueryWithoutRepository(t *testing.T) {
	r := root(t, "gawk-1_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>state</key>", "<key>provides</key><array><string>awk-1_1</string></array><key>state</key>", 1)
	os.WriteFile(db, []byte(s), 0o644)
	x := "xbps-query -r " + r + " "
	ask := func(noRepo int, line string) (string, string, int) {
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if w == nil {
				w = &out
			}
			call := tool + " " + strings.Join(args, " ")
			switch {
			case strings.HasPrefix(call, x+"-R "):
				return noRepo
			case strings.HasSuffix(call, " gawk-1_1"):
				io.WriteString(w, strings.TrimPrefix(call, x)+"\nrepository: https://u:secret@h/r\n")
				return 0
			}
			return int(syscall.ENOENT)
		}}
		rv := dispatch(e, append([]string{"-r", r, "--ignore-conf-repos"}, strings.Fields(line)...))
		return out.String(), errb.String(), rv
	}
	x += "-i "
	// ENOENT is what the tool ends with where a repository has none.
	for _, noRepo := range []int{int(syscall.ENOTSUP), int(syscall.ENOENT)} {
		for _, line := range []string{
			"files nope", "files --size nope", "info nope", "info -a nope", "info -s nope", "info -p pkgver nope",
			"depends nope", "rdepends nope", "show-file nope /x", "--json depends nope", "info -a awk", "depends -a awk",
		} {
			f := strings.Fields(line)
			name := f[len(f)-1]
			if name == "/x" {
				name = "nope"
			}
			out, stderr, rv := ask(noRepo, line)
			where := ", installed or in the repositories\n"
			if slices.Contains(f, "-a") {
				where = " in the repositories\n"
			}
			if rv != int(syscall.ENOENT) || out != "" || !strings.HasPrefix(stderr, "slxbps: no package "+name+where) {
				t.Errorf("%s, the tool ending with %d: status %d, %q, %q", line, noRepo, rv, out, stderr)
			}
		}
		for line, want := range map[string]string{
			"info awk":            "-- gawk-1_1\nrepository: https://***@h/r\n",
			"info -s awk":         "-p pkgver,short_desc -- gawk-1_1 - ",
			"info -x awk":         "-x -- gawk-1_1\n",
			"depends awk":         "-x -- gawk-1_1\n",
			"rdepends awk":        "-X -- gawk-1_1\n",
			"--json rdepends awk": "-X -- gawk-1_1",
		} {
			if out, stderr, rv := ask(noRepo, line); rv != 0 || !strings.Contains(out, want) || stderr != "" {
				t.Errorf("%s, the tool ending with %d: status %d, %q, %q", line, noRepo, rv, out, stderr)
			}
		}
	}
}

// xbps-query searches one property a run, and prints its values: with
// -p twice the last was searched and the first dropped without a word.
func TestSearchPropertyRepeated(t *testing.T) {
	r := root(t)
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "search", "-p", "maintainer", "-p", "license", "GPL")
	if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "search: --property takes one property") {
		t.Errorf("twice: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "search", "-p", "license", "GPL"); rv != 0 || len(f.calls) != 1 || !strings.Contains(f.calls[0], "--property=license") {
		t.Errorf("once: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// Every command takes a name for the same package: a package that has
// the name, installed or in a repository, before one that provides it,
// and an installed provider before one of the repositories.
func TestNameIsOnePackage(t *testing.T) {
	fixtureProvides = map[string][]string{"tool-2.0_1": {"virt-2_1"}, "prov2-1.0_1": {"virt-2_1"}}
	fixtureDepends = map[string][]string{"user-1_1": {"virt>=0"}}
	defer func() { fixtureProvides, fixtureDepends = nil, nil }()
	r := root(t, "tool-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>state</key>", "<key>provides</key><array><string>virt-1_1</string></array><key>state</key>", 1)
	os.WriteFile(db, []byte(s), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/xbps/.tool-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>files</key><array><dict><key>file</key><string>/usr/bin/of-tool-1.0_1</string></dict></array></dict></plist>
`), 0o644)
	real, provider := filepath.Join(t.TempDir(), "real"), filepath.Join(t.TempDir(), "provider")
	writeRepo(t, real, "virt-1.0_1", "user-1_1")
	writeRepo(t, provider, "tool-2.0_1", "user-1_1")
	// The first that provides it there is not the one installed.
	two := filepath.Join(t.TempDir(), "two")
	writeRepo(t, two, "tool-2.0_1", "prov2-1.0_1", "user-1_1")
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(conf, 0o755)
	for _, c := range []struct{ repo, pkg, want string }{
		{real, "virt", "virt-1.0_1"},
		{provider, "virt", "tool-1.0_1"},
		{provider, "virt-1_1", "tool-1.0_1"},
		{two, "-a virt", "prov2-1.0_1"},
		{two, "-a virt-2_1", "prov2-1.0_1"},
		{two, "virt-2_1", "prov2-1.0_1"},
		// A version of it that nothing provides.
		// (That there is none is for xbps-dgraph to say.)
		{provider, "virt-9.9_9", ""},
		{provider, "-a virt-9.9_9", ""},
	} {
		os.WriteFile(filepath.Join(conf, "r.conf"), []byte("repository="+c.repo+"\n"), 0o644)
		// The tool, which finds an installed package by its name alone,
		// and answers with the package it was asked for.
		run := func(out *strings.Builder) func(string, []string, io.Writer) int {
			return func(tool string, args []string, w io.Writer) int {
				if w == nil {
					w = out
				}
				h := &xbps.Handle{Rootdir: r}
				h.Init()
				pkg := args[len(args)-1]
				if strings.Contains(strings.Join(args, " "), "-R") {
					d, _ := h.RpoolGetPkg(pkg)
					if d == nil {
						d, _ = h.RpoolGetVirtualpkg(pkg)
					}
					if d == nil {
						return int(syscall.ENOENT)
					}
					if strings.Contains(strings.Join(args, " "), "--cat=/files.plist") {
						io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>files</key><array><dict><key>file</key><string>/usr/bin/of-`+d.Str("pkgver")+`</string></dict></array></dict></plist>
`)
						return 0
					}
					io.WriteString(w, d.Str("pkgver")+"\n")
					return 0
				}
				d := h.PkgdbGetPkg(pkg)
				if d == nil {
					return int(syscall.ENOENT)
				}
				io.WriteString(w, d.Str("pkgver")+"\n")
				return 0
			}
		}
		for _, line := range []string{
			"info virt", "info -p pkgver virt", "info -s virt", "info -x virt", "--json info virt", "blame virt",
			"files virt", "files --size virt", "--json files virt", "show-file virt /x",
			"depends virt", "--json depends virt", "depends --tree virt", "depends --graph virt",
			"rdepends virt", "rdepends --tree virt", "graph virt",
		} {
			line = strings.Replace(line, "virt", c.pkg, 1)
			var out, errb strings.Builder
			e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run(&out)}
			rv := dispatch(e, append([]string{"-r", r}, strings.Fields(line)...))
			other := "tool-"
			if strings.HasPrefix(c.want, "tool-") {
				other = "tool-2.0_1"
			}
			if c.want == "" {
				if rv != 2 || strings.Contains(out.String(), "tool") || (!strings.Contains(errb.String(), "virt-9.9_9") && !strings.Contains(line, "--graph")) {
					t.Errorf("%s, want no package: status %d, %q, %q", line, rv, out.String(), errb.String())
				}
				continue
			}
			if rv != 0 || !strings.Contains(out.String(), c.want) || strings.Contains(out.String(), other) {
				t.Errorf("%s, want %s: status %d, %q, %q", line, c.want, rv, out.String(), errb.String())
			}
		}
	}
}

// With --available the installed packages are not looked at, and are not
// named to who mistyped one.
func TestNoPackageAvailable(t *testing.T) {
	r, repo := root(t, "toolbox-1.0_1"), filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "toolbax-1.0_1")
	for line, want := range map[string]string{
		"depends --tree toolbux":    "slxbps: no package toolbux, installed or in the repositories\nslxbps: toolbux: did you mean toolbax or toolbox?\n",
		"depends --tree -a toolbux": "slxbps: no package toolbux in the repositories\nslxbps: toolbux: did you mean toolbax?\n",
	} {
		_, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "--ignore-conf-repos", "-R", repo}, strings.Fields(line)...)...)
		if rv != 2 || stderr != want {
			t.Errorf("%s: status %d, %q", line, rv, stderr)
		}
	}
}

// A regular expression that is none is said: the tool ends with EINVAL
// and says nothing, where that of search does.
func TestSearchFileBadRegex(t *testing.T) {
	r := root(t, "a-1.0_1")
	f := &fake{answers: answers{"xbps-query -r " + r + " -o --regex -- (": {rv: 22}}}
	for _, args := range [][]string{{}, {"--json"}, {"--quiet"}} {
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "search-file", "-e", "("}, args...)...); rv != 22 || stderr != "slxbps: search-file: ( is not a regular expression\n" {
			t.Errorf("%q: status %d, %q", args, rv, stderr)
		}
	}
}

// The indexes are read once for a run, whatever number of packages is
// asked for: gone after the first, they still answer for the next. The
// handle that has the package database reads none.
func TestRepositoriesReadOnce(t *testing.T) {
	fixtureProvides = map[string][]string{"tool-2.0_1": {"virt-2_1"}}
	defer func() { fixtureProvides = nil }()
	r, repo := root(t, "here-1.0_1"), filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "tool-2.0_1", "other-1.0_1")
	for _, available := range []bool{false, true} {
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard,
			opts: options{"rootdir": {r}, "ignore-conf-repos": {""}, "repository": {repo}}}
		if available {
			e.opts["available"] = []string{""}
		}
		h, err := e.packages()
		if err != nil {
			t.Fatal(err)
		}
		if d, _, _ := e.packageOf(h, "tool"); d == nil {
			t.Fatal("tool is not found")
		}
		if err := os.Rename(repo, repo+".gone"); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"virt", "other"} {
			if d, _, _ := e.packageOf(h, p); d == nil {
				t.Errorf("available %v: the index is read again for %s", available, p)
			}
		}
		if !available {
			if d, _ := h.RpoolGetPkg("other"); d != nil {
				t.Error("the handle with the package database has read the index too")
			}
		}
		os.Rename(repo+".gone", repo)
	}
}
