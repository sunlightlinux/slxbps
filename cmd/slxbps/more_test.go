package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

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
		{"-r ROOT mark manual foo", []string{"xbps-pkgdb -r ROOT -m manual -- foo"}},
		{"--no-history repolock foo bar", []string{"xbps-pkgdb -m repolock -- foo bar"}},
		{"--no-history repounlock foo", []string{"xbps-pkgdb -m repounlock -- foo"}},
		{"-r ROOT -R /repo -y -v repolock foo", []string{"xbps-pkgdb -r ROOT -v -m repolock -- foo"}},
		{"-r ROOT repounlock foo", []string{"xbps-pkgdb -r ROOT -m repounlock -- foo"}},
		{"alternatives", []string{"xbps-alternatives -l"}},
		{"alt vi", []string{"xbps-alternatives -l -g vi"}},
		// Of the common options xbps-alternatives is given these four.
		{"-r /mnt -C /c -c /cache -R /repo -y -v -d alt", []string{"xbps-alternatives -r /mnt -C /c -v -d -l"}},
		{"alternatives --set nvi", []string{"xbps-alternatives -s nvi"}},
		{"alt -s nvi -g vi", []string{"xbps-alternatives -s nvi -g vi"}},
		{"alt --group=vi --set=nvi -r /mnt", []string{"xbps-alternatives -r /mnt -s nvi -g vi"}},
	} {
		f := &fake{}
		args := strings.Fields(c.line)
		for i, a := range args {
			args[i] = strings.Replace(a, "ROOT", root, 1)
		}
		_, stderr, rv := slx(t, f, args...)
		for i, call := range f.calls {
			f.calls[i] = strings.Replace(call, root, "ROOT", 1)
		}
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
			[]string{p + " -m hold -- a b", up, p + " -m unhold -- a b"}, 5, "still on hold, from an exclude: a b"},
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
	if !reflect.DeepEqual(f.calls, []string{p + " -m unhold -- a", p + " -m unhold -- b", up}) || !strings.Contains(stderr, "interrupted upgrade with an exclude left on hold: a b") || exists(note) {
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
	// One name of the note is a package no more and another cannot be
	// released: the first is passed over, the second stays noted and
	// is said, and the one between them is released all the same. An
	// --exclude of this run joins the note and leaves it again.
	os.WriteFile(note, []byte("gone\na\nb\n"), 0o644)
	f = &fake{answers: map[string]answer{p + " -m unhold -- a": {rv: 2}}}
	// While the upgrade runs the note has both: killed then, the
	// next operation would try both.
	during := ""
	var errb bytes.Buffer
	dispatch(&env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-install" {
			data, _ := os.ReadFile(note)
			during = string(data)
		}
		return f.run(tool, args, w)
	}}, []string{"-r", r, "-R", "/repo", "-y", "upgrade", "-x", "b"})
	stderr = errb.String()
	want := []string{p + " -m unhold -- a", p + " -m unhold -- b", p + " -m hold -- b", up, p + " -m unhold -- b"}
	if data, _ := os.ReadFile(note); !reflect.DeepEqual(f.calls, want) || string(data) != "a\n" || during != "a\nb\n" || !strings.Contains(stderr, "still on hold, from an exclude: a\n") {
		t.Errorf("partly released: note %q, during %q, stderr %q\n ran %q\nwant %q", data, during, stderr, f.calls, want)
	}
	os.Remove(note)
	// A name that is no installed package: refused before anything.
	for _, c := range []struct {
		args string
		rv   int
		msg  string
	}{
		{"-y upgrade -x a -x nothere", 2, "--exclude nothere: no such installed package"},
		{"-n upgrade -x a -x nothere", 2, "--exclude nothere: no such installed package"},
		{"list-upgrades -x nothere", 2, "list-upgrades: --exclude nothere: no such installed package"},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/repo"}, strings.Fields(c.args)...)...)
		if rv != c.rv || len(f.calls) != 0 || !strings.Contains(stderr, c.msg) {
			t.Errorf("%s: status %d, ran %q, stderr %q", c.args, rv, f.calls, stderr)
		}
	}
}

