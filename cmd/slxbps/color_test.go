package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// onTerminal makes the tests' standard output and error a terminal of
// cols columns for the length of the test.
func onTerminal(t *testing.T, cols int) {
	t.Helper()
	oldTTY, oldCols := isTerminal, terminalCols
	isTerminal = func(io.Writer) bool { return true }
	terminalCols = func() int { return cols }
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	t.Cleanup(func() { isTerminal, terminalCols = oldTTY, oldCols })
}

// Colours on a terminal; the text the same, and never with
// --no-color, NO_COLOR, TERM=dumb or --json.
func TestColors(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	found := "[*] font-mono-1_1     A Mono font\n[-] fontconfig-2.15_1 Fonts, monospaced\n"
	f := func() *fake {
		return &fake{answers: answers{
			"xbps-query -Rs -- mono": {out: found},
			"xbps-query -Rs -- font": {out: found},
		}}
	}
	plain, _, _ := slx(t, f(), "search", "mono")

	onTerminal(t, 0)
	out, _, rv := slx(t, f(), "search", "mono")
	want := "[\033[32m*\033[0m] font-\033[1;31mmono\033[0m-1_1     A \033[1;31mMono\033[0m font\n" +
		"[-] fontconfig-2.15_1 Fonts, \033[1;31mmono\033[0mspaced\n"
	if rv != 0 || out != want {
		t.Errorf("coloured search: status %d\n%q\nwant\n%q", rv, out, want)
	}
	if stripped := strings.NewReplacer("\033[32m", "", "\033[1;31m", "", "\033[0m", "").Replace(out); stripped != found {
		t.Errorf("the text changed:\n%q", stripped)
	}
	if plain != found {
		t.Errorf("not on a terminal, the lines of the tool as they are: %q", plain)
	}
	// Several patterns: each is marked.
	if out, _, _ := slx(t, f(), "search", "font", "mono"); !strings.Contains(out, "\033[1;31mfont\033[0m-\033[1;31mmono\033[0m-1_1") {
		t.Errorf("several patterns: %q", out)
	}
	// A shell pattern is not marked: it matches name and version as
	// a whole.
	ff := &fake{answers: answers{"xbps-query -Rs -- mon*": {out: found}}}
	if out, _, _ := slx(t, ff, "search", "mon*"); strings.Contains(out, "\033[1;31m") {
		t.Errorf("a shell pattern was marked: %q", out)
	}

	// Off: no colour.
	for _, off := range [][]string{{"--no-color", "search", "mono"}, {"--json", "search", "mono"}} {
		ff := f()
		out, _, _ := slx(t, ff, off...)
		if strings.Contains(out, "\033[") {
			t.Errorf("%q: coloured: %q", off, out)
		}
	}
	for _, env := range [][2]string{{"NO_COLOR", "1"}, {"TERM", "dumb"}} {
		t.Setenv(env[0], env[1])
		if out, _, _ := slx(t, f(), "search", "mono"); out != found {
			t.Errorf("%s=%s: %q", env[0], env[1], out)
		}
		t.Setenv("NO_COLOR", "")
		t.Setenv("TERM", "xterm")
	}

	// Errors: the slxbps: before them.
	if _, stderr, _ := slx(t, &fake{}, "frobnicate"); !strings.HasPrefix(stderr, "\033[1m\033[31mslxbps:\033[0m unknown command") {
		t.Errorf("error: %q", stderr)
	}
}

