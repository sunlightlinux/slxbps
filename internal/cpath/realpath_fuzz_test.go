package cpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzRealpath: in a tree with links, to "..", to one another and to
// nothing, a name that is resolved is absolute, has no ".", ".." or
// link in it, and is the file that the kernel finds by the name given.
// tree is three bytes a link: where, its name, what it points to.
func FuzzRealpath(f *testing.F) {
	f.Add([]byte{0, 0, 1, 0, 1, 0}, "l/m/d/../a")
	f.Add([]byte{1, 0, 4, 0, 1, 2}, "d/l/../../m//./f")
	f.Add([]byte{0, 0, 3}, "l/f/")
	f.Fuzz(func(t *testing.T, tree []byte, name string) {
		if len(tree) > 24 || len(name) > 100 || strings.ContainsRune(name, 0) {
			return
		}
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Skip(err)
		}
		if err := os.Mkdir(root+"/d", 0o755); err != nil {
			t.Skip(err)
		}
		os.WriteFile(root+"/f", nil, 0o644)
		os.WriteFile(root+"/d/a", nil, 0o644)
		to := []string{"d", "m", "l", "..", "../d", "f", "d/a", root, root + "/l", "nothing", ".", "d/../l/.."}
		for i := 0; i+2 < len(tree); i += 3 {
			in := []string{root, root + "/d"}[tree[i]%2]
			os.Symlink(to[int(tree[i+2])%len(to)], in+"/"+[]string{"l", "m", "a"}[tree[i+1]%3])
		}
		// Only names within the tree: what is above it is not ours.
		p := root + "/" + name
		got, err := Realpath(p)
		if err != nil {
			return
		}
		if !filepath.IsAbs(got) || filepath.Clean(got) != got {
			t.Fatalf("%q: %q", name, got)
		}
		for d := got; d != "/"; d = filepath.Dir(d) {
			if st, err := os.Lstat(d); err != nil || st.Mode()&os.ModeSymlink != 0 {
				t.Fatalf("%q: %q has a link or nothing at %q: %v", name, got, d, err)
			}
		}
		a, aerr := os.Stat(got)
		b, berr := os.Stat(p)
		if aerr != nil || berr != nil || !os.SameFile(a, b) {
			t.Fatalf("%q: %q is not what the name finds: %v, %v", name, got, aerr, berr)
		}
	})
}
