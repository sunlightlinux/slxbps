package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

type answers = map[string]struct {
	out string
	rv  int
}

// What the commands of cmd_more.go run. Those that are recorded are
// given --no-history, or an empty root to record in.
func TestMoreCommandsRun(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct {
		line string
		want []string
	}{
		{"depends foo", []string{"xbps-query -x -- foo"}},
		{"deps --full foo", []string{"xbps-query --fulldeptree -x -- foo"}},
		{"deps -a foo", []string{"xbps-query -R -x -- foo"}},
		{"depends --available --full foo", []string{"xbps-query -R --fulldeptree -x -- foo"}},
		{"-r /mnt -R /repo -v depends foo", []string{"xbps-query -r /mnt -v -x -- foo"}},
		{"rdepends foo", []string{"xbps-query -X -- foo"}},
		{"rdeps -a foo", []string{"xbps-query -R -X -- foo"}},
		{"files foo", []string{"xbps-query -f -- foo"}},
		{"fl -a foo", []string{"xbps-query -R -f -- foo"}},
		{"show-file foo /etc/foo.conf", []string{"xbps-query --cat=/etc/foo.conf -- foo"}},
		{"cat -a foo /etc/foo.conf", []string{"xbps-query -R --cat=/etc/foo.conf -- foo"}},
		{"cat -C /c -- foo -odd", []string{"xbps-query -C /c --cat=-odd -- foo"}},
		{"--no-history mark auto foo bar", []string{"xbps-pkgdb -m auto -- foo bar"}},
		{"--no-history mark manual foo", []string{"xbps-pkgdb -m manual -- foo"}},
		{"-r " + root + " mark manual foo", []string{"xbps-pkgdb -r " + root + " -m manual -- foo"}},
		{"--no-history repolock foo bar", []string{"xbps-pkgdb -m repolock -- foo bar"}},
		{"--no-history repounlock foo", []string{"xbps-pkgdb -m repounlock -- foo"}},
		{"-r " + root + " -R /repo -y -v repolock foo", []string{"xbps-pkgdb -r " + root + " -v -m repolock -- foo"}},
		{"-r " + root + " repounlock foo", []string{"xbps-pkgdb -r " + root + " -m repounlock -- foo"}},
		{"alternatives", []string{"xbps-alternatives -l"}},
		{"alt vi", []string{"xbps-alternatives -l -g vi"}},
		// Of the common options xbps-alternatives is given these four.
		{"-r /mnt -C /c -c /cache -R /repo -y -v -d alt", []string{"xbps-alternatives -r /mnt -C /c -v -d -l"}},
		{"alternatives --set nvi", []string{"xbps-alternatives -s nvi"}},
		{"alt -s nvi -g vi", []string{"xbps-alternatives -s nvi -g vi"}},
		{"alt --group=vi --set=nvi -r /mnt", []string{"xbps-alternatives -r /mnt -s nvi -g vi"}},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, strings.Fields(c.line)...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, c.want) {
			t.Errorf("slxbps %s\n ran %q\nwant %q\n(status %d, stderr %q)", c.line, f.calls, c.want, rv, stderr)
		}
	}
}

