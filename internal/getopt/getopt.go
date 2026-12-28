// Package getopt implements GNU getopt_long(3) as the xbps tools use
// it. Go's flag package cannot stand in: the tools accept options after
// operands, bundled short options ("-Rs"), attached arguments
// ("-r/root", "--rootdir=/root") and unambiguous abbreviations of long
// options ("--repo=..."), and print glibc's diagnostics. Scripts written
// against the C tools depend on all of it.
package getopt

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Option describes one long option, like struct option.
type Option struct {
	Name   string
	HasArg bool
	// OptArg is optional_argument: the option takes an argument only
	// as "--name=value", never from the next word.
	OptArg bool
	Val    int
}

// Parser walks an argument vector.
type Parser struct {
	prog  string
	args  []string
	short string
	long  []Option

	idx      int    // next argument to look at
	cluster  string // rest of a "-abc" cluster being consumed
	operands []string
	done     bool
	posix    bool

	// Err receives diagnostics; os.Stderr by default.
	Err io.Writer
}

// New returns a parser for argv (argv[0] is the program name), with a
// getopt(3) short-option string and a long-option table.
func New(argv []string, short string, long []Option) *Parser {
	p := &Parser{short: short, long: long, Err: os.Stderr}
	if len(argv) > 0 {
		p.prog = argv[0]
		p.args = argv[1:]
	}
	// A leading '+' or POSIXLY_CORRECT stops at the first operand.
	if strings.HasPrefix(p.short, "+") {
		p.posix = true
		p.short = p.short[1:]
	} else if _, ok := os.LookupEnv("POSIXLY_CORRECT"); ok {
		p.posix = true
	}
	return p
}

// Args returns the operands: every non-option argument, in order.
// Valid once Next has returned -1.
func (p *Parser) Args() []string { return p.operands }

func (p *Parser) errf(format string, a ...any) {
	fmt.Fprintf(p.Err, "%s: "+format+"\n", append([]any{p.prog}, a...)...)
}

// Next returns the next option: its short letter or long Val, with its
// argument if it takes one. It returns '?' after printing a diagnostic
// for a bad option, and -1 when the options are exhausted.
func (p *Parser) Next() (int, string) {
	if p.cluster != "" {
		return p.nextShort()
	}
	for !p.done && p.idx < len(p.args) {
		a := p.args[p.idx]
		switch {
		case a == "--":
			p.idx++
			p.operands = append(p.operands, p.args[p.idx:]...)
			p.idx = len(p.args)
			p.done = true
		case strings.HasPrefix(a, "--"):
			p.idx++
			return p.nextLong(a[2:])
		case len(a) > 1 && a[0] == '-':
			p.idx++
			p.cluster = a[1:]
			return p.nextShort()
		default:
			if p.posix {
				p.operands = append(p.operands, p.args[p.idx:]...)
				p.idx = len(p.args)
				p.done = true
				break
			}
			p.operands = append(p.operands, a)
			p.idx++
		}
	}
	return -1, ""
}

func (p *Parser) nextShort() (int, string) {
	c := p.cluster[0]
	p.cluster = p.cluster[1:]
	i := strings.IndexByte(p.short, c)
	if c == ':' || i < 0 {
		p.errf("invalid option -- '%s'", []byte{c})
		return '?', ""
	}
	if i+1 >= len(p.short) || p.short[i+1] != ':' {
		return int(c), ""
	}
	// Takes an argument: the rest of the cluster, or the next word.
	if p.cluster != "" {
		arg := p.cluster
		p.cluster = ""
		return int(c), arg
	}
	if p.idx >= len(p.args) {
		p.errf("option requires an argument -- '%s'", []byte{c})
		return '?', ""
	}
	arg := p.args[p.idx]
	p.idx++
	return int(c), arg
}

func (p *Parser) nextLong(s string) (int, string) {
	name, val, hasVal := strings.Cut(s, "=")
	var match *Option
	var cands []string
	exact := false
	for i := range p.long {
		o := &p.long[i]
		if o.Name == name {
			match, exact = o, true
			break
		}
		if strings.HasPrefix(o.Name, name) {
			// Two abbreviations of options that behave the same
			// are not ambiguous.
			if match == nil || match.HasArg != o.HasArg || match.Val != o.Val {
				cands = append(cands, o.Name)
			}
			if match == nil {
				match = o
			}
		}
	}
	if match == nil {
		p.errf("unrecognized option '--%s'", s)
		return '?', ""
	}
	if !exact && len(cands) > 1 {
		var b strings.Builder
		for _, c := range cands {
			b.WriteString(" '--" + c + "'")
		}
		p.errf("option '--%s' is ambiguous; possibilities:%s", s, b.String())
		return '?', ""
	}
	if match.OptArg {
		return match.Val, val
	}
	if !match.HasArg {
		if hasVal {
			p.errf("option '--%s' doesn't allow an argument", match.Name)
			return '?', ""
		}
		return match.Val, ""
	}
	if hasVal {
		return match.Val, val
	}
	if p.idx >= len(p.args) {
		p.errf("option '--%s' requires an argument", match.Name)
		return '?', ""
	}
	arg := p.args[p.idx]
	p.idx++
	return match.Val, arg
}
