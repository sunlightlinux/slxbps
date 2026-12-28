package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// history --package: each recorded operation that changed a package,
// and how, oldest first; what changed since, outside slxbps, said.
func TestHistoryPackage(t *testing.T) {
	r := root(t, "foo-1.0_1", "bar-1_1")
	snap := func() {
		t.Helper()
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	snap() // 1: the record starts, foo is there
	setPkgdb(t, r, "foo-1.1_1", "bar-1_1")
	snap() // 2 external: upgraded; 3 snapshot
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	old := "<key>pkgver</key><string>foo-1.1_1</string>"
	os.WriteFile(db, []byte(strings.Replace(string(data), old, "<key>hold</key><true/>"+old, 1)), 0o644)
	snap() // 4 external: hold; 5 snapshot
	setPkgdb(t, r, "bar-1_1")
	snap() // 6 external: removed; 7 snapshot
	setPkgdb(t, r, "foo-1.0_1", "bar-1_1")

	out, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--package", "foo")
	if rv != 0 || stderr != "" {
		t.Fatalf("status %d, stderr %q", rv, stderr)
	}
	// The dates are of now, and the columns as wide as they come: the
	// rows are compared with a space for each run of them.
	norm := func(s string) string {
		s = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d`).ReplaceAllString(s, "DATE")
		s = strings.ReplaceAll(s, r, "ROOT")
		return regexp.MustCompile(` +`).ReplaceAllString(s, " ")
	}
	want := "NO DATE OPERATION CHANGE COMMAND\n" +
		"1 DATE snapshot present 1.0_1 (the record starts here) -r ROOT history -s\n" +
		"2 DATE external upgraded 1.0_1 -> 1.1_1 -\n" +
		"4 DATE external marked 1.1_1: hold -\n" +
		"6 DATE external removed 1.1_1 -\n" +
		"\nfoo changed outside slxbps since operation 7: now foo-1.0_1; the next operation records it.\n"
	if got := norm(out); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	// Two packages: a column for which.
	out, _, _ = slx(t, &fake{}, "-r", r, "history", "-p", "foo,bar", "--last", "2")
	want = "NO DATE OPERATION PACKAGE CHANGE COMMAND\n" +
		"4 DATE external foo marked 1.1_1: hold -\n" +
		"6 DATE external foo removed 1.1_1 -\n" +
		"\nfoo changed outside slxbps since operation 7: now foo-1.0_1; the next operation records it.\n"
	if got := norm(out); got != want {
		t.Errorf("two, the last two: got\n%s\nwant\n%s", got, want)
	}

	// As a document.
	doc := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "-p", "foo", "--last", "2"))
	doc = regexp.MustCompile(`"date":"[^"]*"`).ReplaceAllString(doc, `"date":"D"`)
	want = `[{"change":"marked","command":[],"date":"D","id":4,"marks":["hold"],"name":"foo","new":"foo-1.1_1","old":"foo-1.1_1","status":0,"type":"external"},` +
		`{"change":"removed","command":[],"date":"D","id":6,"name":"foo","old":"foo-1.1_1","status":0,"type":"external"}]`
	if doc != want {
		t.Errorf("json\n got %s\nwant %s", doc, want)
	}

	// A name the record never had, nor the system: said, with the
	// names it is close to, status 2. One installed and never changed
	// is no error.
	_, stderr, rv = slx(t, &fake{}, "-r", r, "history", "-p", "fooo")
	if rv != 2 || !strings.Contains(stderr, "fooo is in no recorded operation") || !strings.Contains(stderr, "did you mean foo?") {
		t.Errorf("unknown: status %d, %q", rv, stderr)
	}

	// With what it cannot go with.
	for _, line := range [][]string{{"-p", "foo", "--since", "1"}, {"-p", "foo", "3"}, {"-p", "foo", "-s"}} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, line...)...); rv != exitUsage {
			t.Errorf("%q: status %d, %q", line, rv, stderr)
		}
	}
}

