package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A package installed anew whose name has a notice in the system is
// introduced by it, before the tool runs and asks; an update is not,
// and a system without notices costs no dry run.
func TestNotices(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	r := root(t, "foo-1.0_1", "bar-1.0_1")
	dir := filepath.Join(r, noticeDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"runit-void", "bar"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("Sunlight boots with slinit.\n\nThis is an alternative.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	said := "Notice for runit-void:\n  Sunlight boots with slinit.\n\n  This is an alternative.\n"

	// apparmor brings runit-void, which is new: its notice comes
	// first, then the install itself.
	dry := "xbps-install -n -r " + r + " -y -- apparmor"
	f := &fake{answers: answers{dry: {out: "runit-void-20250212_5 install x86_64 /repo 10 5\napparmor-4.1_1 install x86_64 /repo 10 5\n"}}}
	out, stderr, rv := slx(t, f, "-r", r, "-y", "install", "apparmor")
	want := []string{dry, "xbps-install -r " + r + " -y -- apparmor"}
	if rv != 0 || stderr != "" || !strings.HasPrefix(out, said) || !reflect.DeepEqual(f.calls, want) {
		t.Errorf("install: status %d, ran %q\n%s%s", rv, f.calls, out, stderr)
	}

	// -S is not passed to the dry run, which fetches nothing.
	dryS := "xbps-install -n -r " + r + " -y -- apparmor"
	f = &fake{answers: answers{dryS: {out: "runit-void-20250212_5 install x86_64 /repo 10 5\n"}}}
	if out, _, rv := slx(t, f, "-r", r, "-y", "install", "-S", "apparmor"); rv != 0 || !strings.HasPrefix(out, said) || f.calls[0] != dryS {
		t.Errorf("install -S: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// An update of a package with a notice says nothing.
	dryU := "xbps-install -n -r " + r + " -y -- bar"
	f = &fake{answers: answers{dryU: {out: "bar-1.1_1 update x86_64 /repo 10 5\n"}}}
	if out, _, rv := slx(t, f, "-r", r, "-y", "install", "bar"); rv != 0 || strings.Contains(out, "Notice") || len(f.calls) != 2 {
		t.Errorf("update: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// A dry run says it after the plan.
	dryN := "xbps-install -r " + r + " -y -n -- apparmor"
	f = &fake{answers: answers{dryN: {out: "runit-void-20250212_5 install x86_64 /repo 10 5\n"}}}
	out, _, rv = slx(t, f, "-r", r, "-y", "-n", "install", "apparmor")
	if rv != 0 || !strings.Contains(out, "\n\n"+said+"Nothing was changed: this was a dry run.\n") || len(f.calls) != 1 {
		t.Errorf("dry run: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// A dry run that fails says why itself; the install goes on to
	// say it again, as it would have.
	f = &fake{answers: answers{dry: {out: "apparmor not found\n", rv: 2}}}
	if out, _, _ := slx(t, f, "-r", r, "-y", "install", "apparmor"); strings.Contains(out, "Notice") || len(f.calls) != 2 {
		t.Errorf("failing dry run: ran %q\n%s", f.calls, out)
	}

	// No notices: no dry run.
	plain := root(t, "foo-1.0_1")
	f = &fake{}
	if _, _, rv := slx(t, f, "-r", plain, "-y", "install", "apparmor"); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-install -r " + plain + " -y -- apparmor"}) {
		t.Errorf("no notices: status %d, ran %q", rv, f.calls)
	}
}

// A notice is text: what would drive the terminal is not passed on, and
// a file that is no notice for its size is cut.
func TestNoticeIsText(t *testing.T) {
	r := root(t)
	dir := filepath.Join(r, noticeDir)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "a"), []byte("one\x1b]0;title\x07\ttwo\r\nthree é\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b"), []byte(strings.Repeat("line\n", 1<<20)), 0o644)
	e := &env{stdout: &strings.Builder{}, stderr: &strings.Builder{}}
	got := notices(e, r, [][]string{{"a-1.0_1", "install"}, {"b-1.0_1", "install"}})
	if len(got) != 2 {
		t.Fatalf("%d notices", len(got))
	}
	if got[0] != "Notice for a:\n  one?]0;title?\ttwo\n  three é" {
		t.Errorf("a: %q", got[0])
	}
	if len(got[1]) > 128<<10 || !strings.HasSuffix(got[1], "\n  (cut here: the rest is in "+filepath.Join(dir, "b")+")") {
		t.Errorf("b: %d bytes, ends %q", len(got[1]), got[1][len(got[1])-80:])
	}
}
