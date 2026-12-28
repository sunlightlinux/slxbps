package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What a package that goes replaces is not taken away where another one
// needs it; the tool is asked for its plan only where there is such a pair.
func TestRemoveAndWhatReplaces(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	pkg := func(name, more string) string {
		return "<key>" + name + "</key><dict><key>pkgver</key><string>" + name + "-1.0_1</string><key>state</key><string>installed</string>" + more + "</dict>"
	}
	list := func(key, v string) string {
		return "<key>" + key + "</key><array><string>" + v + "</string></array>"
	}
	const held = "<key>hold</key><true/>"
	const auto = "<key>automatic-install</key><true/>"
	old, app := pkg("old", ""), pkg("app", list("run_depends", "old&gt;=0"))
	repl := pkg("new", auto+list("replaces", "old&gt;=0"))
	both := "<key>replaces</key><array><string>old&gt;=0</string><string>two&gt;=0</string></array>"
	for _, c := range []struct {
		what, db string
		command  []string
		plan     []string // what xbps-remove -n says it removes
		rv       int
		said     string
		ran      string // the removal, "" for none
	}{
		{"needed", old + app + repl, []string{"remove", "new"}, []string{"old", "new"}, 1, "new replaces old, which app needs", ""},
		{"needed, forced", old + app + repl, []string{"remove", "-F", "new"}, nil, 0, "", "-F -- new"},
		{"needed by one that goes", old + app + repl, []string{"remove", "new", "app"}, []string{"old", "app", "new"}, 0, "", "-- new app"},
		{"needed by none", old + repl, []string{"remove", "new"}, []string{"old", "new"}, 0, "", "-- new"},
		{"on hold", pkg("old", held) + app + repl, []string{"remove", "new"}, nil, 0, "", "-- new"},
		{"not there", app + repl, []string{"remove", "new"}, nil, 0, "", "-- new"},
		{"its own older versions", app + old + pkg("new", list("replaces", "new&gt;=0")), []string{"remove", "new"}, nil, 0, "", "-- new"},
		{"a virtual package", pkg("prov", list("provides", "old-1.0_1")) + app + repl, []string{"remove", "new"}, []string{"prov", "new"}, 1, "new replaces prov, which app needs", ""},
		{"by another provider too", pkg("prov", list("provides", "virt-1.0_1")) + pkg("prov2", list("provides", "virt-1.0_1")) + pkg("app", list("run_depends", "virt&gt;=0")) +
			pkg("new", list("replaces", "prov&gt;=0")), []string{"remove", "new"}, []string{"prov", "new"}, 0, "", "-- new"},
		{"two of them", old + pkg("two", "") + pkg("app", "<key>run_depends</key><array><string>old&gt;=0</string><string>two&gt;=0</string></array>") + pkg("new", both),
			[]string{"remove", "new"}, []string{"old", "two", "new"}, 1, "slxbps hold old two\n  slxbps remove new\n  slxbps unhold old two\n", ""},
		{"a chain, of which XBPS takes one", old + app + repl + pkg("newer", list("replaces", "new&gt;=0")), []string{"remove", "newer"}, []string{"new", "newer"}, 0, "", "-- newer"},
		{"the only orphan", old + app + repl, []string{"remove-orphans"}, []string{"old", "new"}, 0, "app needs and xbps-remove would remove with it: left as it is", ""},
		{"orphans", old + app + pkg("new", auto+list("replaces", "old&gt;=0")+list("run_depends", "dep&gt;=0")) + pkg("dep", auto) + pkg("stray", auto),
			[]string{"remove-orphans"}, []string{"old", "new", "dep", "stray"}, 0, "new replaces old, which app needs", "-- stray"},
		{"an orphan for its library", old + app + pkg("new", auto+list("replaces", "old&gt;=0")+list("shlib-requires", "libd.so.1")) + pkg("dep", auto+list("shlib-provides", "libd.so.1")) + pkg("stray", auto),
			[]string{"remove-orphans"}, []string{"old", "new", "dep", "stray"}, 0, "new replaces old, which app needs", "-- stray"},
		{"one of two replaced is needed", old + pkg("two", "") + app + pkg("new", auto+both) + pkg("stray", auto),
			[]string{"remove-orphans"}, []string{"two", "old", "new", "stray"}, 0, "new replaces old, which app needs", "-- stray"},
		{"in the order of the plan", old + app + repl + pkg("alib", auto) + pkg("zapp", auto+list("run_depends", "alib&gt;=0")),
			[]string{"remove-orphans"}, []string{"old", "new", "zapp", "alib"}, 0, "new replaces old, which app needs", "-- zapp alib"},
		{"what is kept needs another", pkg("data", "") + pkg("old", list("run_depends", "data&gt;=0")) + app +
			pkg("new", "<key>replaces</key><array><string>data&gt;=0</string><string>old&gt;=0</string></array>"),
			[]string{"remove", "new"}, []string{"data", "old", "new"}, 1, "slxbps hold old data\n", ""},
		{"what is kept needs what goes", pkg("old", list("run_depends", "new&gt;=0")) + app + repl,
			[]string{"remove", "new"}, []string{"old", "new"}, 1, "Nothing was changed.\n--force-revdeps", ""},
		{"one asked for and one that is not", old + app + pkg("man", list("replaces", "old&gt;=0")) + pkg("new", "<key>replaces</key><array><string>old&gt;=0</string><string>man&gt;=0</string></array>"),
			[]string{"remove", "new"}, []string{"man", "old", "new"}, 1, "slxbps: new replaces old, which app needs and xbps-remove would remove with it.\nNothing", ""},
		{"what is left needs a library another takes", pkg("lib", auto+list("shlib-provides", "lib.so.1")) + pkg("old", list("shlib-requires", "lib.so.1")) + app + repl + pkg("gnew", auto+list("replaces", "lib&gt;=0")) + pkg("stray", auto),
			[]string{"remove-orphans"}, []string{"old", "gnew", "lib", "new", "stray"}, 0, "gnew replaces lib, which old needs", "-- stray"},
		{"no orphan of the kind", old + app + pkg("stray", ""), []string{"remove-orphans"}, nil, 0, "", "-o"},
	} {
		r := filepath.Join(t.TempDir(), "root")
		if err := os.MkdirAll(filepath.Join(r, "var/db/xbps"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeDB(t, r, c.db)
		asked, ran := 0, []string(nil)
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool != "xbps-remove" {
				return 0
			}
			if slices.Contains(args, "-n") {
				asked++
				plan := c.plan
				if i := slices.Index(args, "--"); i >= 0 && c.command[0] == "remove-orphans" {
					plan = args[i+1:]
				}
				for _, p := range plan {
					io.WriteString(w, p+"-1.0_1 remove x86_64  0 0\n")
				}
				return 0
			}
			ran = append(ran, strings.Join(args, " "))
			return 0
		}}
		rv := dispatch(e, append([]string{"-r", r, "-y", "--no-history"}, c.command...))
		if rv != c.rv || !strings.Contains(errb.String(), c.said) || (c.said == "") != (errb.String() == "") {
			t.Errorf("%s: status %d, want %d\n%s", c.what, rv, c.rv, errb.String())
		}
		if c.ran == "" && ran != nil || c.ran != "" && (len(ran) != 1 || !strings.HasSuffix(ran[0], c.ran)) {
			t.Errorf("%s: ran %q, want %q", c.what, ran, c.ran)
		}
		if (asked > 0) != (c.plan != nil) {
			t.Errorf("%s: a dry run %d times", c.what, asked)
		}
	}
}
