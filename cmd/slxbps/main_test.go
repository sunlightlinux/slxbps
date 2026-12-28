package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fake is a stand-in for the xbps-* tools: it notes what was run and
// answers from a table.
type fake struct {
	calls   []string
	answers map[string]struct {
		out string
		rv  int
	}
}

func (f *fake) run(tool string, args []string, out io.Writer) int {
	call := tool + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	a := f.answers[call]
	if out != nil {
		io.WriteString(out, a.out)
	}
	return a.rv
}

// slx runs one command line against a fake and an empty root.
// Without a -r the root directory is that of the machine: its lock counts
// as taken. Root would make it there, wait for a slxbps that runs, and
// not go on where it is root of a user namespace only.
func slx(t *testing.T, f *fake, args ...string) (stdout, stderr string, rv int) {
	t.Helper()
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
	e.locked = !slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "-r") || strings.HasPrefix(a, "--rootdir")
	})
	rv = dispatch(e, args)
	return out.String(), errb.String(), rv
}

func TestParse(t *testing.T) {
	flags := []flag{{"yes", 'y', "", ""}, {"dry-run", 'n', "", ""}, {"rootdir", 'r', "DIR", ""}, {"last", 'l', "N", ""}}
	for _, c := range []struct {
		args     string
		opts     options
		operands []string
		err      string
	}{
		{"a -y b", options{"yes": {""}}, []string{"a", "b"}, ""},
		{"-yn -r /x a", options{"yes": {""}, "dry-run": {""}, "rootdir": {"/x"}}, []string{"a"}, ""},
		{"-r/x --rootdir=/y --rootdir /z", options{"rootdir": {"/x", "/y", "/z"}}, nil, ""},
		{"-yl5 a", options{"yes": {""}, "last": {"5"}}, []string{"a"}, ""},
		{"a -- -y --b", options{}, []string{"a", "-y", "--b"}, ""},
		{"- a", options{}, []string{"-", "a"}, ""},
		{"--rootdir=", options{"rootdir": {""}}, nil, ""},
		{"-x", nil, nil, "unknown option -x"},
		{"-yx", nil, nil, "unknown option -x"},
		{"--nope", nil, nil, "unknown option --nope"},
		{"--yes=1", nil, nil, "option --yes takes no argument"},
		{"-r", nil, nil, "option -r needs an argument"},
		{"--last", nil, nil, "option --last needs an argument"},
	} {
		opts := options{}
		operands, _, err := parse(strings.Fields(c.args), flags, opts, false)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%q: error %v, want %q", c.args, err, c.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(opts, c.opts) || !reflect.DeepEqual(operands, c.operands) {
			t.Errorf("%q: %v %v %v", c.args, opts, operands, err)
		}
	}
	// Up to the first operand only.
	opts := options{}
	_, rest, err := parse([]string{"-y", "install", "-f", "x"}, flags, opts, true)
	if err != nil || !opts.has("yes") || !reflect.DeepEqual(rest, []string{"install", "-f", "x"}) {
		t.Errorf("stop at the operand: %v %v %v", opts, rest, err)
	}
}

// What each command runs: the contract between this command and the
// tools. --dry-run keeps the history out of it.
func TestCommandsRun(t *testing.T) {
	cache := t.TempDir()
	inst := root(t, "foo-1.0_1", "bar-1.0_1")
	if err := os.WriteFile(filepath.Join(cache, "a-1.0_1.noarch.xbps"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		line string
		want []string
	}{
		{"-n install foo bar", []string{"xbps-install -n -- foo bar"}},
		{"-n install --download-only foo", []string{"xbps-install -n -D -- foo"}},
		{"-n install --unpack-only --staging --reproducible foo", []string{"xbps-install -n -U --staging --reproducible -- foo"}},
		{"-n -R /r up --no-sync --unpack-only --staging --reproducible", []string{"xbps-install --repository=/r -n -u -U --staging --reproducible"}},
		{"-n -r /mnt -C /c -c /cache -R /repo1 -R https://e.org/r -y -v -d install foo",
			[]string{"xbps-install -r /mnt -C /c -c /cache --repository=/repo1 --repository=https://e.org/r -y -n -v -d -- foo"}},
		{"install -n foo -r /mnt", []string{"xbps-install -r /mnt -n -- foo"}},
		// The tools' -i and -M, to those that have them.
		{"-n -R /r --ignore-conf-repos --memory-sync install foo", []string{"xbps-install --repository=/r -i -M -n -- foo"}},
		{"--memory-sync search foo", []string{"xbps-query -M -Rs -- foo"}},
		{"sr -i --ignore-conf-repos foo", []string{"xbps-query -i -s -- foo"}},
		{"-r ROOT -n --ignore-conf-repos --memory-sync remove foo", []string{"xbps-remove -r ROOT -n -- foo"}},
		{"-n install -- -odd", []string{"xbps-install -n -- -odd"}},
		{"-r ROOT -n remove foo", []string{"xbps-remove -r ROOT -n -- foo"}},
		{"-r ROOT -n rm -f -F foo", []string{"xbps-remove -r ROOT -n -f -F -- foo"}},
		{"-r ROOT -n autoremove foo", []string{"xbps-remove -r ROOT -n -R -- foo"}},
		{"-r ROOT -n rmo", []string{"xbps-remove -r ROOT -n -o"}},
		{"-r ROOT -n -R /repo remove foo", []string{"xbps-remove -r ROOT -n -- foo"}},
		{"-n -R /r up --no-sync foo", []string{"xbps-install --repository=/r -n -u -- foo"}},
		{"--no-history hold foo bar", []string{"xbps-pkgdb -m hold -- foo bar"}},
		{"--no-history unhold foo", []string{"xbps-pkgdb -m unhold -- foo"}},
		{"-R /r update-repo", []string{"xbps-install --repository=/r -S"}},
		{"ur -y -R /r", []string{"xbps-install --repository=/r -y -S"}},
		{"search foo", []string{"xbps-query -Rs -- foo"}},
		{"sr -i foo", []string{"xbps-query -s -- foo"}},
		{"info -a -f foo", []string{"xbps-query -R -f -- foo"}},
		{"list-installed", []string{"xbps-query -l"}},
		{"li -m", []string{"xbps-query -m"}},
		{"li --hold", []string{"xbps-query -H"}},
		{"li -o", []string{"xbps-query -O"}},
		{"li --repolocked", []string{"xbps-query --list-repolock-pkgs"}},
		{"la -R /repo", []string{"xbps-query --repository=/repo -Rs "}},
		{"check", []string{"xbps-pkgdb -a"}},
		{"check -r INST foo bar", []string{"xbps-pkgdb -r INST -- foo bar"}},
		{"-r ROOT cp", []string{"xbps-reconfigure -r ROOT -a"}},
		{"-r ROOT configure-pending -f", []string{"xbps-reconfigure -r ROOT -a -f"}},
		// A repository of the command line is for what asks the
		// repositories: given to xbps-query otherwise, it would answer
		// from them and not from what is installed.
		{"-R /repo info foo", []string{"xbps-query -- foo"}},
		{"-R /repo info -a foo", []string{"xbps-query --repository=/repo -R -- foo"}},
		{"-R /repo li", []string{"xbps-query -l"}},
		{"-R /repo search -i foo", []string{"xbps-query -s -- foo"}},
		{"-R /repo search foo", []string{"xbps-query --repository=/repo -Rs -- foo"}},
		{"-n search foo", []string{"xbps-query -Rs -- foo"}},
		// A pattern or a property that begins like an option is
		// neither taken for one by the tool nor for a request to
		// look in the repositories.
		{"-R /repo search -i -- -Rx", []string{"xbps-query -s -- -Rx"}},
		{"-R /repo search -i -p -Rx foo", []string{"xbps-query -s --property=-Rx -- foo"}},
		{"search --regex ^foo", []string{"xbps-query -Rs --regex -- ^foo"}},
		{"sr -i -e -p maintainer @example", []string{"xbps-query -s --regex --property=maintainer -- @example"}},
		{"info -p pkgver,short_desc foo", []string{"xbps-query -p pkgver,short_desc -- foo"}},
		{"info -a --property=license foo", []string{"xbps-query -R -p license -- foo"}},
		{"-r ROOT configure-pending", []string{"xbps-reconfigure -r ROOT -a"}},
		{"-r ROOT cp -f", []string{"xbps-reconfigure -r ROOT -a -f"}},
		{"-r ROOT cp -f foo bar", []string{"xbps-reconfigure -r ROOT -f -- foo bar"}},
		{"-r ROOT configure-pending foo", []string{"xbps-reconfigure -r ROOT -- foo"}},
		// A cache without packages is not given to the tool. The root
		// has no repositories, whose packages would stay in the cache.
		{"-r ROOT -c CACHE -n dc -a", []string{"xbps-remove -r ROOT -c CACHE -n -O"}},
		{"-r ROOT -c CACHE delete-cache --all", []string{"xbps-remove -r ROOT -c CACHE -O"}},
		{"-r ROOT -c CACHE dc -a -n", []string{"xbps-remove -r ROOT -c CACHE -n -O"}},
	} {
		// What changes packages records them, in the history of the
		// root: an empty one, as "/" of the machine that runs the
		// tests may have packages, and no right to write there.
		root := t.TempDir()
		paths := strings.NewReplacer("ROOT", root, "CACHE", cache, "INST", inst)
		args := strings.Fields(c.line)
		for i, a := range args {
			args[i] = paths.Replace(a)
		}
		want := make([]string, len(c.want))
		for i, w := range c.want {
			want[i] = paths.Replace(w)
		}
		f := &fake{}
		_, stderr, rv := slx(t, f, args...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, want) {
			t.Errorf("slxbps %s\n ran %q\nwant %q\n(status %d, stderr %q)", c.line, f.calls, c.want, rv, stderr)
		}
	}
}

func TestFetchUsesTheDirectoryAsCache(t *testing.T) {
	f := &fake{}
	dir := t.TempDir()
	if _, _, rv := slx(t, f, "fetch", "-o", dir, "foo"); rv != 0 {
		t.Fatal(rv)
	}
	if want := []string{"xbps-install -c " + dir + " -y -D -- foo"}; !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("ran %q", f.calls)
	}
}

