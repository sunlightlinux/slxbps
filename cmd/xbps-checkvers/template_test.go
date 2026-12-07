package main

import (
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// parse reads a template with a shell that answers from a table.
func parse(text string) (*plist.Dict, []string, *failure) {
	var seen []string
	t := &template{fname: "x/template", buf: cstr([]byte(text)), env: plist.NewDict(),
		sh: func(cmd string) ([]byte, bool) {
			switch cmd {
			case "ver":
				return []byte("1.2"), true
			case "fail":
				return []byte("out"), false
			}
			return nil, true
		},
		dbg: func(key, val string) { seen = append(seen, key+"="+val) }}
	f := t.getPkgver()
	return t.env, seen, f
}

// What the C tool makes of each of these was read off its output; see
// tests/container/cases/checkvers.cases, which has them all.
func TestGetPkgver(t *testing.T) {
	for _, tc := range []struct {
		name, text       string
		pkgname, version string
		revision         string
	}{
		{"plain", "# c\npkgname=a\nversion=1.0\nrevision=2\n", "a", "1.0", "2"},
		{"quotes", "pkgname=\"a\"\nversion=\"1.0\"\nrevision=\"2\"\n", "a", "1.0", "2"},
		{"open quote", "pkgname=\"a\nversion=1.0\"\nrevision=2\n", "a", "1.0", "2"},
		{"comment", "pkgname=a # c\nversion=1.0 # one # two\nrevision=2\t #\n", "a", "1.0 # one", "2"},
		{"comment after quote", "pkgname=\"a\" # c\nversion=1\nrevision=2\n", "a\"", "1", "2"},
		{"hash without space", "pkgname=a#1\nversion=1\nrevision=2\n", "a#1", "1", "2"},
		{"variables", "_a=9\n_b=x\npkgname=${_b}y\nversion=${_a}.$_a\nrevision=2\n", "xy", "9.9", "2"},
		{"modifiers", "_n=xz-utils\npkgname=${_n%-*}${_n#xz}${_n/a/b}${_n:0:2}\nversion=1\nrevision=2\n",
			"xz-utilsxz-utilsxz-utilsxz-utils", "1", "2"},
		{"undefined", "pkgname=$nosuch${nosuch}${nosuch:-x}\nversion=1\nrevision=2\n", "NULLNULLNULL", "1", "2"},
		{"self", "pkgname=a\nversion=$pkgname$version\nrevision=${revision}\n", "a", "aNULL", "NULL"},
		{"dollars", "pkgname=a\nversion=$$$x${}${#}${#x}${%}}\nrevision=1$\n", "a", "$$NULL}}}}}", "1$"},
		{"lone dollar", "pkgname=a\nversion=$\nrevision=\"1$\"\n", "a", "$", "1$"},
		{"command", "pkgname=a$(ver)b\nversion=$(ver)$()\nrevision=2\n", "a1.2b", "1.2", "2"},
		{"skipped lines", ". file\nunset pkgname=b\n# pkgname=c\n\n\npkgname=a\nversion=1\nrevision=2\n", "a", "1", "2"},
		{"indented", "pkgname=a\n\tversion=0\nversion=1\nrevision=2\n", "a", "1", "2"},
		{"borrowed", "pkgname=a\nversion=1\ndo_install() {\n\t:\n}\nrevision=2\n", "a", "1", "2"},
		{"third ends it", "pkgname=a\nversion=1\nrevision=2\nversion=3\nno newline", "a", "1", "2"},
		{"longer names", "pkgnames=x\nversions=y\nrevisions=z\npkgname=a\nversion=1\nrevision=2\n", "a", "1", "2"},
		{"multi-line", "depends=\"\n one\"\npkgname=a\nversion=1\nrevision=2\n", "a", "1", "2"},
		{"crlf", "pkgname=a\r\nversion=1\r\nrevision=2\r\n", "a\r", "1\r", "2\r"},
		{"key of 128", strings.Repeat("k", 128) + "=1\npkgname=a\nversion=1\nrevision=2\n", "a", "1", "2"},
	} {
		env, _, f := parse(tc.text)
		if f != nil {
			t.Errorf("%s: failed: %+v", tc.name, f)
			continue
		}
		if got := env.Str("pkgname"); got != tc.pkgname {
			t.Errorf("%s: pkgname %q, want %q", tc.name, got, tc.pkgname)
		}
		if got := env.Str("version"); got != tc.version {
			t.Errorf("%s: version %q, want %q", tc.name, got, tc.version)
		}
		if got := env.Str("revision"); got != tc.revision {
			t.Errorf("%s: revision %q, want %q", tc.name, got, tc.revision)
		}
	}
}

// Templates that yield less than the three variables, without failing:
// the caller reports them.
func TestGetPkgverMissing(t *testing.T) {
	for _, text := range []string{
		"",
		"\n\n",
		"pkgname=a\nversion=1\n",
		"pkgname=a\nversion=\nrevision=1\n",
		"pkgname=a\nversion=\"\"\nrevision=1\n",
		"pkgname=a\nversion= #1\nrevision=1\n",
		// "p", "v" and "r" are counted as the three, and end the reading
		"p=a\npkgname=a\nversion=1\nrevision=2\n",
		"rev=a\nvers=1\npkgn=1\npkgname=a\nversion=1\nrevision=1\n",
		"=a\npkgname=a\nversion=1\nrevision=1\n",
		"pkgname=a\npkgname=b\npkgname=c\nversion=1\nrevision=1\n",
		"x=\"\n",
	} {
		env, _, f := parse(text)
		if f != nil {
			t.Errorf("%q: failed: %+v", text, f)
			continue
		}
		_, ok1 := env.GetString("pkgname")
		_, ok2 := env.GetString("version")
		_, ok3 := env.GetString("revision")
		if ok1 && ok2 && ok3 {
			t.Errorf("%q: all three variables found", text)
		}
	}
}

func TestGetPkgverFailures(t *testing.T) {
	syntax := "ERROR: syntax error: in file 'x/template'\n"
	for _, tc := range []struct {
		text string
		want failure
	}{
		{"pkgname=a\nversion=${x\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=\"${x\"\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=${x!}\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=${x%y\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=${x%y #}\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=$(ver\nrevision=1\n", failure{msg: syntax}},
		{"pkgname=a\nversion=$(fail)\nrevision=1\n",
			failure{msg: "ERROR: Shell cmd failed: 'fail' for template 'x/template': No such file or directory\n"}},
		{"pkgname=a\nversion=$" + strings.Repeat("v", 1024) + "\nrevision=1\n", failure{msg: "ERROR: out of memory\n"}},
		{strings.Repeat("k", 129) + "=1\n", failure{msg: "ERROR: xbps_dictionary_set failed"}},
		{"pkgname=a\n" + strings.Repeat("k", 120) + "\nrevision=1\n", failure{msg: "ERROR: xbps_dictionary_set failed"}},
		// no newline at the end: assert(p) on a line with '=' ...
		{"pkgname=a\nversion=1\nrevision=1", failure{sig: syscall.SIGABRT, assert: "p", line: 333}},
		{"x=\"", failure{sig: syscall.SIGABRT, assert: "p", line: 333}},
		// ... a read at NULL+1 on one without
		{"pkgname=a\nversion=1\nfoo", failure{sig: syscall.SIGSEGV}},
		{"pkgname=a\n# comment", failure{sig: syscall.SIGSEGV}},
		{"x", failure{sig: syscall.SIGSEGV}},
	} {
		_, _, f := parse(tc.text)
		if f == nil {
			t.Errorf("%q: no failure", tc.text)
		} else if *f != tc.want {
			t.Errorf("%q: %+v, want %+v", tc.text, *f, tc.want)
		}
	}
}

// A line without '=' takes the next line's: its key runs over the lines
// between, its value is all the rest of the file.
func TestGetPkgverBorrowedKey(t *testing.T) {
	_, seen, f := parse("pkgname=a\nversion=1\nfoo() {\n}\nrevision=2\n")
	if f != nil {
		t.Fatalf("failed: %+v", f)
	}
	want := []string{"pkgname=a", "version=1", "foo() {\n}\nrevision=2\n", "}\nrevision=2\n", "revision=2"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Errorf("assignments %q, want %q", seen, want)
	}
}

func TestCheckReverts(t *testing.T) {
	for _, tc := range []struct {
		repover, reverts string
		want             bool
	}{
		{"1.0_1", "", false},
		{"1.0_1", "1.0_1", true},
		{"1.0_1", "0.9_1 1.0_1 1.1_1", true},
		{"1.0_1", "0.9_1 1.1_1", false},
		{"1.0_1", "1", true}, // a prefix is enough
		{"1.0_1", "1.0_12", false},
		{"1.0_1", "0.9_1  1.1_1", true}, // the empty word between two spaces
		{"1.0_1", " 0.9_1", true},
		{"1.0_1", "0.9_1 ", false},
	} {
		if got := checkReverts(tc.repover, tc.reverts); got != tc.want {
			t.Errorf("checkReverts(%q, %q) = %v, want %v", tc.repover, tc.reverts, got, tc.want)
		}
	}
}

func TestDictSet(t *testing.T) {
	d := plist.NewDict()
	if !dictSet(d, strings.Repeat("k", 128), plist.String("v")) {
		t.Error("a key of 128 characters was refused")
	}
	if dictSet(d, strings.Repeat("k", 129), plist.String("v")) {
		t.Error("a key of 129 characters was accepted")
	}
	if !dictSet(d, "", plist.String("v")) {
		t.Error("an empty key was refused")
	}
}
