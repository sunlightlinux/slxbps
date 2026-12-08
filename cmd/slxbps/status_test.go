package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatus(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "app-1.0_1 lib", "lib-3.0_1 +auto", "orphan-0.5_2 +auto", "half-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>pkgver</key><string>half-1.0_1</string><key>state</key><string>installed</string>",
		"<key>pkgver</key><string>half-1.0_1</string><key>state</key><string>unpacked</string>", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>app-1.0_1", "<key>hold</key><true/><key>pkgver</key><string>app-1.0_1", 1)
	if s == string(data) {
		t.Fatal("the database was not changed: the test tests nothing")
	}
	os.WriteFile(db, []byte(s), 0o644)

	// Nothing recorded, nothing cached, no repository.
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "status")
	want := `Packages:      3 installed, 1 of them on request; 1 on hold
Pending:       1 not fully installed or removed ("slxbps list-pending", "slxbps configure-pending")
Orphans:       1, dependencies that nothing needs any more ("slxbps remove-orphans")
Repositories:  none enabled ("slxbps add-repo NAME URL")
Cache:         0 packages, 0 B
History:       nothing recorded yet
`
	if rv != 0 || out != want || stderr != "" || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q, stderr %q\n%s", rv, f.calls, stderr, out)
	}
	// It records nothing itself.
	if _, err := os.Stat(filepath.Join(r, "var/db/slxbps")); !os.IsNotExist(err) {
		t.Fatal("status wrote a record")
	}

	slx(t, &fake{}, "-r", r, "history", "-s")
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "lib-3.0_1.x86_64.xbps"), make([]byte, 2048), 0o644)
	os.WriteFile(filepath.Join(cache, "lib-3.0_1.x86_64.xbps.sig2"), make([]byte, 512), 0o644)
	os.MkdirAll(filepath.Join(r, "var/db/slxbps/files"), 0o755)
	os.WriteFile(filepath.Join(r, "var/db/slxbps/files/app-1.0_1.noarch.xbps"), make([]byte, 100), 0o644)
	// A repository that has no index here, and the upgrades as the
	// tool reports them.
	slx(t, &fake{}, "-r", r, "add-repo", "x", "https://user:secret@example.org/current")
	f = &fake{answers: map[string]answer{
		"xbps-install -r " + r + " -u -n": {out: "lib-3.1_1 update x86_64 https://example.org/current 10 20\n"},
	}}
	out, _, rv = slx(t, f, "-r", r, "st")
	for _, line := range []string{
		"Repositories:  1 in use\n  https://***@example.org/current: its index was never fetched (\"slxbps update-repo\")\n",
		"Upgrades:      1 package would change (\"slxbps list-upgrades\")\n",
		"Cache:         1 package, 2.0 KB; 1 package file kept from installations, 100 B\n",
		"History:       1 operation; the last is 1, snapshot\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
	if rv != 0 || strings.Contains(out, "secret") {
		t.Fatalf("status %d\n%s", rv, out)
	}

	// The same as a document; the packages changed since.
	setPkgdb(t, r, "app-1.0_1")
	got := compact(jsonOf(t, &fake{answers: map[string]answer{"xbps-install -r " + r + " -u -n": {rv: 19}}}, 0, "-r", r, "status"))
	for _, part := range []string{
		`"packages":{"hold":0,"installed":1,"orphans":0,"pending":0,"repolock":0,"requested":1}`,
		`"repositories":[{"indexed":false,"packages":0,"remote":true,"signed":false,"url":"https://***@example.org/current"}]`,
		`"upgrades":null`,
		`"cache":{"bytes":2048,"packages":1}`,
		`"kept_files":{"bytes":100,"packages":1}`,
		`"operations":1`, `"unrecorded_changes":true`, `"type":"snapshot"`,
	} {
		if !strings.Contains(got, part) {
			t.Errorf("no %s in\n%s", part, got)
		}
	}
}
