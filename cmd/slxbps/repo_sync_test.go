package main

import (
	"reflect"
	"strings"
	"testing"
)

// add-repo --sync fetches the index of the one added, and of no other;
// without it nothing is fetched.
func TestAddRepoSync(t *testing.T) {
	r := root(t)
	slx(t, &fake{}, "-r", r, "add-repo", "main", "https://example.org/main")
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "add-repo", "-S", "extra", "https://example.org/extra")
	want := []string{"xbps-install -r " + r + " --repository=https://example.org/extra -i -S"}
	if rv != 0 || !reflect.DeepEqual(f.calls, want) || !strings.Contains(out, "added: extra (https://example.org/extra)") {
		t.Errorf("status %d, ran %q, %q %q", rv, f.calls, out, stderr)
	}
	f = &fake{}
	if _, _, rv := slx(t, f, "-r", r, "add-repo", "other", "https://example.org/other"); rv != 0 || len(f.calls) != 0 {
		t.Errorf("without --sync: status %d, ran %q", rv, f.calls)
	}
	// The fetch fails: the repository stays added, and the status is the tool's.
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{"xbps-install -r " + r + " --repository=https://example.org/bad -i -S": {rv: 16}}}
	if _, _, rv := slx(t, f, "-r", r, "add-repo", "--sync", "bad", "https://example.org/bad"); rv != 16 {
		t.Errorf("failed fetch: status %d, ran %q", rv, f.calls)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "list-repo"); !strings.Contains(out, "bad") {
		t.Errorf("list-repo %q", out)
	}
}
