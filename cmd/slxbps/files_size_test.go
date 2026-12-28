package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// files --size lists the files of the installed package from the list
// XBPS keeps of them, and those of one in the repositories from the
// list in the package.
func TestFilesSize(t *testing.T) {
	const files = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>conf_files</key><array><dict><key>file</key><string>/etc/foo.conf</string><key>size</key><integer>10</integer></dict></array>
<key>files</key><array>
<dict><key>file</key><string>/usr/bin/b</string><key>size</key><integer>2048</integer></dict>
<dict><key>file</key><string>/usr/share/none</string></dict>
<dict><key>file</key><string>/usr/bin/a</string><key>size</key><integer>2048</integer></dict>
</array>
<key>links</key><array><dict><key>file</key><string>/usr/bin/l</string><key>target</key><string>/usr/bin/a</string></dict></array>
</dict></plist>
`
	const want = "SIZE    FILE\n2.0 KB  /usr/bin/a\n2.0 KB  /usr/bin/b\n10 B    /etc/foo.conf\n0 B     /usr/share/none\n\n4 files, 4.0 KB\n"
	r := root(t, "foo-1.0_1")
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/.foo-files.plist"), []byte(files), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	if out, stderr, rv := slx(t, f, "-r", r, "files", "--size", "foo"); rv != 0 || out != want || stderr != "" || len(f.calls) != 0 {
		t.Errorf("installed: status %d, ran %q, %q\n%s", rv, f.calls, stderr, out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "files", "-s", "foo")); got != `[{"path":"/usr/bin/a","size":2048},{"path":"/usr/bin/b","size":2048},{"path":"/etc/foo.conf","size":10},{"path":"/usr/share/none","size":0}]` {
		t.Errorf("json: %s", got)
	}
	x := "xbps-query -r " + r + " -R --cat=/files.plist -- "
	f = &fake{answers: answers{x + "bar": {out: files}, x + "foo": {out: files}, x + "none": {rv: 2}, x + "bad": {out: ""}}}
	for _, args := range [][]string{{"bar"}, {"-a", "foo"}} {
		f.calls = nil
		if out, _, rv := slx(t, f, append([]string{"-r", r, "files", "-s"}, args...)...); rv != 0 || out != want || !reflect.DeepEqual(f.calls, []string{x + args[len(args)-1]}) {
			t.Errorf("%q: status %d, ran %q\n%s", args, rv, f.calls, out)
		}
	}
	if out, stderr, rv := slx(t, f, "-r", r, "files", "-s", "none"); rv != 2 || out != "" || !strings.Contains(stderr, "no package none") {
		t.Errorf("nowhere: status %d, %q %q", rv, out, stderr)
	}
	// A list that cannot be read is not a package without files.
	if out, stderr, rv := slx(t, f, "-r", r, "files", "-s", "bad"); rv != exitFailure || out != "" || !strings.Contains(stderr, "cannot be read") {
		t.Errorf("no list: status %d, %q %q", rv, out, stderr)
	}
}

// files --long says of each file and link what the list says, in the
// order asked for.
func TestFilesLong(t *testing.T) {
	const files = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>conf_files</key><array><dict><key>file</key><string>/etc/foo.conf</string><key>sha256</key><string>cc</string><key>size</key><integer>10</integer></dict></array>
<key>files</key><array>
<dict><key>file</key><string>/usr/bin/b</string><key>sha256</key><string>bb</string><key>size</key><integer>2048</integer></dict>
<dict><key>file</key><string>/usr/bin/a</string></dict>
</array>
<key>links</key><array><dict><key>file</key><string>/usr/bin/l</string><key>target</key><string>/usr/bin/a</string></dict></array>
</dict></plist>
`
	r := root(t, "foo-1.0_1")
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/.foo-files.plist"), []byte(files), 0o644); err != nil {
		t.Fatal(err)
	}
	conf, a, b, l := "configuration 10 B cc /etc/foo.conf", "file 0 B - /usr/bin/a", "file 2.0 KB bb /usr/bin/b", "link - - /usr/bin/l -> /usr/bin/a"
	for order, want := range map[string][]string{"": {conf, a, b, l}, "path": {conf, a, b, l}, "size": {b, conf, a, l}, "type": {conf, a, b, l}} {
		args := []string{"-r", r, "files", "--long", "foo"}
		if order != "" {
			args = append(args, "--sort-by", order)
		}
		f := &fake{}
		out, stderr, rv := slx(t, f, args...)
		var got []string
		for _, line := range strings.Split(out, "\n") {
			got = append(got, strings.Join(strings.Fields(line), " "))
		}
		want = append(append([]string{"TYPE SIZE SHA256 FILE"}, want...), "", "3 files, 2.0 KB; 1 link", "")
		if rv != 0 || stderr != "" || len(f.calls) != 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("by %q: status %d, ran %q, %q\n%s", order, rv, f.calls, stderr, out)
		}
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "files", "-l", "--sort-by=size", "foo")); got != `[{"path":"/usr/bin/b","sha256":"bb","size":2048,"type":"file"},{"path":"/etc/foo.conf","sha256":"cc","size":10,"type":"configuration"},{"path":"/usr/bin/a","size":0,"type":"file"},{"path":"/usr/bin/l","size":0,"target":"/usr/bin/a","type":"link"}]` {
		t.Errorf("json: %s", got)
	}
	for args, msg := range map[string]string{
		"files -l -s foo":              "only one of --size and --long",
		"files --sort-by size foo":     "--sort-by is for --long",
		"files -l --sort-by name foo":  `--sort-by is one of path, size, type, not "name"`,
		"files -s --sort-by path foo ": "--sort-by is for --long",
	} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(args)...)...); rv != exitUsage || !strings.Contains(stderr, msg) {
			t.Errorf("%s: status %d, %q", args, rv, stderr)
		}
	}
}
