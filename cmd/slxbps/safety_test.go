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
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--ignore-safety"); rv != exitUsage || !strings.Contains(stderr, "--ignore-safety is for --takeback, --undo and --revert") {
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

// A package that a new one replaces is removed by xbps-install: an
// install or an upgrade that would remove what the system needs is
// refused as a removal is.
func TestSafetyOfInstall(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	r := root(t, "base-system-0.114_1 core", "core-1.0_1 +auto", "xbps-0.60.7_1")
	plan := "xbps-0.60.7_1 remove x86_64 /r 1 0\ncore-1.0_1 remove x86_64 /r 1 0\nevil-1.0_1 install x86_64 /r 1 2\n"
	dry := "xbps-install -n -r " + r + " -y -- evil"
	f := &fake{answers: map[string]answer{dry: {out: plan}}}
	_, stderr, rv := slx(t, f, "-r", r, "-y", "install", "evil")
	if rv != exitFailure || !reflect.DeepEqual(f.calls, []string{dry}) ||
		!strings.Contains(stderr, "not removed:\n  core-1.0_1 (needed by base-system)\n  xbps-0.60.7_1 (the package manager)\n") {
		t.Errorf("install: status %d, ran %q\n%s", rv, f.calls, stderr)
	}
	// What removes nothing protected goes on; --ignore-safety asks
	// nothing; a dry run is a dry run alone.
	f = &fake{answers: map[string]answer{dry: {out: "evil-1.0_1 install x86_64 /r 1 2\n"}}}
	if _, _, rv := slx(t, f, "-r", r, "-y", "install", "evil"); rv != 0 || len(f.calls) != 2 || f.calls[1] != "xbps-install -r "+r+" -y -- evil" {
		t.Errorf("harmless: status %d, ran %q", rv, f.calls)
	}
	f = &fake{answers: map[string]answer{dry: {out: plan}}}
	if _, _, rv := slx(t, f, "-r", r, "-y", "install", "--ignore-safety", "evil"); rv != 0 || len(f.calls) != 1 {
		t.Errorf("--ignore-safety: status %d, ran %q", rv, f.calls)
	}
	f = &fake{answers: map[string]answer{dry: {out: plan}}}
	if _, _, rv := slx(t, f, "-r", r, "-y", "-n", "install", "evil"); rv != 0 || len(f.calls) != 1 {
		t.Errorf("-n: status %d, ran %q", rv, f.calls)
	}
	// With -S the indexes are fetched first, by themselves: the dry
	// run plans with what the run will have, and the run is without -S.
	f = &fake{answers: map[string]answer{dry: {out: plan}}}
	if _, _, rv := slx(t, f, "-r", r, "-y", "install", "-S", "evil"); rv != exitFailure ||
		!reflect.DeepEqual(f.calls, []string{"xbps-install -r " + r + " -y -S", dry}) {
		t.Errorf("-S: status %d, ran %q", rv, f.calls)
	}
	f = &fake{answers: map[string]answer{dry: {out: "evil-1.0_1 install x86_64 /r 1 2\n"}}}
	if _, _, rv := slx(t, f, "-r", r, "-y", "install", "-S", "evil"); rv != 0 || len(f.calls) != 3 || f.calls[2] != "xbps-install -r "+r+" -y -- evil" {
		t.Errorf("-S, harmless: status %d, ran %q", rv, f.calls)
	}
	// A dry run that fails is the answer; the run is not made.
	f = &fake{answers: map[string]answer{dry: {out: "evil-1.0_1 (update) breaks installed pkg `xbps-0.60.7_1'\n", rv: 19}}}
	if out, _, rv := slx(t, f, "-r", r, "-y", "install", "evil"); rv != 19 || len(f.calls) != 1 || !strings.Contains(out, "breaks installed pkg") {
		t.Errorf("failing dry run: status %d, ran %q, %q", rv, f.calls, out)
	}
	up := "xbps-install -n -r " + r + " --repository=/r -y -u"
	f = &fake{answers: map[string]answer{up: {out: plan}}}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "/r", "-y", "--no-history", "upgrade", "--no-sync"); rv != exitFailure || len(f.calls) != 1 || !strings.Contains(stderr, "not removed") {
		t.Errorf("upgrade: status %d, ran %q\n%s", rv, f.calls, stderr)
	}
}