// A dry run of upgrade --exclude, and list-upgrades --exclude, hold
// nothing: the tool is shown a root directory that has the packages on
// hold, with the configuration, the cache and the indexes of the real
// one, and that is gone afterwards.
func TestExcludeInADryRun(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1", "linux6.6-6.6_1")
	for _, dir := range []string{"var/tmp", "usr/share/xbps.d", "var/db/xbps/https___e_org_r"} {
		os.MkdirAll(filepath.Join(r, dir), 0o755)
	}
	os.WriteFile(filepath.Join(r, "var/db/xbps/lock"), nil, 0o600)
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	before, _ := os.ReadFile(db)
	excl := filepath.Join(t.TempDir(), "excl")
	os.WriteFile(excl, []byte("linux*\n"), 0o644)
	for _, line := range [][]string{
		{"-n", "upgrade", "--no-sync", "-x", "a", "--exclude-from", excl},
		{"list-upgrades", "-x", "a", "--exclude-from", excl},
	} {
		shown := ""
		var errb, out bytes.Buffer
		var e *env
		e = &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool != "xbps-install" || shown != "" || args[0] != "-r" || args[2] != "-C" || args[3] != filepath.Join(r, "etc/xbps.d") ||
				args[4] != "-c" || args[5] != filepath.Join(r, "var/cache/xbps") || !slices.Contains(args, "-n") || !slices.Contains(args, "--repository=/repo") {
				t.Errorf("%q: ran %s %q", line, tool, args)
				return 1
			}
			shown = args[1]
			h := &xbps.Handle{Rootdir: shown, Confdir: args[3]}
			if rv := h.Init(); rv != 0 {
				t.Fatal(rv)
			}
			held := ""
			for name, p := range history.FromPkgdb(h.Pkgdb()) {
				if p.Hold != (name != "b") {
					held += name
				}
			}
			// Its lock is not the system's.
			if exists(filepath.Join(h.Metadir, "lock")) {
				t.Errorf("%q: the lock of the system is there", line)
			}
			if held != "" || !exists(filepath.Join(shown, "usr/share/xbps.d")) || !exists(filepath.Join(h.Metadir, "https___e_org_r")) {
				t.Errorf("%q: wrong of %q, or the links are not there", line, held)
			}
			e.repositories(h)
			io.WriteString(w, "a-1.1_1 hold noarch /repo 10 5\nb-1.1_1 update noarch /repo 10 5\n")
			return 0
		}}
		rv := dispatch(e, append([]string{"-r", r, "-R", "/repo"}, line...))
		if rv != 0 || errb.Len() != 0 || !strings.Contains(out.String(), "a        1.0_1      1.1_1  hold ") {
			t.Errorf("%q: status %d, %q\n%s", line, rv, &errb, &out)
		}
		if e.repos != nil && e.repos.Rootdir == shown {
			t.Errorf("%q: the repositories are asked in the root shown after it", line)
		}
		if !strings.HasPrefix(shown, r+"/var/tmp/slxbps-") || exists(shown) {
			t.Errorf("%q: the root shown is %q, and is there after it: %v", line, shown, exists(shown))
		}
	}
	if after, _ := os.ReadFile(db); !bytes.Equal(before, after) || exists(filepath.Join(r, "var/db/slxbps")) {
		t.Error("the system was changed")
	}
	// A configuration that names the root directory has the tools look
	// there whatever they are told.
	os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/r.conf"), []byte("rootdir="+r+"\n"), 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades", "-x", "a"); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "the configuration names the root directory") {
		t.Errorf("rootdir in the configuration: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// noToolEnded has this command forget the signal that ended the tool of
// the test before: no other would be started, and the same one again is
// taken for that for a moment.
func noToolEnded() {
	stopping.Lock()
	defer stopping.Unlock()
	stopping.last, stopping.told = nil, nil
}

// A signal while no tool runs ends the command, and what guarded made is
// gone, also when it was not whole yet; while a tool runs it is left to
// that.
func TestGuardedDirectory(t *testing.T) {
	noToolEnded()
	ended := make(chan syscall.Signal, 1)
	defer func(f func(syscall.Signal)) { dieBy = f }(dieBy)
	dieBy = func(s syscall.Signal) { ended <- s }
	self := os.Getpid()
	if self <= 1 {
		t.Fatal(self)
	}
	base := t.TempDir()
	made := filepath.Join(base, "made")
	_, remove, err := guarded(func() (string, error) {
		os.MkdirAll(filepath.Join(made, "a"), 0o755)
		syscall.Kill(self, syscall.SIGTERM)
		time.Sleep(50 * time.Millisecond)
		return made, os.WriteFile(filepath.Join(made, "a/late"), nil, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-ended:
		if s != syscall.SIGTERM || exists(made) {
			t.Errorf("by %v; is there: %v", s, exists(made))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the signal did not end the command")
	}
	remove()

	_, remove, err = guarded(func() (string, error) { return made, os.MkdirAll(made, 0o755) })
	if err != nil {
		t.Fatal(err)
	}
	run, _ := startTool("xbps-query", nil)
	syscall.Kill(self, syscall.SIGTERM)
	select {
	case s := <-ended:
		t.Errorf("ended by %v while a tool ran", s)
	case <-time.After(200 * time.Millisecond):
	}
	stopping.Lock()
	delete(stopping.tools, run)
	stopping.Unlock()
	if !exists(made) {
		t.Error("removed while a tool ran")
	}
	remove()
	remove()
	if exists(made) {
		t.Error("left")
	}
}

// A signal is never left to nobody. This one has come, and is not yet
// looked at, when a tool begins to count as running: that gets it.
func TestSignalAsAToolStarts(t *testing.T) {
	t.Cleanup(noToolEnded)
	noToolEnded()
	self := os.Getpid()
	if self <= 1 {
		t.Fatal(self)
	}
	var by []syscall.Signal
	defer func(f func(syscall.Signal)) { dieBy = f }(dieBy)
	dieBy = func(s syscall.Signal) { by = append(by, s) }
	_, remove, err := guarded(func() (string, error) { return "", nil })
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	defer func() { notifySignals = signal.Notify }()
	notifySignals = func(c chan<- os.Signal, s ...os.Signal) {
		if s[0] == syscall.SIGINT {
			syscall.Kill(self, syscall.SIGTERM)
			time.Sleep(100 * time.Millisecond)
		}
		signal.Notify(c, s...)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "xbps-query"), []byte("#!/bin/sh\nexec sleep 5\n"), 0o755)
	t.Setenv("SLXBPS_TOOLS", dir)
	if rv := runTool("xbps-query", nil, io.Discard); rv != 128+int(syscall.SIGTERM) || len(by) != 0 {
		t.Errorf("status %d, ended by %v", rv, by)
	}
}

// What a dry run that was killed left goes with the next one: an old
// directory of a process that is gone, and nothing else.
func TestLeftShadowsAreRemoved(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	tmp := filepath.Join(r, "var/tmp")
	gone := exec.Command("/bin/true")
	if err := gone.Run(); err != nil {
		t.Skip(err)
	}
	dead, alive := gone.ProcessState.Pid(), os.Getpid()
	kept := filepath.Join(r, "kept")
	os.WriteFile(kept, nil, 0o644)
	want := []string{}
	for _, c := range []struct {
		name string
		age  time.Duration
		goes bool
	}{
		{fmt.Sprintf("slxbps-dry-run-%d-1", dead), 25 * time.Hour, true},
		{fmt.Sprintf("slxbps-dry-run-%d-2", dead), 23 * time.Hour, false},
		{fmt.Sprintf("slxbps-dry-run-%d-3", alive), 23 * time.Hour, false},
		// This process is younger than that directory, by the clock.
		{fmt.Sprintf("slxbps-dry-run-%d-8", alive), 25 * time.Hour, false},
		{"slxbps-dry-run--4", 25 * time.Hour, false},
		{"slxbps-dry-run-x-5", 25 * time.Hour, false},
		{fmt.Sprintf("other-%d-6", dead), 25 * time.Hour, false},
	} {
		d := filepath.Join(tmp, c.name)
		os.MkdirAll(d, 0o700)
		os.Symlink(r, filepath.Join(d, "usr"))
		os.Chtimes(d, time.Now().Add(-c.age), time.Now().Add(-c.age))
		if !c.goes {
			want = append(want, c.name)
		}
	}
	link := fmt.Sprintf("slxbps-dry-run-%d-7", dead)
	os.Symlink(r, filepath.Join(tmp, link))
	want = append(want, link)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", "/repo", "list-upgrades", "-x", "a"); rv != 0 {
		t.Fatal(rv, stderr)
	}
	ents, _ := os.ReadDir(tmp)
	left := []string{}
	for _, de := range ents {
		left = append(left, de.Name())
	}
	slices.Sort(want)
	if !slices.Equal(left, want) || !exists(kept) {
		t.Errorf("left %q\nwant %q; what a link leads to is there: %v", left, want, exists(kept))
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

// The xbps package on hold while it has an update: XBPS does nothing
// until it is updated and a hold keeps it from being. That is said,
// once, and the update is not tried.
func TestSelfUpdateOnHold(t *testing.T) {
	r := root(t, "xbps-0.59_1", "a-1.0_1")
	p := "xbps-pkgdb -r " + r
	// xbps is installed, so what the run removes is asked first, of a
	// dry run: the indexes are fetched before it, and the run itself
	// is then without -S.
	sync := "xbps-install -r " + r + " --repository=/repo -y -S"
	up := "xbps-install -r " + r + " --repository=/repo -y -u"
	type answer = struct {
		out string
		rv  int
	}
	// The stand-in for xbps-pkgdb marks nothing: the hold is written
	// when it is asked for.
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	plain, _ := os.ReadFile(db)
	held := strings.Replace(string(plain), "<key>pkgver</key><string>xbps-0.59_1", "<key>hold</key><true/><key>pkgver</key><string>xbps-0.59_1", 1)
	f := &fake{answers: map[string]answer{up: {rv: 16}}}
	run := f.run
	e := func(tool string, args []string, w io.Writer) int {
		switch line := tool + " " + strings.Join(args, " "); line {
		case p + " -m hold -- xbps":
			os.WriteFile(db, []byte(held), 0o644)
		case p + " -m unhold -- xbps":
			os.WriteFile(db, plain, 0o644)
		}
		return run(tool, args, w)
	}
	var out, errb bytes.Buffer
	rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: e},
		[]string{"-r", r, "-R", "/repo", "-y", "upgrade", "-x", "xbps"})
	want := []string{p + " -m hold -- xbps", sync, "xbps-install -n" + strings.TrimPrefix(up, "xbps-install"), up, p + " -m unhold -- xbps"}
	if rv != 16 || !reflect.DeepEqual(f.calls, want) || !strings.Contains(errb.String(), "it is on hold or excluded: nothing was upgraded") {
		t.Fatalf("status %d, stderr %q\n ran %q\nwant %q", rv, errb.String(), f.calls, want)
	}
	// Not on hold, it is updated first and the rest follows.
	f = &fake{answers: map[string]answer{up: {rv: 16}, up + " -n xbps": {out: "xbps-0.60_1 update x86_64 /repo 1 2\n"}}}
	slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	// The fetch, the dry run and the run that stops for xbps; the
	// question whether xbps has an update; the dry run and the run of
	// its update; the dry run and the run again.
	if len(f.calls) != 8 || f.calls[0] != sync || !strings.HasPrefix(f.calls[4], "xbps-install -n ") || !strings.HasSuffix(f.calls[5], " -u xbps") || f.calls[7] != up {
		t.Fatalf("ran %q", f.calls)
	}
	// A dry run that stops for xbps too says what the run would do:
	// the run that stops is left out, and xbps is updated straight.
	dry := "xbps-install -n" + strings.TrimPrefix(up, "xbps-install")
	f = &fake{answers: map[string]answer{up: {rv: 16}, dry: {rv: 16}, up + " -n xbps": {out: "xbps-0.60_1 update x86_64 /repo 1 2\n"}}}
	_, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	want = []string{sync, dry, up + " -n xbps", "xbps-install -n -r " + r + " --repository=/repo -y -u xbps", up + " xbps", dry, up}
	if !reflect.DeepEqual(f.calls, want) || rv != 16 || stderr != "" {
		t.Fatalf("status %d, %q\n ran %q\nwant %q", rv, stderr, f.calls, want)
	}
	// Stopped so, with no update of xbps to be had: the run says why,
	// which the dry run's word was not shown for.
	f = &fake{answers: map[string]answer{up: {rv: 16}, dry: {rv: 16}}}
	_, _, rv = slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	if want := []string{sync, dry, up + " -n xbps", up}; !reflect.DeepEqual(f.calls, want) || rv != 16 {
		t.Fatalf("no update of xbps: status %d\n ran %q\nwant %q", rv, f.calls, want)
	}
	// On hold so, nothing runs that changes anything.
	f = &fake{answers: map[string]answer{up: {rv: 16}, dry: {rv: 16}}}
	run = f.run
	errb.Reset()
	rv = dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: e},
		[]string{"-r", r, "-R", "/repo", "-y", "upgrade", "-x", "xbps"})
	want = []string{p + " -m hold -- xbps", sync, dry, p + " -m unhold -- xbps"}
	if rv != 16 || !reflect.DeepEqual(f.calls, want) || !strings.Contains(errb.String(), "it is on hold or excluded: nothing was upgraded") {
		t.Fatalf("on hold: status %d, stderr %q\n ran %q\nwant %q", rv, errb.String(), f.calls, want)
	}
}

// exclude= in the settings: an upgrade of all holds what matches for the
// run, with what --exclude names; one that names a package does not hold
// that one; a dry run and list-upgrades are shown it held; and with a
// file that cannot be understood an upgrade does not start, while
// list-upgrades goes on and says so.
func TestExcludeSetting(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1", "linux6.1-6.1_1", "linux6.6-6.6_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
	conf := filepath.Join(r, "etc/slxbps.conf")
	os.WriteFile(conf, []byte("exclude=linux* nothere*\n"), 0o644)
	p := "xbps-pkgdb -r " + r
	up := "xbps-install -r " + r + " --repository=/repo -y -u"
	for _, c := range []struct {
		args string
		want []string
	}{
		{"", []string{p + " -m hold -- linux6.1 linux6.6", up, p + " -m unhold -- linux6.1 linux6.6"}},
		{"-x a", []string{p + " -m hold -- a linux6.1 linux6.6", up, p + " -m unhold -- a linux6.1 linux6.6"}},
		{"linux6.6 b", []string{p + " -m hold -- linux6.1", up + " -- linux6.6 b", p + " -m unhold -- linux6.1"}},
		{"linux6.6>=6 linux6.1-6.2_1", []string{up + " -- linux6.6>=6 linux6.1-6.2_1"}},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/repo", "-y", "--no-history", "upgrade", "--no-sync"}, strings.Fields(c.args)...)...)
		if rv != 0 || !reflect.DeepEqual(f.calls, c.want) {
			t.Errorf("upgrade %s: status %d, stderr %q\n ran %q\nwant %q", c.args, rv, stderr, f.calls, c.want)
		}
	}
	for _, line := range [][]string{{"-n", "upgrade", "--no-sync"}, {"list-upgrades"}, {"status"}} {
		held := ""
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
		e.run = func(tool string, args []string, w io.Writer) int {
			if held == "" && tool == "xbps-install" && args[1] != r {
				h := xbps.Handle{Rootdir: args[1]}
				if err := h.Init(); err != 0 {
					t.Error(err)
				} else if h.PkgdbInit() == 0 {
					for _, n := range []string{"a", "b", "linux6.1", "linux6.6"} {
						if modeIs(h.PkgdbGetPkg(n), "hold") {
							held += n + " "
						}
					}
				}
			}
			return 0
		}
		if rv := dispatch(e, append([]string{"-r", r, "-R", "/repo"}, line...)); rv != 0 || held != "linux6.1 linux6.6 " {
			t.Errorf("%q: status %d, shown on hold: %q", line, rv, held)
		}
	}
	os.WriteFile(conf, []byte("exclude=[a\n"), 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade"); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, `line 1: exclude: "[a" is not a pattern`) {
		t.Errorf("bad setting: status %d, ran %q, stderr %q", rv, f.calls, stderr)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades"); rv != 0 || len(f.calls) != 1 || !strings.Contains(stderr, "is not a pattern; what its exclude would leave out is listed too") {
		t.Errorf("bad setting, list: status %d, ran %q, stderr %q", rv, f.calls, stderr)
	}
}

// upgrade --exclude-from: the installed packages that match a line of
// the file are held for the run, with those --exclude names.
func TestUpgradeExcludeFrom(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1", "linux6.1-6.1_1", "linux6.6-6.6_1", "c-1.0_1")
	file := filepath.Join(t.TempDir(), "excl")
	os.WriteFile(file, []byte("# kernels stay\nlinux*\n\n  b  \nnothere*\n[c-d]\n"), 0o644)
	p := "xbps-pkgdb -r " + r
	f := &fake{}
	_, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "--no-history", "upgrade", "--no-sync", "-x", "a", "-x", "b", "--exclude-from", file)
	want := []string{p + " -m hold -- a b c linux6.1 linux6.6", "xbps-install -r " + r + " --repository=/repo -y -u", p + " -m unhold -- a b c linux6.1 linux6.6"}
	if rv != 0 || !reflect.DeepEqual(f.calls, want) {
		t.Errorf("status %d, stderr %q\n ran %q\nwant %q", rv, stderr, f.calls, want)
	}
	got, err := parseExcludes("#a\n  # b\n\n \t\n  linux* \r\nc\n")
	if err != nil || !reflect.DeepEqual(got, []string{"linux*", "c"}) {
		t.Errorf("parseExcludes: %q, %v", got, err)
	}
	cur := history.State{"zz": {}, "a": {}, "ab": {}, "b": {}, "#a": {}}
	if got := matching(cur, []string{"z*", "a*", "?"}, []string{"a"}); !reflect.DeepEqual(got, []string{"ab", "b", "zz"}) {
		t.Errorf("matching: %q", got)
	}
	// Patterns that match nothing: an upgrade as any other.
	os.WriteFile(file, []byte("nothere*\n"), 0o644)
	f = &fake{}
	if _, _, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "--no-history", "upgrade", "--no-sync", "--exclude-from="+file); rv != 0 || len(f.calls) != 1 {
		t.Errorf("no match: status %d, ran %q", rv, f.calls)
	}
	// What cannot be read or understood: refused before anything.
	bad := filepath.Join(t.TempDir(), "bad")
	os.WriteFile(bad, []byte("a\n[b\n"), 0o644)
	// A FIFO is refused, not waited on.
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(t.TempDir(), "big")
	os.WriteFile(big, bytes.Repeat([]byte("a\n"), maxExcludes/2+1), 0o644)
	for _, c := range []struct {
		args []string
		rv   int
		msg  string
	}{
		{[]string{"-y", "upgrade", "--exclude-from", bad}, exitFailure, "bad: line 2: \"[b\" is not a pattern; nothing was changed"},
		{[]string{"-y", "upgrade", "--exclude-from", bad + ".no"}, exitFailure, "no such file or directory"},
		{[]string{"-y", "upgrade", "--exclude-from", filepath.Dir(bad)}, exitFailure, "not a regular file"},
		{[]string{"-y", "upgrade", "--exclude-from", fifo}, exitFailure, "fifo: not a regular file"},
		{[]string{"-y", "upgrade", "--exclude-from", big}, exitFailure, "larger than 1048576 bytes"},
		{[]string{"-n", "upgrade", "--exclude-from", bad}, exitFailure, "bad: line 2: \"[b\" is not a pattern; nothing was changed"},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/repo"}, c.args...)...)
		if rv != c.rv || len(f.calls) != 0 || !strings.Contains(stderr, c.msg) {
			t.Errorf("%q: status %d, ran %q, stderr %q", c.args, rv, f.calls, stderr)
		}
	}
}