// Cut to the width of the terminal as xbps-query cuts: what snprintf
// leaves of cols-1 bytes, the last three dots.
func TestSearchCutToWidth(t *testing.T) {
	found := "[-] a-1_1 0123456789abcdefghij\n[-] b-1_1 short\n"
	onTerminal(t, 20)
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query -Rs -- zz": {out: found}}}
	out, _, _ := slx(t, f, "--no-color", "search", "zz")
	// --no-color on a terminal: cut as the tool cuts.
	if out != "[-] a-1_1 012345...\n[-] b-1_1 short\n" {
		t.Errorf("--no-color: %q", out)
	}
	out, _, _ = slx(t, f, "search", "zz")
	if want := "[-] a-1_1 012345...\n[-] b-1_1 short\n"; out != want {
		t.Errorf("cut: %q, want %q", out, want)
	}
	if n := len("[-] a-1_1 012345..."); n != 19 {
		t.Errorf("width %d", n)
	}
	// Narrower than "..." needs, cut all the same, as snprintf() cuts.
	onTerminal(t, 4)
	if out, _, _ = slx(t, f, "search", "zz"); out != "[-]\n[-]\n" {
		t.Errorf("4 columns: %q", out)
	}
	// A pattern that matches the empty text marks only what it finds.
	onTerminal(t, 0)
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query -Rs --regex -- a|": {out: "[-] ba-1_1 x\n"}}}
	if out, _, _ = slx(t, f, "search", "-e", "a|"); out != "[-] b\033[1;31ma\033[0m-1_1 x\n" {
		t.Errorf("empty matches: %q, ran %q", out, f.calls)
	}
}

// Tables keep their columns: widths counted on the text, the colours
// around it.
func TestColoredTable(t *testing.T) {
	onTerminal(t, 0)
	var b strings.Builder
	e := &env{stdout: &b, opts: options{}}
	e.table([]string{"PACKAGE", "ACTION", "REPOSITORY"}, [][]string{{"foo", "install", "/r"}, {"barbaz", "remove", "/r"}})
	want := "\033[1mPACKAGE\033[0m  \033[1mACTION\033[0m   \033[1mREPOSITORY\033[0m\n" +
		"foo      \033[32minstall\033[0m  /r\n" +
		"barbaz   \033[31mremove\033[0m   /r\n"
	if b.String() != want {
		t.Errorf("%q\nwant\n%q", b.String(), want)
	}
	// Not coloured, the same columns as text/tabwriter makes.
	var p strings.Builder
	e = &env{stdout: &p, opts: options{"no-color": {""}}}
	e.table([]string{"PACKAGE", "ACTION", "REPOSITORY"}, [][]string{{"foo", "install", "/r"}, {"barbaz", "remove", "/r"}})
	if got := strings.NewReplacer("\033[1m", "", "\033[32m", "", "\033[31m", "", "\033[0m", "").Replace(b.String()); got != p.String() {
		t.Errorf("columns differ:\n%q\n%q", got, p.String())
	}
}

// list-installed --install-info: what the package database says of
// each package, as a table and as JSON.
func TestInstallInfo(t *testing.T) {
	r := root(t)
	db := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>bar</key><dict><key>automatic-install</key><true/><key>pkgver</key><string>bar-2.0_1</string><key>state</key><string>installed</string></dict>
<key>foo</key><dict><key>hold</key><true/><key>install-date</key><string>2026-12-08 09:05 EET</string><key>pkgver</key><string>foo-1.0_1</string><key>repolock</key><true/><key>repository</key><string>https://e.org/r</string><key>state</key><string>installed</string></dict>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, rv := slx(t, &fake{}, "-r", r, "li", "-i")
	want := "PACKAGE  VERSION  REASON  FLAGS          INSTALLED             REPOSITORY\n" +
		"bar      2.0_1    auto    -              -                     -\n" +
		"foo      1.0_1    manual  hold,repolock  2026-12-08 09:05 EET  https://e.org/r\n"
	if rv != 0 || out != want {
		t.Errorf("status %d\n%s", rv, out)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "li", "-i", "-H"); !strings.HasPrefix(out, "PACKAGE") || strings.Contains(out, "bar") || !strings.Contains(out, "foo") {
		t.Errorf("-H:\n%s", out)
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "li", "--install-info"))
	if want := `[{"automatic":true,"hold":false,"install_date":"","name":"bar","pkgver":"bar-2.0_1","repolock":false,"repository":"","state":"installed","version":"2.0_1"},{"automatic":false,"hold":true,"install_date":"2026-12-08 09:05 EET","name":"foo","pkgver":"foo-1.0_1","repolock":true,"repository":"https://e.org/r","state":"installed","version":"1.0_1"}]`; got != want {
		t.Errorf("--json:\n%s\nwant\n%s", got, want)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "li", "-i", "--date"); rv != exitUsage || !strings.Contains(stderr, "only one of --size, --date and --install-info") {
		t.Errorf("with --date: status %d, %q", rv, stderr)
	}
}

