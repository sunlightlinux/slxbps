package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const graphHead = "digraph packages {\n\trankdir=LR;\n\tnode [shape=box, fontname=\"Sans\"];\n"

// graph writes the installed packages, or those named with all they
// need, each once, with an edge for each dependency.
func TestGraph(t *testing.T) {
	r := root(t,
		"app-1.0_1 lib gone",
		"tool-2.0_1 lib",
		"lib-1.2_1 +auto base",
		"base-3_1 +auto lib",
		"other-1_1",
	)
	const (
		app   = "\t\"app-1.0_1\" [style=filled, fillcolor=lightblue];\n"
		base  = "\t\"base-3_1\";\n"
		gone  = "\t\"gone>=0\" [style=dashed];\n"
		lib   = "\t\"lib-1.2_1\";\n"
		other = "\t\"other-1_1\" [style=filled, fillcolor=lightblue];\n"
		tool  = "\t\"tool-2.0_1\" [style=filled, fillcolor=lightblue];\n"

		appEdges  = "\t\"app-1.0_1\" -> \"gone>=0\";\n\t\"app-1.0_1\" -> \"lib-1.2_1\";\n"
		baseEdges = "\t\"base-3_1\" -> \"lib-1.2_1\";\n"
		libEdges  = "\t\"lib-1.2_1\" -> \"base-3_1\";\n"
		toolEdges = "\t\"tool-2.0_1\" -> \"lib-1.2_1\";\n"
	)
	for _, c := range []struct{ line, want string }{
		{"graph", app + base + gone + lib + other + tool + appEdges + baseEdges + libEdges + toolEdges},
		{"graph tool", base + lib + tool + baseEdges + libEdges + toolEdges},
		{"graph tool other tool", base + lib + other + tool + baseEdges + libEdges + toolEdges},
		{"graph --reverse lib", app + base + lib + tool + "\t\"app-1.0_1\" -> \"lib-1.2_1\";\n" + baseEdges + libEdges + toolEdges},
	} {
		out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if want := graphHead + c.want + "}\n"; rv != 0 || stderr != "" || out != want {
			t.Errorf("%s: status %d, %q\n%s\nnot\n%s", c.line, rv, stderr, out, want)
		}
	}

	file := filepath.Join(t.TempDir(), "g.dot")
	out, _, rv := slx(t, &fake{}, "-r", r, "graph", "-o", file, "other")
	if b, _ := os.ReadFile(file); rv != 0 || out != "" || string(b) != graphHead+other+"}\n" {
		t.Errorf("-o: status %d, %q, the file has\n%s", rv, out, b)
	}
	// A package that is nowhere: said, and no file written over.
	_, stderr, rv := slx(t, &fake{}, "-r", r, "graph", "-o", file, "other", "nothing")
	if b, _ := os.ReadFile(file); rv != 2 || !strings.Contains(stderr, "no package nothing, installed or in the repositories") || string(b) != graphHead+other+"}\n" {
		t.Errorf("nothing: status %d, %q, the file has\n%s", rv, stderr, b)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "graph", "-o", filepath.Join(r, "no", "g.dot"), "other"); rv != exitFailure || !strings.Contains(stderr, "no such file") {
		t.Errorf("a file that cannot be made: status %d, %q", rv, stderr)
	}
	// Written over as a new file; what is no regular file is not, nor
	// what a link leads to.
	os.Remove(file)
	os.WriteFile(file, []byte("old"), 0o600)
	same := filepath.Join(filepath.Dir(file), "same")
	os.Link(file, same)
	slx(t, &fake{}, "-r", r, "graph", "-o", file, "other")
	b, _ := os.ReadFile(file)
	old, _ := os.ReadFile(same)
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 || string(b) != graphHead+other+"}\n" || string(old) != "old" {
		t.Errorf("over a file: %v, the file has\n%s\nand the old one\n%s", err, b, old)
	}
	link := filepath.Join(filepath.Dir(file), "link")
	os.Symlink(same, link)
	for _, to := range []string{link, "/dev/null", filepath.Dir(file)} {
		_, stderr, rv := slx(t, &fake{}, "-r", r, "graph", "-o", to, "other")
		old, _ := os.ReadFile(same)
		if rv != exitFailure || !strings.Contains(stderr, to+" is not a regular file") || string(old) != "old" {
			t.Errorf("-o %s: status %d, %q, the file has %q", to, rv, stderr, old)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".new-*")); len(left) != 0 {
		t.Errorf("left: %q", left)
	}
	for _, line := range []string{"graph --available", "graph --reverse", "-n graph -o x other", "graph ./other-1_1.noarch.xbps"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != exitUsage || stderr == "" {
			t.Errorf("%s: status %d, %q", line, rv, stderr)
		}
	}
}

// Of the repositories: a package not installed, or with --available;
// what it needs is what the repositories have for it.
func TestGraphAvailable(t *testing.T) {
	r := root(t, "lib-1.2_1")
	repo := filepath.Join(t.TempDir(), "repo")
	fixtureDepends = map[string][]string{"new-1_1": {"lib>=0", "virt>=0"}, "odd-1_1": {"a\"b\n"}}
	fixtureProvides = map[string][]string{"prov-1_1": {"virt-0_1"}}
	defer func() { fixtureDepends, fixtureProvides = nil, nil }()
	writeRepo(t, repo, "new-1_1", "lib-2_1", "prov-1_1", "odd-1_1")
	out, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "graph", "new")
	want := graphHead + "\t\"lib-2_1\";\n\t\"new-1_1\";\n\t\"prov-1_1\";\n\t\"new-1_1\" -> \"lib-2_1\";\n\t\"new-1_1\" -> \"prov-1_1\";\n}\n"
	if rv != 0 || stderr != "" || out != want {
		t.Errorf("status %d, %q\n%s\nnot\n%s", rv, stderr, out, want)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "-R", repo, "graph", "-a", "lib"); out != graphHead+"\t\"lib-2_1\";\n}\n" {
		t.Errorf("-a lib:\n%s", out)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "-R", repo, "graph", "--reverse", "-a", "lib"); !strings.Contains(out, "\t\"new-1_1\" -> \"lib-2_1\";\n") {
		t.Errorf("--reverse -a lib:\n%s", out)
	}
	// What an index says ends no name and no line of the graph.
	if out, _, _ := slx(t, &fake{}, "-r", r, "-R", repo, "graph", "odd"); !strings.Contains(out, "\t\"odd-1_1\" -> \"a\\\"b?\";\n") {
		t.Errorf("odd:\n%s", out)
	}
}
