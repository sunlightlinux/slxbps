package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// jsonOf runs a command with --json and requires its standard output
// to be one JSON document, with nothing before or after.
func jsonOf(t *testing.T, f *fake, want int, args ...string) any {
	t.Helper()
	out, stderr, rv := slx(t, f, append([]string{"--json"}, args...)...)
	if rv != want {
		t.Fatalf("slxbps --json %v: status %d, stderr %q", args, rv, stderr)
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(out))
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("slxbps --json %v: %v\n%s", args, err, out)
	}
	if dec.More() {
		t.Fatalf("slxbps --json %v: more than one document\n%s", args, out)
	}
	return v
}

// compact writes a decoded document on one line, keys sorted.
func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestJSONInstalled(t *testing.T) {
	r := root(t, "app-1.0_1 lib", "lib-3.0_1 +auto", "orphan-0.5_2 +auto")
	type answer = struct {
		out string
		rv  int
	}
	for _, c := range []struct{ args, want string }{
		{"list-installed", `[` +
			`{"automatic":false,"hold":false,"name":"app","pkgver":"app-1.0_1","repolock":false,"state":"installed","version":"1.0_1"},` +
			`{"automatic":true,"hold":false,"name":"lib","pkgver":"lib-3.0_1","repolock":false,"state":"installed","version":"3.0_1"},` +
			`{"automatic":true,"hold":false,"name":"orphan","pkgver":"orphan-0.5_2","repolock":false,"state":"installed","version":"0.5_2"}]`},
		{"li -m", `[{"automatic":false,"hold":false,"name":"app","pkgver":"app-1.0_1","repolock":false,"state":"installed","version":"1.0_1"}]`},
		{"li -H", `[]`},
		{"li --repolocked", `[]`},
		{"li -o", `[{"automatic":true,"hold":false,"name":"orphan","pkgver":"orphan-0.5_2","repolock":false,"state":"installed","version":"0.5_2"}]`},
		{"list-pending", `[]`},
	} {
		f := &fake{answers: map[string]answer{"xbps-query -r " + r + " -O": {out: "orphan-0.5_2\n"}}}
		got := compact(jsonOf(t, f, 0, append([]string{"-r", r}, strings.Fields(c.args)...)...))
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.args, got, c.want)
		}
	}
}

func TestJSONUpgrades(t *testing.T) {
	r := root(t, "foo-1.0_1")
	type answer = struct {
		out string
		rv  int
	}
	f := &fake{answers: map[string]answer{
		"xbps-install -r " + r + " --repository=/repo -u -n": {out: "foo-1.1_1 update noarch https://e.org/r 10 20\nnewdep-0.3_2 install x86_64 https://e.org/r 1 2\n"},
	}}
	want := `[{"action":"update","download_size":20,"installed":"1.0_1","installed_size":10,"name":"foo","new":"1.1_1","repository":"https://e.org/r"},` +
		`{"action":"install","download_size":2,"installed":"","installed_size":1,"name":"newdep","new":"0.3_2","repository":"https://e.org/r"}]`
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "list-upgrades")); got != want {
		t.Errorf("got %s", got)
	}
	// Nothing to upgrade is an empty list, not a sentence.
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", "/repo", "lu")); got != `[]` {
		t.Errorf("nothing to do: %s", got)
	}
	// A failure of the tool is passed on, and nothing is printed.
	f = &fake{answers: map[string]answer{"xbps-install -r " + r + " --repository=/repo -u -n": {rv: 19}}}
	if out, _, rv := slx(t, f, "--json", "-r", r, "-R", "/repo", "lu"); rv != 19 || out != "" {
		t.Errorf("failure: status %d, output %q", rv, out)
	}
}

