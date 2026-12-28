package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/history"
)

func TestStatus(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "app-1.0_1 lib", "lib-3.0_1 +auto", "orphan-0.5_2 +auto", "half-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>pkgver</key><string>half-1.0_1</string><key>state</key><string>installed</string>",
		"<key>pkgver</key><string>half-1.0_1</string><key>state</key><string>unpacked</string>", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>app-1.0_1", "<key>hold</key><true/><key>pkgver</key><string>app-1.0_1", 1)
	if s == string(data) {
		t.Fatal("the database was not changed: the test tests nothing")
	}
	os.WriteFile(db, []byte(s), 0o644)

	// Nothing recorded, nothing cached, no repository.
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "status")
	want := `Packages:      3 installed, 1 of them on request; 1 on hold
Pending:       1 not fully installed or removed ("slxbps list-pending", "slxbps configure-pending")
Orphans:       1, dependencies that nothing needs any more ("slxbps remove-orphans")
Repositories:  none enabled ("slxbps add-repo NAME URL")
Cache:         0 packages, 0 B
History:       nothing recorded yet
`
	if rv != 0 || out != want || stderr != "" || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q, stderr %q\n%s", rv, f.calls, stderr, out)
	}
	// It records nothing itself.
	if _, err := os.Stat(filepath.Join(r, "var/db/slxbps")); !os.IsNotExist(err) {
		t.Fatal("status wrote a record")
	}

	slx(t, &fake{}, "-r", r, "history", "-s")
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "lib-3.0_1.x86_64.xbps"), make([]byte, 2048), 0o644)
	os.WriteFile(filepath.Join(cache, "lib-3.0_1.x86_64.xbps.sig2"), make([]byte, 512), 0o644)
	os.MkdirAll(filepath.Join(r, "var/db/slxbps/files"), 0o755)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/files/app-1.0_1.noarch.xbps"), make([]byte, 100), 0o644)
	// A repository that has no index here, and the upgrades as the
	// tool reports them.
	slx(t, &fake{}, "-r", r, "add-repo", "x", "https://user:secret@example.org/current")
	f = &fake{answers: map[string]answer{
		"xbps-install -r " + r + " -u -n": {out: "lib-3.1_1 update x86_64 https://example.org/current 10 20\n"},
	}}
	out, _, rv = slx(t, f, "-r", r, "st")
	for _, line := range []string{
		"Repositories:  1 in use\n  https://***@example.org/current: its index was never fetched (\"slxbps update-repo\")\n",
		"Upgrades:      1 package would change (\"slxbps list-upgrades\")\n",
		"Cache:         1 package, 2.0 KB; 1 package file kept for going back, 100 B\n",
		"History:       1 operation; the last is 1, snapshot\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if rv != 0 || strings.Contains(out, "secret") {
		t.Fatalf("status %d\n%s", rv, out)
	}

	// The same as a document; the packages changed since.
	setPkgdb(t, r, "app-1.0_1")
	got := compact(jsonOf(t, &fake{answers: map[string]answer{"xbps-install -r " + r + " -u -n": {rv: 19}}}, 0, "-r", r, "status"))
	for _, part := range []string{
		`"packages":{"hold":0,"installed":1,"orphans":0,"pending":0,"repolock":0,"requested":1}`,
		`"repositories":[{"indexed":false,"key_accepted":false,"packages":0,"remote":true,"signed":false,"url":"https://***@example.org/current"}]`,
		`"upgrades":null`,
		`"cache":{"bytes":2048,"packages":1}`,
		`"kept_files":{"bytes":100,"packages":1}`,
		`"operations":1`, `"unrecorded_changes":true`, `"type":"snapshot"`,
	} {
		if !strings.Contains(got, part) {
			t.Errorf("no %s in\n%s", part, got)
		}
	}
}

