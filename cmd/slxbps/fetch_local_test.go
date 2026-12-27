package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// localRepo is a repository of a directory with a package file of each
// of pkgvers, the sums of its index those of the files.
func localRepo(t *testing.T, pkgvers ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	os.Mkdir(dir, 0o755)
	sums := map[string]string{}
	for _, p := range pkgvers {
		sum, err := xbps.FileSHA256(binpkg(t, filepath.Join(dir, p+".noarch.xbps"), p, "noarch"))
		if err != nil {
			t.Fatal(err)
		}
		sums[p] = sum
	}
	writeRepoSums(t, dir, sums)
	return dir
}

// fetch brings the packages of a local repository too, which XBPS uses
// where they are, with their signatures where they have one; not a
// file that is not what the index has.
func TestFetchFromLocalRepository(t *testing.T) {
	repo := localRepo(t, "a-1.0_1", "b-2.0_1")
	os.WriteFile(filepath.Join(repo, "b-2.0_1.noarch.xbps.sig2"), []byte("signature"), 0o644)
	r := root(t)
	dir := filepath.Join(t.TempDir(), "out")
	tool := "xbps-install -r " + r + " -c " + dir + " --repository=" + repo + " -i -y -D -- a"
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{strings.Replace(tool, "xbps-install ", "xbps-install -n ", 1): {out: "b-2.0_1 install noarch " + repo + " 1 1\na-1.0_1 install noarch " + repo + " 1 1\nfar-1.0_1 install noarch https://example.org/r 1 1\n"}}}
	fetch := func() (string, string, int) {
		return slx(t, f, "-r", r, "-R", repo, "--ignore-conf-repos", "fetch", "-o", dir, "a")
	}
	left := func() string {
		ents, _ := os.ReadDir(dir)
		var names []string
		for _, de := range ents {
			names = append(names, de.Name())
		}
		return strings.Join(names, " ")
	}
	all := "a-1.0_1.noarch.xbps b-2.0_1.noarch.xbps b-2.0_1.noarch.xbps.sig2"
	out, stderr, rv := fetch()
	if rv != 0 || stderr != "" || left() != all || !strings.Contains(out, "copied: b-2.0_1.noarch.xbps ("+repo+")\ncopied: a-1.0_1.noarch.xbps ("+repo+")\n") {
		t.Fatalf("status %d, %q, %q, in the directory: %s", rv, out, stderr, left())
	}
	want, _ := os.ReadFile(filepath.Join(repo, "a-1.0_1.noarch.xbps"))
	if got, _ := os.ReadFile(filepath.Join(dir, "a-1.0_1.noarch.xbps")); string(got) != string(want) {
		t.Error("the copy is not the package")
	}
	if out, _, rv := fetch(); rv != 0 || strings.Count(out, "already there: ") != 2 || strings.Contains(out, "copied") {
		t.Errorf("again: status %d, %q", rv, out)
	}

	// Into the repository itself there is nothing to copy.
	dir = repo
	before := left()
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-install -n -r " + r + " -c " + repo + " --repository=" + repo + " -i -y -D -- a": {out: "a-1.0_1 install noarch " + repo + " 1 1\n"}}}
	if out, _, rv := fetch(); rv != 0 || !strings.Contains(out, "already there: a-1.0_1") || left() != before {
		t.Errorf("into the repository: status %d, %q, left %s", rv, out, left())
	}

	// A file that is another than the index says is not copied.
	dir = filepath.Join(t.TempDir(), "out2")
	os.WriteFile(filepath.Join(repo, "a-1.0_1.noarch.xbps"), []byte("another"), 0o644)
	f.answers["xbps-install -n -r "+r+" -c "+dir+" --repository="+repo+" -i -y -D -- a"] = struct {
		out string
		rv  int
	}{out: "a-1.0_1 install noarch " + repo + " 1 1\n"}
	if _, stderr, rv := fetch(); rv != exitFailure || !strings.Contains(stderr, "a-1.0_1.noarch.xbps is not the file its repository's index has") || left() != "" {
		t.Errorf("another file: status %d, %q, left %q", rv, stderr, left())
	}
}

// fetch --from given several times asks those repositories, in the
// order given, and one named twice once.
func TestFetchFromSeveral(t *testing.T) {
	r := root(t)
	for _, n := range []string{"one", "two", "three"} {
		slx(t, &fake{}, "-r", r, "add-repo", n, "https://example.org/"+n)
	}
	f := &fake{}
	_, stderr, rv := slx(t, f, "-r", r, "fetch", "-o", "/dl", "--from", "three", "--from=one", "--from", "https://example.org/three", "foo")
	want := "xbps-install -r " + r + " -c /dl --repository=https://example.org/three --repository=https://example.org/one -i -y -D -- foo"
	if rv != 0 || stderr != "" || len(f.calls) != 1 || f.calls[0] != want {
		t.Errorf("status %d, %q, ran %q\nwant %q", rv, stderr, f.calls, want)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "fetch", "--from", "one", "--from", "nosuch", "foo"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
		t.Errorf("one not there: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}