// A tool's exit status is the command's.
func TestStatusIsPassedOn(t *testing.T) {
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query -Rs -- foo": {rv: 2}}}
	if _, _, rv := slx(t, f, "search", "foo"); rv != 2 {
		t.Fatalf("status %d", rv)
	}
}

// info shows the installed package, and the repository's when there is
// none installed.
func TestInfoFallsBackToTheRepositories(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	f := &fake{answers: map[string]answer{"xbps-query -- foo": {rv: 2}}}
	if _, _, rv := slx(t, f, "info", "foo"); rv != 0 {
		t.Fatalf("status %d", rv)
	}
	if want := []string{"xbps-query -- foo", "xbps-query -R -- foo"}; !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("ran %q", f.calls)
	}
	f = &fake{answers: map[string]answer{"xbps-query -- foo": {rv: 2}, "xbps-query -R -- foo": {rv: 2}}}
	_, stderr, rv := slx(t, f, "info", "foo")
	if rv != 2 || !strings.Contains(stderr, "no package foo") {
		t.Fatalf("neither: status %d, stderr %q", rv, stderr)
	}
}

// When xbps-install stops with EBUSY, the xbps package is updated and
// the upgrade is run again; a dry run shows only what it was told.
func TestUpgradeUpdatesXbpsFirst(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	// A root of its own: "/" of the machine that runs the tests may
	// have the packages the system needs, which add a dry run first.
	r := t.TempDir()
	x := "xbps-install -r " + r + " --repository=/r"
	probe := x + " -y -u -n xbps"
	f := &fake{answers: map[string]answer{probe: {out: "xbps-0.60_1 update x86_64 /r 1 2\n"}}}
	busy := true
	run := func(tool string, args []string, out io.Writer) int {
		rv := f.run(tool, args, out)
		if strings.HasSuffix(strings.Join(args, " "), "-u -S") && busy {
			busy = false
			return 16
		}
		return rv
	}
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
	if rv := dispatch(e, []string{"--no-history", "-r", r, "-R", "/r", "-y", "upgrade"}); rv != 0 {
		t.Fatalf("status %d, stderr %q", rv, errb.String())
	}
	want := []string{x + " -y -u -S", probe, x + " -y -u xbps", x + " -y -u -S"}
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("ran %q", f.calls)
	}
	// How the packages are installed holds for the xbps package too.
	how := x + " -y -u -I -U --staging --reproducible"
	f = &fake{answers: map[string]answer{how + " -n xbps": {out: "xbps-0.60_1 update x86_64 /r 1 2\n"}}}
	busy = true
	e = &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		rv := f.run(tool, args, w)
		if strings.HasSuffix(strings.Join(args, " "), "--reproducible") && busy {
			busy = false
			return 16
		}
		return rv
	}}
	if rv := dispatch(e, []string{"--no-history", "-r", r, "-R", "/r", "-y", "upgrade", "--no-sync", "--ignore-file-conflicts", "--unpack-only", "--staging", "--reproducible"}); rv != 0 ||
		!reflect.DeepEqual(f.calls, []string{how, how + " -n xbps", how + " xbps", how}) {
		t.Fatalf("status %d, ran %q", rv, f.calls)
	}
	// A run that only downloads installs nothing, the xbps package
	// neither: that status is a download that failed.
	f = &fake{answers: map[string]answer{x + " -y -u -D": {rv: 16}, x + " -y -u -n xbps": {out: "xbps-0.60_1 update x86_64 /r 1 2\n"}}}
	if _, _, rv := slx(t, f, "--no-history", "-r", r, "-R", "/r", "-y", "upgrade", "--no-sync", "--download-only"); rv != 16 || len(f.calls) != 1 {
		t.Fatalf("download only: status %d, ran %q", rv, f.calls)
	}
	// What the question about the xbps package says is not shown,
	// and something that is not an update of it is no update.
	f = &fake{answers: map[string]answer{x + " -y -u": {rv: 16}, x + " -y -u -n xbps": {out: "Package 'xbps' is up to date.\nxbps-triggers-1_1 update noarch /r 1 2\n"}}}
	if stdout, stderr, rv := slx(t, f, "--no-history", "-r", r, "-R", "/r", "-y", "upgrade", "--no-sync"); rv != 16 || len(f.calls) != 2 || strings.Contains(stdout+stderr, "up to date") {
		t.Fatalf("no update, said: status %d, ran %q, %q %q", rv, f.calls, stdout, stderr)
	}
	// That status with no update of the xbps package is another
	// failure of the tool: it stands, and nothing more is run.
	f = &fake{answers: map[string]answer{x + " -y -u": {rv: 16}}}
	out.Reset()
	if _, _, rv := slx(t, f, "--no-history", "-r", r, "-R", "/r", "-y", "upgrade", "--no-sync"); rv != 16 || len(f.calls) != 2 {
		t.Fatalf("no update of xbps: status %d, ran %q", rv, f.calls)
	}
}

