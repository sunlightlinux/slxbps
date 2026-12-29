package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// managerRoot is a root whose package manager is slxbps, which provides
// xbps.
func managerRoot(t *testing.T, pkgs ...string) string {
	t.Helper()
	r := root(t, append([]string{"slxbps-1.0_1"}, pkgs...)...)
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	const pkgver = "<key>pkgver</key><string>slxbps-1.0_1</string>"
	s := strings.Replace(string(b), pkgver, pkgver+"<key>pkgname</key><string>slxbps</string><key>provides</key><array><string>xbps-0.60.7_1</string></array>", 1)
	if err := os.WriteFile(db, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestManager(t *testing.T) {
	for _, c := range []struct{ root, want string }{
		{root(t, "a-1.0_1"), ""},
		{root(t, "xbps-0.59_1", "a-1.0_1"), "xbps"},
		{managerRoot(t, "a-1.0_1"), "slxbps"},
	} {
		if got := (&env{opts: options{"rootdir": {c.root}}}).manager(); got != c.want {
			t.Errorf("manager() = %q, want %q", got, c.want)
		}
	}
}

// The package manager installed under another name than xbps is updated
// first too, by the name xbps, and then the rest.
func TestSelfUpdateUnderItsOwnName(t *testing.T) {
	r := managerRoot(t, "a-1.0_1")
	type answer = struct {
		out string
		rv  int
	}
	up := "xbps-install -r " + r + " --repository=/repo -y -u"
	dry := "xbps-install -n" + strings.TrimPrefix(up, "xbps-install")
	sync := "xbps-install -r " + r + " --repository=/repo -y -S"
	f := &fake{answers: map[string]answer{up: {rv: 16}, dry: {rv: 16}, up + " -n xbps": {out: "slxbps-1.1_1 update x86_64 /repo 1 2\n"}}}
	out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	if want := []string{sync, dry, up + " -n xbps", dry + " xbps", up + " xbps", dry, up}; !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("ran %q\nwant %q", f.calls, want)
	}
	if !strings.Contains(out, "The slxbps package is updated first, then the rest.") {
		t.Fatalf("said %q", out)
	}
	// The dry run of an upgrade ends well and has the update in its
	// plan: it is gone to at once, not after a run that XBPS stops with
	// an error.
	const plan = "slxbps-1.1_1 update x86_64 /repo 1 2\n"
	f = &fake{answers: map[string]answer{up: {rv: 16}, dry: {out: plan}, up + " -n xbps": {out: plan}, up + " xbps": {rv: 5}}}
	_, _, rv := slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	if want := []string{sync, dry, up + " -n xbps", dry + " xbps", up + " xbps"}; !reflect.DeepEqual(f.calls, want) || rv != 5 {
		t.Fatalf("planned: status %d, ran %q\nwant %q", rv, f.calls, want)
	}
	// That xbps would come in its place is no update of it: nothing is
	// installed by that name.
	f = &fake{answers: map[string]answer{up: {rv: 16}, dry: {rv: 16}, up + " -n xbps": {out: "slxbps-1.0_1 remove x86_64 /repo 1 2\nxbps-0.60.7_1 install x86_64 /repo 1 2\n"}}}
	slx(t, f, "-r", r, "-R", "/repo", "-y", "upgrade")
	if want := []string{sync, dry, up + " -n xbps", up}; !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("no update of it: ran %q\nwant %q", f.calls, want)
	}
}

// "upgrade xbps" is about the package manager that is installed: asked
// for that name, XBPS would put the xbps package in the place of an
// slxbps that is up to date.
func TestUpgradeNamesTheManager(t *testing.T) {
	for _, c := range []struct {
		root, asked, want string
	}{
		{managerRoot(t, "a-1.0_1"), "xbps", "slxbps"},
		{managerRoot(t, "a-1.0_1"), "slxbps", "slxbps"},
		{managerRoot(t, "a-1.0_1"), "a xbps slxbps", "a slxbps"},
		{managerRoot(t, "a-1.0_1"), "a a", "a a"},
		{root(t, "xbps-0.59_1", "a-1.0_1"), "a xbps", "a xbps"},
	} {
		f := &fake{}
		slx(t, f, append([]string{"-r", c.root, "-R", "/repo", "-y", "upgrade", "--no-sync"}, strings.Fields(c.asked)...)...)
		if n := len(f.calls); n == 0 || !strings.HasSuffix(f.calls[n-1], " -u -- "+c.want) {
			t.Errorf("upgrade %s ran %q, want it to end in %q", c.asked, f.calls, c.want)
		}
	}
}
