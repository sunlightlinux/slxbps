package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// setPkgdb replaces the package database of r with one of pkgs.
func setPkgdb(t *testing.T, r string, pkgs ...string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root(t, pkgs...), "var/db/xbps/pkgdb-0.38.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// tools is a stand-in for the xbps tools in a takeback: the
// repositories have every version asked for, and the calls whose line
// contains one of fail end with 19.
type tools struct {
	calls []string
	fail  []string
}

func (f *tools) run(tool string, args []string, out io.Writer) int {
	call := tool + " " + strings.Join(args, " ")
	if tool == "xbps-query" {
		if out != nil {
			io.WriteString(out, args[len(args)-1]+"\n")
		}
		return 0
	}
	f.calls = append(f.calls, call)
	for _, s := range f.fail {
		if strings.Contains(call, s) {
			if out != nil {
				io.WriteString(out, "X in transaction breaks installed pkg `Y'\n")
			}
			return 19
		}
	}
	return 0
}

func takebackRun(t *testing.T, f *tools, r string) (string, int) {
	t.Helper()
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
	rv := dispatch(e, []string{"-r", r, "-y", "history", "-t", "1"})
	return errb.String(), rv
}

// The state after operation 1 is a-1.0 and b-1.0; now a and b are at
// 1.1 and n is new.
func takebackRoot(t *testing.T, now ...string) string {
	t.Helper()
	r := root(t, "a-1.0_1", "b-1.0_1 a")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	setPkgdb(t, r, now...)
	return r
}

func TestTakebackOrder(t *testing.T) {
	inst := "xbps-install -r R -y -f -- a-1.0_1 b-1.0_1"
	rem := "xbps-remove -r R -y -- n"
	for _, c := range []struct {
		name string
		fail []string
		want []string
		rv   int
		msg  string
	}{
		{"install first when it can be", nil,
			[]string{"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1", inst, rem}, 0, ""},
		{"remove first when a package to remove needs a newer version", []string{"xbps-install -n"},
			[]string{"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1", "xbps-remove -n -r R -y -- n", rem, inst}, 0, ""},
		{"neither: nothing is run", []string{"xbps-install -n", "xbps-remove -n"},
			[]string{"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1", "xbps-remove -n -r R -y -- n"}, 1, "Nothing was changed."},
		{"the second step fails: said so", []string{"xbps-remove -r"},
			[]string{"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1", inst, rem}, 19, "part of the way back"},
		{"the first step fails: nothing more", []string{"xbps-install -r"},
			[]string{"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1", inst}, 19, ""},
	} {
		r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a", "n-1.0_1 a")
		f := &tools{fail: c.fail}
		stderr, rv := takebackRun(t, f, r)
		for i := range f.calls {
			f.calls[i] = strings.ReplaceAll(f.calls[i], r, "R")
		}
		if rv != c.rv || !reflect.DeepEqual(f.calls, c.want) || !strings.Contains(stderr, c.msg) ||
			(c.msg == "" && strings.Contains(stderr, "part of the way")) {
			t.Errorf("%s: status %d, stderr %q\n ran %q\nwant %q", c.name, rv, stderr, f.calls, c.want)
		}
	}
}

// A package on hold or locked to its repository is freed for the way
// back, only if its version changes, and gets the mark back when the
// way fails.
func TestTakebackLiftsMarks(t *testing.T) {
	// The fake tools change no database, so the marks cannot be
	// written for real: what is checked is which are asked for.
	mk := func() string {
		r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a", "keep-1.0_1")
		db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		s := string(data)
		for _, pkgver := range []string{"a-1.1_1", "keep-1.0_1"} {
			s = strings.Replace(s, "<key>pkgver</key><string>"+pkgver, "<key>hold</key><true/><key>repolock</key><true/><key>pkgver</key><string>"+pkgver, 1)
		}
		os.WriteFile(db, []byte(s), 0o644)
		return r
	}
	r := mk()
	f := &tools{}
	if stderr, rv := takebackRun(t, f, r); rv != 0 {
		t.Fatal(stderr)
	}
	want := []string{
		"xbps-install -n -r R -y -f -- a-1.0_1 b-1.0_1",
		"xbps-pkgdb -r R -m unhold -- a",
		"xbps-pkgdb -r R -m repounlock -- a",
		"xbps-install -r R -y -f -- a-1.0_1 b-1.0_1",
		"xbps-remove -r R -y -- keep",
		// The database is as it was for the fake: the marks of the
		// target are asked for from that. keep is removed, and its
		// marks with it.
		"xbps-pkgdb -r R -m unhold -- a",
		"xbps-pkgdb -r R -m repounlock -- a",
	}
	for i := range f.calls {
		f.calls[i] = strings.ReplaceAll(f.calls[i], r, "R")
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("ran %q\nwant %q", f.calls, want)
	}
	r = mk()
	f = &tools{fail: []string{"xbps-install -r"}}
	if _, rv := takebackRun(t, f, r); rv != 19 {
		t.Fatal(rv)
	}
	tail := []string{"xbps-pkgdb -r " + r + " -m hold -- a", "xbps-pkgdb -r " + r + " -m repolock -- a"}
	if n := len(f.calls); n < 2 || !reflect.DeepEqual(f.calls[n-2:], tail) {
		t.Errorf("after a failure ran %q", f.calls)
	}
}

// An entry that cannot be read is shown as such and the others with
// it; the next operation starts again from the state as it is.
func TestUnreadableEntry(t *testing.T) {
	r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
		t.Fatal(stderr)
	}
	dir := filepath.Join(r, "var/db/slxbps/history")
	os.WriteFile(filepath.Join(dir, "00000003.plist"), []byte("<plist"), 0o644)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "history")
	if rv != 0 || !strings.Contains(stderr, "00000003.plist") || strings.Count(out, "\n") < 4 ||
		!strings.Contains(out, "unreadable") || !strings.Contains(out, "external") {
		t.Fatalf("status %d, stderr %q\n%s", rv, stderr, out)
	}
	list := jsonOf(t, &fake{}, 0, "-r", r, "history").([]any)
	if len(list) != 3 || list[2].(map[string]any)["type"] != "unreadable" {
		t.Fatalf("json: %s", compact(list))
	}
	// The record goes on: a new entry, readable, with the state.
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
		t.Fatal(stderr)
	}
	list = jsonOf(t, &fake{}, 0, "-r", r, "history", "-l", "2").([]any)
	if got := []any{list[0].(map[string]any)["type"], list[1].(map[string]any)["type"]}; !reflect.DeepEqual(got, []any{"external", "snapshot"}) {
		t.Fatalf("after the unreadable one: %v", got)
	}
	// Going back to it is refused.
	if stderr, rv := takebackRun(t, &tools{}, r); rv != 0 {
		t.Fatalf("takeback to a readable entry: %s", stderr)
	}
	var out2, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out2, stderr: &errb, run: (&tools{}).run}
	if rv := dispatch(e, []string{"-r", r, "-y", "history", "-t", "3"}); rv != exitFailure {
		t.Fatalf("takeback to the unreadable entry: status %d", rv)
	}
}