func TestJSONRepos(t *testing.T) {
	r := t.TempDir()
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "list-repo")); got != `[]` {
		t.Errorf("none: %s", got)
	}
	for _, line := range []string{"add-repo -p 20 two /srv/two", "add-repo -p 10 one https://example.org/one", "add-repo off /srv/off", "disable-repo off"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 {
			t.Fatalf("%s: %s", line, stderr)
		}
	}
	// One that an include= brings in; XBPS takes an absolute path
	// there from the root directory.
	os.WriteFile(filepath.Join(r, "extra.conf"), []byte("repository=/srv/included\n"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/99-include.conf"), []byte("include=/extra.conf\n"), 0o644)
	d := r + "/etc/xbps.d/"
	want := `[{"enabled":true,"file":"` + d + `10-repository-one.conf","managed":true,"name":"one","order":1,"url":"https://example.org/one"},` +
		`{"enabled":true,"file":"` + d + `20-repository-two.conf","managed":true,"name":"two","order":2,"url":"/srv/two"},` +
		`{"enabled":false,"file":"` + d + `50-repository-off.conf","managed":true,"name":"off","order":0,"url":"/srv/off"},` +
		`{"enabled":true,"file":"","managed":false,"name":"","order":0,"url":"/srv/included"}]`
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "list-repo")); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestJSONWhy(t *testing.T) {
	r := root(t, "app-1.0_1 mid", "mid-1.0_1 +auto lib", "lib-3.0_1 +auto", "orphan-1.0_1 +auto")
	want := `[{"needed_by":[["app-1.0_1","mid-1.0_1","lib-3.0_1"]],"pkgver":"lib-3.0_1","requested":false},` +
		`{"needed_by":[],"pkgver":"app-1.0_1","requested":true},` +
		`{"needed_by":[],"pkgver":"orphan-1.0_1","requested":false}]`
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "why", "lib", "app", "orphan")); got != want {
		t.Errorf("got %s", got)
	}
	// A package that is not installed: the others are answered, the
	// status says one was not.
	if got := compact(jsonOf(t, &fake{}, 2, "-r", r, "why", "nothing", "app")); got != `[{"needed_by":[],"pkgver":"app-1.0_1","requested":true}]` {
		t.Errorf("with a missing one: %s", got)
	}
}

func TestJSONHistory(t *testing.T) {
	r := root(t, "app-1.0_1 lib", "lib-3.0_1 +auto")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "history")); got != `[]` {
		t.Errorf("no history: %s", got)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	// The packages change behind the record, and a second snapshot
	// records that first.
	root2 := root(t, "app-1.1_1", "new-0.1_1")
	data, _ := os.ReadFile(filepath.Join(root2, "var/db/xbps/pkgdb-0.38.plist"))
	os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), data, 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
		t.Fatal(stderr)
	}
	// Three entries: the first snapshot is the start of the record
	// and is not preceded by one of what was there.
	list := jsonOf(t, &fake{}, 0, "-r", r, "history").([]any)
	if len(list) != 3 {
		t.Fatalf("%d operations: %s", len(list), compact(list))
	}
	op := list[1].(map[string]any)
	date, _ := op["date"].(string)
	if len(date) != 20 || date[10] != 'T' || date[19] != 'Z' {
		t.Errorf("date %q", date)
	}
	delete(op, "date")
	want := `{"changes":{"configured":[],"downgraded":[],"installed":[{"name":"new","new":"new-0.1_1"}],"marked":[],"rebuilt":[],` +
		`"removed":[{"name":"lib","old":"lib-3.0_1"}],"upgraded":[{"name":"app","new":"app-1.1_1","old":"app-1.0_1"}]},` +
		`"command":[],"id":2,"packages":2,"status":0,"type":"external"}`
	if got := compact(op); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	// One operation is the same object, and -l bounds the list.
	one := jsonOf(t, &fake{}, 0, "-r", r, "history", "2").(map[string]any)
	delete(one, "date")
	if compact(one) != want {
		t.Errorf("history 2: %s", compact(one))
	}
	if last := jsonOf(t, &fake{}, 0, "-r", r, "history", "-l", "1").([]any); len(last) != 1 || last[0].(map[string]any)["id"].(float64) != 3 {
		t.Errorf("-l 1: %s", compact(last))
	}
	first := list[0].(map[string]any)
	if cmd := compact(first["command"]); cmd != `["slxbps","-r","`+r+`","history","--snapshot"]` {
		t.Errorf("command: %s", cmd)
	}
}

// --json with a command that has none, or with an action, is refused
// before anything runs.
func TestJSONRefused(t *testing.T) {
	r := root(t, "app-1.0_1")
	for _, line := range []string{"install foo", "search -p license foo", "show-file foo /x", "info -x app", "add-repo x /srv/x", "history -s", "history -t 1", "history -u", "history -k 2", "help"} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "--json"}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "--json") {
			t.Errorf("%s: status %d, ran %q, out %q, stderr %q", line, rv, f.calls, out, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(r, "var/db/slxbps")); !os.IsNotExist(err) {
		t.Errorf("something was recorded: %v", err)
	}
}

