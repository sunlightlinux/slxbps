package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestProvides(t *testing.T) {
	r := root(t, "htop-3.5.3_1", "gawk-5.4.2_1")
	q := func(mode, prop, re string) string {
		return "xbps-query -r " + r + " " + mode + " --regex --property=" + prop + " -- " + re
	}
	f := &fake{answers: answers{
		q("-Rs", "provides", "^(cmd:)?htop-[^-]+$"):            {out: "htop-3.5.3_1: cmd:htop-3.5.3_1 (https://r)\n"},
		q("-Rs", "provides", "^(cmd:)?libssl\\.so\\.3-[^-]+$"): {},
		q("-Rs", "shlib-provides", "^libssl\\.so\\.3$"):        {out: "libssl3-3.5.10_1: libssl.so.3 (https://r)\n"},
		// gawk is in a later repository too, of another version: it is
		// listed once, from the first.
		q("-Rs", "provides", "^(cmd:)?awk-[^-]+$"): {out: "gawk-5.4.2_1: awk-0_1 (https://r)\nmawk-1.3.4_1: awk-0_1 (https://v)\ngawk-5.4.1_1: awk-0_1 (https://v)\n"},
	}}
	out, stderr, rv := slx(t, f, "-r", r, "provides", "/usr/bin/htop", "libssl.so.3", "awk", "nothing")
	want := "PACKAGE               PROVIDES             REPOSITORY\n" +
		"[*] htop-3.5.3_1      command htop         https://r\n" +
		"[-] libssl3-3.5.10_1  library libssl.so.3  https://r\n" +
		"[*] gawk-5.4.2_1      virtual awk          https://r\n" +
		"[-] mawk-1.3.4_1      virtual awk          https://v\n"
	if rv != 2 || out != want || !strings.Contains(stderr, "nothing in the repositories provides nothing") {
		t.Errorf("status %d\n%s---\n%s---\nwant\n%s", rv, out, stderr, want)
	}
	// The name is matched whole: a library's name is asked of both.
	if len(f.calls) != 5 {
		t.Errorf("ran %q", f.calls)
	}

	// --installed asks the package database, and has no repository.
	f = &fake{answers: answers{q("-s", "provides", "^(cmd:)?awk-[^-]+$"): {out: "gawk-5.4.2_1: awk-0_1\n"}}}
	if out, _, rv := slx(t, f, "-r", r, "provides", "-i", "awk"); rv != 0 || out != "PACKAGE           PROVIDES\n[*] gawk-5.4.2_1  virtual awk\n" {
		t.Errorf("--installed: status %d\n%s", rv, out)
	}

	// --json: what was found, the status of what was not.
	f = &fake{answers: answers{q("-Rs", "provides", "^(cmd:)?htop-[^-]+$"): {out: "htop-3.5.3_1: cmd:htop-3.5.3_1 (https://r)\n"}}}
	out, _, rv = slx(t, f, "-r", r, "--json", "provides", "htop", "nothing")
	var got []provider
	if err := json.Unmarshal([]byte(out), &got); err != nil || rv != 2 ||
		!reflect.DeepEqual(got, []provider{{Name: "htop", Kind: "command", Pkgver: "htop-3.5.3_1", Installed: true, Repository: "https://r"}}) {
		t.Errorf("--json: status %d, %v\n%s", rv, err, out)
	}

	// A library by its path is the library.
	f = &fake{answers: answers{q("-Rs", "shlib-provides", "^libssl\\.so\\.3$"): {out: "libssl3-3.5.10_1: libssl.so.3 (https://r)\n"}}}
	if out, _, rv := slx(t, f, "-r", r, "provides", "/usr/lib/libssl.so.3"); rv != 0 || !strings.Contains(out, "library libssl.so.3") {
		t.Errorf("a library's path: status %d\n%s", rv, out)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "provides", "/usr/lib/htop"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "neither a command") {
		t.Errorf("not a library in lib: status %d\n%s", rv, stderr)
	}
	// A path out of the directories of commands is search-file's.
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "provides", "/etc/fstab"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "search-file -a /etc/fstab") {
		t.Errorf("a file: status %d, ran %q\n%s", rv, f.calls, stderr)
	}

	// A tool that fails says why, with its status.
	f = &fake{answers: answers{q("-Rs", "provides", "^(cmd:)?htop-[^-]+$"): {out: "ERROR: something\n", rv: 5}}}
	if _, stderr, rv := slx(t, f, "-r", r, "provides", "htop"); rv != 5 || !strings.Contains(stderr, "ERROR: something") {
		t.Errorf("failing: status %d\n%s", rv, stderr)
	}
}