// The list says of each operation what "history N" says of it, though
// it reads every entry once: an entry that cannot be read is passed
// over, and the next one compared with the last that can.
func TestListAgreesWithOperations(t *testing.T) {
	r := t.TempDir()
	st := history.Open(r)
	pkg := func(v string) history.Pkg { return history.Pkg{Pkgver: "a-" + v, State: "installed"} }
	for i, s := range []history.State{
		{"a": pkg("1_1")},
		{"a": pkg("2_1")},
		{"a": pkg("3_1")}, // unreadable below
		{"a": pkg("4_1"), "b": {Pkgver: "b-1_1", State: "installed"}},
		{"b": {Pkgver: "b-1_1", State: "installed"}},
	} {
		if err := st.Add(&history.Entry{Date: time.Unix(int64(i), 0), Type: "install", State: s}); err != nil {
			t.Fatal(err)
		}
	}
	for _, broken := range []int{3, 1} {
		os.WriteFile(filepath.Join(st.Dir, fmt.Sprintf("%08d.plist", broken)), []byte("<plist"), 0o644)
		list := jsonOf(t, &fake{}, 0, "-r", r, "history").([]any)
		if len(list) != 5 {
			t.Fatalf("json: %s", compact(list))
		}
		for i, op := range list {
			if op.(map[string]any)["type"] == "unreadable" {
				continue
			}
			if one := jsonOf(t, &fake{}, 0, "-r", r, "history", strconv.Itoa(i+1)); !reflect.DeepEqual(op, one) {
				t.Errorf("entry %d broken: the list has %s\nhistory %d has %s", broken, compact(op), i+1, compact(one))
			}
		}
	}
}