// The queries of one package show the installed one, and the
// repository's when there is none installed.
func TestMoreQueriesFallBackToTheRepositories(t *testing.T) {
	for _, c := range []struct {
		line, local, repo string
	}{
		{"depends foo", "xbps-query -x -- foo", "xbps-query -R -x -- foo"},
		{"depends --full foo", "xbps-query --fulldeptree -x -- foo", "xbps-query -R --fulldeptree -x -- foo"},
		{"rdepends foo", "xbps-query -X -- foo", "xbps-query -R -X -- foo"},
		{"files foo", "xbps-query -f -- foo", "xbps-query -R -f -- foo"},
		{"show-file foo /f", "xbps-query --cat=/f -- foo", "xbps-query -R --cat=/f -- foo"},
	} {
		f := &fake{answers: answers{c.local: {rv: 2}}}
		_, stderr, rv := slx(t, f, strings.Fields(c.line)...)
		if want := []string{c.local, c.repo}; rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, want) {
			t.Errorf("slxbps %s: ran %q, status %d, stderr %q", c.line, f.calls, rv, stderr)
		}
		f = &fake{answers: answers{c.local: {rv: 2}, c.repo: {rv: 2}}}
		_, stderr, rv = slx(t, f, strings.Fields(c.line)...)
		if rv != 2 || !strings.Contains(stderr, "no package foo, installed or in the repositories") {
			t.Errorf("slxbps %s, neither: status %d, stderr %q", c.line, rv, stderr)
		}
		// Another failure is not "no such package": nothing more is asked.
		f = &fake{answers: answers{c.local: {rv: 19}}}
		_, stderr, rv = slx(t, f, strings.Fields(c.line)...)
		if rv != 19 || stderr != "" || len(f.calls) != 1 {
			t.Errorf("slxbps %s, failing: ran %q, status %d, stderr %q", c.line, f.calls, rv, stderr)
		}
	}
}

// A tool's exit status is the command's.
func TestMoreStatusIsPassedOn(t *testing.T) {
	for line, call := range map[string]string{
		"deps -a foo":                    "xbps-query -R -x -- foo",
		"rdeps -a foo":                   "xbps-query -R -X -- foo",
		"files -a foo":                   "xbps-query -R -f -- foo",
		"cat -a foo /f":                  "xbps-query -R --cat=/f -- foo",
		"--no-history mark auto foo":     "xbps-pkgdb -m auto -- foo",
		"--no-history repolock foo":      "xbps-pkgdb -m repolock -- foo",
		"--no-history repounlock foo":    "xbps-pkgdb -m repounlock -- foo",
		"alternatives":                   "xbps-alternatives -l",
		"alternatives vi":                "xbps-alternatives -l -g vi",
		"alternatives --set nvi":         "xbps-alternatives -s nvi",
		"alternatives -s nvi --group vi": "xbps-alternatives -s nvi -g vi",
	} {
		f := &fake{answers: answers{call: {rv: 22}}}
		if _, _, rv := slx(t, f, strings.Fields(line)...); rv != 22 || !reflect.DeepEqual(f.calls, []string{call}) {
			t.Errorf("slxbps %s: status %d, ran %q", line, rv, f.calls)
		}
	}
}

func TestMoreUsageErrors(t *testing.T) {
	for _, c := range []struct {
		line string
		want string
	}{
		{"depends", "depends: missing argument: PACKAGE"},
		{"deps a b", "depends: too many arguments"},
		{"depends --frob a", "depends: unknown option --frob"},
		{"rdepends", "rdepends: missing argument: PACKAGE"},
		{"rdeps a b", "rdepends: too many arguments"},
		{"rdepends --full a", "rdepends: unknown option --full"},
		{"files", "files: missing argument: PACKAGE"},
		{"fl a b", "files: too many arguments"},
		{"files --full a", "files: unknown option --full"},
		{"show-file a", "show-file: missing argument: PACKAGE FILE"},
		{"cat a /b /c", "show-file: too many arguments"},
		{"mark", "mark: missing argument: auto|manual PACKAGE..."},
		{"mark auto", "mark: missing argument: auto|manual PACKAGE..."},
		{"mark hold a", `mark: "hold" is neither auto nor manual`},
		{"mark a manual", `mark: "a" is neither auto nor manual`},
		{"repolock", "repolock: missing argument: PACKAGE..."},
		{"repounlock", "repounlock: missing argument: PACKAGE..."},
		{"alternatives a b", "alternatives: too many arguments"},
		{"alternatives --set", "alternatives: option --set needs an argument"},
		{"alt -g vi", "alternatives: --group goes with --set"},
		{"alt vi -s nvi", "alternatives: with --set the group is given with --group"},
		// These tools have no dry run and would make the change.
		{"-n mark auto a", "mark: --dry-run is not supported here"},
		{"-n repolock a", "repolock: --dry-run is not supported here"},
		{"repounlock -n a", "repounlock: --dry-run is not supported here"},
		{"-n alt -s nvi", "alternatives: --dry-run is not supported here"},
	} {
		f := &fake{}
		args := append([]string{"-r", t.TempDir()}, strings.Fields(c.line)...)
		_, stderr, rv := slx(t, f, args...)
		if rv != exitUsage || !strings.Contains(stderr, c.want) || len(f.calls) != 0 {
			t.Errorf("slxbps %s: status %d, ran %q, stderr %q", c.line, rv, f.calls, stderr)
		}
	}
	// Listing changes nothing: a dry run of it is the listing.
	f := &fake{}
	if _, _, rv := slx(t, f, "-n", "alternatives"); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-alternatives -l"}) {
		t.Errorf("-n alternatives: status %d, ran %q", rv, f.calls)
	}
}