// --memory-sync writes no index: not with what fetches and writes
// them, and an upgrade does not. --ignore-conf-repos is not for what
// the cache may lose.
func TestMemorySync(t *testing.T) {
	for _, line := range []string{"--memory-sync update-repo", "--memory-sync -y install -S foo", "--memory-sync list-upgrades --sync"} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-R", "https://e.org/r"}, strings.Fields(line)...)...); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "not with what fetches and writes them") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	// A root of its own: "/" of the machine that runs the tests may
	// have the packages the system needs, which add a dry run.
	r := t.TempDir()
	f := &fake{}
	if _, _, rv := slx(t, f, "--no-history", "-r", r, "-R", "https://e.org/r", "--memory-sync", "-y", "upgrade"); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-install -r " + r + " --repository=https://e.org/r -M -y -u"}) {
		t.Errorf("upgrade: status %d, ran %q", rv, f.calls)
	}
	// A dry run with it does read what the repositories have now.
	f = &fake{}
	if _, stderr, _ := slx(t, f, "-R", "https://e.org/r", "--memory-sync", "-n", "upgrade"); strings.Contains(stderr, "fetches nothing") || !reflect.DeepEqual(f.calls, []string{"xbps-install --repository=https://e.org/r -M -n -u"}) {
		t.Errorf("dry run: ran %q, %q", f.calls, stderr)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-R", "/r", "--ignore-conf-repos", "delete-cache"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "not with --ignore-conf-repos") {
		t.Errorf("delete-cache: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// A package whose signature does not verify: what XBPS said is
// explained, for the copy of another repository in the cache that it
// most often is; the status is the tool's.
func TestBadSignatureExplained(t *testing.T) {
	r := root(t)
	run := func(errs string, rv int) (string, int) {
		var o, eb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &o, stderr: &eb, run: func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" && !slices.Contains(args, "-n") {
				if _, ok := w.(*teeErr); !ok {
					t.Errorf("the run's errors are not kept: %T", w)
				}
				io.WriteString(w, errs)
				return rv
			}
			return 0
		}}
		got := dispatch(e, []string{"-r", r, "--no-history", "-y", "install", "tree"})
		return eb.String(), got
	}
	errs, rv := run("ERROR: tree-2.3.2_1: the RSA signature is not valid!\nERROR: tree-2.3.2_1: removed pkg archive and its signature.\nERROR: Transaction failed! see above for errors.\n", 1)
	if rv != 1 || !strings.Contains(errs, "slxbps: the signature of tree-2.3.2_1 did not verify with the key of its repository") ||
		!strings.Contains(errs, `"slxbps delete-cache"`) {
		t.Errorf("status %d:\n%s", rv, errs)
	}
	// Another failure is left as XBPS said it.
	if errs, rv = run("ERROR: Transaction failed! see above for errors.\n", 1); rv != 1 || strings.Contains(errs, "signature") {
		t.Errorf("another failure: status %d:\n%s", rv, errs)
	}
	// So is what a script of a package says, not as the tool does.
	if errs, _ = run("evil-1_1: the RSA signature is not valid!\nit said ERROR: evil-1_1: the RSA signature is not valid!\n", 1); strings.Contains(errs, "signature") {
		t.Errorf("what a script says:\n%s", errs)
	}
}

// The errors of a tool among all it wrote, in the places it writes them.
func TestToolErrors(t *testing.T) {
	text := "Do you want to continue? [Y/n] ERROR: one\n" +
		"[ 5%] a-1_1.noarch.xbps: [7B 5%] 1B/s ETA: 00m01s\033[K\rERROR: two\n" +
		"ERROR: three\n" +
		"four: the RSA signature is not valid!\n" +
		"the script says ERROR: five\n"
	if got := strings.Join(toolErrors(text), " "); got != "one two three" {
		t.Errorf("%q", got)
	}
	if downloadFailed("x: [trans] failed to download `a-1_1' package\n") || !downloadFailed("a\nERROR: [trans] failed to download `a-1_1' package from `u': x\n") {
		t.Error("a download that failed")
	}
}