func TestListUpgrades(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	// A root of its own: the installed versions are read from it, not
	// from the machine the test runs on.
	r := root(t, "foo-1.0_1")
	f := &fake{answers: map[string]answer{
		"xbps-install -r " + r + " --repository=/repo -u -n": {out: "foo-1.1_1 update noarch https://e.org/r 10 20\nnewdep-0.3_2 install x86_64 https://e.org/r 1 2\n"},
	}}
	out, _, rv := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades")
	if rv != 0 {
		t.Fatal(rv)
	}
	want := "PACKAGE  INSTALLED  NEW    ACTION   REPOSITORY\n" +
		"foo      1.0_1      1.1_1  update   https://e.org/r\n" +
		"newdep   -          0.3_2  install  https://e.org/r\n" +
		"\n2 packages; 22 B to download; 11 B more on disk afterwards\n"
	if out != want {
		t.Fatalf("got:\n%s", out)
	}
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "list-upgrades")); !strings.Contains(got, `{"action":"update","download_size":20,"installed":"1.0_1","installed_size":10,"name":"foo","new":"1.1_1","repository":"https://e.org/r"}`) {
		t.Fatalf("%s", got)
	}
	// What the versions that go took is taken off; a package in the
	// cache is not fetched; one removed frees what it had; a line
	// without sizes, or with sizes that are none, counts nothing.
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	sized := strings.Replace(string(data), "<key>pkgver</key><string>foo-1.0_1</string>", "<key>installed_size</key><integer>4096</integer><key>pkgver</key><string>foo-1.0_1</string>", 1)
	if sized == string(data) {
		t.Fatal("the database was not changed")
	}
	os.WriteFile(db, []byte(sized), 0o644)
	os.MkdirAll(filepath.Join(r, "var/cache/xbps"), 0o755)
	os.WriteFile(filepath.Join(r, "var/cache/xbps/cached-1_1.noarch.xbps"), []byte("package"), 0o644)
	os.WriteFile(filepath.Join(r, "var/cache/xbps/cached-1_1.noarch.xbps.sig2"), []byte("signature"), 0o644)
	// Without its signature the tool fetches it again.
	os.WriteFile(filepath.Join(r, "var/cache/xbps/nosig-1_1.noarch.xbps"), []byte("package"), 0o644)
	for _, c := range []struct{ lines, sum string }{
		{"foo-1.1_1 update noarch /repo 1024 0\n", "1 package; 0 B to download; 3.0 KB less on disk afterwards"},
		{"foo-1.1_1 update noarch https://e.org/r 4096 2048\n", "1 package; 2.0 KB to download"},
		{"foo-1.0_1 remove noarch /repo 1 0\nnew-1_1 install noarch https://e.org/r 96 7\n", "2 packages; 7 B to download; 3.9 KB less on disk afterwards"},
		// From a local repository nothing is fetched, nor what the
		// cache has already.
		{"foo-1.1_1 update noarch /repo 4096 2048\n", "1 package; 0 B to download"},
		{"cached-1_1 install noarch https://e.org/r 5 2048\nnew-1_1 install noarch https://e.org/r 5 7\n", "2 packages; 7 B to download; 10 B more on disk afterwards"},
		{"nosig-1_1 install noarch https://e.org/r 5 2048\n", "1 package; 2.0 KB to download; 5 B more on disk afterwards"},
		{"foo-1.1_1 update noarch /repo\n", "1 package; 0 B to download; 4.0 KB less on disk afterwards"},
		{"foo-1.1_1 update noarch /repo -99999 7\n", "1 package; 0 B to download; 4.0 KB less on disk afterwards"},
		{"foo-1.0_1 hold noarch /repo 9999 9999\n", "1 package; 0 B to download"},
	} {
		f := &fake{answers: map[string]answer{"xbps-install -r " + r + " --repository=/repo -u -n": {out: c.lines}}}
		if out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades"); !strings.HasSuffix(out, "\n\n"+c.sum+"\n") {
			t.Errorf("%q:\n%s", c.lines, out)
		}
	}
	os.WriteFile(db, data, 0o644)
	// --sync fetches the indexes in a run of its own, before the dry
	// run: xbps-install fetches nothing in a dry run. What the fetch
	// prints is not part of the list.
	sync := "xbps-install -r " + r + " --repository=/repo -S"
	f = &fake{answers: map[string]answer{
		sync: {out: "[*] Updating repository `https://e.org/current/x86_64-repodata' ...\n"},
		"xbps-install -r " + r + " --repository=/repo -u -n": {out: "foo-1.1_1 update noarch /repo 10 20\n"},
	}}
	if out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "lu", "-S"); strings.Count(out, "\n") != 4 || !strings.Contains(out, "foo ") ||
		strings.Contains(out, "Updating") || len(f.calls) != 2 || f.calls[0] != sync {
		t.Fatalf("with --sync: ran %q\n%s", f.calls, out)
	}
	// A fetch that fails is the answer; no list of the old indexes.
	f = &fake{answers: map[string]answer{sync: {out: "ERROR: failed\n", rv: 5}}}
	if out, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "lu", "-S"); rv != 5 || out != "" || !strings.Contains(stderr, "ERROR: failed") || len(f.calls) != 1 {
		t.Fatalf("failed sync: status %d, ran %q, out %q, stderr %q", rv, f.calls, out, stderr)
	}
	out, _, _ = slx(t, &fake{}, "-r", r, "-R", "/repo", "lu", "--sync")
	if out != "Every package is up to date.\n" {
		t.Fatalf("nothing to do: %q", out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, c := range []struct {
		line string
		want string
	}{
		{"", "Usage: slxbps"},
		{"frobnicate", `unknown command "frobnicate"`},
		{"instal", `Did you mean "install"?`},
		{"upgrad", `Did you mean "upgrade"?`},
		{"list", "Did you mean one of: list-available, list-installed, list-keys, list-newest, list-pending, list-repo, list-upgrades?"},
		{"install", "install: missing argument: PACKAGE..."},
		{"rmo foo", "remove-orphans takes no arguments"},
		{"search -p license a b", "search: --property takes one pattern"},
		{"search --name a b*", "nor a pattern"},
		{"install --frob x", "install: unknown option --frob"},
		{"--frob install x", "unknown option --frob"},
		{"install -yé x", "unknown option -é\n"},
		{"info -f -x foo", "only one of --files, --deps, --revdeps and --property"},
		{"li -m -H", "only one of --manual"},
		{"add-repo x /srv/x -p 100", "invalid priority"},
		{"repo-priority x ten", "invalid priority"},
		{"history -l 0", `invalid number "0"`},
		{"history x", `invalid operation number "x"`},
		{"history -t 0", `invalid operation number "0"`},
		{"history -s 3", "one of --snapshot, --takeback, --undo, --revert, --keep, --since, --package and an operation number"},
		{"history --since 0", `invalid number "0"`},
		{"history -u -t 1", "one of --snapshot"},
		{"history --since 1 --last 2", "--last is for the list of operations"},
		{"history 1 -l 2", "--last is for the list of operations"},
		{"history --unverified", "--unverified is for --takeback, --undo and --revert"},
		{"history -s --unverified", "--unverified is for --takeback, --undo and --revert"},
		{"history --repack", "--repack is for --takeback, --undo and --revert"},
		{"history 1 --no-repack", "--no-repack is for --takeback, --undo and --revert"},
		{"history -k 0", `invalid number "0"`},
		{"info -p pkgver -f foo", "only one of --files, --deps, --revdeps and --property"},
	} {
		f := &fake{}
		args := append([]string{"-r", t.TempDir()}, strings.Fields(c.line)...)
		if c.line == "" || strings.HasPrefix(c.line, "--frob") {
			args = strings.Fields(c.line)
		}
		_, stderr, rv := slx(t, f, args...)
		if c.want == "" {
			if rv != 0 {
				t.Errorf("slxbps %s: status %d, stderr %q", c.line, rv, stderr)
			}
			continue
		}
		if rv != exitUsage || !strings.Contains(stderr, c.want) || len(f.calls) != 0 {
			t.Errorf("slxbps %s: status %d, ran %q, stderr %q", c.line, rv, f.calls, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	out, _, rv := slx(t, &fake{}, "help")
	if rv != 0 {
		t.Fatal(rv)
	}
	// Every command is listed, under a group that exists, and can be
	// described; a short name leads to one command only.
	seen := map[string]string{}
	for _, c := range commands {
		if !strings.Contains(out, "  "+c.name+" ") && !strings.Contains(out, "  "+c.name+" (") {
			t.Errorf("%s is not in the help", c.name)
		}
		found := false
		for _, g := range groups {
			found = found || g == c.group
		}
		if !found {
			t.Errorf("%s: no group %q", c.name, c.group)
		}
		for _, n := range []string{c.name, c.alias} {
			if n == "" {
				continue
			}
			if other, dup := seen[n]; dup {
				t.Errorf("%q names both %s and %s", n, other, c.name)
			}
			seen[n] = c.name
		}
		if c.summary == "" || c.long == "" || c.run == nil {
			t.Errorf("%s: incomplete", c.name)
		}
		for _, f := range c.flags {
			if findLong(globalFlags, f.long) != nil || (f.short != 0 && findShort(globalFlags, f.short) != nil) {
				t.Errorf("%s: option --%s or -%c is a global one", c.name, f.long, f.short)
			}
		}
		h, _, rv := slx(t, &fake{}, "help", c.name)
		h2, _, _ := slx(t, &fake{}, c.name, "--help")
		if rv != 0 || h != h2 || !strings.HasPrefix(h, "Usage: slxbps "+c.name) {
			t.Errorf("help %s: status %d\n%s", c.name, rv, h)
		}
	}
	one, _, _ := slx(t, &fake{}, "help", "hold")
	two, _, _ := slx(t, &fake{}, "help", "unhold")
	if both, _, rv := slx(t, &fake{}, "help", "hold", "unhold"); rv != 0 || both != one+"\n"+two {
		t.Errorf("help of two commands: status %d\n%s", rv, both)
	}
	if out, stderr, rv := slx(t, &fake{}, "help", "hold", "nothere"); rv != exitUsage || out != "" || !strings.Contains(stderr, `unknown command "nothere"`) {
		t.Errorf("help of an unknown one: status %d, %q, %q", rv, out, stderr)
	}
	if out2, _, _ := slx(t, &fake{}, "--help"); out2 != out {
		t.Error("--help is not help")
	}
	v, _, rv := slx(t, &fake{}, "-V")
	if rv != 0 || !strings.HasPrefix(v, "slxbps ") || !strings.Contains(v, "XBPS: ") {
		t.Errorf("version: %q", v)
	}
}

// --dry-run is honoured or refused, never ignored: a command whose
// tool has no dry run would make the change.
func TestDryRunIsNotIgnored(t *testing.T) {
	for _, c := range commands {
		f := &fake{}
		// As many operands as the command takes, so that this is the
		// only thing wrong with the line.
		n := c.min
		if n == 0 && c.max != 0 {
			n = 1
		}
		args := append([]string{"-r", t.TempDir(), "-n", c.name}, []string{"1", "2", "3"}[:n]...)
		_, stderr, rv := slx(t, f, args...)
		refused := rv == exitUsage && strings.Contains(stderr, "--dry-run is not supported here")
		switch {
		case c.dry:
			for _, call := range f.calls {
				tool := strings.Fields(call)[0]
				if (tool == "xbps-install" || tool == "xbps-remove") && !strings.Contains(call, " -n") {
					t.Errorf("%s: ran %q without -n", c.name, call)
				}
				if tool != "xbps-install" && tool != "xbps-remove" && tool != "xbps-query" {
					t.Errorf("%s: a dry run ran %q", c.name, call)
				}
			}
		case c.reads || c.group == "Queries":
			if refused {
				t.Errorf("%s changes nothing and refused --dry-run", c.name)
			}
		default:
			if !refused || len(f.calls) != 0 {
				t.Errorf("%s: status %d, ran %q, stderr %q", c.name, rv, f.calls, stderr)
			}
		}
	}
	for _, name := range []string{"hold", "unhold", "configure-pending", "update-repo", "add-repo", "mark", "repolock"} {
		if c := lookup(name); c == nil || c.dry || c.reads {
			t.Errorf("%s must refuse --dry-run", name)
		}
	}
}

func TestRedact(t *testing.T) {
	got := redact([]string{"slxbps", "-R", "https://user:secret@example.org/a@b", "--repository=http://u@h/x", "install", "a@b", "/srv/x"})
	want := []string{"slxbps", "-R", "https://***@example.org/a@b", "--repository=http://***@h/x", "install", "a@b", "/srv/x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	// Every URL of a sentence, and nothing that only looks like the
	// user of one: an "@" after the host, or after a space.
	for in, want := range map[string]string{
		"only https://u:p@a/x is asked; not https://v:q@b/y, http://c/z": "only https://***@a/x is asked; not https://***@b/y, http://c/z",
		"http://host/x?to=me@example.org":                                "http://host/x?to=me@example.org",
		"http://host?to=me@example.org":                                  "http://host?to=me@example.org",
		"see http://host and write to me@example.org":                    "see http://host and write to me@example.org",
		"http://[::1]:8080/r http://t0ken@[::1]:8080/r":                  "http://[::1]:8080/r http://***@[::1]:8080/r",
	} {
		if got := redactText(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	// A password may have what ends a host in it; in a text it is
	// still told from an address after a URL without one.
	for in, want := range map[string]string{
		"cannot fetch https://user:pa?ss@host/r: refused": "cannot fetch https://***@host/r: refused",
		"cannot fetch https://user:pa#ss@host/r: refused": "cannot fetch https://***@host/r: refused",
		"cannot fetch https://user:p@ss@host/r: refused":  "cannot fetch https://***@host/r: refused",
		"https://a.org?m=x@y":                             "https://a.org?m=x@y",
		"see https://a.org, mail me@b.org":                "see https://a.org, mail me@b.org",
		"homepage: https://medium.com/@x":                 "homepage: https://medium.com/@x",
	} {
		if got := redactText(in); got != want {
			t.Errorf("text %q: got %q", in, got)
		}
	}
	// One URL, as XBPS reads it: all before the "@" that comes before
	// the first "/" is the user and the password.
	for in, want := range map[string]string{
		"https://user:pa?ss@host/r":               "https://***@host/r",
		"https://user:pa#ss@host/r":               "https://***@host/r",
		"https://user:pa ss@host/r":               "https://***@host/r",
		"https://to?ken@host/r":                   "https://***@host/r",
		"https://user:p@ss@host/r":                "https://***@host/r",
		"repository: https://user:pa ss@host/r\n": "repository: https://***@host/r\n",
		"--repository=https://user:pa?ss@host/r":  "--repository=https://***@host/r",
		"https://[::1]/a@b":                       "https://[::1]/a@b",
		"https://u:s@[::1]:80/r":                  "https://***@[::1]:80/r",
	} {
		if got := redactURL(in); got != want {
			t.Errorf("URL %q: got %q", in, got)
		}
	}
}

// With no repository to ask, XBPS finds nothing to do and says
// nothing. slxbps says what is missing.
func TestNoRepository(t *testing.T) {
	r := root(t, "foo-1.0_1")
	for _, line := range []string{"list-upgrades", "-y upgrade", "update-repo"} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitFailure || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "no repository is enabled") {
			t.Errorf("%s: status %d, ran %q, out %q, stderr %q", line, rv, f.calls, out, stderr)
		}
	}
	// A disabled one is not one to ask.
	slx(t, &fake{}, "-r", r, "add-repo", "x", "/srv/x")
	if _, _, rv := slx(t, &fake{}, "-r", r, "list-upgrades"); rv != 0 {
		t.Errorf("with a repository: status %d", rv)
	}
	slx(t, &fake{}, "-r", r, "disable-repo", "x")
	if _, _, rv := slx(t, &fake{}, "-r", r, "list-upgrades"); rv != exitFailure {
		t.Errorf("with a disabled repository: status %d", rv)
	}
}

// xbps-install fetches no index in a dry run. Where the run was to
// fetch them, slxbps says that what is shown is from the old ones.
func TestDryRunSaysItFetchesNothing(t *testing.T) {
	for _, c := range []struct {
		line, want string
		note       bool
	}{
		{"-n it -S -f -f -A foo", "xbps-install -n -S -A -f -f -- foo", true},
		{"-n -R /r upgrade", "xbps-install --repository=/r -n -u -S", true},
		{"-n -R /r upgrade --no-sync", "xbps-install --repository=/r -n -u", false},
		{"-n -R /r list-upgrades --sync", "xbps-install --repository=/r -n -u -n", true},
		{"-n -R /r list-upgrades", "xbps-install --repository=/r -n -u -n", false},
		{"-n install foo", "xbps-install -n -- foo", false},
		{"-R /r upgrade", "xbps-install --repository=/r -u -S", false},
	} {
		// A root of its own: "/" of the machine that runs the tests
		// may have the packages the system needs, which add a dry run.
		r := t.TempDir()
		want := strings.Replace(c.want, "xbps-install ", "xbps-install -r "+r+" ", 1)
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"--no-history", "-r", r}, strings.Fields(c.line)...)...)
		if rv != 0 || len(f.calls) != 1 || f.calls[0] != want || strings.Contains(stderr, "a dry run fetches nothing") != c.note {
			t.Errorf("slxbps %s: status %d, ran %q, stderr %q", c.line, rv, f.calls, stderr)
		}
	}
}

// No line of the help is wider than a terminal of 80 columns shows,
// for any command; and wrapping loses no word.
func TestHelpFits(t *testing.T) {
	names := []string{""}
	for _, c := range commands {
		names = append(names, c.name)
	}
	for _, name := range names {
		args := []string{"help"}
		if name != "" {
			args = append(args, name)
		}
		out, _, rv := slx(t, &fake{}, args...)
		if rv != 0 {
			t.Fatalf("help %s: status %d", name, rv)
		}
		for _, l := range strings.Split(out, "\n") {
			if len(l) > 80 {
				t.Errorf("help %s: %d columns: %s", name, len(l), l)
			}
		}
	}
	for _, c := range []struct {
		text  string
		width int
		want  []string
	}{
		{"", 10, []string{""}},
		{"one", 10, []string{"one"}},
		{"one two three", 7, []string{"one two", "three"}},
		{"one two three", 8, []string{"one two", "three"}},
		{"one two three", 6, []string{"one", "two", "three"}},
		{"a verylongwordindeed b", 5, []string{"a", "verylongwordindeed", "b"}},
		{"exactly ten", 11, []string{"exactly ten"}},
	} {
		if got := wrap(c.text, c.width); !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q", c.text, c.width, got)
		}
	}
}

// search --description: of what the tool found, the packages it finds in
// their description too, asked for that property with the same options.
func TestSearchDescription(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	f := &fake{answers: map[string]answer{
		"xbps-query -Rs --regex -- ^git":                       {out: "[*] git-2.45_1   Fast version control\n[-] tig-2.5_1    Git: a text interface\n[-] cgit-1.2_3   git on the web\n"},
		"xbps-query -Rs --regex --property=short_desc -- ^git": {out: "tig-2.5_1: Git: a text interface (/r)\ncgit-1.2_3: git on the web (/r)\n"},
		"xbps-query -Rs --regex -- web":                        {out: "[-] cgit-1.2_3   git on the web\n[-] webfoo-1_1   other\n"},
		"xbps-query -Rs --regex --property=short_desc -- web":  {out: "cgit-1.2_3: git on the web (/r)\n"},
		"xbps-query -s -- git":                                 {out: "[*] git-2.45_1   Fast version control\n"},
	}}
	out, _, rv := slx(t, f, "search", "--description", "-e", "^git")
	if rv != 0 || out != "[-] tig-2.5_1    Git: a text interface\n[-] cgit-1.2_3   git on the web\n" {
		t.Errorf("status %d, ran %q\n%s", rv, f.calls, out)
	}
	if got := jsonOf(t, f, 0, "search", "--description", "-e", "^git"); strings.Count(compact(got), `"pkgver"`) != 2 || strings.Contains(compact(got), "git-2.45_1") {
		t.Errorf("--json: %s", compact(got))
	}
	if out, _, rv := slx(t, f, "search", "--description", "-e", "^git", "web"); rv != 0 || out != "[-] cgit-1.2_3   git on the web\n" {
		t.Errorf("two patterns: status %d\n%s", rv, out)
	}
	// None there, though the name has it; and the installed ones.
	if out, _, rv := slx(t, f, "search", "--description", "-i", "git"); rv != 0 || out != "" || f.calls[len(f.calls)-1] != "xbps-query -s --property=short_desc -- git" {
		t.Errorf("-i: status %d, ran %q\n%s", rv, f.calls, out)
	}
	// The status of the tool is the command's, of the second run too.
	f = &fake{answers: map[string]answer{"xbps-query -Rs --property=short_desc -- git": {rv: 5}}}
	for _, args := range [][]string{{"git"}, {"--json", "git"}, {"git", "web"}} {
		if out, _, rv := slx(t, f, append([]string{"search", "--description"}, args...)...); rv != 5 || out != "" {
			t.Errorf("%q: status %d\n%s", args, rv, out)
		}
	}
	for _, with := range []string{"--name", "-pmaintainer"} {
		if _, stderr, rv := slx(t, f, "search", "--description", with, "git"); rv != exitUsage || !strings.Contains(stderr, "only one of --name, --description and --property") {
			t.Errorf("with %s: status %d, %q", with, rv, stderr)
		}
	}
}

// search --name: of what the tool found, the packages that have the
// text in their name or version.
func TestSearchName(t *testing.T) {
	found := "[*] git-2.45_1        Fast version control\n" +
		"[-] tig-2.5_1         Text interface for Git\n" +
		"[-] LibGit2-1.7_1     The Git linkable library\n" +
		"[-] cgit-1.2_3        A web interface\n" +
		"[-] other-1_1         a digit counter\n"
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query --repository=/r -Rs -- GIT": {out: found}}}
	out, _, rv := slx(t, f, "-R", "/r", "search", "--name", "GIT")
	want := "[*] git-2.45_1        Fast version control\n" +
		"[-] LibGit2-1.7_1     The Git linkable library\n" +
		"[-] cgit-1.2_3        A web interface\n"
	if rv != 0 || out != want || !reflect.DeepEqual(f.calls, []string{"xbps-query --repository=/r -Rs -- GIT"}) {
		t.Errorf("status %d, ran %q\n%s", rv, f.calls, out)
	}
	// The tool's status is the command's.
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query -s -- zzz": {out: found, rv: 2}}}
	if _, _, rv := slx(t, f, "search", "-i", "--name", "zzz"); rv != 2 || !reflect.DeepEqual(f.calls, []string{"xbps-query -s -- zzz"}) {
		t.Errorf("status %d, ran %q", rv, f.calls)
	}
	for _, with := range []string{"--regex", "--property=license"} {
		f = &fake{}
		if _, stderr, rv := slx(t, f, "search", "--name", with, "git"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "not with --regex or --property") {
			t.Errorf("%s: status %d, ran %q, %q", with, rv, f.calls, stderr)
		}
	}
	// A pattern is matched by the tool against name and version,
	// and is no text that is in them.
	for _, pattern := range []string{"git>=2", "gi*", "g?t", "[g]it"} {
		f = &fake{}
		if _, stderr, rv := slx(t, f, "search", "--name", pattern); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "nor a pattern") {
			t.Errorf("%s: status %d, ran %q, %q", pattern, rv, f.calls, stderr)
		}
	}
}