// Whether the last change can be undone: where the record has
// another state, and whether the versions of it are to be had.
func TestStatusUndo(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	out, _, _ := slx(t, &fake{}, "-r", r, "status")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); strings.Contains(out, "Undo:") || !strings.Contains(got, `"undo":null`) {
		t.Fatalf("nothing to undo:\n%s\n%s", out, got)
	}
	setPkgdb(t, r, "a-1.1_1")
	kept := filepath.Join(r, "var/db/slxbps/files")
	os.MkdirAll(kept, 0o755)
	for _, c := range []struct {
		keep, line, json string
	}{
		{"", `Undo:          not as things are: 2 of the 2 versions operation 1 had are nowhere ("slxbps -n history --undo")` + "\n",
			`"undo":{"missing":2,"to":1,"versions":2}`},
		{"a-1.0_1.noarch.xbps", "Undo:          not as things are: 1 of the 2 versions operation 1 had is nowhere",
			`"undo":{"missing":1,"to":1,"versions":2}`},
		{"b-1.0_1.noarch.xbps", "Undo:          back to operation 1; every version it needs is at hand\n",
			`"undo":{"missing":0,"to":1,"versions":2}`},
	} {
		if c.keep != "" {
			pkgver, arch, _ := cachedName(c.keep)
			binpkg(t, filepath.Join(kept, c.keep), pkgver, arch)
		}
		out, _, rv := slx(t, &fake{}, "-r", r, "status")
		got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status"))
		if rv != 0 || !strings.Contains(out, c.line) || !strings.Contains(got, c.json) {
			t.Errorf("with %q:\n%s\n%s", c.keep, out, got)
		}
	}
	// A kept file that cannot be read is no way back.
	os.Truncate(filepath.Join(kept, "b-1.0_1.noarch.xbps"), 700)
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"undo":{"missing":1,"to":1,"versions":2}`) {
		t.Errorf("damaged kept file: %s", got)
	}
	// A cached package that nothing vouches for is not one either.
	os.Remove(filepath.Join(kept, "b-1.0_1.noarch.xbps"))
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "b-1.0_1.noarch.xbps"), []byte("package"), 0o644)
	os.WriteFile(filepath.Join(cache, "b-1.0_1.noarch.xbps.sig2"), []byte("signature"), 0o644)
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"undo":{"missing":1,"to":1,"versions":2}`) {
		t.Errorf("unsigned cache: %s", got)
	}
}

