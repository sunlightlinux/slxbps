package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// What the system needs to work is not removed without
// --ignore-safety: the base meta packages and all they depend on,
// xbps and slinit. What goes is asked of a dry run of the tool first.
func TestSafety(t *testing.T) {
	type answers = map[string]struct {
		out string
		rv  int
	}
	r := root(t, "base-system-0.114_1 glibc bash", "glibc-2.41_1 +auto", "bash-5.3_1 +auto readline",
		"readline-8.3_1 +auto", "xbps-0.60.7_1", "slinit-4.15.0_1", "foo-1.0_1", "sunlight-base-0.1_7")
	dry := func(args, out string) answers {
		return answers{"xbps-remove -r " + r + " " + args: {out: out}}
	}
	for _, c := range []struct {
		line    string
		dry     string // the arguments of the dry run, "" for none
		planned string // what the dry run says goes
		refused string // "" when it is not refused
	}{
		// Through bash, readline is needed by base-system too.
		{"remove readline", "-y -n -- readline", "readline-8.3_1 remove x86_64 /r 100 0\n", "readline-8.3_1 (needed by base-system)"},
		{"autoremove base-system", "-y -R -n -- base-system",
			"base-system-0.114_1 remove x86_64 /r 1 0\nbash-5.3_1 remove x86_64 /r 1 0\nglibc-2.41_1 remove x86_64 /r 1 0\n",
			"base-system-0.114_1 (a base meta package)\n  bash-5.3_1 (needed by base-system)\n  glibc-2.41_1 (needed by base-system)"},
		{"remove xbps", "-y -n -- xbps", "xbps-0.60.7_1 remove x86_64 /r 1 0\n", "xbps-0.60.7_1 (the package manager)"},
		{"remove-orphans", "-y -o -n", "slinit-4.15.0_1 remove x86_64 /r 1 0\n", "slinit-4.15.0_1 (the init system)"},
		{"remove sunlight-base", "-y -n -- sunlight-base", "sunlight-base-0.1_7 remove x86_64 /r 1 0\n", "sunlight-base-0.1_7 (a base meta package)"},
		// A dry run is refused as the operation would be, and asks
		// with -n once.
		{"-n remove glibc", "-y -n -- glibc", "glibc-2.41_1 remove x86_64 /r 1 0\n", "glibc-2.41_1 (needed by base-system)"},
		// What is not protected goes, after the dry run.
		{"remove foo", "-y -n -- foo", "foo-1.0_1 remove x86_64 /r 1 0\n", ""},
		// --ignore-safety asks nothing.
		{"remove --ignore-safety glibc", "", "", ""},
	} {
		f := &fake{}
		if c.dry != "" {
			f.answers = dry(c.dry, c.planned)
		}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-y"}, strings.Fields(c.line)...)...)
		if c.refused != "" {
			want := []string{"xbps-remove -r " + r + " " + c.dry}
			if rv != exitFailure || !strings.Contains(stderr, "not removed:\n  "+c.refused+"\nNothing was changed. --ignore-safety") || !reflect.DeepEqual(f.calls, want) {
				t.Errorf("%s: status %d, ran %q\n%s", c.line, rv, f.calls, stderr)
			}
			continue
		}
		if rv != 0 || stderr != "" {
			t.Errorf("%s: status %d, ran %q\n%s", c.line, rv, f.calls, stderr)
		}
		last := f.calls[len(f.calls)-1]
		if strings.Contains(last, " -n") {
			t.Errorf("%s: the removal was not run: %q", c.line, f.calls)
		}
		if (c.dry == "") != (len(f.calls) == 1) {
			t.Errorf("%s: ran %q", c.line, f.calls)
		}
	}

	// A dry run that fails is the answer: the removal would fail the
	// same way, and is not run to say it twice.
	f0 := &fake{answers: answers{"xbps-remove -r " + r + " -y -n -- foo": {out: "foo-1.0_1 in transaction breaks installed pkg `bar-1_1'\n", rv: 19}}}
	if out, _, rv := slx(t, f0, "-r", r, "-y", "remove", "foo"); rv != 19 || len(f0.calls) != 1 || !strings.Contains(out, "breaks installed pkg") {
		t.Errorf("failing dry run: status %d, ran %q\n%s", rv, f0.calls, out)
	}

	// A root without any protected package asks no dry run.
	plain := root(t, "foo-1.0_1")
	f := &fake{}
	if _, _, rv := slx(t, f, "-r", plain, "-y", "remove", "foo"); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-remove -r " + plain + " -y -- foo"}) {
		t.Errorf("plain root: status %d, ran %q", rv, f.calls)
	}

	// Going back that would remove slinit is refused too; with
	// --ignore-safety it goes on.
	r = root(t, "foo-1.0_1")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	setPkgdb(t, r, "foo-1.0_1", "slinit-4.15.0_1")
	tb := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: tb.run}
	if rv := dispatch(e, []string{"-r", r, "-y", "history", "--undo"}); rv != exitFailure || len(tb.calls) != 0 ||
		!strings.Contains(errb.String(), "not removed:\n  slinit (the init system)") {
		t.Errorf("undo: status %d, ran %q\n%s", rv, tb.calls, errb.String())
	}
	e = &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: tb.run}
	if rv := dispatch(e, []string{"-r", r, "-y", "history", "--undo", "--ignore-safety"}); rv != 0 ||
		!reflect.DeepEqual(tb.calls, []string{"xbps-remove -r " + r + " -y -- slinit"}) {
		t.Errorf("undo --ignore-safety: status %d, ran %q", rv, tb.calls)
	}
	// Elsewhere than with --takeback or --undo it is a mistake.
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--ignore-safety"); rv != exitUsage || !strings.Contains(stderr, "--ignore-safety is for --takeback and --undo") {
		t.Errorf("history --ignore-safety: status %d, %q", rv, stderr)
	}
}

