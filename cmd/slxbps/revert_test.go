package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// revertRoot records: 1 a snapshot of a-1.0 and b-1.0; 2 c installed;
// 3 a snapshot; 4 a upgraded to 1.1; 5 a snapshot. Each change is
// recorded as "external", as one made by xbps-install is.
func revertRoot(t *testing.T) string {
	t.Helper()
	r := root(t, "a-1.0_1", "b-1.0_1 a")
	for _, state := range [][]string{nil, {"a-1.0_1", "b-1.0_1 a", "c-1.0_1"}, {"a-1.1_1", "b-1.0_1 a", "c-1.0_1"}} {
		if state != nil {
			setPkgdb(t, r, state...)
		}
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	return r
}

func revertRun(t *testing.T, r string, args ...string) ([]string, string, string, int) {
	t.Helper()
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
	rv := dispatch(e, append([]string{"-r", r, "-y", "history"}, args...))
	for i := range f.calls {
		f.calls[i] = strings.ReplaceAll(f.calls[i], r, "R")
	}
	return f.calls, out.String(), errb.String(), rv
}

// What one operation did is taken back; what came after stays.
func TestRevert(t *testing.T) {
	r := revertRoot(t)
	calls, out, stderr, rv := revertRun(t, r, "--revert", "2")
	if rv != 0 || !reflect.DeepEqual(calls, []string{"xbps-remove -n -r R -y -- c", "xbps-remove -r R -y -- c"}) || stderr != "" ||
		!strings.Contains(out, "Taking back what operation 2 (external, ") || !strings.Contains(out, "  removed    c-1.0_1\n") {
		t.Errorf("revert 2: status %d, ran %q\n%s%s", rv, calls, out, stderr)
	}
	// The upgrade of a, with c left.
	calls, out, _, rv = revertRun(t, r, "--revert", "4")
	if rv != 0 || !reflect.DeepEqual(calls, []string{"xbps-install -r R -y -f -- a-1.0_1"}) || !strings.Contains(out, "downgraded a 1.1_1 -> 1.0_1") || strings.Contains(out, "c-1.0_1") {
		t.Errorf("revert 4: status %d, ran %q\n%s", rv, calls, out)
	}
	// A dry run runs nothing.
	if calls, out, _, rv := revertRun(t, r, "-n", "--revert", "4"); rv != 0 || len(calls) != 0 || !strings.Contains(out, "Nothing was changed.") {
		t.Errorf("dry run: status %d, ran %q\n%s", rv, calls, out)
	}
	// A snapshot changed nothing.
	if calls, out, _, rv := revertRun(t, r, "--revert", "3"); rv != 0 || len(calls) != 0 || out != "Nothing of what operation 3 did is left to take back.\n" {
		t.Errorf("revert 3: status %d, ran %q, %q", rv, calls, out)
	}
	for _, c := range []struct {
		args []string
		rv   int
		msg  string
	}{
		{[]string{"--revert", "1"}, 1, "operation 1 starts the record: what it changed is not known"},
		{[]string{"--revert", "9"}, 1, "no operation 9 in the history"},
		{[]string{"--revert", "x"}, exitUsage, `invalid operation number "x"`},
		{[]string{"--revert", "2", "--undo"}, exitUsage, "one of --snapshot, --takeback, --undo, --revert"},
		{[]string{"--revert", "2", "--unverified", "--repack"}, 0, ""},
	} {
		calls, _, stderr, rv := revertRun(t, r, c.args...)
		if rv != c.rv || !strings.Contains(stderr, c.msg) || (c.rv != 0 && len(calls) != 0) {
			t.Errorf("%q: status %d, ran %q, %q", c.args, rv, calls, stderr)
		}
	}
}

// A package changed again since is left as it is, and said.
func TestRevertKeepsWhatChangedSince(t *testing.T) {
	r := revertRoot(t)
	// c is gone, a is at 1.2: neither is as 2 and 4 left them.
	setPkgdb(t, r, "a-1.2_1", "b-1.0_1 a")
	calls, out, stderr, rv := revertRun(t, r, "--revert", "2")
	if rv != 0 || len(calls) != 0 || stderr != "slxbps: c was removed since operation 2: left as it is\n" ||
		out != "Nothing of what operation 2 did is left to take back.\n" {
		t.Errorf("revert 2: status %d, ran %q, %q, %q", rv, calls, out, stderr)
	}
	_, _, stderr, _ = revertRun(t, r, "-n", "--revert", "4")
	if stderr != "slxbps: a is at a-1.2_1 since operation 4 left it at a-1.1_1: left as it is\n" {
		t.Errorf("revert 4: %q", stderr)
	}
}

// Without the entry before it, what an operation did is not known.
func TestRevertNeedsTheEntryBefore(t *testing.T) {
	r := revertRoot(t)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/history/00000003.plist"), []byte("<plist"), 0o644)
	calls, _, stderr, rv := revertRun(t, r, "--revert", "4")
	if rv != 1 || len(calls) != 0 || !strings.Contains(stderr, "operation 3 cannot be read, so what 4 changed is not known") {
		t.Errorf("status %d, ran %q, %q", rv, calls, stderr)
	}
}

// What the operation installed stays when a package installed since
// needs it.
func TestRevertKeepsWhatIsNeeded(t *testing.T) {
	r := revertRoot(t)
	setPkgdb(t, r, "a-1.1_1", "b-1.0_1 a", "c-1.0_1", "d-1.0_1 c")
	calls, out, stderr, rv := revertRun(t, r, "--revert", "2")
	if rv != 0 || len(calls) != 0 || stderr != "slxbps: c, which operation 2 installed, is needed by d: left as it is\n" ||
		out != "Nothing of what operation 2 did is left to take back.\n" {
		t.Errorf("status %d, ran %q, %q, %q", rv, calls, out, stderr)
	}
}

// What an upgrade of app brought in goes with it, unless a package that
// stays needs it as it is now, by a shared library or by what only it
// provides any more, or xbps-remove says that one does. What it was
// brought in for does without it at its old version, where that is known.
func TestRevertAndWhoNeedsIt(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	pkg := func(pkgver, more string) string {
		name := pkgver[:strings.LastIndexByte(pkgver, '-')]
		return "<key>" + name + "</key><dict><key>pkgver</key><string>" + pkgver + "</string><key>state</key><string>installed</string>" + more + "</dict>"
	}
	list := func(key, v string) string {
		return "<key>" + key + "</key><array><string>" + v + "</string></array>"
	}
	app1, app2 := pkg("app-1.0_1", ""), pkg("app-2.0_1", list("run_depends", "newlib&gt;=1.0"))
	newlib := pkg("newlib-1.0_1", list("provides", "vnew-1.0_1")+list("shlib-provides", "libnew.so.1"))
	other := pkg("other-1.0_1", list("run_depends", "vnew&gt;=0"))
	const stays = "slxbps: newlib, which operation 2 installed, is needed by "
	for _, c := range []struct {
		what, before, after, now string
		repo, opt                string
		says                     string // of xbps-remove
		by                       string // who needs newlib, or "" when it goes
	}{
		{what: "nobody else", before: app1, after: app2 + newlib, now: app2 + newlib},
		{what: "with --ignore-safety", opt: "--ignore-safety", before: app1, after: app2 + newlib, now: app2 + newlib},
		{what: "what app was is not known", repo: "none", before: app1, after: app2 + newlib, now: app2 + newlib, by: "app"},
		{what: "a shared library", before: app1, after: app2 + newlib, now: app2 + newlib + pkg("shu-1.0_1", list("shlib-requires", "libnew.so.1")), by: "shu"},
		{what: "a shared library another has", before: app1, after: app2 + newlib,
			now: app2 + newlib + pkg("shu-1.0_1", list("shlib-requires", "libnew.so.1")) + pkg("too-1.0_1", list("shlib-provides", "libnew.so.1"))},
		{what: "its provider was upgraded and provides it no more", before: app1 + other + pkg("oldprov-1.0_1", list("provides", "vnew-1.0_1")),
			after: app2 + newlib + other + pkg("oldprov-1.0_1", list("provides", "vnew-1.0_1")),
			now:   app2 + newlib + other + pkg("oldprov-2.0_1", ""), by: "other"},
		{what: "a package the operation did not change", before: app1 + pkg("user-1.0_1", list("run_depends", "newlib&gt;=0")),
			after: app2 + newlib + pkg("user-1.0_1", list("run_depends", "newlib&gt;=0")),
			now:   app2 + newlib + pkg("user-1.0_1", list("run_depends", "newlib&gt;=0")), by: "user"},
		{what: "xbps-remove says so", before: app1, after: app2 + newlib, now: app2 + newlib + pkg("odd-1.0_1", ""),
			says: "newlib-1.0_1 in transaction breaks installed pkg `app-2.0_1'\nnewlib-1.0_1 in transaction breaks installed pkg `odd-1.0_1'\n", by: "odd"},
		{what: "xbps-remove says so of a library", before: app1, after: app2 + newlib, now: app2 + newlib + pkg("odd-1.0_1", ""),
			says: "odd-1.0_1: broken, unresolvable shlib `libnew.so.1'\n", by: "odd"},
	} {
		r, repo := root(t), filepath.Join(t.TempDir(), "repo")
		os.Mkdir(repo, 0o755)
		if c.repo == "" {
			indexDir(t, repo, "app-1.0_1")
		} else {
			indexDir(t, repo, "x-1.0_1")
		}
		for _, db := range []string{c.before, c.after, c.now} {
			writeDB(t, r, db)
			if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
				t.Fatal(stderr)
			}
		}
		for _, dry := range []bool{true, false} {
			f := &tools{}
			var out, errb strings.Builder
			run := func(tool string, args []string, w io.Writer) int {
				rv := f.run(tool, args, w)
				if tool == "xbps-remove" && slices.Contains(args, "-n") && c.says != "" && w != nil {
					io.WriteString(w, c.says)
					return 19
				}
				return rv
			}
			e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
			args := []string{"-r", r, "-R", repo, "-y"}
			if dry {
				args = append(args, "-n")
			}
			if args = append(args, "history", "--revert", "2"); c.opt != "" {
				args = append(args, c.opt)
			}
			rv := dispatch(e, args)
			removes := false
			for _, call := range f.calls {
				call = strings.ReplaceAll(strings.ReplaceAll(call, repo, "REPO"), r, "R")
				if strings.HasPrefix(call, "xbps-remove ") && !strings.Contains(call, " -n ") {
					removes = true
					if call != "xbps-remove -r R -y -- newlib" {
						t.Errorf("%s: ran %q", c.what, call)
					}
				}
			}
			planned := strings.Contains(out.String(), "  removed    newlib-1.0_1\n")
			if rv != 0 || planned != (c.by == "") || removes != (planned && !dry) || !strings.Contains(errb.String(), map[bool]string{true: stays + c.by + ": left as it is\n"}[c.by != ""]) {
				t.Errorf("%s, dry %v: status %d, ran %q\n%s%s", c.what, dry, rv, f.calls, out.String(), errb.String())
			}
		}
	}
	// There is no --force of a way back to give the tool.
	r := revertRoot(t)
	if calls, _, _, rv := revertRun(t, r, "--revert", "2", "--force"); rv != exitUsage || len(calls) != 0 {
		t.Errorf("--force: status %d, ran %q", rv, calls)
	}
}
