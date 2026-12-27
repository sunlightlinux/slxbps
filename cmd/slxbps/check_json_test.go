package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// check --json: each complaint of xbps-pkgdb as an object, what is about
// no package on standard error, and the status of the tool.
func TestCheckJSON(t *testing.T) {
	r := root(t, "a-1.0_1", "b-2.0_1")
	for _, c := range []struct{ line, want string }{
		{"ERROR: a: unexistent file /usr/bin/a.", `{"file":"/usr/bin/a","kind":"missing","message":"unexistent file /usr/bin/a.","package":"a","pkgver":"a-1.0_1"}`},
		{"ERROR: a: unexistent file /etc/a.conf", `"file":"/etc/a.conf","kind":"missing"`},
		{"ERROR: a: hash mismatch for /usr/x: y.", `"file":"/usr/x: y","kind":"changed"`},
		{"ERROR: a: can't check `/etc/s' (Permission denied)", `"file":"/etc/s","kind":"unreadable"`},
		{"ERROR: a: broken symlink /usr/l (target: /x)", `"file":"/usr/l","kind":"link"`},
		{"WARNING: a: modified symlink /usr/l points to y (shall be x)", `"file":"/usr/l","kind":"link"`},
		{"WARNING: a: `/usr/l' symlink with empty target object!", `"file":"/usr/l","kind":"link"`},
		{"ERROR: a: dependency not satisfied: c>=1.0", `"dependency":"c\u003e=1.0","kind":"dependency"`},
		{"ERROR: a: alternatives group vi symlink /usr/bin/vi has wrong target.", `"group":"vi","kind":"alternative"`},
		{"ERROR: a: metadata file has been modified!", `"kind":"metadata"`},
		{"ERROR: a: a new thing", `"kind":"other"`},
	} {
		f := &fake{answers: map[string]struct {
			out string
			rv  int
		}{"xbps-pkgdb -r " + r + " -a": {"Checking a-1.0_1 ...\n" + c.line + "\nERROR: a: files check FAILED.\n", 1}}}
		got := compact(jsonOf(t, f, 1, "-r", r, "check"))
		if !strings.Contains(got, c.want) || strings.Count(got, `"kind"`) != 1 {
			t.Errorf("%s\n got %s\nwant %s", c.line, got, c.want)
		}
	}
	// The full stop of the message, which that of a configuration file
	// has not, and the one of a name.
	faults, _ := parseFaults("ERROR: a: unexistent file /usr/x.\nERROR: b: unexistent file /etc/b.\nERROR: a: unexistent file /usr/y..\n"+
		"ERROR: a: files check FAILED.\nERROR: a: unexistent file /etc/conf.\nERROR: a: unexistent file /etc/a.conf\nERROR: a: conf files check FAILED.\nERROR: b: conf files check FAILED.\n",
		map[string]string{"a": "a-1.0_1", "b": "b-2.0_1"})
	files := ""
	for _, f := range faults {
		files += f.File + " "
	}
	if files != "/usr/x /usr/y. /etc/conf. /etc/a.conf /etc/b. " {
		t.Errorf("missing files: %s", files)
	}
	answer := func(call, out string, rv int) *fake {
		return &fake{answers: map[string]struct {
			out string
			rv  int
		}{"xbps-pkgdb -r " + r + call: {out, rv}}}
	}
	// By package, whatever the order they were checked in.
	out, stderr, rv := slx(t, answer(" --checks files -a", "ERROR: b: hash mismatch for /b.\nERROR: a: hash mismatch for /a.\nWARNING: package database locked, waiting...\n", 1),
		"-r", r, "--json", "check", "--only", "files")
	if rv != 1 || strings.Index(out, `"/a"`) > strings.Index(out, `"/b"`) || stderr != "WARNING: package database locked, waiting...\n" {
		t.Errorf("two packages: status %d, %q\n%s", rv, stderr, out)
	}
	if out, _, rv := slx(t, answer(" -- a", "", 0), "-r", r, "--json", "check", "a"); rv != 0 || out != "[]\n" {
		t.Errorf("nothing wrong: status %d, %q", rv, out)
	}
	f := &fake{}
	if out, stderr, rv := slx(t, f, "-r", r, "--json", "check", "c"); rv != 2 || out != "[]\n" || len(f.calls) != 0 || !strings.Contains(stderr, "c is not installed") {
		t.Errorf("not installed: status %d, ran %q, %q %q", rv, f.calls, out, stderr)
	}
	// The others are checked all the same, by their names.
	if out, stderr, rv := slx(t, answer(" -- b", "", 0), "-r", r, "--json", "check", "c", "b-2.0_1"); rv != 2 || out != "[]\n" || !strings.Contains(stderr, "c is not installed") {
		t.Errorf("one not installed: status %d, %q %q", rv, out, stderr)
	}
	if out, _, rv := slx(t, answer(" -- b", "ERROR: b: hash mismatch for /b.\n", 1), "-r", r, "--json", "check", "c", "b"); rv != 1 || !strings.Contains(out, `"/b"`) {
		t.Errorf("one not installed, one wrong: status %d, %q", rv, out)
	}
	if _, stderr, rv := slx(t, f, "-r", r, "--json", "check", "--reinstall"); rv != exitUsage || !strings.Contains(stderr, "not with --reinstall") {
		t.Errorf("--reinstall: status %d, %q", rv, stderr)
	}
}

// A package named in several ways is checked once, and a list of faults
// that has it several times all the same keeps the names of the files.
func TestCheckOnceEach(t *testing.T) {
	r := root(t, "a-1.0_1", "b-2.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key>", "<key>provides</key><array><string>v-1_1</string></array><key>pkgver</key>", 1)), 0o644)
	for _, line := range []string{"check", "check --json", "check --reinstall"} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append(append([]string{"-r", r}, strings.Fields(line)...), "a", "b", "a-1.0_1", "v", "a>=0")...)
		if want := []string{"xbps-pkgdb -r " + r + " -- a b"}; rv != 0 || !slices.Equal(f.calls, want) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	round := "ERROR: a: unexistent file /usr/bin/dot..\nERROR: a: files check FAILED.\nERROR: a: unexistent file /etc/conf.\nERROR: a: conf files check FAILED.\n"
	faults, _ := parseFaults(round+round+round, map[string]string{"a": "a-1.0_1"})
	files := ""
	for _, f := range faults {
		files += f.File + " "
	}
	if want := strings.Repeat("/usr/bin/dot. /etc/conf. ", 3); files != want {
		t.Errorf("got  %s\nwant %s", files, want)
	}
}