// --undo goes to the newest recorded state that is not the present
// one: the entry before the last when nothing changed since, the last
// one when something did.
func TestUndo(t *testing.T) {
	undo := func(r string) (string, []string, int) {
		f := &tools{}
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
		rv := dispatch(e, []string{"-r", r, "-y", "history", "--undo"})
		return out.String() + errb.String(), f.calls, rv
	}
	// One entry, and the packages are as it says.
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	if out, calls, rv := undo(r); rv != exitFailure || len(calls) != 0 || !strings.Contains(out, "nothing to undo") {
		t.Fatalf("one entry: status %d, ran %q, %s", rv, calls, out)
	}
	// Changed since, without a record: back to the last entry.
	setPkgdb(t, r, "a-1.1_1")
	out, calls, rv := undo(r)
	if rv != 0 || !strings.Contains(out, "after operation 1 ") || len(calls) != 1 || !strings.HasSuffix(calls[0], "-f -- a-1.0_1") {
		t.Fatalf("unrecorded change: status %d, ran %q, %s", rv, calls, out)
	}
	// The undo recorded the change as 2 and the fake tools changed
	// nothing; recorded once more, it is the entry before the last
	// two that differs.
	slx(t, &fake{}, "-r", r, "history", "-s")
	out, calls, rv = undo(r)
	if rv != 0 || !strings.Contains(out, "after operation 1 ") || len(calls) != 1 {
		t.Fatalf("recorded change: status %d, ran %q, %s", rv, calls, out)
	}
	// Entries with the present state are passed over.
	slx(t, &fake{}, "-r", r, "history", "-s")
	if out, _, _ = undo(r); !strings.Contains(out, "after operation 1 ") {
		t.Fatalf("two entries alike: %s", out)
	}
}

func TestKeep(t *testing.T) {
	r := root(t, "a-1.0_1")
	for i := 0; i < 5; i++ {
		slx(t, &fake{}, "-r", r, "history", "-s")
	}
	dir := filepath.Join(r, "var/db/slxbps/history")
	count := func() int { ents, _ := os.ReadDir(dir); return len(ents) }
	out, _, rv := slx(t, &fake{}, "-r", r, "-n", "history", "--keep", "2")
	if rv != 0 || count() != 5 || !strings.Contains(out, "Operations 1 to 3 would be removed") {
		t.Fatalf("dry run: status %d, %d entries, %s", rv, count(), out)
	}
	out, _, rv = slx(t, &fake{}, "-r", r, "history", "-k", "2")
	if rv != 0 || count() != 2 || !strings.Contains(out, "Removed operations 1 to 3") {
		t.Fatalf("status %d, %d entries, %s", rv, count(), out)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "history", "-k", "2"); !strings.Contains(out, "nothing to remove") {
		t.Fatalf("again: %s", out)
	}
	// The numbers stay, the next entry is 6, and the oldest one left
	// does not claim to have installed everything.
	slx(t, &fake{}, "-r", r, "history", "-s")
	list := jsonOf(t, &fake{}, 0, "-r", r, "history").([]any)
	var ids []float64
	for _, o := range list {
		ids = append(ids, o.(map[string]any)["id"].(float64))
	}
	if !reflect.DeepEqual(ids, []float64{4, 5, 6}) {
		t.Fatalf("ids %v", ids)
	}
	if first := list[0].(map[string]any); first["changes"] != nil {
		t.Fatalf("the oldest entry: %s", compact(first))
	}
	if second := list[1].(map[string]any); second["changes"] == nil {
		t.Fatalf("the second entry: %s", compact(second))
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "history", "-t", "2"); rv != exitFailure || !strings.Contains(stderr, "no operation 2") {
		t.Fatalf("takeback to a removed entry: status %d, %s", rv, stderr)
	}
}

