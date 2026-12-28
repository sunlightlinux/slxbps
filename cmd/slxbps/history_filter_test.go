package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// history --type, --after and --before: the list and that of a package
// have the operations asked for alone, --last the last of those, and
// what each changed is still told from the entry before it, whether
// that is listed or not.
func TestHistoryFilter(t *testing.T) {
	r := root(t, "a-3_1", "z-1_1")
	st := history.Open(r)
	for i, en := range []struct{ kind, pkgver string }{{"install", "a-1_1"}, {"upgrade", "a-2_1"}, {"hold", "a-2_1"}, {"upgrade", "a-3_1"}, {"remove", ""}, {"install", "a-3_1"}} {
		s := history.State{"z": {Pkgver: "z-1_1", State: "installed"}}
		if en.pkgver != "" {
			s["a"] = history.Pkg{Pkgver: en.pkgver, State: "installed"}
		}
		if err := st.Add(&history.Entry{Date: time.Date(2026, 12, i+1, 12, 0, 0, 0, time.Local), Type: en.kind, State: s}); err != nil {
			t.Fatal(err)
		}
	}
	for args, want := range map[string]string{
		"":                               "1 install +2 ~0 -0|2 upgrade +0 ~1 -0|3 hold +0 ~0 -0|4 upgrade +0 ~1 -0|5 remove +0 ~0 -1|6 install +1 ~0 -0",
		"--type upgrade":                 "2 upgrade +0 ~1 -0|4 upgrade +0 ~1 -0",
		"--type upgrade --last 1":        "4 upgrade +0 ~1 -0",
		"--type remove,hold":             "3 hold +0 ~0 -0|5 remove +0 ~0 -1",
		"--type remove --type hold -l 9": "3 hold +0 ~0 -0|5 remove +0 ~0 -1",
		"--after 2026-12-05":             "5 remove +0 ~0 -1|6 install +1 ~0 -0",
		"--before 2026-12-02":            "1 install +2 ~0 -0",
		"--after=2026-12-02T --before 2": "",
		"--after 2026-12-02 --before=2026-12-04 --type upgrade": "2 upgrade +0 ~1 -0",
		"--package a --type upgrade":                            "2 upgrade upgraded 1_1 -> 2_1|4 upgrade upgraded 2_1 -> 3_1",
		"-p a --after 2026-12-04 -l 2":                          "5 remove removed 3_1|6 install installed 3_1",
	} {
		out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, strings.Fields(args)...)...)
		if want == "" {
			if rv != exitUsage || !strings.Contains(stderr, "--after 2026-12-02T: not a day") {
				t.Errorf("%s: status %d, %q", args, rv, stderr)
			}
			continue
		}
		var got []string
		for _, l := range strings.Split(out, "\n")[1:] {
			if f := strings.Fields(l); len(f) > 4 && f[0] < "A" {
				got = append(got, strings.Join(append([]string{f[0]}, f[3:len(f)-1]...), " "))
			}
		}
		if rv != 0 || stderr != "" || strings.Join(got, "|") != want {
			t.Errorf("%s: status %d, %q\n got %s\nwant %s", args, rv, stderr, strings.Join(got, "|"), want)
		}
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "--type", "upgrade", "-l", "1")); strings.Count(got, `"id"`) != 1 || !strings.Contains(got, `"id":4`) {
		t.Errorf("json: %s", got)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "--type", "import")); got != "[]" {
		t.Errorf("json of none: %s", got)
	}
	for args, says := range map[string]string{
		"--type upgarde":     "No operation in the record is \"upgarde\"; there are: hold, install, remove, upgrade.\n",
		"--after 2027-01-01": "No recorded operation is of that time and type.\n",
		"--package a --type remove,upgarde -l 1 --before 2026-12-01": "No operation in the record is \"upgarde\"",
	} {
		if out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, strings.Fields(args)...)...); rv != 0 || stderr != "" || !strings.HasPrefix(out, says) {
			t.Errorf("%s: status %d, %q, %q", args, rv, out, stderr)
		}
	}
	for args, says := range map[string]string{
		"--type install 3":                                   "are for the list of operations and --package",
		"--undo --after 2026-12-01":                          "are for the list of operations and --package",
		"--since 1 --before 2026-12-01":                      "are for the list of operations and --package",
		"--type ,":                                           "--type needs an operation",
		"--before yesterday":                                 "--before yesterday: not a day",
		"--after 2026-12-04 --before 2026-12-02":             "--after 2026-12-04 is not before --before 2026-12-02",
		"--package a --after 2026-12-02 --before 2026-12-02": "--after 2026-12-02 is not before --before 2026-12-02",
	} {
		if out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, strings.Fields(args)...)...); rv != exitUsage || out != "" || !strings.Contains(stderr, says) {
			t.Errorf("%s: status %d, %q, %q", args, rv, out, stderr)
		}
	}
	// An entry that cannot be read is of no known type or time: it is
	// said, and not listed.
	files, _ := filepath.Glob(filepath.Join(r, "var/db/slxbps/history", "*2*"))
	if len(files) != 1 {
		t.Fatal(fmt.Sprint(files))
	}
	os.WriteFile(files[0], []byte("x"), 0o644)
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--type", "upgrade"); rv != 0 || !strings.Contains(stderr, "history: ") || strings.Contains(out, "unreadable") || strings.Count(out, "upgrade") != 1 {
		t.Errorf("unreadable: status %d, %q, %q", rv, out, stderr)
	}
}

