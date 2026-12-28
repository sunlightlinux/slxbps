package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tools say nothing where there is nothing to do; on a terminal the
// command says so, but not when a plan was turned down, something was
// changed or the tool failed, and never in a pipe or as JSON.
func TestNothingToDoIsSaid(t *testing.T) {
	const upToDate = "Every package is up to date.\n"
	const noOrphan = "No package is an orphan: every dependency that is installed is needed.\n"
	type c struct {
		args    string
		planned string // what the dry run of the tool says
		rv      int
		change  bool
		want    string
	}
	run := func(c c) (out string, rv int) {
		r := root(t, "a-1.0_1", "b-1.0_1")
		os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
		var b strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &b, stderr: io.Discard}
		e.run = func(tool string, args []string, w io.Writer) int {
			for _, a := range args {
				if a == "-n" {
					if w != nil {
						io.WriteString(w, c.planned)
					}
					return 0
				}
			}
			if c.change {
				setPkgdb(t, r, "a-1.1_1", "b-1.0_1")
			}
			return c.rv
		}
		rv = dispatch(e, append([]string{"-r", r, "-R", "/repo", "--ignore-conf-repos"}, strings.Fields(c.args)...))
		return b.String(), rv
	}
	cases := []c{
		{"upgrade", "", 0, false, upToDate},
		{"-n upgrade --no-sync", "", 0, false, upToDate},
		{"upgrade", "b-1.1_1 update noarch /repo 1 1\n", 0, false, ""},
		{"upgrade", "b-1.1_1 hold noarch /repo 1 1\na-1.1_1 hold noarch /repo 1 1\n", 0, false, "Every package is up to date, but those on hold or left out: a b.\n"},
		{"upgrade", "", 5, false, ""},
		{"upgrade a", "", 0, false, ""},
		{"upgrade --download-only", "", 0, false, ""},
		{"remove-orphans", "", 0, false, noOrphan},
		{"remove-orphans", "b-1.0_1 remove noarch /repo 1 1\n", 0, false, ""},
		{"configure-pending", "", 0, false, "No package is pending.\n"},
		{"configure-pending -f", "", 0, false, ""},
		{"check", "", 0, false, "Checked 2 packages: no error was found.\n"},
		{"check a a-1.0_1", "", 0, false, "Checked 1 package: no error was found.\n"},
		{"check", "", 1, false, ""},
		{"check a nothere", "", 0, false, ""},
	}
	for _, c := range cases {
		if out, _ := run(c); out != "" {
			t.Errorf("%s in a pipe: %q", c.args, out)
		}
	}
	onTerminal(t, 0)
	for _, c := range cases {
		want := c.rv
		if strings.Contains(c.args, "nothere") {
			want = 2
		}
		if out, rv := run(c); rv != want || out != c.want {
			t.Errorf("%s, planned %q: status %d, %q, want %q", c.args, c.planned, rv, out, c.want)
		}
	}
	for _, c := range []c{{"upgrade", "", 0, true, ""}, {"remove-orphans", "", 0, true, ""}} {
		if out, _ := run(c); strings.Contains(out, upToDate) || strings.Contains(out, noOrphan) {
			t.Errorf("%s that changed something: %q", c.args, out)
		}
	}
	if out, _ := run(c{args: "--json check"}); out != "[]\n" {
		t.Errorf("check --json: %q", out)
	}
}