// The settings file in the status: nothing when there is none, the
// setting, or what is wrong with the file, which fails nothing here.
func TestStatusSettings(t *testing.T) {
	r := root(t, "a-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	conf := filepath.Join(r, "etc/slxbps.conf")
	for _, c := range []struct{ conf, line, json string }{
		{"", "", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":[],"history_keep":0,"repack":false}`},
		{"repack=false\n", "", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":[],"history_keep":0,"repack":false}`},
		{"repack=true\n", "Settings:      versions about to be replaced or removed are repacked first (repack=true)\n", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":[],"history_keep":0,"repack":true}`},
		{"repack=maybe\n", "Settings:      " + conf + `: line 1: repack is true or false, not "maybe"` + "\n               (what changes the packages does not start until that is put right)\n",
			`"settings":{"bandwidth_limit":0,"download_retries":0,"error":"` + conf + `: line 1: repack is true or false, not \"maybe\"","exclude":[],"history_keep":0,"repack":false}`},
		{"history-keep=1\n", "Settings:      the history keeps its newest 1 operation (history-keep=1)\n", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":[],"history_keep":1,"repack":false}`},
		{"bandwidth-limit=300\n", "Settings:      downloads take no more than 300 KB a second (bandwidth-limit=300)\n", `"settings":{"bandwidth_limit":300,"download_retries":0,"exclude":[],"history_keep":0,"repack":false}`},
		{"exclude=linux* a\n", "Settings:      upgrades leave out the packages that match linux* a (exclude)\n", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":["linux*","a"],"history_keep":0,"repack":false}`},
		{"download-retries=3\n", "Settings:      a run a download stopped is tried again 3 times (download-retries=3)\n", `"settings":{"bandwidth_limit":0,"download_retries":3,"exclude":[],"history_keep":0,"repack":false}`},
		{"history-keep=30\nrepack=true\n", "Settings:      versions about to be replaced or removed are repacked first (repack=true)\n" +
			"               the history keeps its newest 30 operations (history-keep=30)\n", `"settings":{"bandwidth_limit":0,"download_retries":0,"exclude":[],"history_keep":30,"repack":true}`},
	} {
		os.Remove(conf)
		if c.conf != "" {
			os.WriteFile(conf, []byte(c.conf), 0o644)
		}
		out, _, rv := slx(t, &fake{}, "-r", r, "status")
		got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status"))
		if rv != 0 || !strings.Contains(got, c.json) || strings.Contains(out, "Settings:") != (c.line != "") || !strings.Contains(out, c.line) {
			t.Errorf("with %q:\n%s\n%s", c.conf, out, got)
		}
	}
}

// history-keep in the settings: each operation recorded leaves the
// newest N, a snapshot too; and a settings file that is wrong stops
// whatever would be recorded, before it is run.
func TestHistoryKeepSetting(t *testing.T) {
	r := root(t, "a-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	conf := filepath.Join(r, "etc/slxbps.conf")
	ids := func() []int {
		l, err := history.Open(r).IDs()
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	change := func(pkgver string) {
		t.Helper()
		f := &fake{}
		run := func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" {
				setPkgdb(t, r, pkgver)
			}
			return f.run(tool, args, w)
		}
		var out, errb bytes.Buffer
		if rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}, []string{"-r", r, "-y", "install", "a"}); rv != 0 {
			t.Fatalf("status %d: %s", rv, errb.String())
		}
	}
	// Without the setting every operation stays.
	change("a-1.1_1")
	change("a-1.2_1")
	if got := ids(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("no setting: %v", got)
	}
	os.WriteFile(conf, []byte("history-keep=2\n"), 0o644)
	change("a-1.3_1")
	if got := ids(); !reflect.DeepEqual(got, []int{3, 4}) {
		t.Fatalf("history-keep=2: %v", got)
	}
	// An operation that changes nothing records nothing and removes
	// nothing.
	change("a-1.3_1")
	if got := ids(); !reflect.DeepEqual(got, []int{3, 4}) {
		t.Fatalf("nothing changed: %v", got)
	}
	slx(t, &fake{}, "-r", r, "history", "-s")
	if got := ids(); !reflect.DeepEqual(got, []int{4, 5}) {
		t.Fatalf("a snapshot: %v", got)
	}
	// --no-history records nothing, so nothing is removed either.
	os.WriteFile(conf, []byte("history-keep=1\n"), 0o644)
	f := &fake{}
	if _, _, rv := slx(t, f, "-r", r, "-y", "--no-history", "install", "a"); rv != 0 || len(ids()) != 2 {
		t.Fatalf("--no-history: status %d, %v", rv, ids())
	}
	// A file that is wrong: nothing that would be recorded is run,
	// with --no-history either; what only reads goes on.
	os.WriteFile(conf, []byte("history-keep=many\n"), 0o644)
	for _, line := range []string{"-y install a", "-y remove a", "-y upgrade", "hold a", "mark auto a", "-y --no-history install a", "--no-history hold a", "-y configure-pending", "history -s"} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/repo"}, strings.Fields(line)...)...); rv != exitFailure || len(f.calls) != 0 ||
			!strings.Contains(stderr, conf+": line 1: history-keep is a number from 1 to 1000000") {
			t.Errorf("%s: status %d, ran %q: %q", line, rv, f.calls, stderr)
		}
	}
	for _, line := range []string{"list-installed", "history", "info a"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 {
			t.Errorf("%s: status %d: %q", line, rv, stderr)
		}
	}
}

// The status counts the configuration files with a new version
// beside them, and says nothing of them when there are none.
func TestStatusToMerge(t *testing.T) {
	r := installedPkg(t, nil)
	out, _, _ := slx(t, &fake{}, "-r", r, "status")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); strings.Contains(out, "To merge") || !strings.Contains(got, `"to_merge":0`) {
		t.Fatalf("none:\n%s\n%s", out, got)
	}
	os.WriteFile(filepath.Join(r, "etc/p.conf.new-1.1_1"), []byte("a=3\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/p.conf.new-1.2_1"), []byte("a=4\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/other.new-1_1"), []byte("x\n"), 0o644)
	out, _, _ = slx(t, &fake{}, "-r", r, "status")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"to_merge":1`) ||
		!strings.Contains(out, "To merge:      1 configuration file with a new version beside it (\"slxbps merge-conf\")\n") {
		t.Fatalf("one file, two versions waiting:\n%s\n%s", out, got)
	}
}

// A snapshot with settings that cannot be read records nothing: not
// the change made outside that it would have caught up with either.
func TestSnapshotReadsSettingsFirst(t *testing.T) {
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.0_1", "b-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("history-keep=zzz\n"), 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv == 0 || !strings.Contains(stderr, "slxbps.conf") {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	entries, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/history"))
	if len(entries) != 1 {
		t.Fatalf("%d entries recorded", len(entries))
	}
}

// config: what the files of xbps.d come to, the command line over
// them, a password of a repository not shown.
func TestConfig(t *testing.T) {
	r := root(t, "a-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
	os.MkdirAll(filepath.Join(r, "usr/share/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(r, "usr/share/xbps.d/00-sys.conf"), []byte("repository=/sys\nsyslog=false\nignorepkg=fromsys\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/10-a.conf"), []byte("repository=https://u:secret@e.org/r\nignorepkg=foo\nnoextract=/usr/share/doc/*\npreserve=/etc/x\nkeepconf=true\nbestmatching=true\nkeepconff=true\n"), 0o644)
	out, _, rv := slx(t, &fake{}, "-r", r, "-R", "/first", "-c", "/elsewhere", "config")
	want := "Root directory:    " + r + "\n" +
		"Configuration:     " + r + "/etc/xbps.d, after " + r + "/usr/share/xbps.d\n" +
		"Package database:  " + r + "/var/db/xbps\n" +
		"Cache:             /elsewhere\n"
	rest := "syslog:            no\n" +
		"bestmatching:      yes\n" +
		"keepconf:          yes\n" +
		"repository:        /first\n" +
		"                   https://***@e.org/r\n" +
		"                   /sys\n" +
		"ignorepkg:         foo\n" +
		"                   fromsys\n" +
		"noextract:         /usr/share/doc/*\n" +
		"preserve:          /etc/x\n"
	if rv != 0 || !strings.HasPrefix(out, want) || !strings.HasSuffix(out, rest) || strings.Contains(out, "secret") {
		t.Fatalf("status %d\n%s", rv, out)
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "config"))
	for _, has := range []string{`"syslog":false`, `"keepconf":true`, `"bestmatching":true`, `"repositories":["https://***@e.org/r","/sys"]`,
		`"ignorepkg":["foo","fromsys"]`, `"noextract":["/usr/share/doc/*"]`, `"preserve":["/etc/x"]`, `"cachedir":"` + r + `/var/cache/xbps"`} {
		if !strings.Contains(got, has) {
			t.Errorf("no %s in\n%s", has, got)
		}
	}
	// Nothing configured: the defaults, and empty lists.
	r = root(t, "a-1.0_1")
	out, _, _ = slx(t, &fake{}, "-r", r, "cfg")
	if !strings.HasSuffix(out, "syslog:            yes\nbestmatching:      no\nkeepconf:          no\nrepository:        none\nignorepkg:         none\nnoextract:         none\npreserve:          none\n") {
		t.Fatalf("defaults:\n%s", out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "config")); !strings.Contains(got, `"repositories":[]`) || !strings.Contains(got, `"preserve":[]`) {
		t.Fatalf("defaults: %s", got)
	}
	// One switch is not the other.
	os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/b.conf"), []byte("bestmatching=true\n"), 0o644)
	if out, _, _ = slx(t, &fake{}, "-r", r, "config"); !strings.Contains(out, "bestmatching:      yes\nkeepconf:          no\n") {
		t.Fatalf("bestmatching alone:\n%s", out)
	}
}

// status works out the upgrades while it reads the indexes itself. What
// the tool complains of comes after what this command says meanwhile,
// whichever was first.
func TestStatusUpgradesBeside(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ran := make(chan bool)
	e := &env{stdout: &stdout, stderr: &stderr, run: func(tool string, args []string, out io.Writer) int {
		io.WriteString(out, "lib-3.1_1 update x86_64 https://example.org/current 10 20\n")
		io.WriteString(out.(*apart).err, "ERROR: the tool's\n")
		close(ran)
		return 0
	}}
	join := upgradesBeside(e)
	<-ran
	io.WriteString(e.stderr, "ERROR: its own\n")
	lines, rv, stop := join()
	if rv != 0 || stop != 0 || len(lines) != 1 || lines[0][0] != "lib-3.1_1" {
		t.Errorf("status %d, %q", rv, lines)
	}
	if want := "ERROR: its own\nERROR: the tool's\n"; stderr.String() != want || stdout.Len() != 0 {
		t.Errorf("stderr %q, want %q; stdout %q", stderr.String(), want, stdout.String())
	}
}

// status counts what merge-conf lists: a file that two packages have
// once, and none whose path in the package database is not a clean one.
func TestStatusToMergeIsMergeConf(t *testing.T) {
	r := confRoot(t)
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>sshd</key>", `<key>other</key><dict><key>conf_files</key><array><string>/etc/ssh/moduli</string></array><key>pkgver</key><string>other-1_1</string><key>state</key><string>installed</string></dict><key>sshd</key>`, 1)), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/xbps/.other-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>conf_files</key><array>
<dict><key>file</key><string>/etc/ssh/moduli</string></dict>
<dict><key>file</key><string>/etc/../etc/ssh/moduli</string></dict>
</array></dict></plist>
`), 0o644)
	list, _ := jsonOf(t, &fake{}, 0, "-r", r, "merge-conf").([]any)
	if len(list) != 2 {
		t.Fatalf("merge-conf lists %d files, want 2: %s", len(list), compact(list))
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"to_merge":2`) {
		t.Errorf("status counts others than the 2 of merge-conf: %s", got)
	}
}

// A signal to stop while the upgrades are worked out beside: the tool
// gets it, what it said is shown, and status ends as interrupted.
func TestStatusInterrupted(t *testing.T) {
	t.Cleanup(noToolEnded)
	r := root(t, "a-1.0_1")
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	script := "#!/bin/sh\necho \"ERROR: the tool's\" >&2\n: >'" + started + "'\nexec sleep 10\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-install"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	go func() {
		for i := 0; i < 500; i++ {
			if _, err := os.Stat(started); err == nil {
				// To this process, which is the test's own.
				syscall.Kill(os.Getpid(), syscall.SIGTERM)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	var stdout, stderr bytes.Buffer
	e := &env{stdout: &stdout, stderr: &stderr, run: runTool}
	rv := dispatch(e, []string{"-r", r, "-R", "/srv/repo", "status"})
	if rv != 128+int(syscall.SIGTERM) || stdout.Len() != 0 {
		t.Errorf("status %d, printed %q", rv, stdout.String())
	}
	// main ends by it, as a tool does, and not with the status.
	if s := stopAsked(); s != syscall.SIGTERM {
		t.Errorf("to end by %v", s)
	}
	stopping.asked = nil
	if !strings.Contains(stderr.String(), "ERROR: the tool's\n") {
		t.Errorf("what the tool said is lost: %q", stderr.String())
	}
}

// It ends by that signal, not with a status of its own. The command is
// this test again, which goes through main.
func TestStatusDiesByTheSignal(t *testing.T) {
	const name = "SLXBPS_TEST_STATUS_ROOT"
	if r := os.Getenv(name); r != "" {
		unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) // for SIGQUIT
		hangupTaken()
		os.Args = []string{"slxbps", "-r", r, "-R", "/srv/repo", "status"}
		main()
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
		r, dir := root(t, "a-1.0_1"), t.TempDir()
		started := filepath.Join(dir, "started")
		os.WriteFile(filepath.Join(dir, "xbps-install"), []byte("#!/bin/sh\necho \"ERROR: the tool's\" >&2\n: >'"+started+"'\nexec sleep 10\n"), 0o755)
		cmd := exec.Command(os.Args[0], "-test.run=^TestStatusDiesByTheSignal$")
		cmd.Env = append(os.Environ(), name+"="+r, "SLXBPS_TOOLS="+dir)
		var said bytes.Buffer
		cmd.Stdout, cmd.Stderr = &said, &said
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if !within(t, started) {
			t.Error("the tool did not start")
		}
		cmd.Process.Signal(sig)
		cmd.Wait()
		if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != sig || said.String() != "ERROR: the tool's\n" {
			t.Errorf("%v: signaled %v, status %d, said %q", sig, ws.Signaled(), ws.ExitStatus(), said.String())
		}
	}
}