// search-file looks for each path in turn; its status is the first
// that was not 0.
func TestSearchFileEach(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	f := &fake{answers: answers{
		"xbps-query -o -- /a": {out: "a-1_1: /a (regular file)\n"},
		"xbps-query -o -- /b": {rv: 2},
		"xbps-query -o -- /c": {out: "c-1_1: /c (regular file)\n", rv: 3},
	}}
	// The tool writes to the terminal itself, which the fake does
	// not; tests/frontend sees the output.
	out, stderr, rv := slx(t, f, "search-file", "/a", "/b", "/c")
	if rv != 2 || len(f.calls) != 3 || out != "a-1_1: /a (regular file)\nc-1_1: /c (regular file)\n" || stderr != "" {
		t.Errorf("status %d, ran %q, %q, %q", rv, f.calls, out, stderr)
	}
}

// A path no package has is said, and its status is ENOENT; the ones
// after it are looked for all the same. --quiet names each package
// once; --json gives the lines, a link with its target.
func TestSearchFileOutput(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	f := &fake{answers: answers{
		"xbps-query -o -- /usr/bin/*": {out: "vim-9_1: /usr/bin/vim (regular file)\n" +
			"vim-9_1: /usr/bin/vi -> /usr/bin/vim (link)\n" +
			"tar-1.35_1: /usr/bin/tar (regular file)\n" +
			"vim-9_1: /usr/bin/ex -> vim (link)\n"},
		"xbps-query -Ro --regex -- ^/etc/vimrc$": {out: "vim-common-9_1: /etc/vimrc (configuration file)\n"},
	}}
	out, stderr, rv := slx(t, f, "search-file", "/nowhere", "/usr/bin/*")
	if rv != 2 || stderr != "slxbps: no installed package has /nowhere\n" || strings.Count(out, "\n") != 4 {
		t.Errorf("status %d, %q, %q", rv, out, stderr)
	}
	out, stderr, rv = slx(t, f, "sf", "-q", "/usr/bin/*", "/nowhere")
	if rv != 2 || out != "vim\ntar\n" || !strings.Contains(stderr, "no installed package has /nowhere") {
		t.Errorf("quiet: status %d, %q, %q", rv, out, stderr)
	}
	got := compact(jsonOf(t, f, 0, "sf", "-a", "-e", "^/etc/vimrc$"))
	want := `[{"package":"vim-common","path":"/etc/vimrc","pattern":"^/etc/vimrc$","pkgver":"vim-common-9_1","type":"configuration"}]`
	if got != want {
		t.Errorf("json\n got %s\nwant %s", got, want)
	}
	got = compact(jsonOf(t, f, 0, "sf", "/usr/bin/*"))
	if !strings.Contains(got, `{"package":"vim","path":"/usr/bin/vi","pattern":"/usr/bin/*","pkgver":"vim-9_1","target":"/usr/bin/vim","type":"link"}`) ||
		!strings.Contains(got, `"path":"/usr/bin/ex","pattern":"/usr/bin/*","pkgver":"vim-9_1","target":"vim"`) {
		t.Errorf("json links: %s", got)
	}
	out, stderr, _ = slx(t, f, "--json", "sf", "-a", "/x")
	if compact(func() any { var v any; json.Unmarshal([]byte(out), &v); return v }()) != "[]" || !strings.Contains(stderr, "no package of the repositories has /x") {
		t.Errorf("json, nothing: %q, %q", out, stderr)
	}
	if _, stderr, rv := slx(t, f, "--json", "sf", "-q", "/x"); rv != exitUsage || !strings.Contains(stderr, "--quiet or --json") {
		t.Errorf("both: status %d, %q", rv, stderr)
	}
}

