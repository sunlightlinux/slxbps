package fnmatch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The results are those of glob(3) of glibc in the C locale.
func TestGlob(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.conf", "B.conf", ".h.conf", "x[1].conf", "x1.conf", `s\t.conf`, "sub/a.conf", "sub/.h", "sub2/b.conf"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("nosuch", dir+"/dead.conf"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ pat, want string }{
		{"*.conf", `B.conf a.conf dead.conf s\t.conf x1.conf x[1].conf`},
		{".*.conf", ".h.conf"},
		{"?h.conf", ""},
		{"[.]h.conf", ""},
		{"x[1].conf", "x1.conf"},
		{`x\[1].conf`, "x[1].conf"},
		{"x[1", ""},
		{"x[1*", "x[1].conf"},
		{`s\t.conf`, ""},
		{`s\\t.conf`, `s\t.conf`},
		{"dead.conf", "dead.conf"},
		{"nosuch", ""},
		{"nosuch/*", ""},
		{"sub/*", "sub/a.conf"},
		{"sub/.*", "sub/. sub/.. sub/.h"},
		{"sub//a.conf", "sub//a.conf"},
		{"*/*.conf", "sub/a.conf sub2/b.conf"},
		{"*//a.conf", "sub//a.conf"},
		{"sub*/", "sub/ sub2/"},
		{"sub//", "sub/"},
		{"a.conf/", "a.conf"},
		{"[ad]*/", ""},
		{"./a.conf", "./a.conf"},
	} {
		var got []string
		for _, p := range Glob(dir + "/" + c.pat) {
			got = append(got, strings.TrimPrefix(p, dir+"/"))
		}
		if want := strings.Fields(c.want); !slices.Equal(got, want) {
			t.Errorf("Glob(%q) = %q, want %q", c.pat, got, want)
		}
	}
	if got := Glob("///"); !slices.Equal(got, []string{"//"}) {
		t.Errorf("Glob(///) = %q", got)
	}
}
