package main

import (
	"reflect"
	"strings"
	"testing"
)

// update-repo with repositories named fetches their indexes and no
// other's; one that is nowhere stops it before anything is fetched.
func TestUpdateRepoNamed(t *testing.T) {
	r := root(t)
	slx(t, &fake{}, "-r", r, "add-repo", "main", "https://example.org/main")
	slx(t, &fake{}, "-r", r, "add-repo", "extra", "https://example.org/extra")
	slx(t, &fake{}, "-r", r, "add-repo", "off", "https://example.org/off")
	slx(t, &fake{}, "-r", r, "disable-repo", "off")
	x := "xbps-install -r " + r + " "
	for line, want := range map[string]string{
		"update-repo":            x + "-S",
		"update-repo extra":      x + "--repository=https://example.org/extra -i -S",
		"update-repo extra main": x + "--repository=https://example.org/extra --repository=https://example.org/main -i -S",
		// By its URL, and once when it is named twice.
		"ur -f https://example.org/main main": x + "--repository=https://example.org/main -i -S",
		// Disabled: what is said of one whose index is not fetched
		// is not said of it.
		"update-repo off": x + "--repository=https://example.org/off -i -S",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "update-repo", "main", "nosuch"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
		t.Errorf("unknown: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}
