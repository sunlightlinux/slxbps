package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// No command sends a terminal a control character that came with a
// package or an index: not in what slxbps writes, not in what it has a
// tool write. In a pipe everything is as it is.
func TestNoCommandDrivesTheTerminal(t *testing.T) {
	const evil = "e\x1b]0;x\x07\u009b1m"
	r := root(t, "a-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	setState := func(version string) {
		pkg := "a" + evil
		s := strings.ReplaceAll(string(data), "<key>a</key>", "<key>"+pkg+"</key>")
		s = strings.ReplaceAll(s, "a-1.0_1", pkg+"-"+version)
		s = strings.ReplaceAll(s, "<key>state</key>", "<key>automatic-install</key><true/><key>state</key>")
		os.WriteFile(db, []byte(s), 0o644)
	}
	setState("1.0_1")
	slx(t, &fake{}, "-r", r, "history", "--snapshot")
	setState("1.1_1")
	slx(t, &fake{}, "-r", r, "history", "--snapshot")
	os.MkdirAll(filepath.Join(r, "var/cache/xbps"), 0o755)
	os.WriteFile(filepath.Join(r, "var/cache/xbps/a"+evil+"-0.9_1.noarch.xbps"), nil, 0o644)

	tool := func(_ string, args []string, w io.Writer) int {
		if w == nil {
			t.Errorf("%q writes to the terminal itself", args)
			return 0
		}
		// A line comes in two parts, the escape sequence cut.
		io.WriteString(w, "a\x1b")
		io.WriteString(w, "]0;x\x07-1.0_1: \ttext\nlast "+evil)
		return 0
	}
	run := func(line string) (string, string) {
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: tool}
		args := strings.Fields(line)
		for i := range args {
			args[i] = strings.ReplaceAll(args[i], "EVIL", "a"+evil)
		}
		dispatch(e, append([]string{"-r", r}, args...))
		return out.String(), errb.String()
	}
	lines := []string{
		"list-installed", "list-installed --manual", "list-installed --automatic", "list-available",
		"info EVIL", "info -f EVIL", "info -p short_desc EVIL", "files EVIL", "depends EVIL", "rdepends EVIL",
		"search -p homepage x", "search-file /x", "alternatives", "history 2", "history 3", "history --since 1",
		"history --package EVIL", "-n history --undo", "why EVIL", "delete-cache -n", "info nope-EVIL", "why nope-EVIL",
		"--optEVIL", "commandEVIL",
	}
	if out, _ := run("list-installed --automatic"); !strings.Contains(out, "\x1b") {
		t.Errorf("in a pipe the name is not as it is: %q", out)
	}
	onTerminal(t, 200)
	t.Setenv("NO_COLOR", "1")
	for _, l := range lines {
		out, errs := run(l)
		if out+errs == "" {
			t.Errorf("%s: says nothing", l)
		}
		if i := strings.IndexFunc(out+errs, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }); i >= 0 {
			t.Errorf("%s: %q", l, out+errs)
		}
	}
	// The tab of a list of the tool stays; its lines are cut as it cuts
	// them on a terminal, and only those of a list.
	if out, _ := run("info -f EVIL"); !strings.Contains(out, ": \ttext\nlast e?]0;x??1m") {
		t.Errorf("info -f: %q", out)
	}
	terminalCols = func() int { return 10 }
	if out, _ := run("list-installed"); !strings.HasPrefix(out, "a?]0;x...\n") {
		t.Errorf("list-installed in 10 columns: %q", out)
	}
	if out, _ := run("list-available --uninstalled"); !strings.HasPrefix(out, "a?]0;x...\n") {
		t.Errorf("list-available --uninstalled in 10 columns: %q", out)
	}
	if out, _ := run("files EVIL"); !strings.Contains(out, "text\n") {
		t.Errorf("files in 10 columns: %q", out)
	}
}

// A text is shown on a terminal in one way, whether slxbps writes it or
// has a tool write it: its tab stays, what is not UTF-8 is a "?". In a
// table the tab is one too, for the columns to stay.
func TestOneWayToShowAText(t *testing.T) {
	const text, want = "a-1_1 - one\ttwo \xff\x9b1m \ufffd", "a-1_1 - one\ttwo ??1m \ufffd"
	onTerminal(t, 200)
	var out, errb strings.Builder
	e := &env{stdout: &out, stderr: &errb, opts: options{"no-color": {""}}}
	e.run = func(_ string, _ []string, w io.Writer) int { io.WriteString(w, text+"\n"); return 0 }
	e.query(nil, false)
	e.printf("%s\n", e.shown(text))
	e.errorf("%s", text)
	if got := out.String(); got != want+"\n"+want+"\n" {
		t.Errorf("%q", got)
	}
	if got := errb.String(); got != "slxbps: "+want+"\n" {
		t.Errorf("an error: %q", got)
	}
	out.Reset()
	e.table([]string{"A", "B"}, [][]string{{"x\ty", "z"}})
	if got := out.String(); got != "A    B\nx?y  z\n" {
		t.Errorf("a table: %q", got)
	}
}