// list-upgrades --install-info: each package of the upgrade with what
// the package database says of the version installed; one that comes
// new has none of it.
func TestListUpgradesInstallInfo(t *testing.T) {
	r := root(t)
	db := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>bar</key><dict><key>automatic-install</key><true/><key>pkgver</key><string>bar-2.0_1</string><key>state</key><string>installed</string></dict>
<key>foo</key><dict><key>install-date</key><string>2026-12-08 09:05 EET</string><key>pkgver</key><string>foo-1.0_1</string><key>repolock</key><true/><key>repository</key><string>https://e.org/r</string><key>state</key><string>installed</string></dict>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(db), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{
		"xbps-install -r " + r + " --repository=/repo -u -n": {out: "bar-2.1_1 update noarch https://e.org/r 10 20\nfoo-1.1_1 update noarch https://e.org/r 10 20\nnew-0.3_2 install x86_64 https://e.org/r 1 2\n"},
	}}
	out, _, rv := slx(t, f, "-r", r, "-R", "/repo", "lu", "-i")
	want := "PACKAGE  INSTALLED  NEW    ACTION   REASON  FLAGS     DATE                  FROM\n" +
		"bar      2.0_1      2.1_1  update   auto    -         -                     -\n" +
		"foo      1.0_1      1.1_1  update   manual  repolock  2026-12-08 09:05 EET  https://e.org/r\n" +
		"new      -          0.3_2  install  -       -         -                     -\n"
	if rv != 0 || !strings.HasPrefix(out, want) || !strings.Contains(out[len(want):], "to download") {
		t.Errorf("status %d\n%s", rv, out)
	}
	got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "list-upgrades", "--install-info"))
	foo := `"install_info":{"automatic":false,"hold":false,"install_date":"2026-12-08 09:05 EET","name":"foo","pkgver":"foo-1.0_1","repolock":true,"repository":"https://e.org/r","state":"installed","version":"1.0_1"}`
	if !strings.Contains(got, foo) || strings.Count(got, "install_info") != 2 || strings.Contains(got, `"name":"new","new":"0.3_2","repository":"https://e.org/r","install_info"`) {
		t.Errorf("--json:\n%s", got)
	}
	// Without --install-info, nothing of that.
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "list-upgrades")); strings.Contains(got, "install_info") {
		t.Errorf("--json without it: %s", got)
	}
	// --long describes from the index, this from the database: one.
	g := &fake{}
	if _, stderr, rv := slx(t, g, "-r", r, "-R", "/repo", "lu", "-i", "-l"); rv != exitUsage || !strings.Contains(stderr, "only one of --long and --install-info") || len(g.calls) != 0 {
		t.Errorf("with --long: status %d, %q", rv, stderr)
	}
}

// info --short: one line a package, of two properties the tool gives.
func TestInfoShort(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	f := &fake{answers: answers{
		"xbps-query -p pkgver,short_desc -- foo":     {out: "foo-1.0_1\nThe foo\n"},
		"xbps-query -p pkgver,short_desc -- bar":     {rv: 2},
		"xbps-query -R -p pkgver,short_desc -- bar":  {out: "bar-2.0_1\nThe bar, in the repositories\n"},
		"xbps-query -p pkgver,short_desc -- nodesc":  {out: "nodesc-1_1\n"},
		"xbps-query -p pkgver,short_desc -- gone":    {rv: 2},
		"xbps-query -R -p pkgver,short_desc -- gone": {rv: 2},
	}}
	out, stderr, rv := slx(t, f, "info", "-s", "foo", "bar", "nodesc", "gone")
	want := "foo-1.0_1 - The foo\nbar-2.0_1 - The bar, in the repositories\nnodesc-1_1\n"
	if rv != 2 || out != want || !strings.Contains(stderr, "no package gone, installed or in the repositories") {
		t.Errorf("status %d, %q\n%q", rv, stderr, out)
	}
	// What a tool that fails says is not lost.
	f = &fake{answers: answers{"xbps-query -p pkgver,short_desc -- broken": {out: "half of it\n", rv: 5}}}
	if out, _, rv := slx(t, f, "info", "-s", "broken"); rv != 5 || out != "half of it\n" {
		t.Errorf("failing: status %d, %q", rv, out)
	}
	for _, with := range []string{"-f", "-x", "-X", "--json", "-p=pkgver"} {
		if _, stderr, rv := slx(t, &fake{}, "info", "--short", with, "foo"); rv != exitUsage || !strings.Contains(stderr, "--short is one line a package") {
			t.Errorf("%s: status %d, %q", with, rv, stderr)
		}
	}
}