// What the oldest entry of a record that is no snapshot changed is
// known: the root had no package before it.
func TestHistoryPackageFirstOperation(t *testing.T) {
	r := root(t)
	f := &fake{}
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		// The install installs.
		if tool == "xbps-install" {
			setPkgdb(t, r, "foo-1.0_1")
		}
		return f.run(tool, args, w)
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "install", "foo"}); rv != 0 {
		t.Fatal(errb.String())
	}
	got, _, rv := slx(t, &fake{}, "-r", r, "history", "-p", "foo")
	if rv != 0 || !regexp.MustCompile(`\n1 +\S+ \S+ +install +installed 1\.0_1 +-r `).MatchString(got) {
		t.Fatalf("status %d\n%s", rv, got)
	}
}

// The change outside slxbps is counted from the newest entry that
// could be read, and said with its number.
func TestHistoryPackageNewestUnreadable(t *testing.T) {
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.1_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.2_1")
	// 1 the snapshot, 2 the change to 1.1_1, 3 unreadable; 1.2_1 is
	// not recorded.
	os.WriteFile(filepath.Join(r, "var/db/slxbps/history/00000003.plist"), []byte("<plist"), 0o644)
	out, _, _ := slx(t, &fake{}, "-r", r, "history", "-p", "a")
	if !strings.Contains(out, "a changed outside slxbps since operation 2: now a-1.2_1") {
		t.Errorf("%s", out)
	}
	// A usage error is said before anything else.
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-p", "zz", "-l", "0"); rv != exitUsage || strings.Contains(stderr, "zz") {
		t.Errorf("status %d, %q", rv, stderr)
	}
}

// What was unpacked and is configured now is said to be configured: its
// INSTALL script ran. The way back says so before, and the record after.
func TestHistorySaysConfigured(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	whole, _ := os.ReadFile(db)
	snap := func() {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	// Both unpacked, and b automatic.
	half := strings.ReplaceAll(string(whole), "<string>installed</string>", "<string>unpacked</string>")
	half = strings.Replace(half, "<key>pkgver</key><string>b-", "<key>automatic-install</key><true/><key>pkgver</key><string>b-", 1)
	snap()                                // 1
	os.WriteFile(db, []byte(half), 0o644) // as an interrupted run leaves it
	out, stderr, rv := slx(t, &fake{}, "-r", r, "-n", "history", "--takeback", "1")
	if rv != 0 || !strings.Contains(out, "\n  configured a-1.0_1\n  configured b-1.0_1\n  marked     b-1.0_1\n") {
		t.Errorf("the dry run: status %d\n%s%s", rv, out, stderr)
	}
	snap() // 2 external, 3
	os.WriteFile(db, whole, 0o644)
	snap() // 4 external, 5
	out, _, _ = slx(t, &fake{}, "-r", r, "history", "4")
	if !strings.Contains(out, "  configured a-1.0_1\n  configured b-1.0_1\n  marked     b-1.0_1\n") {
		t.Errorf("the entry:\n%s", out)
	}
	out, _, _ = slx(t, &fake{}, "-r", r, "history")
	if !regexp.MustCompile(`\n4 .* external +\+0 ~0 -0 \*2 `).MatchString(out) {
		t.Errorf("the list:\n%s", out)
	}
	out, _, _ = slx(t, &fake{}, "-r", r, "history", "-p", "a,b", "--last", "2")
	if !regexp.MustCompile(`(?s) a +configured 1\.0_1 +-\n.* b +configured 1\.0_1: manual +-\n`).MatchString(out) {
		t.Errorf("of the packages:\n%s", out)
	}
	doc := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "4"))
	if !strings.Contains(doc, `"configured":[{"name":"a","new":"a-1.0_1","old":"a-1.0_1"},{"name":"b",`) || !strings.Contains(doc, `"marked":[{"name":"b",`) {
		t.Errorf("json: %s", doc)
	}
}
