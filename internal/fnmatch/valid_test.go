package fnmatch

import "testing"

func TestValid(t *testing.T) {
	for _, p := range []string{"", "*", "a?", "linux6.6", "gtk[+-]", "gtk[-+]", "gtk[]+]", "gtk[!]+]", "[a-c]*", "[!2]", "[^2]", "[[:digit:]]", "[![:digit:]x]", "a]", `\[`, `[\]]`, "[a-a]", "[a-cx-z]", "[a-c-b]", "[a-]", "[-a]", "[]-a]", "[!a-c]"} {
		if !Valid(p) {
			t.Errorf("%q is refused", p)
		}
	}
	for _, p := range []string{"[", "[a", "[]", "[!]", "a[b", `a\`, `[a\`, `[a\]`, "[[:foo:]]", "py*[[:foo:]]", "python[[:digit:]", "[[:digit", "[a][b", "[z-a]", "[9-0]", "a[b-dz-a]"} {
		if Valid(p) {
			t.Errorf("%q is taken", p)
		}
	}
	// What an expression is taken for has something that it matches.
	for p, name := range map[string]string{"gtk[+-]": "gtk-", "gtk[-+]": "gtk+", "gtk[]+]": "gtk+", `[\]]`: "]", "[![:digit:]x]": "a"} {
		if !Match(p, name, 0) {
			t.Errorf("%q does not match %q", p, name)
		}
	}
}