// One repository alone: by its name in list-repo or its URL, the
// configured ones left out.
func TestOnlyRepository(t *testing.T) {
	r := t.TempDir()
	for _, line := range []string{"add-repo one https://example.org/one", "add-repo two /srv/two", "add-repo off /srv/off", "disable-repo off"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 {
			t.Fatalf("%s: %s", line, stderr)
		}
	}
	for _, c := range []struct {
		line string
		want string
		says string // on stderr, "" for nothing
	}{
		{"la one", "xbps-query -r " + r + " --repository=https://example.org/one -i -Rs ", ""},
		{"la /srv/two", "xbps-query -r " + r + " --repository=/srv/two -i -Rs ", ""},
		// A disabled one is asked when it is named.
		{"la off", "xbps-query -r " + r + " --repository=/srv/off -i -Rs ", "off is disabled: its packages are as its index was when last fetched"},
		{"search --from two foo", "xbps-query -r " + r + " --repository=/srv/two -i -Rs -- foo", ""},
		{"fetch -o /dl --from one foo", "xbps-install -r " + r + " -c /dl --repository=https://example.org/one -i -y -D -- foo", ""},
		// A --repository given beside is not asked: the one named is.
		{"-R /srv/x la two", "xbps-query -r " + r + " --repository=/srv/two -i -Rs ", "only /srv/two is asked; not /srv/x"},
		{"-R /srv/x la /srv/x", "xbps-query -r " + r + " --repository=/srv/x -i -Rs ", ""},
		{"-R /srv/x -R /srv/y la /srv/x", "xbps-query -r " + r + " --repository=/srv/x -i -Rs ", ""},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if rv != 0 || len(f.calls) != 1 || f.calls[0] != c.want || (c.says == "") != (stderr == "") || !strings.Contains(stderr, c.says) {
			t.Errorf("%s: status %d, ran %q, %q\nwant %q", c.line, rv, f.calls, stderr, c.want)
		}
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "la", "nowhere"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, `no repository nowhere: "slxbps list-repo" lists them`) {
		t.Errorf("unknown: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	if _, stderr, rv := slx(t, f, "-r", r, "search", "-i", "--from", "one", "foo"); rv != exitUsage || !strings.Contains(stderr, "not with --installed") {
		t.Errorf("--installed: status %d, %q", rv, stderr)
	}
	if _, stderr, rv := slx(t, f, "-r", r, "la", "one", "two"); rv != exitUsage || !strings.Contains(stderr, "too many arguments") {
		t.Errorf("two: status %d, %q", rv, stderr)
	}
}

// On a terminal, an operation recorded says its number and the way
// back; in a pipe, nothing is added to what the tools say.
func TestRecordedSaysSo(t *testing.T) {
	r := root(t, "foo-1.0_1")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	installs := func(pkgs ...string) func(string, []string, io.Writer) int {
		return func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" && !strings.Contains(strings.Join(args, " "), " -n") {
				setPkgdb(t, r, pkgs...)
			}
			return 0
		}
	}
	run := func(f func(string, []string, io.Writer) int, args ...string) string {
		var out, errb strings.Builder
		if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f}, args); rv != 0 {
			t.Fatalf("%q: status %d, %s", args, rv, errb.String())
		}
		return out.String()
	}
	if out := run(installs("foo-1.0_1", "bar-1.0_1"), "-r", r, "-y", "install", "bar"); out != "" {
		t.Errorf("in a pipe: %q", out)
	}
	onTerminal(t, 0)
	want := "\033[2mRecorded as operation 3: \"slxbps history 3\" shows it, \"slxbps history --undo\" takes it back.\033[0m\n"
	if out := run(installs("foo-1.0_1", "bar-1.0_1", "baz-1.0_1"), "-r", r, "-y", "install", "baz"); out != want {
		t.Errorf("on a terminal: %q", out)
	}
	// Nothing changed, nothing recorded, nothing said.
	if out := run(installs("foo-1.0_1", "bar-1.0_1", "baz-1.0_1"), "-r", r, "-y", "install", "baz"); out != "" {
		t.Errorf("no change: %q", out)
	}
	// Processes that run what the operation replaced, and a kernel it
	// took away: said after it, of the root it changed. What ran
	// replaced files before it is not its doing, and not said.
	defer func(f func(string) *restartState) { stillRunning = f }(stillRunning)
	state := func(reboot bool, stale ...string) *restartState {
		n := len(stale)
		st := &restartState{Processes: &n, Reboot: reboot, stale: map[string]bool{}}
		for _, k := range stale {
			st.stale[k] = true
		}
		return st
	}
	scans := func(asked *[]string, states ...*restartState) func(string) *restartState {
		return func(rootdir string) *restartState {
			*asked = append(*asked, rootdir)
			st := states[0]
			states = states[1:]
			return st
		}
	}
	var asked []string
	stillRunning = scans(&asked, state(false, "7 /usr/lib/old.so"), state(true, "7 /usr/lib/old.so", "8 /usr/lib/libssl.so.3", "9 /usr/lib/libssl.so.3", "9 /usr/lib/libcrypto.so.3"))
	out := run(installs("foo-1.0_1", "bar-1.0_1", "baz-1.0_1", "qux-1.0_1"), "-r", r, "-y", "install", "qux")
	if !strings.HasSuffix(out, "takes it back.\033[0m\n"+
		"\033[2m2 processes still run files that were replaced: \"slxbps needs-restart\" lists them.\033[0m\n"+
		"\033[2mThe modules of the running kernel are gone: reboot to run the kernel installed.\033[0m\n") || !reflect.DeepEqual(asked, []string{r, r}) {
		t.Errorf("still running, asked of %q: %q", asked, out)
	}
	// A reboot owed already, and a process newly: the process alone.
	stillRunning = scans(&asked, state(true), state(true, "8 /usr/lib/libssl.so.3"))
	if out := run(installs("foo-1.0_1", "bar-1.0_1", "baz-1.0_1"), "-r", r, "-y", "install", "baz"); !strings.HasSuffix(out, "takes it back.\033[0m\n\033[2m1 process still runs files that were replaced: \"slxbps needs-restart\" lists it.\033[0m\n") {
		t.Errorf("one: %q", out)
	}
	// Only what was stale before: nothing said.
	stillRunning = scans(&asked, state(true, "8 /usr/lib/libssl.so.3"), state(true, "8 /usr/lib/libssl.so.3"))
	if out := run(installs("foo-1.0_1", "bar-1.0_1"), "-r", r, "-y", "install", "bar"); strings.Count(out, "\n") != 1 {
		t.Errorf("as before: %q", out)
	}
	// Not all processes could be read: nothing said.
	stillRunning = scans(&asked, &restartState{}, &restartState{Reboot: true})
	if out := run(installs("foo-1.0_1", "bar-1.0_1", "baz-1.0_1"), "-r", r, "-y", "install", "baz"); strings.Count(out, "\n") != 1 {
		t.Errorf("partial: %q", out)
	}
}