// An entry that differs from now only in a package having been
// unpacked and not configured is not what undo goes back to: there
// is nothing to do for it. The one before it is.
func TestUndoPassesStatesItCannotRestore(t *testing.T) {
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.1_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<string>installed</string>", "<string>unpacked</string>", 1)), 0o644)
	slx(t, &fake{}, "-r", r, "history", "-s")
	os.WriteFile(db, data, 0o644)
	slx(t, &fake{}, "-r", r, "history", "-s")
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
	rv := dispatch(e, []string{"-r", r, "-y", "history", "--undo"})
	if rv != 0 || !strings.Contains(out.String(), "after operation 1 ") || len(f.calls) != 1 {
		t.Fatalf("status %d, ran %q\n%s%s", rv, f.calls, out.String(), errb.String())
	}
}

// logTo writes what is said into the list the tools' calls go to.
type logTo struct{ calls *[]string }

func (l logTo) Write(p []byte) (int, error) {
	*l.calls = append(*l.calls, "said: "+string(p))
	return len(p), nil
}

// The hold of a package whose version changes is lifted only for the
// tools' runs, which pass a signal on and come back: not before the
// packages are repacked, which is done here, takes its time, and which
// an interrupt ends with the hold off and nothing to put it back.
func TestTakebackLiftsMarksAfterRepacking(t *testing.T) {
	r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key><string>a-1.1_1",
		"<key>hold</key><true/><key>pkgver</key><string>a-1.1_1", 1)), 0o644)
	f := &tools{}
	var out strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: logTo{&f.calls}, run: f.run}
	if rv := dispatch(e, []string{"-r", r, "-y", "--no-history", "history", "-t", "1", "--repack"}); rv != 0 {
		t.Fatalf("status %d: %q", rv, f.calls)
	}
	unhold, repacked := -1, -1
	for i, c := range f.calls {
		switch {
		case strings.Contains(c, "-m unhold -- a") && unhold < 0:
			unhold = i
		case strings.HasPrefix(c, "said: ") && strings.Contains(c, "not repacked"):
			// The packages of the fake root have no architecture.
			repacked = i
		}
	}
	if unhold < 0 || repacked < 0 || unhold < repacked {
		t.Errorf("the hold was lifted at %d, the last package repacked at %d:\n%s", unhold, repacked, strings.Join(f.calls, "\n"))
	}
}

// The state before an operation that could not be written down then
// (a full disk, which the removal then relieves) is written before
// the operation's own entry: without it the operation would stand for
// every package that was there, and --revert of it remove them.
func TestRecordedWritesTheStateBeforeFirst(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	dir := filepath.Join(r, "var/db/slxbps/history")
	os.MkdirAll(filepath.Dir(dir), 0o755)
	// A file where the directory goes: nothing can be recorded.
	os.WriteFile(dir, nil, 0o644)
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		os.Remove(dir)
		setPkgdb(t, r, "a-1.0_1")
		return 0
	}}
	if rv := dispatch(e, []string{"-r", r, "-y", "remove", "--ignore-safety", "b"}); rv != 0 {
		t.Fatalf("status %d: %q", rv, errb.String())
	}
	if !strings.Contains(errb.String(), "history: ") {
		t.Fatalf("the failure to record was not said: %q", errb.String())
	}
	hist, _, _ := slx(t, &fake{}, "-r", r, "history")
	shown, _, _ := slx(t, &fake{}, "-r", r, "history", "2")
	if !strings.Contains(hist, "snapshot") || !strings.Contains(shown, "removed    b-1.0_1") {
		t.Errorf("history:\n%s\noperation 2:\n%s", hist, shown)
	}
	_, stderr, rv := slx(t, &fake{}, "-r", r, "-n", "history", "--revert", "1")
	if rv == 0 || !strings.Contains(stderr, "starts the record") {
		t.Errorf("revert 1: status %d, %q", rv, stderr)
	}
}

