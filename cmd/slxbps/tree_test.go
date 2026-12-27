package main

import (
	"bytes"
	"io"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func TestDepTree(t *testing.T) {
	// app needs lib and tool; tool needs lib (again) and a cycle back
	// through c to tool; gone is nowhere.
	pkgs := map[string][]string{
		"app-1_1":  {"lib>=1", "tool>=0", "gone>=2"},
		"lib-1_1":  nil,
		"tool-1_1": {"lib>=0", "c>=0"},
		"c-1_1":    {"tool>=0"},
	}
	lookup := func(p string) (string, []string) {
		name := p
		if i := strings.IndexAny(p, "<>="); i >= 0 {
			name = p[:i]
		}
		for pv, deps := range pkgs {
			if strings.HasPrefix(pv, name+"-") {
				return pv, deps
			}
		}
		return "", nil
	}
	got := strings.Join(renderTree(depTree("app", lookup)), "\n")
	want := `app-1_1
├── lib-1_1
├── tool-1_1
│   ├── lib-1_1 (above)
│   └── c-1_1
│       └── tool-1_1 (a cycle: it needs what needs it)
└── gone>=2 (nothing satisfies it)`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if n := depTree("nothing", lookup); !n.Missing {
		t.Errorf("nothing: %+v", n)
	}
}

// A package of a tree is looked up once, but what the library says of a
// dependency it cannot read is said each time it comes.
func TestDepTreeAsksOnce(t *testing.T) {
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	var said bytes.Buffer
	xbps.Stderr = &said
	asked := map[string]int{}
	depTree("app", onceEach(func(p string) (string, []string) {
		asked[p]++
		switch p {
		case "app":
			return "app-1_1", []string{"lib", "tool", "bad"}
		case "tool":
			return "tool-1_1", []string{"lib", "bad"}
		case "bad":
			xbps.Errorf("invalid pkgpattern: %s\n", p)
			return "", nil
		}
		return p + "-1_1", nil
	}))
	if want := map[string]int{"app": 1, "lib": 1, "tool": 1, "bad": 2}; !maps.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	if want := strings.Repeat("ERROR: invalid pkgpattern: bad\n", 2); said.String() != want || xbps.Stderr != &said {
		t.Errorf("said %q, want %q", said.String(), want)
	}
}

// depends --tree reads the package database: the installed package, its
// dependencies by their patterns, each once.
func TestDependsTree(t *testing.T) {
	r := root(t, "app-1_1 lib tool", "lib-1_1", "tool-1_1 lib")
	f := &fake{}
	out, _, rv := slx(t, f, "-r", r, "depends", "--tree", "app")
	want := "app-1_1\n├── lib-1_1\n└── tool-1_1\n    └── lib-1_1 (above)\n"
	if rv != 0 || out != want || len(f.calls) != 0 {
		t.Errorf("status %d, ran %q\n%s", rv, f.calls, out)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "depends", "-t", "nothing"); rv != 2 || !strings.Contains(stderr, "no package nothing") {
		t.Errorf("nothing: status %d, %q", rv, stderr)
	}
	for _, bad := range [][]string{{"--full"}, {"--graph"}} {
		args := append([]string{"-r", r, "depends", "-t", "app"}, bad...)
		if _, _, rv := slx(t, &fake{}, args...); rv != exitUsage {
			t.Errorf("%q: status %d", bad, rv)
		}
	}
	if _, _, rv := slx(t, &fake{}, "-r", r, "--json", "depends", "-t", "app"); rv != exitUsage {
		t.Errorf("--json: status %d", rv)
	}
}

// rdepends --tree: what depends on the package, and on those; from the
// package database, or from the indexes.
func TestRdependsTree(t *testing.T) {
	r := root(t, "app-1_1 lib>=0 tool>=0", "lib-1_1", "tool-1_1 lib>=0", "other-1_1")
	f := &fake{}
	out, _, rv := slx(t, f, "-r", r, "rdepends", "--tree", "lib")
	if want := "lib-1_1\n├── app-1_1\n└── tool-1_1\n    └── app-1_1 (above)\n"; rv != 0 || out != want || len(f.calls) != 0 {
		t.Errorf("installed: status %d, ran %q\n%s", rv, f.calls, out)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "rdepends", "-t", "other"); out != "other-1_1\n" {
		t.Errorf("nothing depends on it: %q", out)
	}

	// The indexes: two repositories with the same versions, a virtual
	// package, a dependency by a glob whose name is not the package's.
	fixtureDepends = map[string][]string{
		"app-2_1":  {"lib>=2", "tool>=0"},
		"tool-2_1": {"li*"},
		"old-1_1":  {"lib<2"},
		"web-1_1":  {"httpd>=0"},
		"cli-1_1":  {"tool>=0"},
		"raw-1_1":  {"plain"}, // what lib provides, not as a pkgver
	}
	fixtureProvides = map[string][]string{"lib-2_1": {"httpd-1_1", "plain"}}
	defer func() { fixtureDepends, fixtureProvides = nil, nil }()
	repo1, repo2 := filepath.Join(t.TempDir(), "r1"), filepath.Join(t.TempDir(), "r2")
	writeRepo(t, repo1, "lib-2_1", "app-2_1", "tool-2_1")
	writeRepo(t, repo2, "lib-2_1", "app-2_1", "tool-2_1", "old-1_1", "web-1_1", "cli-1_1", "raw-1_1")
	out, _, rv = slx(t, &fake{}, "-r", r, "-R", repo1, "-R", repo2, "rdepends", "-t", "-a", "lib")
	want := "lib-2_1\n├── app-2_1\n├── raw-1_1\n├── tool-2_1\n│   ├── app-2_1 (above)\n│   └── cli-1_1\n└── web-1_1\n"
	if rv != 0 || out != want {
		t.Errorf("available: status %d\n%s\nwant\n%s", rv, out, want)
	}
	// By the virtual package: what depends on that only.
	if out, _, _ := slx(t, &fake{}, "-r", r, "-R", repo1, "-R", repo2, "rdepends", "-t", "-a", "httpd"); out != "lib-2_1\n└── web-1_1\n" {
		t.Errorf("virtual: %q", out)
	}
	// By a pattern of it: as upstream, the provider and all that
	// depends on what it provides.
	if out, _, _ := slx(t, &fake{}, "-r", r, "-R", repo1, "-R", repo2, "rdepends", "-t", "-a", "httpd>=0"); !strings.HasPrefix(out, "lib-2_1\n├── app-2_1\n") || !strings.Contains(out, "web-1_1") {
		t.Errorf("virtual pattern: %q", out)
	}
	if _, _, rv := slx(t, &fake{}, "-r", r, "--json", "rdepends", "-t", "lib"); rv != exitUsage {
		t.Errorf("--json: status %d", rv)
	}
}