// On a terminal, info of an installed package ends with what the
// repositories have of it; in a pipe, with --short or -p, nothing.
func TestInfoRepositoryNote(t *testing.T) {
	r := root(t, "foo-1.0_1")
	q := "xbps-query -r " + r + " "
	type answer = struct {
		out string
		rv  int
	}
	props := "pkgver: foo-1.0_1\nshort_desc: foo\n"
	for there, want := range map[string]string{
		"foo-1.1_1": "In the repositories: foo-1.1_1, an update (\"slxbps upgrade foo\").",
		"foo-1.0_1": "In the repositories: the same version.",
		"foo-0.9_1": "In the repositories: foo-0.9_1, older than this one.",
		"":          "In the repositories: not there.",
	} {
		a := map[string]answer{
			q + "-- foo":              {out: props},
			q + "-p pkgver -- foo":    {out: "foo-1.0_1\n"},
			q + "-R -p pkgver -- foo": {out: there + "\n"},
		}
		if there == "" {
			a[q+"-R -p pkgver -- foo"] = answer{rv: 2}
		}
		// The properties pass through slxbps, which hides a password
		// in the repository's URL: what follows them is what it adds.
		if out, _, _ := slx(t, &fake{answers: a}, "-r", r, "info", "foo"); out != props {
			t.Errorf("in a pipe: %q", out)
		}
		t.Run(there, func(t *testing.T) {
			onTerminal(t, 0)
			out, stderr, rv := slx(t, &fake{answers: a}, "-r", r, "info", "foo")
			if rv != 0 || out != props+sgrFaint+want+sgrReset+"\n" {
				t.Errorf("status %d, %q, %q", rv, out, stderr)
			}
			for _, args := range [][]string{{"info", "-s", "foo"}, {"info", "-p", "pkgver", "foo"}} {
				f := &fake{answers: a}
				slx(t, f, append([]string{"-r", r}, args...)...)
				if len(f.calls) != 1 {
					t.Errorf("%q: ran %q", args, f.calls)
				}
			}
		})
	}
}

