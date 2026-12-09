package main

import (
	"fmt"
	"strings"
)

// flag is one option of the command line.
type flag struct {
	long  string
	short byte   // 0 for none
	arg   string // name of its argument in the help; empty for a switch
	help  string
}

// options holds the options given: every value of an option that takes
// one, and one empty string for each time a switch was given.
type options map[string][]string

func (o options) has(long string) bool { return len(o[long]) > 0 }

// last returns the value given last, or def.
func (o options) last(long, def string) string {
	if v := o[long]; len(v) > 0 {
		return v[len(v)-1]
	}
	return def
}

func findLong(flags []flag, name string) *flag {
	for i := range flags {
		if flags[i].long == name {
			return &flags[i]
		}
	}
	return nil
}

func findShort(flags []flag, c byte) *flag {
	for i := range flags {
		if flags[i].short == c {
			return &flags[i]
		}
	}
	return nil
}

// parse reads options from args into opts. With stopAtOperand it
// returns at the first operand, and the rest begins with it; otherwise
// options and operands may be mixed, and "--" ends the options.
// Long options take their argument as --name=value or as the next
// word; short ones as -nvalue or the next word, and switches may be
// put together as -yn.
func parse(args []string, flags []flag, opts options, stopAtOperand bool) (operands, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if stopAtOperand {
				return operands, args[i+1:], nil
			}
			return append(operands, args[i+1:]...), nil, nil
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			f := findLong(flags, name)
			if f == nil {
				if ours, ok := eopkgOptions[name]; ok && findLong(flags, strings.Fields(ours)[0]) != nil {
					return nil, nil, fmt.Errorf("unknown option --%s\n--%s is eopkg's; here it is \"--%s\"", name, name, ours)
				}
				if near := nearestLong(flags, name); near != "" {
					return nil, nil, fmt.Errorf("unknown option --%s\nDid you mean \"--%s\"?", name, near)
				}
				return nil, nil, fmt.Errorf("unknown option --%s", name)
			}
			switch {
			case f.arg == "" && hasVal:
				return nil, nil, fmt.Errorf("option --%s takes no argument", name)
			case f.arg == "":
				val = ""
			case !hasVal:
				if i+1 >= len(args) {
					return nil, nil, fmt.Errorf("option --%s needs an argument", name)
				}
				i++
				val = args[i]
			}
			opts[f.long] = append(opts[f.long], val)
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				f := findShort(flags, a[j])
				if f == nil {
					return nil, nil, fmt.Errorf("unknown option -%c", a[j])
				}
				if f.arg == "" {
					opts[f.long] = append(opts[f.long], "")
					continue
				}
				val := a[j+1:]
				if val == "" {
					if i+1 >= len(args) {
						return nil, nil, fmt.Errorf("option -%c needs an argument", a[j])
					}
					i++
					val = args[i]
				}
				opts[f.long] = append(opts[f.long], val)
				break
			}
		default:
			if stopAtOperand {
				return operands, args[i:], nil
			}
			operands = append(operands, a)
		}
	}
	return operands, nil, nil
}

// flagHelp formats the options for a usage text.
func flagHelp(flags []flag) string {
	var left []string
	width := 0
	for _, f := range flags {
		s := "    "
		if f.short != 0 {
			s = fmt.Sprintf("-%c, ", f.short)
		}
		s += "--" + f.long
		if f.arg != "" {
			s += " " + f.arg
		}
		left = append(left, s)
		if len(s) > width {
			width = len(s)
		}
	}
	// The text of an option is kept within helpWidth columns: the
	// words that do not fit go on under where it starts.
	var b strings.Builder
	indent := strings.Repeat(" ", width+4)
	for i, f := range flags {
		lines := wrap(f.help, helpWidth-len(indent))
		fmt.Fprintf(&b, "  %-*s  %s\n", width, left[i], lines[0])
		for _, l := range lines[1:] {
			b.WriteString(indent + l + "\n")
		}
	}
	return b.String()
}

// helpWidth is how wide the help is written: a terminal of 80
// columns shows it without folding lines itself.
const helpWidth = 79

// wrap breaks text at spaces into lines of at most width bytes; a
// word longer than that has a line to itself. There is always one
// line.
func wrap(text string, width int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= width:
			line += " " + w
		default:
			lines = append(lines, line)
			line = w
		}
	}
	return append(lines, line)
}

// eopkgOptions are long options of eopkg that slxbps has under
// another name: one who knows eopkg types them. Each is said where the
// command has the option it stands for, the first word; a second is
// the value it takes for it.
var eopkgOptions = map[string]string{
	"reinstall":          "force",
	"bypass-update-repo": "no-sync",
	"fetch-only":         "download-only",
	"destdir":            "rootdir",
	"yes-all":            "yes",
	// fetch --repo, search --repository is the global -R here.
	"repo":           "from",
	"output-dir":     "output",
	"explicit":       "manual",
	"retry-attempts": "retry",
	// search --summary: the short description is what the indexes have.
	"summary": "property short_desc",
}

// nearestLong is the long option of flags nearest to name, a word
// mistyped: within two edits, and no more than half the word away, so
// that a short one is not "corrected" into anything. "" when none is.
func nearestLong(flags []flag, name string) string {
	best, bestDist := "", 3
	for _, f := range flags {
		if f.long == "" {
			continue
		}
		if d := distance(name, f.long); d < bestDist && 2*d <= len(name) {
			best, bestDist = f.long, d
		}
	}
	return best
}
