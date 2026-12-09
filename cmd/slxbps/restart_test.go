package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func TestDeletedMaps(t *testing.T) {
	maps := "5599761f1000-5599761f3000 r--p 00000000 08:04 16911125                   /usr/bin/head\n" +
		"7f00-7f01 r-xp 00000000 08:04 1                          /usr/lib/libssl.so.3 (deleted)\n" +
		"7f01-7f02 r--p 00001000 08:04 1                          /usr/lib/libssl.so.3 (deleted)\n" +
		"7f02-7f03 rw-s 00000000 00:01 2                          /memfd:pulseaudio (deleted)\n" +
		"7f03-7f04 r--p 00000000 08:04 3                          /home/u/.cache/x.kcache (deleted)\n" +
		"7f04-7f05 r--p 00000000 08:04 4                          /usr/share/a dir/with space.dat (deleted)\n" +
		"7f05-7f06 rw-p 00000000 00:00 0                          [heap]\n" +
		"7f06-7f07 rw-p 00000000 00:00 0 \n" +
		"7f07-7f08 r-xp 00000000 08:04 5                          /opt/app/bin/app (deleted)\n"
	want := []string{"/usr/lib/libssl.so.3", "/usr/share/a dir/with space.dat", "/opt/app/bin/app"}
	if got := deletedMaps(maps); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if got := deletedMaps(""); got != nil {
		t.Errorf("empty: %q", got)
	}
}

func TestStaleProcs(t *testing.T) {
	stale := "7f00-7f01 r-xp 00000000 08:04 1 /usr/lib/libssl.so.3 (deleted)\n"
	proc := fstest.MapFS{
		"12/maps":    {Data: []byte(stale)},
		"12/cmdline": {Data: []byte("/usr/bin/sshd\x00-D\x00")},
		"12/status":  {Data: []byte("Name:\tsshd\nUid:\t0\t0\t0\t0\n")},
		"7/maps":     {Data: []byte(stale)},
		"7/cmdline":  {Data: []byte("sshd-session: root@pts/0\x00")},
		"7/status":   {Data: []byte("Uid:\t1000\t1000\t1000\t1000\n")},
		"9/maps":     {Data: []byte(stale)},
		"9/comm":     {Data: []byte("kworker-like\n")},
		"30/maps":    {Data: []byte("7f00-7f01 r-xp 00000000 08:04 1 /usr/lib/libssl.so.3\n")},
		"self/maps":  {Data: []byte(stale)},
		"cpuinfo":    {Data: []byte("x")},
		"40/cmdline": {Data: []byte("gone\x00")},
		"41/maps/x":  {Data: []byte("not a file")},
	}
	got, partial := staleProcs(proc)
	want := []staleProc{
		{PID: 7, Command: "sshd-session", UID: 1000, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
		{PID: 9, Command: "kworker-like", UID: -1, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
		{PID: 12, Command: "sshd", UID: 0, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
	}
	if !reflect.DeepEqual(got, want) || partial {
		t.Errorf("partial %v\ngot  %+v\nwant %+v", partial, got, want)
	}
}

func TestOwners(t *testing.T) {
	// zlib comes after libssl3: the search goes on until each path
	// wanted has its package.
	r := root(t, "libssl3-3.5_1", "foo-1_1", "zlib-1.3_1")
	os.WriteFile(filepath.Join(r, "var/db/xbps/.zlib-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>files</key><array><dict><key>file</key><string>/usr/lib/libz.so.1</string></dict></array></dict></plist>
`), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/xbps/.libssl3-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>files</key><array><dict><key>file</key><string>/usr/lib/libssl.so.3.5</string></dict></array><key>links</key><array><dict><key>file</key><string>/usr/lib/libssl.so.3</string></dict></array></dict></plist>
`), 0o644)
	h := &xbps.Handle{Rootdir: r}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	h.PkgdbInit()
	got := owners(h, map[string]bool{"/usr/lib/libssl.so.3": true, "/usr/lib/libssl.so.3.5": true, "/usr/lib/gone.so": true, "/usr/lib/libz.so.1": true})
	if !reflect.DeepEqual(got, map[string]string{"/usr/lib/libssl.so.3": "libssl3", "/usr/lib/libssl.so.3.5": "libssl3", "/usr/lib/libz.so.1": "zlib"}) {
		t.Errorf("got %v", got)
	}
}

func TestShortFiles(t *testing.T) {
	if got := shortFiles([]string{"/a/b.so", "/c.so", "/d/e/f", "/g", "/h"}); got != "b.so c.so f +2" {
		t.Errorf("got %q", got)
	}
}

// It looks at this system: another root is refused.
func TestNeedsRestartRootdir(t *testing.T) {
	r := root(t)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "needs-restart"); rv != exitFailure || !strings.Contains(stderr, "whose root is /") || len(f.calls) != 0 {
		t.Errorf("status %d, %q", rv, stderr)
	}
}

func TestKernelGone(t *testing.T) {
	mods := fstest.MapFS{"7.3.0-nf7/modules.dep": {Data: []byte("x")}}
	for _, c := range []struct {
		fs      fstest.MapFS
		release string
		want    bool
	}{{mods, "7.3.0-nf7", false}, {mods, "7.2.0-nf6", true}, {fstest.MapFS{}, "6.12.0", false}, {mods, "", false}} {
		if got := kernelGone(c.fs, c.release); got != c.want {
			t.Errorf("%q in %v: %v", c.release, c.fs, got)
		}
	}
}

// status says what needs-restart would, when there is something, and
// has it in --json; for another root, nothing.
func TestStatusRestart(t *testing.T) {
	r := root(t, "foo-1_1")
	defer func(f func(string) *restartState) { stillRunning = f }(stillRunning)
	n := 3
	for _, c := range []struct {
		st   *restartState
		line string
		js   string
	}{
		{&restartState{&n, true}, "Restart:       3 processes still running files that were replaced; a reboot, the running kernel's modules are gone (\"slxbps needs-restart\")\n", `"restart":{"processes":3,"reboot":true}`},
		{&restartState{nil, true}, "Restart:       a reboot, the running kernel's modules are gone (\"slxbps needs-restart\")\n", `"restart":{"processes":null,"reboot":true}`},
		{&restartState{nil, false}, "", `"restart":{"processes":null,"reboot":false}`},
		{nil, "", ""},
	} {
		stillRunning = func(string) *restartState { return c.st }
		out, _, _ := slx(t, &fake{}, "-r", r, "status")
		if c.line != "" && !strings.Contains(out, "\n"+c.line) || c.line == "" && strings.Contains(out, "Restart:") {
			t.Errorf("%+v:\n%s", c.st, out)
		}
		got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status"))
		if c.js != "" && !strings.Contains(got, c.js) || c.js == "" && strings.Contains(got, `"restart"`) {
			t.Errorf("%+v json: %s", c.st, got)
		}
	}
}
