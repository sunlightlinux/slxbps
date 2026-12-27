package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/sunlightlinux/slxbps/internal/term"
)

// Colours are for a person at a terminal, as eopkg has them: never
// in what goes to a pipe or a file, so that scripts read the same
// text as before, and not with --no-color, NO_COLOR
// (https://no-color.org) or TERM=dumb. --json writes no table and
// no line of a search, so it has none either.

const (
	sgrBold   = "\033[1m"
	sgrRed    = "\033[31m"
	sgrGreen  = "\033[32m"
	sgrYellow = "\033[33m"
	sgrCyan   = "\033[36m"
	sgrMatch  = "\033[1;31m"
	sgrFaint  = "\033[2m"
	sgrReset  = "\033[0m"
)

// isTerminal says whether w is a terminal; tests replace it.
var isTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTTY(f)
}

// terminalCols is the width of the terminal standard output is, 0
// when it is none; tests replace it.
var terminalCols = term.MaxCols

// colored says whether what is written to w is coloured.
func (e *env) colored(w io.Writer) bool {
	if e.opts.has("no-color") || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return isTerminal(w)
}

// paint wraps s in the colour sgr when what goes to w is coloured.
func (e *env) paint(w io.Writer, sgr, s string) string {
	if s == "" || !e.colored(w) {
		return s
	}
	return sgr + s + sgrReset
}

// plain is s without what would drive the terminal it is shown on, a
// "?" for each control character but the tab, and for what is not
// UTF-8: for a text that somebody else wrote.
func plain(s string) string {
	var b strings.Builder
	for i, n := 0, 0; i < len(s); i += n {
		var r rune
		r, n = utf8.DecodeRuneInString(s[i:])
		// U+FFFD itself takes three bytes, a byte that is no letter one.
		if r != '\t' && unicode.IsControl(r) || r == utf8.RuneError && n == 1 {
			b.WriteByte('?')
		} else {
			b.WriteString(s[i : i+n])
		}
	}
	return b.String()
}

// cellColors are the colours of the values of the table columns that
// say a state or an action, by column header.
var cellColors = map[string]map[string]string{
	"ACTION": {
		"install": sgrGreen, "update": sgrCyan, "remove": sgrRed,
		"downgrade": sgrYellow, "reinstall": sgrYellow, "configure": sgrCyan,
	},
	"STATE": {
		"ok": sgrGreen, "unchanged": sgrGreen, "verified": sgrGreen, "matches": sgrGreen,
		"changed": sgrYellow, "unknown": sgrYellow,
		"missing": sgrRed, "failed": sgrRed, "unreadable": sgrRed, "mismatch": sgrRed, "too-short": sgrRed,
		"unpacked": sgrYellow, "half-removed": sgrYellow,
	},
}

// table writes rows in aligned columns: with text/tabwriter as it
// always has, or, coloured, with the same widths counted on the text
// alone, the header bold and the states and actions in colour.
func (e *env) table(header []string, rows [][]string) {
	if isTerminal(e.stdout) {
		for _, r := range rows {
			for i := range r {
				r[i] = visible(r[i])
			}
		}
	}
	if !e.colored(e.stdout) {
		var b strings.Builder
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, strings.Join(header, "\t"))
		for _, r := range rows {
			fmt.Fprintln(w, strings.Join(r, "\t"))
		}
		w.Flush()
		e.printf("%s", b.String())
		return
	}
	all := append([][]string{header}, rows...)
	width := make([]int, len(header))
	for _, r := range all {
		for i, c := range r {
			if i < len(width) {
				width[i] = max(width[i], utf8.RuneCountInString(c))
			}
		}
	}
	var b strings.Builder
	for n, r := range all {
		for i, c := range r {
			text := c
			switch {
			case n == 0:
				text = sgrBold + c + sgrReset
			case i < len(header) && cellColors[header[i]][c] != "":
				text = cellColors[header[i]][c] + c + sgrReset
			}
			b.WriteString(text)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(c)+2))
			}
		}
		b.WriteString("\n")
	}
	e.printf("%s", b.String())
}

