package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The manual page and the completions are written by hand. These tests
// fail when one of them lacks a command, a short name or a long option
// that the code has.

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// word matches s as a whole word: not part of a longer name or option.
func word(s string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(s) + `($|[^\w-])`)
}

func TestManualPage(t *testing.T) {
	man := readDoc(t, "../../doc/slxbps.1")

	// Global options, in the OPTIONS section.
	for _, f := range globalFlags {
		if !word("Fl -" + f.long).MatchString(man) {
			t.Errorf("slxbps.1: global option --%s is missing", f.long)
		}
	}

	for _, c := range commands {
		start := strings.Index(man, ".It Cm "+c.name+" ")
		if start < 0 {
			start = strings.Index(man, ".It Cm "+c.name+"\n")
		}
		if start < 0 {
			t.Errorf("slxbps.1: command %s is missing", c.name)
			continue
		}
		// Its entry ends where the next command's begins.
		entry := man[start+1:]
		if end := strings.Index(entry, "\n.It Cm "); end >= 0 {
			entry = entry[:end]
		}
		head := entry[:strings.Index(entry, "\n")]
		if c.alias != "" {
			alias := strings.ReplaceAll(c.alias, "?", `\&?`)
			if !strings.Contains(head, ", Cm "+alias) {
				t.Errorf("slxbps.1: short name %s of %s is missing", c.alias, c.name)
			}
		}
		for _, f := range c.flags {
			if !word("Fl -" + f.long).MatchString(entry) {
				t.Errorf("slxbps.1: option --%s of %s is missing", f.long, c.name)
			}
		}
	}

	// The examples of the help, in EXAMPLES, each with what it does.
	for _, list := range examples {
		for _, x := range list {
			want := strings.ToUpper(x.does[:1]) + x.does[1:] + ":\n.Dl $ " + x.line + "\n"
			if !strings.Contains(man, want) {
				t.Errorf("slxbps.1: example %q is missing, or what it does is not %q", x.line, x.does)
			}
		}
	}
}

func TestCompletions(t *testing.T) {
	for _, path := range []string{"../../completions/slxbps.bash", "../../completions/slxbps.zsh"} {
		text := readDoc(t, path)
		name := strings.TrimPrefix(path, "../../")
		for _, f := range globalFlags {
			if !word("--" + f.long).MatchString(text) {
				t.Errorf("%s: global option --%s is missing", name, f.long)
			}
			if f.short != 0 && !word("-"+string(f.short)).MatchString(text) &&
				!strings.Contains(text, "{-"+string(f.short)+",") {
				t.Errorf("%s: global option -%c is missing", name, f.short)
			}
		}
		for _, c := range commands {
			if !word(c.name).MatchString(text) {
				t.Errorf("%s: command %s is missing", name, c.name)
			}
			if c.alias != "" && !word(c.alias).MatchString(text) {
				t.Errorf("%s: short name %s of %s is missing", name, c.alias, c.name)
			}
			for _, f := range c.flags {
				if !word("--" + f.long).MatchString(text) {
					t.Errorf("%s: option --%s of %s is missing", name, f.long, c.name)
				}
			}
		}
	}
}

func TestManualTable(t *testing.T) {
	md := readDoc(t, "../../doc/slxbps.md")
	for _, c := range commands {
		if !strings.Contains(md, "`"+c.name+"`") {
			t.Errorf("slxbps.md: command %s is not in the table", c.name)
		}
	}
}
