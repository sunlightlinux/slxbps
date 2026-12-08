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
		"Cache:         1 package, 2.0 KB; 1 package file kept for going back, 100 B\n",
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

// Whether the last change can be undone: where the record has
// another state, and whether the versions of it are to be had.
func TestStatusUndo(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	out, _, _ := slx(t, &fake{}, "-r", r, "status")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); strings.Contains(out, "Undo:") || !strings.Contains(got, `"undo":null`) {
		t.Fatalf("nothing to undo:\n%s\n%s", out, got)
	}
	setPkgdb(t, r, "a-1.1_1")
	kept := filepath.Join(r, "var/db/slxbps/files")
	os.MkdirAll(kept, 0o755)
	for _, c := range []struct {
		keep, line, json string
	}{
		{"", `Undo:          not as things are: 2 of the 2 versions operation 1 had are nowhere ("slxbps -n history --undo")` + "\n",
			`"undo":{"missing":2,"to":1,"versions":2}`},
		{"a-1.0_1.noarch.xbps", "Undo:          not as things are: 1 of the 2 versions operation 1 had is nowhere",
			`"undo":{"missing":1,"to":1,"versions":2}`},
		{"b-1.0_1.noarch.xbps", "Undo:          back to operation 1; every version it needs is at hand\n",
			`"undo":{"missing":0,"to":1,"versions":2}`},
	} {
		if c.keep != "" {
			os.WriteFile(filepath.Join(kept, c.keep), []byte("package"), 0o600)
		}
		out, _, rv := slx(t, &fake{}, "-r", r, "status")
		got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status"))
		if rv != 0 || !strings.Contains(out, c.line) || !strings.Contains(got, c.json) {
			t.Errorf("with %q:\n%s\n%s", c.keep, out, got)
		}
	}
	// A cached package that nothing vouches for is not a way back.
	os.Remove(filepath.Join(kept, "b-1.0_1.noarch.xbps"))
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "b-1.0_1.noarch.xbps"), []byte("package"), 0o644)
	os.WriteFile(filepath.Join(cache, "b-1.0_1.noarch.xbps.sig2"), []byte("signature"), 0o644)
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"undo":{"missing":1,"to":1,"versions":2}`) {
		t.Errorf("unsigned cache: %s", got)
	}
}

// The settings file in the status: nothing when there is none, the
// setting, or what is wrong with the file, which fails nothing here.
func TestStatusSettings(t *testing.T) {
	r := root(t, "a-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	conf := filepath.Join(r, "etc/slxbps.conf")
	for _, c := range []struct{ conf, line, json string }{
		{"", "", `"settings":{"repack":false}`},
		{"repack=false\n", "", `"settings":{"repack":false}`},
		{"repack=true\n", "Settings:      versions about to be replaced or removed are repacked first (repack=true)\n", `"settings":{"repack":true}`},
		{"repack=maybe\n", "Settings:      " + conf + `: line 1: repack is true or false, not "maybe"` + "\n               (install, upgrade and remove do not start until that is put right)\n",
			`"settings":{"error":"` + conf + `: line 1: repack is true or false, not \"maybe\"","repack":false}`},
	} {
		os.Remove(conf)
		if c.conf != "" {
			os.WriteFile(conf, []byte(c.conf), 0o644)
		}
		out, _, rv := slx(t, &fake{}, "-r", r, "status")
		got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status"))
		if rv != 0 || !strings.Contains(got, c.json) || strings.Contains(out, "Settings:") != (c.line != "") || !strings.Contains(out, c.line) {
			t.Errorf("with %q:\n%s\n%s", c.conf, out, got)
		}
	}
}