// While the tools of a way back run, the marks it took off are written
// down: a slxbps that is killed then (a signal it cannot catch, no
// memory, no power) puts nothing back itself, and the next operation
// does, from the notes. When the way back ends, by itself or by a tool
// that failed, the notes are gone.
func TestTakebackNotesTheMarksItLifts(t *testing.T) {
	marked := func(t *testing.T) string {
		r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a")
		db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		s := strings.Replace(string(data), "<key>pkgver</key><string>a-1.1_1", "<key>hold</key><true/><key>pkgver</key><string>a-1.1_1", 1)
		s = strings.Replace(s, "<key>pkgver</key><string>b-1.1_1", "<key>repolock</key><true/><key>pkgver</key><string>b-1.1_1", 1)
		os.WriteFile(db, []byte(s), 0o644)
		return r
	}
	notes := func(r string) string {
		h, _ := os.ReadFile(filepath.Join(r, "var/db/slxbps/hold-lifted"))
		l, _ := os.ReadFile(filepath.Join(r, "var/db/slxbps/repolock-lifted"))
		return "hold: " + string(h) + "repolock: " + string(l)
	}
	for _, fail := range [][]string{nil, {"xbps-install -r"}} {
		r := marked(t)
		f := &tools{fail: fail}
		during := "the tool was not run"
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" && !slices.Contains(args, "-n") {
				during = notes(r)
			}
			return f.run(tool, args, w)
		}}
		dispatch(e, []string{"-r", r, "-y", "--no-history", "history", "-t", "1"})
		if during != "hold: a\nrepolock: b\n" {
			t.Errorf("fail %q: while xbps-install ran, the notes had %q\nran %q", fail, during, f.calls)
		}
		if got := notes(r); got != "hold: repolock: " {
			t.Errorf("fail %q: afterwards the notes had %q; stderr %q", fail, got, errb.String())
		}
	}

	// Killed: the notes are there, and one names a package that was
	// removed since. The next operation that takes the lock puts the
	// marks back before anything else, and says so; a query and a dry
	// run do not.
	r := marked(t)
	p := "xbps-pkgdb -r " + r
	os.MkdirAll(filepath.Join(r, "var/db/slxbps"), 0o755)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/hold-lifted"), []byte("a\ngone\n--rootdir=/\n"), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/repolock-lifted"), []byte("b\n"), 0o644)
	for _, line := range []string{"list-installed", "-n remove b"} {
		f := &fake{}
		slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if strings.Contains(strings.Join(f.calls, "|"), "xbps-pkgdb") || notes(r) != "hold: a\ngone\n--rootdir=/\nrepolock: b\n" {
			t.Errorf("%s: ran %q, notes %q", line, f.calls, notes(r))
		}
	}
	f := &fake{}
	_, stderr, rv := slx(t, f, "-r", r, "--no-history", "unhold", "b")
	want := []string{p + " -m hold -- a", p + " -m repolock -- b", p + " -m unhold -- b"}
	if rv != 0 || !reflect.DeepEqual(f.calls, want) || notes(r) != "hold: repolock: " ||
		!strings.Contains(stderr, "putting back the hold that an interrupted slxbps had taken off for its run: a\n") ||
		!strings.Contains(stderr, "putting back the repository lock that an interrupted slxbps had taken off for its run: b\n") {
		t.Errorf("status %d, notes %q, stderr %q\n ran %q\nwant %q", rv, notes(r), stderr, f.calls, want)
	}
	// A mark that cannot be put back stays noted, and is said.
	os.WriteFile(filepath.Join(r, "var/db/slxbps/hold-lifted"), []byte("a\n"), 0o644)
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{p + " -m hold -- a": {rv: 2}}}
	if _, stderr, _ := slx(t, f, "-r", r, "--no-history", "unhold", "b"); notes(r) != "hold: a\nrepolock: " || !strings.Contains(stderr, "still without their hold: a") {
		t.Errorf("a hold that cannot be set: notes %q, stderr %q", notes(r), stderr)
	}
}

