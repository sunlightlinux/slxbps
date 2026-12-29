package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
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
		"7f04-7f05 r-xp 00000000 08:04 4                          /usr/lib/a dir/with space.so (deleted)\n" +
		// Data a trigger wrote anew: no code to restart for.
		"7f09-7f0a r--s 00000000 08:04 6                          /usr/share/mime/mime.cache (deleted)\n" +
		"7f0a-7f0b r--p 00000000 08:04 7                          /usr/lib/locale/locale-archive (deleted)\n" +
		"7f05-7f06 rw-p 00000000 00:00 0                          [heap]\n" +
		"7f06-7f07 rw-p 00000000 00:00 0 \n" +
		"7f07-7f08 r-xp 00000000 08:04 5                          /opt/app/bin/app (deleted)\n"
	want := []string{"/usr/lib/libssl.so.3", "/usr/lib/a dir/with space.so", "/opt/app/bin/app"}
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
		// Of a container, and of a chroot: not this system's files.
		"self/ns/mnt": {Mode: fs.ModeSymlink, Data: []byte("mnt:[4026531841]")},
		"12/ns/mnt":   {Mode: fs.ModeSymlink, Data: []byte("mnt:[4026531841]")},
		"12/root":     {Mode: fs.ModeSymlink, Data: []byte("/")},
		"50/maps":     {Data: []byte(stale)},
		"50/ns/mnt":   {Mode: fs.ModeSymlink, Data: []byte("mnt:[4026532999]")},
		"51/maps":     {Data: []byte(stale)},
		"51/root":     {Mode: fs.ModeSymlink, Data: []byte("/srv/chroot")},
		// A kernel thread of its own namespace maps nothing: not
		// counted.
		"52/maps":   {Data: []byte("")},
		"52/ns/mnt": {Mode: fs.ModeSymlink, Data: []byte("mnt:[4026531860]")},
	}
	got, partial, elsewhere := staleProcs(proc)
	want := []staleProc{
		{PID: 7, Command: "sshd-session", UID: 1000, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
		{PID: 9, Command: "kworker-like", UID: -1, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
		{PID: 12, Command: "sshd", UID: 0, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
	}
	if !reflect.DeepEqual(got, want) || partial || elsewhere != 2 {
		t.Errorf("partial %v, elsewhere %d\ngot  %+v\nwant %+v", partial, elsewhere, got, want)
	}
}

// This command, whose own file an update of slxbps replaces, is not to be
// restarted.
func TestStaleProcsNotThisOne(t *testing.T) {
	stale := []byte("7f00-7f01 r-xp 00000000 08:04 1 /usr/bin/slxbps (deleted)\n")
	got, _, _ := staleProcs(fstest.MapFS{
		"self":    {Mode: fs.ModeSymlink, Data: []byte("60")},
		"60/maps": {Data: stale},
		"61/maps": {Data: stale},
	})
	if len(got) != 1 || got[0].PID != 61 {
		t.Errorf("got %+v, want process 61 alone", got)
	}
	if self, err := fs.ReadLink(os.DirFS("/proc"), "self"); err != nil || self != strconv.Itoa(os.Getpid()) {
		t.Errorf("/proc/self is %q, %v; this is %d", self, err, os.Getpid())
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
		{&restartState{Processes: &n, Reboot: true}, "Restart:       3 processes still running files that were replaced; a reboot, the running kernel's modules are gone (\"slxbps needs-restart\")\n", `"restart":{"processes":3,"reboot":true}`},
		{&restartState{Reboot: true}, "Restart:       a reboot, the running kernel's modules are gone (\"slxbps needs-restart\")\n", `"restart":{"processes":null,"reboot":true}`},
		{&restartState{}, "", `"restart":{"processes":null,"reboot":false}`},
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

func TestShowRestart(t *testing.T) {
	show := func(r jsonRestart) string {
		var out strings.Builder
		e := &env{stdout: &out, stderr: &out}
		e.showRestart(r)
		return out.String()
	}
	procs := []staleProc{
		{PID: 7, Command: "sshd", UID: 0, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{"libssl3"}, Service: "sshd"},
		{PID: 9, Command: "vim", UID: 0, Files: []string{"/usr/lib/libssl.so.3"}, Packages: []string{}},
	}
	want := "PID  COMMAND  USER  SERVICE  UPDATED  FILES\n" +
		"7    sshd     root  sshd     libssl3  libssl.so.3\n" +
		"9    vim      root  -        -        libssl.so.3\n" +
		"\n2 processes still run the old code: restart them, or the services they belong to (\"slinitctl restart SERVICE\").\n"
	if got := show(jsonRestart{Processes: procs}); got != want {
		t.Errorf("services:\n%s", got)
	}
	// No init system that names services: no column, no slinitctl.
	procs[0].Service = ""
	want = "PID  COMMAND  USER  UPDATED  FILES\n" +
		"7    sshd     root  libssl3  libssl.so.3\n" +
		"9    vim      root  -        libssl.so.3\n" +
		"\n2 processes still run the old code: restart them, or the services they belong to.\n"
	if got := show(jsonRestart{Processes: procs}); got != want {
		t.Errorf("no services:\n%s", got)
	}
	if got := show(jsonRestart{Processes: procs[:1], Reboot: true, Kernel: "7.2", Partial: true}); !strings.HasSuffix(got, "\n1 process still runs the old code: restart it, or the service it belongs to.\n"+
		"The running kernel, 7.2, has no modules installed any more: reboot to run the one installed.\n"+
		"Only the processes of this user were looked at; as root, all of them are.\n") {
		t.Errorf("one, reboot, partial:\n%s", got)
	}
	if got := show(jsonRestart{Processes: []staleProc{}, Reboot: true, Kernel: "7.2"}); got != "The running kernel, 7.2, has no modules installed any more: reboot to run the one installed.\n" {
		t.Errorf("reboot alone: %q", got)
	}
	if got := show(jsonRestart{Processes: []staleProc{}}); got != "No running program uses a file that was replaced.\n" {
		t.Errorf("nothing: %q", got)
	}
	if got := show(jsonRestart{Processes: []staleProc{}, Elsewhere: 3}); !strings.HasSuffix(got, "\n3 processes of containers, or of other root directories, run replaced files of their own, not of this system's packages: they are not listed.\n") {
		t.Errorf("elsewhere: %q", got)
	}
	// What a process names itself, and the files it maps, reach the
	// terminal of root with no control character of theirs.
	evil := []staleProc{{PID: 5, Command: "x\x1b]0;pwned\x07\x1b[2J\nfake", UID: 0, Files: []string{"/usr/lib/\x1b[31mred.so"}, Packages: []string{}}}
	if got := show(jsonRestart{Processes: evil}); strings.ContainsAny(got, "\x1b\x07") || strings.Count(got, "\n") != 4 || !strings.Contains(got, "x?]0;pwned??[2J?fake") {
		t.Errorf("control characters: %q", got)
	}
}

// slinitctl whoami answers one name; anything else is no name.
func TestServicesOf(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := servicesOf([]int{1}); len(got) != 0 {
		t.Errorf("no slinitctl: %v", got)
	}
	os.WriteFile(filepath.Join(dir, "slinitctl"), []byte(`#!/bin/sh
case $2 in
42) echo sshd ;;
43) echo 'slinitctl: Error: no process 43' >&2; exit 1 ;;
44) printf 'a\nb\n' ;;
esac
`), 0o755)
	if got := servicesOf([]int{42, 43, 44}); !reflect.DeepEqual(got, map[int]string{42: "sshd"}) {
		t.Errorf("got %v", got)
	}
}