// matcher finds in a line what the search patterns found, for them to
// be shown: the text of a pattern, letters compared as the tool
// compares them, or with --regex the expression. (A shell or version
// pattern matches the name and version as a whole; its text, "mon*",
// is found nowhere, and nothing is marked.) An expression Go cannot
// read is not marked.
func matcher(patterns []string, regex bool) *regexp.Regexp {
	var parts []string
	for _, p := range patterns {
		switch {
		case p == "":
		case regex:
			if _, err := regexp.Compile(p); err == nil {
				parts = append(parts, "(?:"+p+")")
			}
		default:
			parts = append(parts, regexp.QuoteMeta(p))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	re, err := regexp.Compile("(?i)" + strings.Join(parts, "|"))
	if err != nil {
		return nil
	}
	return re
}

// foundLine is a line of the search as the terminal is to show it:
// cut to its width as the tool cuts it ("..." at the end), then, when
// coloured, the installed mark green and what the patterns found
// marked.
func (e *env) foundLine(l string, re *regexp.Regexp) string {
	l = cutToTerminal(e.shown(l))
	if !e.colored(e.stdout) {
		return l
	}
	mark, rest := "", l
	if len(l) >= 4 && (l[:4] == "[*] " || l[:4] == "[-] ") {
		mark, rest = l[:4], l[4:]
		if mark == "[*] " {
			mark = "[" + sgrGreen + "*" + sgrReset + "] "
		}
	}
	if re != nil {
		// A pattern that matches nothing ("x*") marks nothing.
		rest = re.ReplaceAllStringFunc(rest, func(m string) string {
			if m == "" {
				return m
			}
			return sgrMatch + m + sgrReset
		})
	}
	return mark + rest
}

// cutToTerminal is a line of a list cut to the width of the terminal,
// as xbps-query cuts it when it writes to one itself: snprintf() into
// a buffer of cols bytes, then "..." over the end when there is room
// for it; but in letters, where the tool counts bytes and may cut one
// in two.
func cutToTerminal(l string) string {
	cols := terminalCols()
	if cols <= 0 || utf8.RuneCountInString(l) < cols {
		return l
	}
	r := []rune(l)
	if cols > 4 {
		return string(r[:cols-4]) + "..."
	}
	return string(r[:cols-1])
}

// query runs xbps-query and has its answer go to standard output: as
// it comes when that is a pipe or a file; on a terminal line by line,
// each control character that a package or an index brought as "?". A
// list, for which the tool cuts the lines to a terminal it writes to,
// is cut here.
func (e *env) query(args []string, list bool) int {
	return e.forTerminal(list, func(out io.Writer) int { return e.run("xbps-query", args, out) })
}

// forTerminal calls run with the output to give a tool: none, for it to
// write to standard output itself, or what shows it on a terminal, see
// query.
func (e *env) forTerminal(list bool, run func(out io.Writer) int) int {
	if !isTerminal(e.stdout) {
		return run(nil)
	}
	w := &plainLines{w: e.out(), list: list}
	// What run takes for its own reading is what is shown here.
	var out io.Writer = w
	texts := e.hidden(nil)
	h := &hider{w: w, texts: texts}
	if len(texts) > 0 {
		out = h
	}
	rv := run(out)
	h.flush()
	w.flush()
	return rv
}

// plainLines writes each line, when it is whole, as plain has it.
type plainLines struct {
	w    io.Writer
	list bool
	rest []byte
}

func (p *plainLines) Write(b []byte) (int, error) {
	p.rest = append(p.rest, b...)
	if i := bytes.LastIndexByte(p.rest, '\n'); i >= 0 {
		io.WriteString(p.w, p.lines(string(p.rest[:i+1])))
		p.rest = append(p.rest[:0], p.rest[i+1:]...)
	}
	return len(b), nil
}

func (p *plainLines) lines(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if lines[i] = plain(l); p.list {
			lines[i] = cutToTerminal(lines[i])
		}
	}
	return strings.Join(lines, "\n")
}

func (p *plainLines) flush() { io.WriteString(p.w, p.lines(string(p.rest))) }

// plainOut is the text of a tool, its lines as plain has them on a
// terminal and as they are otherwise.
func (e *env) plainOut(text string) string {
	if !isTerminal(e.stdout) {
		return text
	}
	return (&plainLines{}).lines(text)
}