// What search-file asks the tool, found or not.
func TestSearchFileRuns(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"search-file /bin/sh", []string{"xbps-query -o -- /bin/sh"}},
		{"sf -a */bin/sh", []string{"xbps-query -Ro -- */bin/sh"}},
		{"sf -e ^/usr/s?bin/x /bin/sh", []string{"xbps-query -o --regex -- ^/usr/s?bin/x", "xbps-query -o --regex -- /bin/sh"}},
		{"-R /repo sf /bin/sh", []string{"xbps-query -o -- /bin/sh"}},
		{"sf -q -- -x", []string{"xbps-query -o -- -x"}},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, strings.Fields(c.line)...)
		if rv != 2 || !strings.HasPrefix(stderr, "slxbps: no ") || !reflect.DeepEqual(f.calls, c.want) {
			t.Errorf("slxbps %s\n ran %q\nwant %q\n(status %d, stderr %q)", c.line, f.calls, c.want, rv, stderr)
		}
	}
}

// Several patterns list what each of them finds, the tool asked as
// for each alone, in the order of the first answer.
func TestSearchEach(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	f := &fake{answers: answers{
		"xbps-query -Rs -- font": {out: "[-] font-mono-1_1       A mono font\n[*] font-sans-2_1     A sans font\n[-] fontconfig-2.15_1 Fonts, configured\n"},
		"xbps-query -Rs -- MONO": {out: "[-] monodevelop-8_1   An IDE\n[-] font-mono-1_1     A mono font\n[*] fontconfig-2.15_1 Mono and others\n"},
	}}
	out, _, rv := slx(t, f, "search", "font", "MONO")
	// A description that begins with spaces keeps them.
	want := "[-] font-mono-1_1       A mono font\n" +
		"[-] fontconfig-2.15_1 Fonts, configured\n"
	if rv != 0 || out != want || !reflect.DeepEqual(f.calls, []string{"xbps-query -Rs -- font", "xbps-query -Rs -- MONO"}) {
		t.Errorf("status %d, ran %q\n%s", rv, f.calls, out)
	}
	if got := compact(jsonOf(t, f, 0, "search", "font", "MONO")); got != `[{"description":"A mono font","installed":false,"name":"font-mono","pkgver":"font-mono-1_1","version":"1_1"},{"description":"Fonts, configured","installed":false,"name":"fontconfig","pkgver":"fontconfig-2.15_1","version":"2.15_1"}]` {
		t.Errorf("--json: %s", got)
	}
	// --name keeps of each answer what has the text in its name.
	out, _, rv = slx(t, f, "search", "--name", "font", "MONO")
	if rv != 0 || out != "[-] font-mono-1_1   A mono font\n" {
		t.Errorf("--name: status %d\n%s", rv, out)
	}
	// Nothing in common: nothing, and no failure; an answer that
	// failed is the command's status.
	out, _, rv = slx(t, f, "search", "font", "zzz")
	if rv != 0 || out != "" {
		t.Errorf("nothing in common: status %d\n%s", rv, out)
	}
	if got := compact(jsonOf(t, f, 0, "search", "font", "zzz")); got != "[]" {
		t.Errorf("nothing, --json: %s", got)
	}
	f = &fake{answers: answers{"xbps-query -s -- b": {rv: 2}}}
	if _, _, rv := slx(t, f, "search", "-i", "a", "b", "c"); rv != 2 || len(f.calls) != 2 {
		t.Errorf("failed answer: status %d, ran %q", rv, f.calls)
	}
}