// A package needed only as one provider of a virtual package goes
// while another provider stays, and not when all of them go.
func TestSafetyOfProviders(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	r := root(t, "base-system-0.114_1 awk bash", "bash-5.3_1 +auto", "gawk-5.3_1 +auto", "mawk-1.3_1 +auto", "other-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, _ := os.ReadFile(db)
	s := string(b)
	for _, p := range []string{"gawk-5.3_1", "mawk-1.3_1"} {
		s = strings.Replace(s, "<key>pkgver</key><string>"+p, "<key>provides</key><array><string>awk-0_1</string></array><key>pkgver</key><string>"+p, 1)
	}
	if err := os.WriteFile(db, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		names, refused string
	}{
		{"gawk", ""},
		{"mawk", ""},
		// The one the tree has is refused: the other is not needed.
		{"gawk mawk", "awk-"},
		{"bash", "bash-5.3_1 (needed by base-system)"},
	} {
		dry := "xbps-remove -r " + r + " -y -n -- " + c.names
		var plan string
		for _, n := range strings.Fields(c.names) {
			plan += map[string]string{"gawk": "gawk-5.3_1", "mawk": "mawk-1.3_1", "bash": "bash-5.3_1"}[n] + " remove x86_64 /r 1 0\n"
		}
		f := &fake{answers: map[string]answer{dry: {out: plan}}}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-y", "remove"}, strings.Fields(c.names)...)...)
		switch {
		case c.refused == "" && (rv != 0 || len(f.calls) != 2):
			t.Errorf("%s: status %d, ran %q\n%s", c.names, rv, f.calls, stderr)
		case c.refused != "" && (rv != exitFailure || !strings.Contains(stderr, "not removed:\n  ") || !strings.Contains(stderr, c.refused)):
			t.Errorf("%s: status %d\n%s", c.names, rv, stderr)
		}
	}

	// A provider of two virtual packages, of which it alone provides
	// one, stays.
	r = root(t, "base-system-0.114_1 vi", "mawk-1.3_1 +auto", "gawk-5.3_1 +auto")
	db = filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, _ = os.ReadFile(db)
	s = strings.Replace(string(b), "<key>run_depends</key><array><string>vi&gt;=0</string>", "<key>run_depends</key><array><string>vi&gt;=0</string><string>awk&gt;=0</string>", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>mawk-", "<key>provides</key><array><string>awk-0_1</string><string>vi-0_1</string></array><key>pkgver</key><string>mawk-", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>gawk-", "<key>provides</key><array><string>awk-0_1</string></array><key>pkgver</key><string>gawk-", 1)
	os.WriteFile(db, []byte(s), 0o644)
	f := &fake{answers: map[string]answer{"xbps-remove -r " + r + " -y -n -- mawk": {out: "mawk-1.3_1 remove x86_64 /r 1 0\n"}}}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "remove", "mawk"); rv != exitFailure || !strings.Contains(stderr, "mawk-1.3_1 (needed by base-system)") {
		t.Errorf("sole provider of vi: status %d\n%s", rv, stderr)
	}

	// With another provider of each, it may go; not with the other
	// provider of one of them, though one of the other stays.
	r = root(t, "base-system-0.114_1 vi", "mawk-1.3_1 +auto", "gawk-5.3_1 +auto", "nvi-1.8_1 +auto")
	db = filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, _ = os.ReadFile(db)
	s = strings.Replace(string(b), "<key>run_depends</key><array><string>vi&gt;=0</string>", "<key>run_depends</key><array><string>vi&gt;=0</string><string>awk&gt;=0</string>", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>mawk-", "<key>provides</key><array><string>awk-0_1</string><string>vi-0_1</string></array><key>pkgver</key><string>mawk-", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>gawk-", "<key>provides</key><array><string>awk-0_1</string></array><key>pkgver</key><string>gawk-", 1)
	s = strings.Replace(s, "<key>pkgver</key><string>nvi-", "<key>provides</key><array><string>vi-0_1</string></array><key>pkgver</key><string>nvi-", 1)
	os.WriteFile(db, []byte(s), 0o644)
	for names, refused := range map[string]bool{"mawk": false, "mawk nvi": true} {
		var plan string
		for _, n := range strings.Fields(names) {
			plan += map[string]string{"mawk": "mawk-1.3_1", "nvi": "nvi-1.8_1"}[n] + " remove x86_64 /r 1 0\n"
		}
		f := &fake{answers: map[string]answer{"xbps-remove -r " + r + " -y -n -- " + names: {out: plan}}}
		_, stderr, rv := slx(t, f, append([]string{"-r", r, "-y", "remove"}, strings.Fields(names)...)...)
		if refused != (rv == exitFailure && strings.Contains(stderr, "mawk-1.3_1 (needed by base-system)")) {
			t.Errorf("%s: status %d\n%s", names, rv, stderr)
		}
	}

	// A package that a dependency names stays, though it provides
	// what another package provides too.
	r = root(t, "base-system-0.114_1 bash sh", "bash-5.3_1 +auto", "dash-0.5_1 +auto")
	db = filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, _ = os.ReadFile(db)
	s = string(b)
	for _, p := range []string{"bash-5.3_1", "dash-0.5_1"} {
		s = strings.Replace(s, "<key>pkgver</key><string>"+p, "<key>provides</key><array><string>sh-0_1</string></array><key>pkgver</key><string>"+p, 1)
	}
	os.WriteFile(db, []byte(s), 0o644)
	f = &fake{answers: map[string]answer{"xbps-remove -r " + r + " -y -n -- bash": {out: "bash-5.3_1 remove x86_64 /r 1 0\n"}}}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "remove", "bash"); rv != exitFailure || !strings.Contains(stderr, "bash-5.3_1 (needed by base-system)") {
		t.Errorf("named and a provider: status %d\n%s", rv, stderr)
	}
}