// mark, repolock and repounlock are recorded when they change the
// package database, under their own name.
func TestMoreMarksAreRecorded(t *testing.T) {
	pkgdb := func(root, key string) {
		t.Helper()
		dir := filepath.Join(root, "var/db/xbps")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		doc := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>foo</key>
	<dict>
		<key>` + key + `</key>
		<true/>
		<key>pkgver</key>
		<string>foo-1.0_1</string>
		<key>state</key>
		<string>installed</string>
	</dict>
</dict>
</plist>
`
		if err := os.WriteFile(filepath.Join(dir, xbps.PkgdbFile), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ line, before, after, kind string }{
		{"mark auto foo", "x-none", "automatic-install", "mark"},
		{"repolock foo", "x-none", "repolock", "repolock"},
		{"repounlock foo", "repolock", "x-none", "repounlock"},
	} {
		root := t.TempDir()
		pkgdb(root, c.before)
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
		// The tool's part: the package database with the mark in it.
		e.run = func(string, []string, io.Writer) int { pkgdb(root, c.after); return 0 }
		if rv := dispatch(e, append([]string{"-r", root}, strings.Fields(c.line)...)); rv != 0 || errb.Len() != 0 {
			t.Fatalf("slxbps %s: status %d, stderr %q", c.line, rv, errb.String())
		}
		last, err := history.Open(root).Last()
		if err != nil || last == nil || last.Type != c.kind {
			t.Errorf("slxbps %s: recorded %+v, %v", c.line, last, err)
		}
	}
}

// upgrade --exclude: the packages named are on hold for the run and
// released after it, whatever the run did; one that is on hold
// already is left as it is.
func TestUpgradeExclude(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1", "held-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>pkgver</key><string>held-1.0_1", "<key>hold</key><true/><key>pkgver</key><string>held-1.0_1", 1)
	if s == string(data) {
		t.Fatal("no hold was set")
	}
	os.WriteFile(db, []byte(s), 0o644)
	p := "xbps-pkgdb -r " + r
	up := "xbps-install -r " + r + " --repository=/repo -y -u -S"
	type answer = struct {
		out string
		rv  int
	}
	for _, c := range []struct {
		name string
		fail map[string]answer
		want []string
		rv   int
		msg  string
	}{
		{"held, upgraded, released", nil, []string{p + " -m hold -- a b", up, p + " -m unhold -- a b"}, 0, ""},
		{"released when the upgrade fails", map[string]answer{up: {rv: 19}}, []string{p + " -m hold -- a b", up, p + " -m unhold -- a b"}, 19, ""},
		{"the hold fails: nothing runs, what was held is released", map[string]answer{p + " -m hold -- a b": {rv: 5}},
			[]string{p + " -m hold -- a b", p + " -m unhold -- a b"}, 5, ""},
		{"the release fails: said, with the way out", map[string]answer{p + " -m unhold -- a b": {rv: 5}},
			[]string{p + " -m hold -- a b", up, p + " -m unhold -- a b"}, 5, "still on hold, from --exclude: a b"},
	} {
		f := &fake{answers: c.fail}
		_, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "-x", "a", "--exclude=held", "-x", "b")
		if rv != c.rv || !reflect.DeepEqual(f.calls, c.want) || !strings.Contains(stderr, c.msg) {
			t.Errorf("%s: status %d, stderr %q\n ran %q\nwant %q", c.name, rv, stderr, f.calls, c.want)
		}
	}
	// The release that failed left its note: the next operation
	// releases those packages before it does anything, says so, and
	// the note is gone. Only "held" is excluded here, on hold
	// already: no tool for the marks of this run.
	note := filepath.Join(r, "var/db/slxbps/held-for-upgrade")
	if data, _ := os.ReadFile(note); string(data) != "a\nb\n" {
		t.Fatalf("note: %q", data)
	}
	f := &fake{}
	_, stderr, _ := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "-x", "held")
	if !reflect.DeepEqual(f.calls, []string{p + " -m unhold -- a b", up}) || !strings.Contains(stderr, "interrupted \"upgrade --exclude\" left on hold: a b") || exists(note) {
		t.Errorf("left held: ran %q, stderr %q, note %v", f.calls, stderr, exists(note))
	}
	f = &fake{}
	if slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade", "-x", "held"); !reflect.DeepEqual(f.calls, []string{up}) {
		t.Errorf("held already: ran %q", f.calls)
	}
	// What is not a package name in the note goes to no tool.
	os.WriteFile(note, []byte("a\n--rootdir=/\n../x\n"), 0o644)
	f = &fake{}
	if slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade"); !reflect.DeepEqual(f.calls, []string{p + " -m unhold -- a", up}) {
		t.Errorf("odd note: ran %q", f.calls)
	}
	// A dry run changes nothing, the note included.
	os.WriteFile(note, []byte("a\n"), 0o644)
	f = &fake{}
	if slx(t, f, "-r", r, "-R", "/repo", "-n", "upgrade"); !exists(note) || strings.Contains(strings.Join(f.calls, "|"), "unhold") {
		t.Errorf("dry run: ran %q, note %v", f.calls, exists(note))
	}
	os.Remove(note)
	// A name that is no installed package, and a dry run: refused
	// before anything.
	for _, c := range []struct {
		args string
		rv   int
		msg  string
	}{
		{"-y upgrade -x a -x nothere", 2, "--exclude nothere: no such installed package"},
		{"-n upgrade -x a", exitUsage, "a dry run does not do"},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/repo"}, strings.Fields(c.args)...)...)
		if rv != c.rv || len(f.calls) != 0 || !strings.Contains(stderr, c.msg) {
			t.Errorf("%s: status %d, ran %q, stderr %q", c.args, rv, f.calls, stderr)
		}
	}
}

func TestListSubsetsOfEopkg(t *testing.T) {
	r := root(t, "app-1.0_1 lib", "lib-3.0_1 +auto", "other-1_1 +auto")
	f := &fake{}
	out, _, rv := slx(t, f, "-r", r, "list-installed", "--automatic")
	if rv != 0 || out != "lib-3.0_1\nother-1_1\n" || len(f.calls) != 0 {
		t.Fatalf("--automatic: status %d, ran %q, %q", rv, f.calls, out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "li", "-a")); strings.Contains(got, `"app"`) || !strings.Contains(got, `"lib"`) {
		t.Fatalf("--automatic --json: %s", got)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "li", "-a", "-m"); rv != exitUsage || !strings.Contains(stderr, "only one of") {
		t.Fatalf("-a -m: status %d, %q", rv, stderr)
	}
	type answer = struct {
		out string
		rv  int
	}
	f = &fake{answers: map[string]answer{"xbps-query -r " + r + " --repository=/repo -Rs ": {
		out: "[*] app-1.0_1   an application\n[-] lib-3.1_1   a library\n[-] new-1.0_1   [*] in its description\n"}}}
	out, _, rv = slx(t, f, "-r", r, "-R", "/repo", "list-available", "--uninstalled")
	if rv != 0 || out != "[-] lib-3.1_1   a library\n[-] new-1.0_1   [*] in its description\n" {
		t.Fatalf("--uninstalled: status %d, %q", rv, out)
	}
}