// info --json gives the record of each package as XBPS keeps it.
func TestJSONInfo(t *testing.T) {
	r := root(t, "a-1.0_1 +auto b", "b-2.0_1")
	got := jsonOf(t, &fake{}, 0, "-r", r, "info", "a", "b-2.0_1")
	want := `[{"pkgver":"a-1.0_1","properties":{"automatic-install":true,"pkgname":"a","pkgver":"a-1.0_1","run_depends":["b\u003e=0"],"state":"installed"},"source":"installed"},` +
		`{"pkgver":"b-2.0_1","properties":{"pkgname":"b","pkgver":"b-2.0_1","state":"installed"},"source":"installed"}]`
	if compact(got) != want {
		t.Fatalf("got  %s\nwant %s", compact(got), want)
	}
	// One that is nowhere is said, and is the status; the others are there.
	f := &fake{}
	out, stderr, rv := slx(t, f, "--json", "-r", r, "info", "a", "nope")
	if rv != 2 || !strings.Contains(out, `"a-1.0_1"`) || strings.Contains(out, "nope") || !strings.Contains(stderr, "no package nope") || len(f.calls) != 0 {
		t.Fatalf("status %d, ran %q, out %q, stderr %q", rv, f.calls, out, stderr)
	}
	// --available looks in the repositories only, and there are none.
	if out, _, rv := slx(t, &fake{}, "--json", "-r", r, "info", "-a", "a"); rv != 2 || out != "[]\n" {
		t.Fatalf("--available: status %d, out %q", rv, out)
	}
	// --property leaves those named, where the package has them.
	got = jsonOf(t, &fake{}, 0, "-r", r, "info", "-p", "state,run_depends,nothing", "a", "b")
	want = `[{"pkgver":"a-1.0_1","properties":{"run_depends":["b\u003e=0"],"state":"installed"},"source":"installed"},` +
		`{"pkgver":"b-2.0_1","properties":{"state":"installed"},"source":"installed"}]`
	if compact(got) != want {
		t.Fatalf("got  %s\nwant %s", compact(got), want)
	}
	if _, stderr, rv := slx(t, &fake{}, "--json", "-r", r, "info", "-f", "a"); rv != exitUsage || !strings.Contains(stderr, "not with --files") {
		t.Fatalf("--files: status %d, %q", rv, stderr)
	}
}

func TestJSONValue(t *testing.T) {
	d := plist.NewDict()
	d.Set("n", plist.Int(-3))
	d.Set("u", plist.Uint(1<<63))
	d.Set("data", plist.Data("\x00\xff"))
	inner := plist.NewDict()
	inner.SetBool("yes", true)
	a := plist.NewArray()
	a.Add(inner)
	a.AddString("<&>")
	d.Set("list", a)
	d.Set("empty", plist.NewArray())
	b, err := json.Marshal(jsonValue(d))
	want := `{"data":"AP8=","empty":[],"list":[{"yes":true},"\u003c\u0026\u003e"],"n":-3,"u":9223372036854775808}`
	if err != nil || string(b) != want {
		t.Fatalf("%v\ngot  %s\nwant %s", err, b, want)
	}
}

