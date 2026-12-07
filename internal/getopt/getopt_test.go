package getopt

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

var long = []Option{
	{Name: "rootdir", HasArg: true, Val: 'r'},
	{Name: "regex", Val: 1000},
	{Name: "repository", HasArg: true, Val: 1001},
	{Name: "verbose", Val: 'v'},
}

func parse(t *testing.T, args ...string) (opts string, operands []string, stderr string) {
	t.Helper()
	t.Setenv("POSIXLY_CORRECT", "")
	var buf bytes.Buffer
	p := New(append([]string{"prog"}, args...), "r:vx", long)
	p.posix = false
	p.Err = &buf
	var got []string
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		if c < 256 {
			got = append(got, fmt.Sprintf("%c=%s", c, arg))
		} else {
			got = append(got, fmt.Sprintf("%d=%s", c, arg))
		}
	}
	return strings.Join(got, " "), p.Args(), buf.String()
}

func TestGetopt(t *testing.T) {
	for _, c := range []struct {
		args     []string
		opts     string
		operands string
		err      string
	}{
		{[]string{"-v", "a", "b"}, "v=", "a b", ""},
		{[]string{"a", "-v", "b"}, "v=", "a b", ""}, // options after operands
		{[]string{"-vx"}, "v= x=", "", ""},
		{[]string{"-vr/root", "a"}, "v= r=/root", "a", ""},
		{[]string{"-r", "/root"}, "r=/root", "", ""},
		{[]string{"--rootdir=/root"}, "r=/root", "", ""},
		{[]string{"--rootdir", "/root"}, "r=/root", "", ""},
		{[]string{"--root=/r"}, "r=/r", "", ""},  // unambiguous abbreviation
		{[]string{"--rege"}, "1000=", "", ""},
		{[]string{"--", "-v"}, "", "-v", ""},
		{[]string{"a", "--", "-v", "b"}, "", "a -v b", ""},
		{[]string{"-"}, "", "-", ""},
		{[]string{"-z"}, "?=", "", "prog: invalid option -- 'z'\n"},
		{[]string{"-r"}, "?=", "", "prog: option requires an argument -- 'r'\n"},
		{[]string{"--nope"}, "?=", "", "prog: unrecognized option '--nope'\n"},
		{[]string{"--rootdir"}, "?=", "", "prog: option '--rootdir' requires an argument\n"},
		{[]string{"--verbose=1"}, "?=", "", "prog: option '--verbose' doesn't allow an argument\n"},
		{[]string{"--re"}, "?=", "", "prog: option '--re' is ambiguous; possibilities: '--regex' '--repository'\n"},
	} {
		opts, operands, stderr := parse(t, c.args...)
		if opts != c.opts || strings.Join(operands, " ") != c.operands || stderr != c.err {
			t.Errorf("%q: opts %q operands %q stderr %q; want %q %q %q",
				c.args, opts, operands, stderr, c.opts, c.operands, c.err)
		}
	}
}