// --undo is of the last change: with the state before it unreadable it
// does not go back further, to a state nobody asked for.
func TestUndoPastUnreadable(t *testing.T) {
	r := root(t, "a-1.0_1")
	for _, v := range []string{"a-1.0_1", "a-1.1_1", "a-1.2_1"} {
		setPkgdb(t, r, v)
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	// 1 is a-1.0_1; each snapshot after a change nobody recorded has
	// an "external" before it.
	ids, err := history.Open(r).IDs()
	if err != nil || len(ids) != 5 {
		t.Fatalf("entries %v, %v", ids, err)
	}
	os.WriteFile(filepath.Join(r, "var/db/slxbps/history/00000003.plist"), nil, 0o644)
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "-n", "history", "--undo")
	if rv != exitFailure || strings.Contains(out, "Going back") || !strings.Contains(stderr, "operation 3 cannot be read") {
		t.Errorf("status %d, ran %q, %q, %q", rv, f.calls, out, stderr)
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "status"); rv != 0 || strings.Contains(out, "Undo:") || !strings.Contains(stderr, "operation 3 cannot be read") {
		t.Errorf("status: %d, %q, %q", rv, out, stderr)
	}
}

// What is wrong with --last is wrong with nothing recorded too.
func TestHistoryLastNoRecord(t *testing.T) {
	r := root(t)
	for _, n := range []string{"abc", "0"} {
		if out, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--last", n); rv != exitUsage || out != "" || !strings.Contains(stderr, "invalid number") {
			t.Errorf("--last %s: status %d, %q, %q", n, rv, out, stderr)
		}
	}
	// A record that has no number left says so once.
	st := history.Open(r)
	os.MkdirAll(st.Dir, 0o755)
	os.WriteFile(filepath.Join(st.Dir, "99999999.plist"), nil, 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != exitFailure || strings.Contains(stderr, "history: history:") || !strings.Contains(stderr, "no number is left") {
		t.Errorf("no number left: status %d, %q", rv, stderr)
	}
}

// A way back that stops on the way leaves each package as it was or as it
// is to be, marks and all, says how to go on, and gone again comes to the
// end that one not interrupted comes to.
func TestTakebackInTwoGoes(t *testing.T) {
	r := root(t, "a-1.0_1", "d-1.0_1 +auto")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	setPkgdb(t, r, "a-1.1_1", "n-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	f := &tools{}
	stop := true
	run := func(tool string, args []string, out io.Writer) int {
		rv := f.run(tool, args, out)
		if tool == "xbps-install" && args[0] != "-n" && stop {
			setPkgdb(t, r, "a-1.0_1", "d-1.0_1", "n-1.0_1")
			data, _ := os.ReadFile(db)
			os.WriteFile(db, []byte(strings.Replace(string(data), "<string>d-1.0_1</string><key>state</key><string>installed", "<string>d-1.0_1</string><key>state</key><string>unpacked", 1)), 0o644)
			return 143
		}
		return rv
	}
	var errb strings.Builder
	again := func() ([]string, int) {
		f.calls = nil
		errb.Reset()
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: run}
		rv := dispatch(e, []string{"-r", r, "-y", "history", "--takeback", "1"})
		for i := range f.calls {
			f.calls[i] = strings.ReplaceAll(f.calls[i], r, "R")
		}
		return f.calls, rv
	}
	calls, rv := again()
	want := []string{"xbps-install -n -r R -y -f -- a-1.0_1 d-1.0_1", "xbps-install -r R -y -f -- a-1.0_1 d-1.0_1", "xbps-pkgdb -r R -m auto -- d"}
	if rv != 143 || !reflect.DeepEqual(calls, want) {
		t.Errorf("stopped: status %d, ran\n%q\nwant\n%q", rv, calls, want)
	}
	if said := errb.String(); !strings.Contains(said, "part of the way back") || !strings.Contains(said, "\nWhen what "+`xbps-install says is put right, "slxbps history --takeback 1" goes the rest of it.`) {
		t.Errorf("stopped: said %q", said)
	}
	// (The mark is not in the database: the fake tool wrote none.)
	stop = false
	calls, rv = again()
	want = []string{"xbps-remove -r R -y -- n", "xbps-reconfigure -r R -- d", "xbps-pkgdb -r R -m auto -- d"}
	if rv != 0 || !reflect.DeepEqual(calls, want) {
		t.Errorf("again: status %d, ran\n%q\nwant\n%q, said %q", rv, calls, want, errb.String())
	}
}

