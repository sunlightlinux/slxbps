package main

import (
	"os"
	"path/filepath"
	"reflect"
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
	if rv != 0 || !reflect.DeepEqual(calls, []string{"xbps-remove -r R -y -- c"}) || stderr != "" ||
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