// A dry run of what installs or removes shows what would be done as
// list-upgrades does, and passes on what else the tool printed; a
// real run leaves the tool its output.
func TestDryRunPlan(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	r := root(t, "foo-1.0_1", "old-1.0_1")
	in := "xbps-install -r " + r + " -n -- foo new"
	f := &fake{answers: answers{in: {out: "foo-1.1_1 update noarch https://e.org/r 4096 2048\nnew-0.3_2 install x86_64 https://e.org/r 100 7\nA note of the tool.\n"}}}
	out, _, rv := slx(t, f, "-r", r, "-n", "install", "foo", "new")
	want := "A note of the tool.\n" +
		"PACKAGE  INSTALLED  NEW    ACTION   REPOSITORY\n" +
		"foo      1.0_1      1.1_1  update   https://e.org/r\n" +
		"new      -          0.3_2  install  https://e.org/r\n" +
		"\n2 packages; 2.0 KB to download; 4.1 KB more on disk afterwards\n" +
		"Nothing was changed: this was a dry run.\n"
	if rv != 0 || out != want {
		t.Errorf("install: status %d\n%s\n%s", rv, out, want)
	}
	rm := "xbps-remove -r " + r + " -n -- old"
	f = &fake{answers: answers{rm: {out: "old-1.0_1 remove noarch /repo 0 0\n"}}}
	out, _, rv = slx(t, f, "-r", r, "-n", "remove", "old")
	if rv != 0 || !strings.Contains(out, "old      1.0_1      -    remove  /repo\n\n1 package; 0 B to download\nNothing was changed") {
		t.Errorf("remove: status %d\n%s", rv, out)
	}
	// What is only fetched is not installed: no word of the disk,
	// and the action is what happens.
	fa := &fake{}
	slx(t, fa, "-r", r, "-n", "fetch", "-o", "/out", "new")
	if len(fa.calls) != 1 || !strings.Contains(fa.calls[0], " -D ") {
		t.Fatalf("fetch ran %q", fa.calls)
	}
	fa = &fake{answers: answers{fa.calls[0]: {out: "new-0.3_2 install x86_64 https://e.org/r 100 7\n"}}}
	out, _, rv = slx(t, fa, "-r", r, "-n", "fetch", "-o", "/out", "new")
	if rv != 0 || !strings.Contains(out, "new      -          0.3_2  download  https://e.org/r\n\n1 package; 7 B to download\nNothing was changed") {
		t.Errorf("fetch: status %d\n%s", rv, out)
	}
	// The status is the tool's, with a plan too.
	f = &fake{answers: answers{rm: {out: "old-1.0_1 remove noarch /repo 0 0\n", rv: 5}}}
	if _, _, rv = slx(t, f, "-r", r, "-n", "remove", "old"); rv != 5 {
		t.Errorf("remove, failing: status %d", rv)
	}
	// A real run: the tool writes where it writes, nothing is read
	// but a copy of its errors.
	read := false
	var o, eb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &o, stderr: &eb, run: func(tool string, args []string, w io.Writer) int {
		_, tee := w.(*teeErr)
		read = read || (w != nil && tool != "xbps-query" && !tee)
		return 0
	}}
	if rv := dispatch(e, []string{"-r", r, "--no-history", "-y", "remove", "old"}); rv != 0 || read {
		t.Errorf("a real run: status %d, output read %v", rv, read)
	}
	// Nothing to do, and a failure: what the tool gave, and its status.
	f = &fake{answers: answers{in: {rv: 19}}}
	if out, _, rv = slx(t, f, "-r", r, "-n", "install", "foo", "new"); rv != 19 || out != "" {
		t.Errorf("failed: status %d, %q", rv, out)
	}
}

