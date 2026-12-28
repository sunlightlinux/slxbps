package ere

import "testing"

// What xbps-query 0.60.7 (glibc 2.41) says of these patterns with
// "--regex -s PATTERN -p maintainer", for a package with each of the
// texts: the letters of those it finds, or its error.
func TestAsGlibc(t *testing.T) {
	texts := []string{
		`a`, `ab`, `aab`, `abab`, `b`, `z`, `Z_1`,
		`foo bar`, `foobar`, `a{2}`, `a.b`, `a\b`, `d`, `n`,
		`x-y`, `]`, `-`, `libGL.so.1`, `é`, `A)`, `1 2`,
	}
	const all = "abcdefghijklmnopqrstu"
	for _, tt := range []struct{ pattern, match, err string }{
		{`a**`, all, ""},
		{`a|`, all, ""},
		{`|b`, all, ""},
		{`()`, all, ""},
		{`(|x)y`, "o", ""},
		{`a+?$`, all, ""},
		{`^*`, "", "Invalid preceding regular expression"},
		{`^+a`, "", "Invalid preceding regular expression"},
		{`(*a)`, "", "Invalid preceding regular expression"},
		{`a|*b`, "", "Invalid preceding regular expression"},
		{`{1}`, "", "Invalid preceding regular expression"},
		{`a{`, "", "Unmatched \\{"},
		{`a{1`, "", "Unmatched \\{"},
		{`a{1,`, "", "Unmatched \\{"},
		{`a{}`, "", "Invalid content of \\{\\}"},
		{`a{,2}b`, "bcdehiklr", ""},
		{`^a{2,}b`, "c", ""},
		{`a{2,1}`, "", "Invalid content of \\{\\}"},
		{`a{1a}`, "", "Invalid content of \\{\\}"},
		{`a{1,2,3}`, "", "Invalid content of \\{\\}"},
		{`a{0}$`, all, ""},
		{`a{32768}`, "", "Regular expression too big"},
		{`a\{2}`, "j", ""},
		{`a}`, "", ""},
		{`A)`, "t", ""},
		{`(a`, "", "Unmatched ( or \\("},
		{`[a`, "", "Unmatched [, [^, [:, [., or [="},
		{`[`, "", "Invalid regular expression"},
		{`[^`, "", "Invalid regular expression"},
		{`[]`, "", "Unmatched [, [^, [:, [., or [="},
		{`[]]`, "p", ""},
		{`[^]]$`, "abcdefghijklmnoqrstu", ""},
		{`[a-]$`, "aq", ""},
		{`[Z-a]`, "", "Invalid range end"},
		{`[_-a]`, "", "Invalid range end"},
		{`[a-c-e]`, "", "Invalid range end"},
		{`[[:foo:]]`, "", "Invalid character class name"},
		{`[[:alpha:`, "", "Unmatched [, [^, [:, [., or [="},
		{`[[:digit:]-z]`, "", "Invalid range end"},
		{`[[:UPPER:]]`, "", "Invalid character class name"},
		{`[[:upper:]]`, "abcdefghijklmnort", ""},
		{`[[.a.]]b`, "bcd", ""},
		{`[[=z=]]`, "fg", ""},
		{`[[.ab.]]`, "", "Invalid collation character"},
		{`[[.hyphen.]]`, "", "Invalid collation character"},
		{`[+-[.-.]]`, "oq", ""},
		{`[a\]b`, "bcdl", ""},
		{`[\.]`, "klr", ""},
		{`\`, "", "Trailing backslash"},
		{`a\`, "", "Trailing backslash"},
		{`\d`, "", ""},
		{`\D`, "m", ""},
		{`\n`, "", ""},
		{`\Z`, "fg", ""},
		{`\z`, "", ""},
		{`\w\W\w`, "hjkloru", ""},
		{`\s`, "hu", ""},
		{`^\S+$`, "abcdefgijklmnopqrst", ""},
		{`\<b`, "ehkl", ""},
		{`\<bar\>`, "h", ""},
		{`\bfoo\b`, "h", ""},
		{`o\Bb`, "i", ""},
		{"\\`a\\'", "a", ""},
		{`a^`, "", ""},
		{`$`, all, ""},
		{`.`, all, ""},
		{`^..$`, "bst", ""},
		{`a.b`, "ckl", ""},
		{`a\.b`, "k", ""},
		{`\1`, "", "Invalid back reference"},
		{`(a)\2`, "", "Invalid back reference"},
		{`(?i)a`, "", "Invalid preceding regular expression"},
		{`(?:a)`, "", "Invalid preceding regular expression"},
		{`(ab){2}`, "d", ""},
		{`(a|b){3}`, "cd", ""},
		{`x\-y`, "o", ""},
		{`gl\.SO`, "r", ""},
	} {
		re, err := Compile(tt.pattern)
		if err != nil || tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("%q: error %v, want %q", tt.pattern, err, tt.err)
			}
			continue
		}
		got := ""
		for i, s := range texts {
			if re.MatchString(s) {
				got += string(rune('a' + i))
			}
		}
		if got != tt.match {
			t.Errorf("%q matches %q, want %q", tt.pattern, got, tt.match)
		}
	}
}

func TestBackref(t *testing.T) {
	if _, err := Compile(`(a)\1`); err != ErrBackref {
		t.Errorf("error %v", err)
	}
}

// A pattern that would need more memory than it may have, and one that
// keeps a matcher that goes back busy for ever.
func TestSize(t *testing.T) {
	if _, err := Compile(`(((a{99}){99}){99}){99}`); err != errSpace {
		t.Errorf("error %v", err)
	}
	re, err := Compile(`((a*)*)*b`)
	if err != nil {
		t.Fatal(err)
	}
	s := make([]byte, 1<<16)
	for i := range s {
		s[i] = 'a'
	}
	if re.MatchString(string(s)) {
		t.Error("a match")
	}
}