// history --long shows each operation of the list as its number alone
// does, with a line between them, and the same filters.
func TestHistoryLong(t *testing.T) {
	r := root(t, "a-2_1")
	st := history.Open(r)
	for i, en := range []struct{ kind, pkgver string }{{"install", "a-1_1"}, {"upgrade", "a-2_1"}, {"hold", "a-2_1"}, {"upgrade", "a-2_1"}} {
		if err := st.Add(&history.Entry{Date: time.Date(2026, 12, i+1, 12, 0, 0, 0, time.Local), Type: en.kind, Command: []string{"slxbps", en.kind},
			State: history.State{"a": {Pkgver: en.pkgver, State: "installed"}}}); err != nil {
			t.Fatal(err)
		}
	}
	show := func(args ...string) string {
		out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, args...)...)
		if rv != 0 || stderr != "" {
			t.Errorf("%q: status %d, %q", args, rv, stderr)
		}
		return out
	}
	one := map[string]string{}
	for _, id := range []string{"1", "2", "3", "4"} {
		one[id] = show(id)
	}
	if !strings.Contains(one["2"], "Command:   slxbps upgrade\n") || !strings.Contains(one["2"], "upgraded   a 1_1 -> 2_1\n") {
		t.Fatalf("operation 2: %q", one["2"])
	}
	for args, want := range map[string]string{
		"--long":                         strings.Join([]string{one["1"], one["2"], one["3"], one["4"]}, "\n"),
		"--long -l 2":                    one["3"] + "\n" + one["4"],
		"--long --type upgrade --last 1": one["4"],
		"--long --type upgrade":          one["2"] + "\n" + one["4"],
	} {
		if got := show(strings.Fields(args)...); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", args, got, want)
		}
	}
	for _, args := range []string{"--long 2", "--long --package a", "--long --undo"} {
		if out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "history"}, strings.Fields(args)...)...); rv != exitUsage || out != "" || !strings.Contains(stderr, "--long is for the list") {
			t.Errorf("%s: status %d, %q, %q", args, rv, out, stderr)
		}
	}
}

// heapAt, as standard output, keeps how much was held at the most when
// something was written.
type heapAt struct{ most uint64 }

func (h *heapAt) Write(p []byte) (int, error) {
	if strings.HasPrefix(string(p), "Operation ") {
		h.most = max(h.most, heapInUse())
	}
	return len(p), nil
}

// heapInUse collects twice: what the tests before this one left in a
// sync.Pool outlives one collection, and would be taken for held at the
// start and gone when it is looked at again.
func heapInUse() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// Every entry has the whole list of packages: history --long holds a few
// at a time, however many the record has and are shown.
func TestHistoryLongHoldsFew(t *testing.T) {
	record := func(n int) string {
		r := root(t, "a-1_1")
		st := history.Open(r)
		s := history.State{}
		for p := range 300 {
			s[fmt.Sprintf("package%d", p)] = history.Pkg{Pkgver: fmt.Sprintf("package%d-1.0_1", p), State: "installed", Build: strings.Repeat("0a", 32)}
		}
		for i := range n {
			s["package0"] = history.Pkg{Pkgver: fmt.Sprintf("package0-1.%d_1", i), State: "installed"}
			if err := st.Add(&history.Entry{Date: time.Now(), Type: "upgrade", State: s}); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	short, long := record(6), record(60)
	for _, opts := range [][]string{nil, {"--type", "upgrade"}, {"--type", "upgrade", "--last", "50"}} {
		held := func(r string) uint64 {
			before := heapInUse()
			h := &heapAt{}
			e := &env{stdin: strings.NewReader(""), stdout: h, stderr: io.Discard}
			if rv := dispatch(e, append([]string{"-r", r, "history", "--long"}, opts...)); rv != 0 || h.most <= before {
				t.Fatalf("%q: status %d, %d bytes held after %d", opts, rv, h.most, before)
			}
			return h.most - before
		}
		if few, many := held(short), held(long); many > 3*few {
			t.Errorf("%q: %d bytes are held for 60 operations, %d for 6", opts, many, few)
		} else {
			t.Logf("%q: %d bytes for 60, %d for 6", opts, many, few)
		}
	}
}
