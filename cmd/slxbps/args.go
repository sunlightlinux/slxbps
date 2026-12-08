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
	var b strings.Builder
	for i, f := range flags {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, left[i], f.help)
	}
	return b.String()
}
