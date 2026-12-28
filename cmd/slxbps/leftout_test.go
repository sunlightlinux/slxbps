package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/settings"
)

// An upgrade that cannot be, because it needs a newer version of a
// package left out of it, says which, and what leaves it out: a list, a
// dry run, a status and the upgrade itself. A dependency that is missing
// for another reason is the tool's to say.
func TestLeftOutIsNeeded(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1", "liba-1.0_1")
	conf := filepath.Join(r, settings.Path)
	os.MkdirAll(filepath.Dir(conf), 0o755)
	os.WriteFile(conf, []byte("exclude=x* [a]\n"), 0o644)
	excl := filepath.Join(t.TempDir(), "excl")
	os.WriteFile(excl, []byte("lib*\n"), 0o644)
	const missing = "MISSING: a>=1.1_1\nMISSING: liba>=2\nERROR: Transaction aborted due to unresolved dependencies.\n"
	slxbps := func(rv int, args ...string) (string, string, int) {
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
		e.run = func(tool string, args []string, w io.Writer) int {
			if tool != "xbps-install" {
				return 0
			}
			switch w := w.(type) {
			case *apart:
				io.WriteString(w.err, missing)
			case *teeErr:
				io.WriteString(w, missing)
				errb.WriteString(missing)
			default:
				errb.WriteString(missing)
			}
			return rv
		}
		got := dispatch(e, append([]string{"-r", r, "-R", "/repo", "-y"}, args...))
		return out.String(), errb.String(), got
	}
	a := "slxbps: a>=1.1_1 is needed for the upgrade, and a is left out of it by exclude=[a] in " + conf + "\n"
	lib := "slxbps: liba>=2 is needed for the upgrade, and liba is left out of it by "
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list-upgrades"}, missing + a},
		{[]string{"-n", "upgrade", "--no-sync"}, missing + a},
		{[]string{"--no-history", "upgrade", "--no-sync"}, missing + a},
		{[]string{"list-upgrades", "--exclude", "liba"}, missing + a + lib + "--exclude liba\n"},
		{[]string{"list-upgrades", "--exclude-from", excl}, missing + a + lib + "--exclude-from, with lib*\n"},
		{[]string{"--no-history", "upgrade", "--no-sync", "a"}, missing},
	} {
		out, stderr, rv := slxbps(19, c.args...)
		if rv != 19 || out != "" || stderr != c.want {
			t.Errorf("%q: status %d, %q\n got %s\nwant %s", c.args, rv, out, stderr, c.want)
		}
	}
	if out, stderr, rv := slxbps(19, "status"); rv != 0 || strings.Count(stderr, a) != 1 || strings.Count(stderr, missing) != 1 || !strings.Contains(out, "\"slxbps list-upgrades\" says why") {
		t.Errorf("status: status %d, %q, %q", rv, stderr, out)
	}
	out, stderr, rv := slxbps(19, "--json", "list-upgrades")
	want := `{"error":"the upgrade needs packages that are left out of it","excluded":[{"by":"exclude=[a] in ` + conf + `","needed":"a\u003e=1.1_1","package":"a"}]}`
	var got any
	json.Unmarshal([]byte(out), &got)
	if rv != 19 || stderr != missing+a || compact(got) != want {
		t.Errorf("json: status %d, %q, %s", rv, stderr, out)
	}
	// Not of a run that did not fail.
	if _, stderr, rv := slxbps(0, "list-upgrades"); rv != 0 || stderr != missing {
		t.Errorf("no failure: status %d, %q", rv, stderr)
	}
}
