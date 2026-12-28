package ere

import "testing"

// FuzzCompile: no pattern makes a program of more than maxInst, and one
// that compiles matches without a panic, the same each time it is asked.
func FuzzCompile(f *testing.F) {
	for _, s := range []string{`a**`, `^a{2,}b`, `[[:alpha:]]+$`, `(a|b)*abb`, `\bfoo\b`, `[^]a-z]`, `a{,}`, `()*`, `x(|y){3}`, `((a{255}){255}){255}`, `[[=a=]-z]`, `\1`} {
		f.Add(s, "foo abb aab_1 A-z")
	}
	f.Fuzz(func(t *testing.T, p, s string) {
		// Longer ones say no more, and a match costs the product.
		if len(p) > 200 || len(s) > 200 {
			return
		}
		re, err := Compile(p)
		if err != nil {
			return
		}
		if len(re.prog) > maxInst {
			t.Fatalf("%q: %d instructions", p, len(re.prog))
		}
		if len(re.prog) > 1<<14 {
			return
		}
		if re.MatchString(s) != re.MatchString(s) {
			t.Fatalf("%q does not say the same of %q twice", p, s)
		}
	})
}