// list-installed --size: the largest first, equals by name, the sum
// below; as a document, the same order with the bytes.
func TestInstalledBySize(t *testing.T) {
	r := root(t, "small-1.0_1", "big-2.0_1 +auto", "none-1_1", "mid-1.0_1", "mid2-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := string(data)
	for pkgver, n := range map[string]string{"small-1.0_1": "10", "big-2.0_1": "3145728", "mid-1.0_1": "2048", "mid2-1.0_1": "2048"} {
		old := "<key>pkgver</key><string>" + pkgver + "</string>"
		if !strings.Contains(s, old) {
			t.Fatal(pkgver)
		}
		s = strings.Replace(s, old, "<key>installed_size</key><integer>"+n+"</integer>"+old, 1)
	}
	os.WriteFile(db, []byte(s), 0o644)
	out, _, rv := slx(t, &fake{}, "-r", r, "list-installed", "--size")
	want := "PACKAGE      SIZE\nbig-2.0_1    3.0 MB\nmid-1.0_1    2.0 KB\nmid2-1.0_1   2.0 KB\nsmall-1.0_1  10 B\nnone-1_1     0 B\n\n5 packages, 3.0 MB\n"
	if rv != 0 || out != want {
		t.Fatalf("status %d\n%q\n%q", rv, out, want)
	}
	// A subset.
	out, _, _ = slx(t, &fake{}, "-r", r, "li", "-s", "-m")
	if strings.Contains(out, "big-2.0_1") || !strings.Contains(out, "4 packages, 4.0 KB") {
		t.Fatalf("--manual:\n%s", out)
	}
	got := jsonOf(t, &fake{}, 0, "-r", r, "li", "-s").([]any)
	var order []string
	for _, p := range got {
		m := p.(map[string]any)
		order = append(order, m["name"].(string)+":"+compact(m["installed_size"]))
	}
	if strings.Join(order, " ") != "big:3145728 mid:2048 mid2:2048 small:10 none:0" {
		t.Fatalf("order %q", order)
	}
	if first := got[0].(map[string]any); first["pkgver"] != "big-2.0_1" || first["automatic"] != true {
		t.Fatalf("first: %s", compact(first))
	}
}

// history --since: the difference between a recorded state and now.
func TestHistorySince(t *testing.T) {
	r := root(t, "a-1.0_1", "gone-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	out, _, rv := slx(t, &fake{}, "-r", r, "history", "--since", "1")
	if rv != 0 || out != "The packages are as they were after operation 1.\n" {
		t.Fatalf("status %d: %q", rv, out)
	}
	setPkgdb(t, r, "a-1.1_1", "new-1.0_1")
	out, _, rv = slx(t, &fake{}, "-r", r, "history", "--since", "1")
	for _, part := range []string{"Since operation 1 (snapshot, ", "  installed  new-1.0_1\n", "  upgraded   a 1.0_1 -> 1.1_1\n", "  removed    gone-1.0_1\n"} {
		if !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
	// It reads: nothing is recorded for the change it found.
	if ents, _ := os.ReadDir(filepath.Join(r, "var/db/slxbps/history")); rv != 0 || len(ents) != 1 {
		t.Fatalf("status %d, %d entries", rv, len(ents))
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "history", "--since", "1"))
	want := `{"configured":[],"downgraded":[],"installed":[{"name":"new","new":"new-1.0_1"}],"marked":[],"rebuilt":[],"removed":[{"name":"gone","old":"gone-1.0_1"}],"upgraded":[{"name":"a","new":"a-1.1_1","old":"a-1.0_1"}]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--since", "7"); rv != exitFailure || !strings.Contains(stderr, "no operation 7") {
		t.Fatalf("status %d: %q", rv, stderr)
	}
}

// list-installed --date: the latest first, equals by name, those
// without a time last; as a document, the same order with the times.
func TestInstalledByDate(t *testing.T) {
	r := root(t, "old-1.0_1", "new-2.0_1 +auto", "none-1_1", "same-1.0_1", "odd-1_1", "mid-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := string(data)
	for pkgver, d := range map[string]string{"old-1.0_1": "2025-01-02 10:00 EET", "new-2.0_1": "2026-12-08 09:05 EET",
		"same-1.0_1": "2026-03-01 23:59 +0330", "mid-1.0_1": "2026-03-01 23:59 +0330", "odd-1_1": "yesterday"} {
		old := "<key>pkgver</key><string>" + pkgver + "</string>"
		if !strings.Contains(s, old) {
			t.Fatal(pkgver)
		}
		s = strings.Replace(s, old, "<key>install-date</key><string>"+d+"</string>"+old, 1)
	}
	os.WriteFile(db, []byte(s), 0o644)
	out, _, rv := slx(t, &fake{}, "-r", r, "list-installed", "--date")
	want := "PACKAGE     INSTALLED\n" +
		"new-2.0_1   2026-12-08 09:05 EET\n" +
		"mid-1.0_1   2026-03-01 23:59 +0330\n" +
		"same-1.0_1  2026-03-01 23:59 +0330\n" +
		"old-1.0_1   2025-01-02 10:00 EET\n" +
		"none-1_1    -\n" +
		"odd-1_1     yesterday\n"
	if rv != 0 || out != want {
		t.Fatalf("status %d\n%s\n%s", rv, out, want)
	}
	out, _, _ = slx(t, &fake{}, "-r", r, "li", "--date", "-a")
	if out != "PACKAGE    INSTALLED\nnew-2.0_1  2026-12-08 09:05 EET\n" {
		t.Fatalf("--automatic:\n%s", out)
	}
	got := jsonOf(t, &fake{}, 0, "-r", r, "li", "--date").([]any)
	var order []string
	for _, p := range got {
		m := p.(map[string]any)
		order = append(order, m["name"].(string)+"="+m["install_date"].(string))
	}
	if strings.Join(order, " ") != "new=2026-12-08 09:05 EET mid=2026-03-01 23:59 +0330 same=2026-03-01 23:59 +0330 old=2025-01-02 10:00 EET none= odd=yesterday" {
		t.Fatalf("order %q", order)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "li", "--date", "--size"); rv != exitUsage || !strings.Contains(stderr, "only one of --size, --date and --install-info") {
		t.Fatalf("both: status %d, %q", rv, stderr)
	}
}

// search and list-available as documents: the lines of the tool,
// read.
func TestJSONFound(t *testing.T) {
	found := "[*] git-2.45.1_1      Fast version   control\n" +
		"[-] tig-2.5_1         Text interface for Git\n" +
		"[-] lib-a-b-1.0_2     \n" +
		"something else\n" +
		"[-] notapkgver text\n" +
		"[-] other-1_1         a digit counter\n"
	type answers = map[string]struct {
		out string
		rv  int
	}
	want := `[{"description":"Fast version   control","installed":true,"name":"git","pkgver":"git-2.45.1_1","version":"2.45.1_1"},` +
		`{"description":"Text interface for Git","installed":false,"name":"tig","pkgver":"tig-2.5_1","version":"2.5_1"},` +
		`{"description":"","installed":false,"name":"lib-a-b","pkgver":"lib-a-b-1.0_2","version":"1.0_2"},` +
		`{"description":"a digit counter","installed":false,"name":"other","pkgver":"other-1_1","version":"1_1"}]`
	f := &fake{answers: answers{"xbps-query -Rs -- git": {out: found}}}
	if got := compact(jsonOf(t, f, 0, "search", "git")); got != want {
		t.Errorf("search:\n%s\n%s", got, want)
	}
	f = &fake{answers: answers{"xbps-query -Rs -- git": {out: found}}}
	if got := compact(jsonOf(t, f, 0, "search", "--name", "git")); strings.Count(got, `"name"`) != 1 || !strings.Contains(got, `"pkgver":"git-2.45.1_1"`) {
		t.Errorf("search --name: %s", got)
	}
	f = &fake{answers: answers{"xbps-query -Rs ": {out: found}}}
	if got := compact(jsonOf(t, f, 0, "list-available")); got != want {
		t.Errorf("list-available:\n%s", got)
	}
	f = &fake{answers: answers{"xbps-query -Rs ": {out: found}}}
	if got := compact(jsonOf(t, f, 0, "list-available", "-U")); strings.Count(got, `"name"`) != 3 || strings.Contains(got, `"installed":true`) {
		t.Errorf("list-available -U: %s", got)
	}
	// Nothing found is an empty list; a tool that failed gives no
	// document, and its status.
	f = &fake{}
	if got := compact(jsonOf(t, f, 0, "search", "zzz")); got != "[]" {
		t.Errorf("nothing: %s", got)
	}
	f = &fake{answers: answers{"xbps-query -Rs -- git": {out: found, rv: 3}}}
	if out, _, rv := slx(t, f, "--json", "search", "git"); rv != 3 || out != "" {
		t.Errorf("failed: status %d, %q", rv, out)
	}
	if _, stderr, rv := slx(t, &fake{}, "--json", "search", "-p", "license", "MIT"); rv != exitUsage || !strings.Contains(stderr, "not with --property") {
		t.Errorf("--property: status %d, %q", rv, stderr)
	}
}

// depends, rdepends and files as documents: the lines of the tool as
// a list, of the installed package or of the repositories' one.
func TestJSONQueryPackage(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	f := &fake{answers: answers{"xbps-query -x -- app": {out: "libc>=2.39\nzlib>=1.3_1\n"}}}
	if got := compact(jsonOf(t, f, 0, "depends", "app")); got != `["libc\u003e=2.39","zlib\u003e=1.3_1"]` { // compact() writes > so
		t.Errorf("depends: %s", got)
	}
	// Not installed: what the first run printed is not in the list.
	f = &fake{answers: answers{"xbps-query -X -- app": {out: "stale-1_1\n", rv: 2}, "xbps-query -R -X -- app": {out: "user-1.0_1\n"}}}
	if got := compact(jsonOf(t, f, 0, "rdepends", "app")); got != `["user-1.0_1"]` || len(f.calls) != 2 {
		t.Errorf("rdepends: %s, ran %q", got, f.calls)
	}
	f = &fake{answers: answers{"xbps-query -R -f -- app": {out: "/usr/bin/app\n/usr/bin/a -> app\n/usr/share/a b -> c\n"}}}
	if got := compact(jsonOf(t, f, 0, "files", "-a", "app")); got != `[{"path":"/usr/bin/app"},{"path":"/usr/bin/a","target":"app"},{"path":"/usr/share/a b","target":"c"}]` {
		t.Errorf("files: %s", got)
	}
	// Nothing listed is an empty list; no such package and a tool
	// that failed give no document.
	f = &fake{}
	if got := compact(jsonOf(t, f, 0, "depends", "--full", "app")); got != "[]" || !reflect.DeepEqual(f.calls, []string{"xbps-query --fulldeptree -x -- app"}) {
		t.Errorf("nothing: %s, ran %q", got, f.calls)
	}
	f = &fake{answers: answers{"xbps-query -f -- app": {rv: 2}, "xbps-query -R -f -- app": {out: "x\n", rv: 2}}}
	if out, stderr, rv := slx(t, f, "--json", "files", "app"); rv != 2 || out != "" || !strings.Contains(stderr, "no package app") {
		t.Errorf("no package: status %d, %q, %q", rv, out, stderr)
	}
	f = &fake{answers: answers{"xbps-query --fulldeptree -x -- app": {out: "a-1_1\n", rv: 19}}}
	if out, _, rv := slx(t, f, "--json", "depends", "--full", "app"); rv != 19 || out != "" {
		t.Errorf("failed: status %d, %q", rv, out)
	}
}

// Every command that takes several names gives, with --json, a document
// of those that are something; one that is not is said, and the status.
func TestJSONOfSeveralNames(t *testing.T) {
	r := root(t, "a-1.0_1", "b-2.0_1")
	answer := func(out string) struct {
		out string
		rv  int
	} {
		return struct {
			out string
			rv  int
		}{out, 0}
	}
	for _, c := range []struct {
		line, has string
		answers   []string // a call, and what it prints
	}{
		{"info", `"pkgver":"b-2.0_1"`, nil},
		{"why", `"b-2.0_1"`, nil},
		{"blame", `"pkgver":"b-2.0_1"`, []string{"xbps-query -r ROOT -p pkgver -- b", "b-2.0_1\n"}},
		{"check", `"file":"/x"`, []string{"xbps-pkgdb -r ROOT -- b", "ERROR: b: hash mismatch for /x.\n"}},
		{"check --conf-files", `"package":"b"`, nil},
		{"provides", `"name":"b"`, []string{"xbps-query -r ROOT -Rs --regex --property=provides -- ^(cmd:)?b-[^-]+$", "b-2.0_1: cmd:b-2.0_1 (/r)\n"}},
		{"search-file", `"path":"/b"`, []string{"xbps-query -r ROOT -o -- /b", "b-2.0_1: /b (regular file)\n"}},
	} {
		os.WriteFile(filepath.Join(r, "var/db/xbps/.b-files.plist"), []byte(`<plist version="1.0"><dict><key>conf_files</key><array><dict><key>file</key><string>/etc/gone</string><key>sha256</key><string>00</string></dict></array></dict></plist>`), 0o644)
		f := &fake{answers: map[string]struct {
			out string
			rv  int
		}{"xbps-query -r " + r + " -p pkgver -- nope": {"", 2}, "xbps-query -r " + r + " -R -p pkgver -- nope": {"", 2}}}
		if c.answers != nil {
			f.answers[strings.Replace(c.answers[0], "ROOT", r, 1)] = answer(c.answers[1])
		}
		names := []string{"nope", "b", "nope"}
		if c.line == "search-file" {
			names[1] = "/b"
		}
		for _, only := range []bool{false, true} {
			if only {
				names = names[:1]
			}
			out, stderr, rv := slx(t, f, append(append([]string{"--json", "-r", r}, strings.Fields(c.line)...), names...)...)
			var list []any
			if err := json.Unmarshal([]byte(out), &list); err != nil {
				t.Errorf("%s %q: %v: %q, ran %q", c.line, names, err, out, f.calls)
				continue
			}
			if want := !only; rv != 2 || strings.Contains(compact(list), c.has) != want || (len(list) == 0) == want || !strings.Contains(stderr, "nope") {
				t.Errorf("%s %q: status %d, %s, %q, ran %q", c.line, names, rv, compact(list), stderr, f.calls)
			}
		}
	}
}