// The same version in two repositories is listed once, as and where
// the tool first lists it; another version stays.
func TestSearchOnceEach(t *testing.T) {
	found := "[*] vim-9.2_1      Vim\n[-] gvim-9.2_1     Vim GTK\n[-] apvlv-0.5_1    Vim-like\n[*] vim-9.2_1      Vim\n[-] gvim-9.1_1     Vim GTK\n"
	f := func() *fake {
		return &fake{answers: answers{"xbps-query -Rs -- vim": {out: found}, "xbps-query -Rs -- gvim": {out: "[-] gvim-9.2_1 Vim GTK\n[-] gvim-9.2_1 Vim GTK\n[-] gvim-9.1_1 Vim GTK\n"}}}
	}
	want := "[*] vim-9.2_1      Vim\n[-] gvim-9.2_1     Vim GTK\n[-] apvlv-0.5_1    Vim-like\n[-] gvim-9.1_1     Vim GTK\n"
	if out, _, _ := slx(t, f(), "search", "vim"); out != want {
		t.Errorf("plain:\n%s", out)
	}
	if out, _, _ := slx(t, f(), "search", "--name", "vim"); out != "[*] vim-9.2_1      Vim\n[-] gvim-9.2_1     Vim GTK\n[-] gvim-9.1_1     Vim GTK\n" {
		t.Errorf("--name:\n%s", out)
	}
	if got := compact(jsonOf(t, f(), 0, "search", "vim")); strings.Count(got, `"pkgver":"vim-9.2_1"`) != 1 || strings.Count(got, `"pkgver":"gvim-9.1_1"`) != 1 {
		t.Errorf("json: %s", got)
	}
	if out, _, _ := slx(t, f(), "search", "vim", "gvim"); out != "[-] gvim-9.2_1    Vim GTK\n[-] gvim-9.1_1    Vim GTK\n" {
		t.Errorf("several patterns:\n%q", out)
	}
	onTerminal(t, 0)
	if out, _, _ := slx(t, f(), "--no-color", "search", "vim"); out != want {
		t.Errorf("on a terminal:\n%s", out)
	}
}