// A package whose removal was interrupted is installed again by the way
// back, from the repository it came from too, and the present state, which
// has it half removed, is not one that --undo goes to.
func TestUndoOfAHalfRemoval(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1", "c-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	os.Mkdir(repo, 0o755)
	indexDir(t, repo, "c-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	set := func(from, to string) {
		data, _ := os.ReadFile(db)
		if !strings.Contains(string(data), from) {
			t.Fatalf("no %q in %s", from, data)
		}
		os.WriteFile(db, []byte(strings.Replace(string(data), from, to, 1)), 0o644)
	}
	set("<key>pkgver</key><string>c-1.0_1</string>", "<key>filename-sha256</key><string>"+strings.Repeat("0", 64)+"</string>"+
		"<key>metafile-sha256</key><string>"+strings.Repeat("b", 64)+"</string><key>pkgver</key><string>c-1.0_1</string>")
	snapshot := func() {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	snapshot()
	set("<string>c-1.0_1</string><key>state</key><string>installed", "<string>c-1.0_1</string><key>state</key><string>half-removed")
	snapshot()
	for _, way := range [][]string{{"--undo"}, {"--takeback", "1"}, {"--revert", "2"}} {
		f := &tools{}
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: f.run}
		rv := dispatch(e, append([]string{"-r", r, "-R", repo, "-y", "history"}, way...))
		if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "xbps-install ") || !strings.HasSuffix(f.calls[0], " -f -- c-1.0_1") {
			t.Errorf("%q: status %d, ran %q, said %q", way, rv, f.calls, errb.String())
		}
	}
}

// A way back finishes the removal of a package that was left half removed,
// whatever else it is for, and says so.
func TestWayBackOfAHalfRemoved(t *testing.T) {
	r := root(t, "a-1.0_1", "c-1.0_1", "d-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	set := func(from, to string) {
		data, _ := os.ReadFile(db)
		if !strings.Contains(string(data), from) {
			t.Fatalf("no %q in %s", from, data)
		}
		os.WriteFile(db, []byte(strings.Replace(string(data), from, to, 1)), 0o644)
	}
	snap := func() {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	snap()
	set("<string>c-1.0_1</string><key>state</key><string>installed", "<string>c-1.0_1</string><key>state</key><string>half-removed")
	snap()                                                                                  // 2, and 3
	set("<key>pkgver</key><string>a-", "<key>hold</key><true/><key>pkgver</key><string>a-") // 4
	snap()
	for _, dry := range []string{"-n", "-y"} {
		f := &tools{}
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: f.run}
		rv := dispatch(e, []string{"-r", r, dry, "history", "--revert", "4"})
		if strings.Count(out.String(), "\n  removed    c-1.0_1 (it is half removed: that is finished)\n") != 1 || !strings.Contains(out.String(), "  marked     a-1.0_1\n") {
			t.Errorf("%s: status %d, %s%s", dry, rv, out.String(), errb.String())
		}
		if ran := slices.Contains(f.calls, "xbps-remove -r "+r+" -y -- c"); ran != (dry == "-y") {
			t.Errorf("%s: ran %q", dry, f.calls)
		}
	}
}