// A long option mistyped is answered with the nearest one, of the
// command or of all; a word too far from any, or too short, is not.
func TestOptionSuggested(t *testing.T) {
	r := root(t, "foo-1.0_1")
	for args, want := range map[string]string{
		"install --dyr-run foo":       "slxbps: install: unknown option --dyr-run\nDid you mean \"--dry-run\"?\nTry \"slxbps help install\".\n",
		"--rootdri /x list-installed": "slxbps: unknown option --rootdri\nDid you mean \"--rootdir\"?\nTry \"slxbps help\".\n",
		"install --x foo":             "slxbps: install: unknown option --x\nTry \"slxbps help install\".\n",
		"install --reinstall foo":     "slxbps: install: unknown option --reinstall\n--reinstall is eopkg's; here it is \"--force\"\nTry \"slxbps help install\".\n",
		"--destdir /x list-installed": "slxbps: unknown option --destdir\n--destdir is eopkg's; here it is \"--rootdir\"\nTry \"slxbps help\".\n",
		// Not "--regex", two edits away: what eopkg calls it.
		"search --repo x foo":        "slxbps: search: unknown option --repo\n--repo is eopkg's; here it is \"--from\"\nTry \"slxbps help search\".\n",
		"fetch --output-dir /x foo":  "slxbps: fetch: unknown option --output-dir\n--output-dir is eopkg's; here it is \"--output\"\nTry \"slxbps help fetch\".\n",
		"list-installed --explicit":  "slxbps: list-installed: unknown option --explicit\n--explicit is eopkg's; here it is \"--manual\"\nTry \"slxbps help list-installed\".\n",
		"--retry-attempts 2 upgrade": "slxbps: unknown option --retry-attempts\n--retry-attempts is eopkg's; here it is \"--retry\"\nTry \"slxbps help\".\n",
		"upgrade --retry-attempts 2": "slxbps: upgrade: unknown option --retry-attempts\n--retry-attempts is eopkg's; here it is \"--retry\"\nTry \"slxbps help upgrade\".\n",
		"search --summary editor":    "slxbps: search: unknown option --summary\n--summary is eopkg's; here it is \"--description\"\nTry \"slxbps help search\".\n",
		// Where the command has no such option, it is not offered.
		"remove --fetch-only foo": "slxbps: remove: unknown option --fetch-only\nTry \"slxbps help remove\".\n",
		"install --ye foo":        "slxbps: install: unknown option --ye\nDid you mean \"--yes\"?\nTry \"slxbps help install\".\n",
		// Two edits from --sync, of two letters: too far.
		"install --sy foo":         "slxbps: install: unknown option --sy\nTry \"slxbps help install\".\n",
		"install --frobnicate foo": "slxbps: install: unknown option --frobnicate\nTry \"slxbps help install\".\n",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(args)...)...)
		if rv != exitUsage || stderr != want || len(f.calls) != 0 {
			t.Errorf("%s: status %d, %q", args, rv, stderr)
		}
	}
}