// slxbps is the package manager as xbps is: it is not removed, nor
// replaced by what is not a package manager; but the one goes where
// the other comes in its place, xbps back for slxbps or slxbps for
// xbps.
func TestSafetyOfPackageManagers(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	r := root(t, "slxbps-1.51.1_1", "slinit-4.16.0_1")
	rm := "xbps-remove -r " + r + " -y -n -- slxbps"
	f := &fake{answers: map[string]answer{rm: {out: "slxbps-1.51.1_1 remove x86_64 /r 1 0\n"}}}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "remove", "slxbps"); rv != exitFailure ||
		!strings.Contains(stderr, "not removed:\n  slxbps-1.51.1_1 (the package manager)\n") {
		t.Errorf("remove slxbps: status %d, ran %q\n%s", rv, f.calls, stderr)
	}
	for _, c := range []struct {
		pkg, plan string
		refused   bool
	}{
		// Back to the C tools.
		{"xbps", "slxbps-1.51.1_1 remove x86_64 /r 1 0\nxbps-0.60.7_1 install x86_64 /r 1 2\n", false},
		// Something else in its place.
		{"evil", "slxbps-1.51.1_1 remove x86_64 /r 1 0\nevil-1.0_1 install x86_64 /r 1 2\n", true},
		// The init system does not go for a package manager.
		{"xbps", "slxbps-1.51.1_1 remove x86_64 /r 1 0\nslinit-4.16.0_1 remove x86_64 /r 1 0\nxbps-0.60.7_1 install x86_64 /r 1 2\n", true},
	} {
		dry := "xbps-install -n -r " + r + " -y -- " + c.pkg
		f := &fake{answers: map[string]answer{dry: {out: c.plan}}}
		_, stderr, rv := slx(t, f, "-r", r, "-y", "--no-history", "install", c.pkg)
		if refused := strings.Contains(stderr, "not removed"); refused != c.refused || (rv != 0) != c.refused {
			t.Errorf("install %s over %q: status %d\n%s", c.pkg, c.plan, rv, stderr)
		}
	}
	// And slxbps in the place of xbps.
	r = root(t, "xbps-0.60.7_1")
	dry := "xbps-install -n -r " + r + " -y -- slxbps"
	f = &fake{answers: map[string]answer{dry: {out: "xbps-0.60.7_1 remove x86_64 /r 1 0\nslxbps-1.51.1_1 install x86_64 /r 1 2\n"}}}
	if _, stderr, rv := slx(t, f, "-r", r, "-y", "--no-history", "install", "slxbps"); rv != 0 {
		t.Errorf("slxbps for xbps: status %d\n%s", rv, stderr)
	}
}
