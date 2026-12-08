package main

import (
	"io"
	"strings"
	"testing"
)

// onTerminal makes the tests' standard output and error a terminal of
// cols columns for the length of the test.
func onTerminal(t *testing.T, cols int) {
	t.Helper()
	oldTTY, oldCols := isTerminal, terminalCols
	isTerminal = func(io.Writer) bool { return true }
	terminalCols = func() int { return cols }
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	t.Cleanup(func() { isTerminal, terminalCols = oldTTY, oldCols })
}

// Colours on a terminal; the text the same, and never with
// --no-color, NO_COLOR, TERM=dumb or --json.
func TestColors(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	found := "[*] font-mono-1_1     A Mono font\n[-] fontconfig-2.15_1 Fonts, monospaced\n"
	f := func() *fake {
		return &fake{answers: answers{
			"xbps-query -Rs -- mono": {out: found},
			"xbps-query -Rs -- font": {out: found},
		}}
	}
	plain, _, _ := slx(t, f(), "search", "mono")

	onTerminal(t, 0)
	out, _, rv := slx(t, f(), "search", "mono")
	want := "[\033[32m*\033[0m] font-\033[1;31mmono\033[0m-1_1     A \033[1;31mMono\033[0m font\n" +
		"[-] fontconfig-2.15_1 Fonts, \033[1;31mmono\033[0mspaced\n"
	if rv != 0 || out != want {
		t.Errorf("coloured search: status %d\n%q\nwant\n%q", rv, out, want)
	}
	if stripped := strings.NewReplacer("\033[32m", "", "\033[1;31m", "", "\033[0m", "").Replace(out); stripped != found {
		t.Errorf("the text changed:\n%q", stripped)
	}
	if plain != "" {
		t.Errorf("not on a terminal the tool writes itself, the fake nothing: %q", plain)
	}
	// Several patterns: each is marked.
	if out, _, _ := slx(t, f(), "search", "font", "mono"); !strings.Contains(out, "\033[1;31mfont\033[0m-\033[1;31mmono\033[0m-1_1") {
		t.Errorf("several patterns: %q", out)
	}
	// A shell pattern is not marked: it matches name and version as
	// a whole.
	ff := &fake{answers: answers{"xbps-query -Rs -- mon*": {out: found}}}
	if out, _, _ := slx(t, ff, "search", "mon*"); strings.Contains(out, "\033[1;31m") {
		t.Errorf("a shell pattern was marked: %q", out)
	}

	// Off: the tool writes to the terminal itself.
	for _, off := range [][]string{{"--no-color", "search", "mono"}, {"--json", "search", "mono"}} {
		ff := f()
		out, _, _ := slx(t, ff, off...)
		if strings.Contains(out, "\033[") {
			t.Errorf("%q: coloured: %q", off, out)
		}
	}
	for _, env := range [][2]string{{"NO_COLOR", "1"}, {"TERM", "dumb"}} {
		t.Setenv(env[0], env[1])
		if out, _, _ := slx(t, f(), "search", "mono"); out != "" {
			t.Errorf("%s=%s: %q", env[0], env[1], out)
		}
		t.Setenv("NO_COLOR", "")
		t.Setenv("TERM", "xterm")
	}

	// Errors: the slxbps: before them.
	if _, stderr, _ := slx(t, &fake{}, "frobnicate"); !strings.HasPrefix(stderr, "\033[1m\033[31mslxbps:\033[0m unknown command") {
		t.Errorf("error: %q", stderr)
	}
}

// Cut to the width of the terminal as xbps-query cuts: what snprintf
// leaves of cols-1 bytes, the last three dots.
func TestSearchCutToWidth(t *testing.T) {
	found := "[-] a-1_1 0123456789abcdefghij\n[-] b-1_1 short\n"
	onTerminal(t, 20)
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-query -Rs -- zz": {out: found}}}
	out, _, _ := slx(t, f, "--no-color", "search", "zz")
	// --no-color on a terminal: the tool writes itself, and cuts.
	if out != "" {
		t.Errorf("--no-color: %q", out)
	}
	out, _, _ = slx(t, f, "search", "zz")
	if want := "[-] a-1_1 012345...\n[-] b-1_1 short\n"; out != want {
		t.Errorf("cut: %q, want %q", out, want)
	}
	if n := len("[-] a-1_1 012345..."); n != 19 {
		t.Errorf("width %d", n)
	}
}

// Tables keep their columns: widths counted on the text, the colours
// around it.
func TestColoredTable(t *testing.T) {
	onTerminal(t, 0)
	var b strings.Builder
	e := &env{stdout: &b, opts: options{}}
	e.table([]string{"PACKAGE", "ACTION", "REPOSITORY"}, [][]string{{"foo", "install", "/r"}, {"barbaz", "remove", "/r"}})
	want := "\033[1mPACKAGE\033[0m  \033[1mACTION\033[0m   \033[1mREPOSITORY\033[0m\n" +
		"foo      \033[32minstall\033[0m  /r\n" +
		"barbaz   \033[31mremove\033[0m   /r\n"
	if b.String() != want {
		t.Errorf("%q\nwant\n%q", b.String(), want)
	}
	// Not coloured, the same columns as text/tabwriter makes.
	var p strings.Builder
	e = &env{stdout: &p, opts: options{"no-color": {""}}}
	e.table([]string{"PACKAGE", "ACTION", "REPOSITORY"}, [][]string{{"foo", "install", "/r"}, {"barbaz", "remove", "/r"}})
	if got := strings.NewReplacer("\033[1m", "", "\033[32m", "", "\033[31m", "", "\033[0m", "").Replace(b.String()); got != p.String() {
		t.Errorf("columns differ:\n%q\n%q", got, p.String())
	}
}
