package main

import (
	"encoding/json"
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
