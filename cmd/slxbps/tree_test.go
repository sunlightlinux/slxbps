package main

import (
	"strings"
	"testing"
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