// The kernel is found by the package that has its modules.
func TestKernelPackage(t *testing.T) {
	r := root(t, "linux-next-7.3.0_3", "linux-next-full-7.3.0_7", "linuxconsoletools-1.8_1", "foo-1.0_1")
	files := func(name string, paths ...string) {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict><key>files</key><array>`)
		for _, p := range paths {
			b.WriteString("<dict><key>file</key><string>" + p + "</string></dict>")
		}
		b.WriteString("</array></dict></plist>\n")
		if err := os.WriteFile(filepath.Join(r, "var/db/xbps", "."+name+"-files.plist"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files("linux-next", "/usr/lib/modules/7.3.0-lowlatency-sunlight-n3/kernel/a.ko", "/boot/vmlinuz-7.3.0-lowlatency-sunlight-n3")
	files("linux-next-full", "/usr/lib/modules/7.3.0-lowlatency-sunlight-nf6/kernel/a.ko")
	files("linuxconsoletools", "/usr/bin/jstest")
	files("foo", "/usr/lib/modules/7.3.0-x/kernel/a.ko")
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: (&fake{}).run}
	e.opts = options{"rootdir": {r}}
	h, err := e.handle()
	if err != nil {
		t.Fatal(err)
	}
	for release, want := range map[string]string{
		"7.3.0-lowlatency-sunlight-n3":  "linux-next",
		"7.3.0-lowlatency-sunlight-nf6": "linux-next-full",
		"7.3.0-lowlatency-sunlight":     "", // a prefix of another is not it
		"7.3.0-x":                       "", // only linux* packages
		"":                              "",
	} {
		if got := kernelPackage(h, release); got != want {
			t.Errorf("%q: %q, want %q", release, got, want)
		}
	}
	// A root that is not the running system has no running kernel.
	if got := runningKernel(h); got != "" {
		t.Errorf("runningKernel of %s: %q", r, got)
	}
}
