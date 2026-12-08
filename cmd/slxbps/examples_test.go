package main

import (
	"strings"
	"testing"
)

// Every command has examples, and none of them is refused: each line
// is run, on an empty root over tools that do nothing, and must not
// be a usage error.
func TestExamples(t *testing.T) {
	for _, c := range commands {
		if len(examples[c.name]) == 0 {
			t.Errorf("%s has no example", c.name)
		}
	}
	for name, list := range examples {
		c := lookup(name)
		if c == nil || c.name != name {
			t.Errorf("examples of %q, which is no command", name)
			continue
		}
		help, _, _ := slx(t, &fake{}, "help", name)
		for _, x := range list {
			if !strings.Contains(help, "\nExamples:\n") || !strings.Contains(help, "\n  "+x.line+"\n      ") {
				t.Errorf("help %s has not %q", name, x.line)
			}
			// What a pipe gives it to is not slxbps.
			cmdline, _, _ := strings.Cut(x.line, " | ")
			f := strings.Fields(cmdline)
			if f[0] != "slxbps" || x.does == "" || strings.HasSuffix(x.does, ".") {
				t.Errorf("%s: %q, %q", name, x.line, x.does)
				continue
			}
			args := f[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
			if len(args) == 0 || lookup(args[0]) != c {
				t.Errorf("%s: %q runs another command", name, x.line)
				continue
			}
			_, stderr, rv := slx(t, &fake{}, append([]string{"-r", t.TempDir(), "-y"}, f[1:]...)...)
			if rv == exitUsage {
				t.Errorf("%s: %q is refused: %s", name, x.line, stderr)
			}
		}
	}
}