// What replaces a package of the target is not removed after that is
// there, for xbps-remove takes it along: it goes first, or is left. A half
// removed package that another needs is left too, and what is done and
// said is the same in a dry run.
func TestWayBackAndWhatReplaces(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	pkg := func(pkgver, state, more string) string {
		name := pkgver[:strings.LastIndexByte(pkgver, '-')]
		return "<key>" + name + "</key><dict><key>pkgver</key><string>" + pkgver + "</string><key>state</key><string>" + state + "</string>" + more + "</dict>"
	}
	list := func(key, v string) string {
		return "<key>" + key + "</key><array><string>" + v + "</string></array>"
	}
	const in = "installed"
	rold := pkg("rold-1.0_1", in, "")
	rnew := pkg("rnew-1.0_1", in, list("replaces", "rold&gt;=0"))
	dep := pkg("dep-1.0_1", in, "")
	rnewDep := pkg("rnew-1.0_1", in, list("replaces", "rold&gt;=0")+list("run_depends", "dep&gt;=0"))
	user := pkg("user-1.0_1", in, list("run_depends", "half&gt;=0"))
	half := pkg("half-1.0_1", "half-removed", "")
	held := "<key>hold</key><true/>"
	for _, c := range []struct {
		what, before, now string
		refuse            bool     // xbps-remove does, now
		left              string   // what is said to be left
		ran               []string // the changes, by tool and names
	}{
		{"nothing needs it", rold, rnew, false, "", []string{"xbps-remove rnew", "xbps-install rold-1.0_1"}},
		{"it is needed now", rold, rnew, true, "rnew replaces rold, which xbps-remove would remove with it, and cannot be removed before", []string{"xbps-install rold-1.0_1"}},
		{"both are there", rold, rold + rnew, false, "rnew replaces rold, which xbps-remove would remove with it", nil},
		{"and what it needs", rold, rold + rnewDep + dep, false, "dep is needed by rnew", nil},
		{"the other is on hold", pkg("rold-1.0_1", in, held), pkg("rold-1.0_1", in, held) + rnew, false, "", []string{"xbps-remove rnew"}},
		{"a half removed one", user + half, pkg("user-1.0_1", in, held+list("run_depends", "half&gt;=0")) + half, false, "half is half removed, and needed by user", []string{"xbps-pkgdb user"}},
	} {
		r, repo := root(t), filepath.Join(t.TempDir(), "repo")
		os.Mkdir(repo, 0o755)
		indexDir(t, repo, "rold-1.0_1")
		writeDB(t, r, c.before)
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
		writeDB(t, r, c.now)
		for _, dry := range []string{"-n", "-y"} {
			f := &tools{}
			var out, errb strings.Builder
			e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
				rv := f.run(tool, args, w)
				if tool == "xbps-remove" && c.refuse {
					return 19
				}
				return rv
			}}
			rv := dispatch(e, []string{"-r", r, "-R", repo, dry, "--no-history", "history", "--takeback", "1"})
			var ran []string
			for _, call := range f.calls {
				if tool, names, ok := strings.Cut(call, " -- "); ok && !strings.Contains(call, " -n ") && !strings.HasPrefix(call, "xbps-query") {
					ran = append(ran, strings.Fields(tool)[0]+" "+names)
				}
			}
			want := c.ran
			if dry == "-n" {
				want = nil
			}
			if rv != 0 || !slices.Equal(ran, want) || (c.left == "") != (errb.String() == "") || !strings.Contains(errb.String(), c.left) {
				t.Errorf("%s, %s: status %d, ran %q, want %q\n%s%s", c.what, dry, rv, ran, want, out.String(), errb.String())
			}
		}
	}
}