// provides --hint: the line a shell prints for a command it did not
// find, or nothing.
func TestProvidesHint(t *testing.T) {
	// nvi has vi as it is installed; foo has not bar yet.
	r := root(t)
	os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>foo</key><dict><key>pkgver</key><string>foo-1_1</string><key>state</key><string>installed</string></dict>
<key>nvi</key><dict><key>pkgver</key><string>nvi-1.81_1</string><key>provides</key><array><string>cmd:vi-1.81_1</string></array><key>state</key><string>installed</string></dict>
</dict></plist>
`), 0o644)
	q := func(re string) string {
		return "xbps-query -r " + r + " -Rs --regex --property=provides -- " + re
	}
	cases := []struct {
		name, out string
		rv        int
		want      string
	}{
		{"htop", "htop-3.5.3_1: cmd:htop-3.5.3_1 (https://r)\nhtop-3.5.2_1: cmd:htop-3.5.2_1 (https://v)\n", 0,
			"htop: command not found; \"slxbps install htop\" installs it\n"},
		{"ed", "ed-1_1: cmd:ed-1_1 (https://r)\nbusybox-1_1: cmd:ed-0_1 (https://r)\n", 0,
			"ed: command not found; it is in ed and busybox: \"slxbps install PACKAGE\" installs one\n"},
		{"many", "a-1_1: cmd:many-1_1 (r)\nb-1_1: cmd:many-1_1 (r)\nc-1_1: cmd:many-1_1 (r)\nd-1_1: cmd:many-1_1 (r)\ne-1_1: cmd:many-1_1 (r)\nf-1_1: cmd:many-1_1 (r)\n", 0,
			"many: command not found; it is in a, b, c, d and 2 more: \"slxbps install PACKAGE\" installs one\n"},
		// Installed, of another version: not to be installed again.
		{"vi", "busybox-1_1: cmd:vi-0_1 (r)\nnvi-1.82_1: cmd:vi-1.82_1 (r)\n", 0,
			"vi: command not found; the installed package nvi has it: its directory may not be in PATH, or \"slxbps alternatives\" chose another\n"},
		{"bar", "foo-2_1: cmd:bar-2_1 (r)\n", 0,
			"bar: command not found; the version of foo in the repositories has it: \"slxbps upgrade foo\" brings it\n"},
		// The tool searches with REG_ICASE: LS is not ls.
		{"LS", "coreutils-9_1: cmd:ls-9_1 (r)\n", 2, ""},
		{"HTOP", "htop-3_1: cmd:htop-3_1 (r)\n", 2, ""},
		{"nothing", "", 2, ""},
	}
	for _, c := range cases {
		f := &fake{answers: answers{q("^cmd:" + c.name + "-[^-]+$"): {out: c.out}}}
		out, stderr, rv := slx(t, f, "-r", r, "provides", "--hint", "--", c.name)
		if rv != c.rv || out != c.want || stderr != "" {
			t.Errorf("%s: status %d, %q, %q", c.name, rv, out, stderr)
		}
	}
	// A tool that fails, or a path: nothing at all, and not 0.
	f := &fake{answers: answers{q("^cmd:x-[^-]+$"): {out: "ERROR: no index\n", rv: 5}}}
	if out, stderr, rv := slx(t, f, "-r", r, "provides", "--hint", "x"); rv != 5 || out != "" || stderr != "" {
		t.Errorf("failing: status %d, %q, %q", rv, out, stderr)
	}
	f = &fake{}
	if out, stderr, rv := slx(t, f, "-r", r, "provides", "--hint", "./x"); rv != 2 || out != "" || stderr != "" || len(f.calls) != 0 {
		t.Errorf("a path: status %d, %q, %q", rv, out, stderr)
	}
	for _, bad := range [][]string{{"--hint", "a", "b"}, {"--hint", "-i", "a"}, {"--json", "provides", "--hint", "a"}} {
		args := append([]string{"-r", r}, bad...)
		if bad[0] != "--json" {
			args = append([]string{"-r", r, "provides"}, bad...)
		}
		if _, _, rv := slx(t, &fake{}, args...); rv != exitUsage {
			t.Errorf("%q: status %d", bad, rv)
		}
	}
}

// xbps-query searches with REG_ICASE: what it finds of another case
// is not what was asked.
func TestProvidesCase(t *testing.T) {
	r := root(t)
	q := "xbps-query -r " + r + " -Rs --regex --property=provides -- ^(cmd:)?LS-[^-]+$"
	f := &fake{answers: answers{q: {out: "coreutils-9_1: cmd:ls-9_1 (r)\n"}}}
	out, stderr, rv := slx(t, f, "-r", r, "provides", "LS")
	if rv != 2 || out != "" || !strings.Contains(stderr, "nothing in the repositories provides LS") {
		t.Errorf("status %d, %q, %q", rv, out, stderr)
	}
	for _, c := range []struct {
		value, name string
		want        bool
	}{{"cmd:ls-9_1", "ls", true}, {"cmd:ls-9_1", "LS", false}, {"awk-0_1", "awk", true}, {"libGL.so.1", "libgl.so.1", false},
		{"libGL.so.1", "libGL.so.1", true}, {"cmd:g++-14_1", "g++", true}, {"cmd:ls-x-9_1", "ls", false}, {"cmd:ls-", "ls", false}} {
		if got := providesExactly(c.value, c.name); got != c.want {
			t.Errorf("providesExactly(%q, %q) = %v", c.value, c.name, got)
		}
	}
}