// The directory of a repository may have spaces in its name.
func TestPlanLinesRepositoryWithSpaces(t *testing.T) {
	lines, rest := planLines("foo-1.1_1 update noarch /srv/my  own repo 10 20\nbar-1_1 install noarch /srv/repo 30 40\n")
	want := [][]string{
		{"foo-1.1_1", "update", "noarch", "/srv/my  own repo", "10", "20"},
		{"bar-1_1", "install", "noarch", "/srv/repo", "30", "40"},
	}
	if !reflect.DeepEqual(lines, want) || len(rest) != 0 {
		t.Errorf("%q, the rest %q", lines, rest)
	}
}

// list-upgrades --long describes each package that comes from what
// the index of its repository says of that version, and nothing of
// one that goes.
func TestListUpgradesLong(t *testing.T) {
	r := root(t, "foo-1.0_1", "old-1_1")
	repo := filepath.Join(t.TempDir(), "repo")
	// The one that goes is in the repository too: what it is is not
	// told, it goes.
	writeRepo(t, repo, "foo-1.1_1", "old-1_1")
	f := &fake{answers: answers{
		"xbps-install -r " + r + " --repository=" + repo + " -u -n": {out: "foo-1.1_1 update noarch " + repo + " 10 20\nold-1_1 remove noarch " + repo + " 1 2\n"},
	}}
	out, _, rv := slx(t, f, "-r", r, "-R", repo, "list-upgrades", "--long")
	if rv != 0 || !strings.HasSuffix(out, "afterwards\n\nfoo 1.1_1: a package\n") || strings.Contains(out, "Homepage") {
		t.Fatalf("status %d\n%s", rv, out)
	}
	got := compact(jsonOf(t, f, 0, "-r", r, "-R", repo, "list-upgrades", "-l"))
	if !strings.Contains(got, `"name":"foo","new":"1.1_1","repository":"`+repo+`","short_desc":"a package"}`) || strings.Count(got, "short_desc") != 1 {
		t.Fatalf("json: %s", got)
	}
	// Without --long, nothing of that.
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", repo, "list-upgrades")); strings.Contains(got, "short_desc") {
		t.Fatalf("json without --long: %s", got)
	}
}
