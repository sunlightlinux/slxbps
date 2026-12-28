package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/history"
)

func TestUserinfo(t *testing.T) {
	for u, want := range map[string][]hiddenText{
		"https://me:s3cr3t@a.example/x":             {{"https", "://me:s3cr3t@"}},
		"--repository=http://me:s3cr3t@a.example/x": {{"http", "://me:s3cr3t@"}},
		"https://TOKEN@a.example":                   {{"https", "://TOKEN@"}},
		"https://me:a@b?c#d e@a.example/x@y":        {{"https", "://me:a@b?c#d e@"}},
		"https://me:s%33cr%2Ft%40@a.example/x":      {{"https", "://me:s%33cr%2Ft%40@"}, {"https", "://me:s3cr/t@@"}},
		"https://me:100%@a.example/x":               {{"https", "://me:100%@"}},
		"https://a.example/x@y":                     nil,
		"https://@a.example/x":                      nil,
		"-Rhttps://me:s3cr3t@a.example/x":           {{"https", "://me:s3cr3t@"}},
		"-R=git+ssh-2.0://me@a.example/x":           {{"git+ssh-2.0", "://me@"}},
		"://a@b":                                    nil, // a colon at the end of a write would wait
		"é://a@b":                                   nil,
		"2://a@b":                                   nil,
		"/srv/me:s3cr3t@a/x":                        nil,
		"name@example.org":                          nil,
	} {
		if got := userinfo(u); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", u, got, want)
		}
	}
}

// However the output is cut into writes, the texts are not seen and
// nothing else changes: a password of one letter is hidden in the URL
// and nowhere else.
func TestHider(t *testing.T) {
	texts := []hiddenText{{"http", "://u:a@"}, {"https", "://u:a@x:y@"}, {"ftp", "://://z@"}}
	in := "a http://u:a@host/ https://u:a@x:y@h :// http://u:q@ u:a@ banana é: ftp://://z@ http://http://u:a@ [Y/n] http://u:a"
	want := "a http://***@host/ https://***@h :// http://u:q@ u:a@ banana é: ftp://***@ http://http://***@ [Y/n] http://u:a"
	for n := 1; n <= len(in); n++ {
		var b bytes.Buffer
		h := &hider{w: &b, texts: texts}
		for s := in; s != ""; s = s[min(n, len(s)):] {
			io.WriteString(h, s[:min(n, len(s))])
			if len(h.rest) >= len("://u:a@x:y@") {
				t.Fatalf("%d bytes at a time: %q waits", n, h.rest)
			}
		}
		if h.flush(); b.String() != want {
			t.Fatalf("%d bytes at a time:\n%s\nwant:\n%s", n, b.String(), want)
		}
	}
	// What asks for something is seen before the answer.
	for _, question := range []string{"Do you want to continue? [Y/n] ", "Password:", "Continue at 12:", "http", "C:/"} {
		var b bytes.Buffer
		h := &hider{w: &b, texts: texts}
		if io.WriteString(h, "x\n"+question); b.String() != "x\n"+question {
			t.Errorf("%q waits: %q", question, b.String())
		}
	}
	// The end of the output may be one text and the beginning of another.
	var b bytes.Buffer
	h := &hider{w: &b, texts: texts}
	io.WriteString(h, "x https://u:a@")
	if h.flush(); b.String() != "x https://***@" {
		t.Errorf("at the end: %q", b.String())
	}
	b.Reset()
	io.WriteString(h, "http:")
	if h.flush(); b.String() != "http:" {
		t.Errorf("at the end: %q", b.String())
	}
}

// privateRoot is a root directory with a repository that has a password.
func privateRoot(t *testing.T) string {
	r := root(t)
	conf := filepath.Join(r, "etc/xbps.d/00-a.conf")
	if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("repository=https://me:s3cr3t@a.example/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

// The password of a repository is not in what a tool shows, on standard
// output or standard error, in a file or on a terminal, and is in what
// slxbps reads of it.
func TestToolOutputHidesPasswords(t *testing.T) {
	r := privateRoot(t)
	fakeTool(t, "[ -t 1 ] && echo terminal\necho '1 https://me:s3cr3t@a.example/x'\necho '2 https://me:s3cr3t@a.example/x' >&2\n"+
		"printf '3 http://you:0t'; printf 'her@b.example/ me:s3cr3t\\n'\nprintf '4 https://me:s3cr3t@a.example/x? [Y/n] ' >&2\nexit 5\n")
	e := &env{opts: options{"rootdir": {r}, "repository": {"http://you:0ther@b.example/"}}}
	all := []string{"1 https://***@a.example/x", "2 https://***@a.example/x", "3 http://***@b.example/ me:s3cr3t", "4 https://***@a.example/x? [Y/n] "}
	run := func(out io.Writer) func() {
		return func() {
			if rv := e.runTool("xbps-install", nil, out); rv != 5 {
				t.Errorf("status %d", rv)
			}
		}
	}
	for _, copied := range []bool{false, true} {
		var out io.Writer
		tee := &teeErr{}
		if copied {
			out = tee
		}
		if got, want := shownIn(t, true, run(out)), "terminal\n"+strings.Join(all, "\n"); got != want {
			t.Errorf("on a terminal, copy %v:\n%s\nwant:\n%s", copied, got, want)
		}
		got := shownIn(t, false, run(out))
		if strings.Contains(got, "://me:") || strings.Contains(got, "://you:") || strings.Count(got, "://***@") != 4 {
			t.Errorf("in a pipe, copy %v:\n%s", copied, got)
		}
		if copied && strings.Count(tee.String(), "2 https://me:s3cr3t@") != 2 {
			t.Errorf("the copy: %q", tee.String())
		}
	}
	var read, held bytes.Buffer
	if got := shownIn(t, false, run(&apart{&read, &held})); got != "" || held.String() != all[1]+"\n"+all[3] || !strings.HasPrefix(read.String(), "1 https://me:s3cr3t@") {
		t.Errorf("apart: %q, %q, %q", got, read.String(), held.String())
	}
}

// The debugging output of a tool names the repository a package came
// from: it is hidden there, though nothing in xbps.d has it now.
func TestDebugHidesPasswordOfPkgdb(t *testing.T) {
	r := root(t, "a-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	with := strings.Replace(string(data), "<key>state</key>", "<key>repository</key><string>https://me:s3cr3t@gone.example/x</string><key>state</key>", 1)
	if err := os.WriteFile(db, []byte(with), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, "echo '[DEBUG] stored (https://me:s3cr3t@gone.example/x)' >&2\n")
	e := &env{opts: options{"rootdir": {r}, "debug": {""}}}
	if got := shownIn(t, false, func() { e.runTool("xbps-install", nil, nil) }); got != "[DEBUG] stored (https://***@gone.example/x)\n" {
		t.Error(got)
	}
}

// Without a password in a URL the output of a tool is that of slxbps
// itself: nothing passes through here.
func TestNothingToHide(t *testing.T) {
	r := root(t)
	fakeTool(t, "[ /proc/self/fd/1 -ef /proc/$PPID/fd/1 ] && exit 0; exit 1\n")
	e := &env{opts: options{"rootdir": {r}, "repository": {"https://b.example/"}}}
	if n := e.hidden([]string{"-y", "--", "a@b"}); n != nil {
		t.Errorf("hidden: %q", n)
	}
	if rv := e.runTool("xbps-install", nil, nil); rv != 0 {
		t.Error("the tool has another standard output than this command")
	}
}

// What slxbps read of a tool, and shows after it, has no password either.
func TestShownLaterHidesPasswords(t *testing.T) {
	const said = "[DEBUG] added repository https://me:s3cr3t@a.example/x\n"
	for _, args := range [][]string{
		{"--json", "check"}, {"-y", "check", "--reinstall"},
		{"-v", "-n", "install", "a"}, {"-v", "-n", "fetch", "a"}, {"-v", "-n", "upgrade"}, {"-v", "-n", "remove", "a"},
		{"-v", "search", "a"}, {"-v", "list-available", "--uninstalled"},
	} {
		r := privateRoot(t)
		putPkgdb(t, r)
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, out io.Writer) int {
			io.WriteString(out, said)
			return 0
		}}
		dispatch(e, append([]string{"-r", r}, args...))
		if got := out.String() + errb.String(); strings.Contains(got, "s3cr3t") || !strings.Contains(got, "added repository https://***@a.example/x") {
			t.Errorf("%q: %q", args, got)
		}
	}
	// What fails in the dry run ahead of the operation is said as it was.
	for _, args := range [][]string{{"-y", "remove", "a"}, {"-y", "install", "b"}, {"provides", "a"}, {"info", "--short", "a"}} {
		r := privateRoot(t)
		putPkgdb(t, r)
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, out io.Writer) int {
			if out != nil {
				io.WriteString(out, said)
			}
			return 1
		}}
		dispatch(e, append([]string{"-r", r}, args...))
		if got := out.String() + errb.String(); strings.Contains(got, "s3cr3t") || !strings.Contains(got, "repository https://***@") {
			t.Errorf("%q, failing: %q", args, got)
		}
	}
}

// putPkgdb gives r a package database with a in it.
func putPkgdb(t *testing.T, r string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root(t, "a-1.0_1", "base-system-1_1"), "var/db/xbps/pkgdb-0.38.plist"))
	if err == nil {
		err = os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), data, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The two ways of a tool's output that do not end in the standard output
// and the standard error of this command each by itself: all of it to the
// second, and line by line on a terminal.
func TestOtherWaysHidePasswords(t *testing.T) {
	r := privateRoot(t)
	fakeTool(t, "[ -t 1 ] && echo terminal; echo '1 https://me:s3cr3t@a.example/x'; printf '2 https://me:s3cr3t@a.example/x? [Y/n] ' >&2\n")
	e := &env{opts: options{"rootdir": {r}}}
	e.run = e.runTool
	const lines = "1 https://***@a.example/x\n2 https://***@a.example/x? [Y/n] "
	for _, terminal := range []bool{true, false} {
		want := lines
		if terminal {
			want = "terminal\n" + lines
		}
		if got := shownIn(t, terminal, func() {
			stdout, err := os.Create(filepath.Join(r, "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			defer stdout.Close()
			os.Stdout = stdout
			e.fetchIndexes(os.Stderr)
			if fi, err := stdout.Stat(); err != nil || fi.Size() != 0 {
				t.Errorf("standard output: %v, %v", fi, err)
			}
		}); got != want {
			t.Errorf("all to standard error, terminal %v: %q", terminal, got)
		}
	}
	is := isTerminal
	defer func() { isTerminal = is }()
	isTerminal = func(io.Writer) bool { return true }
	var out bytes.Buffer
	e.stdout = &out
	e.forTerminal(false, func(w io.Writer) int {
		io.WriteString(w, "a-1_1: x (https://me:s3c")
		io.WriteString(w, "r3t@a.example/x)\n")
		return 0
	})
	if out.String() != "a-1_1: x (https://***@a.example/x)\n" {
		t.Errorf("line by line: %q", out.String())
	}
}

// The same of what is read on the way: the errors of the update check of
// status, held back until the tables are ready, those of making an index
// of package files, and those of looking which way back can be gone.
func TestReadOnTheWayHidesPasswords(t *testing.T) {
	const said, want = "ERROR: https://me:s3cr3t@a.example/x: no\n", "ERROR: https://***@a.example/x: no"
	r := privateRoot(t)
	putPkgdb(t, r)
	var errb bytes.Buffer
	e := &env{opts: options{"rootdir": {r}}, stdout: io.Discard, stderr: &errb}
	e.run = func(tool string, args []string, out io.Writer) int {
		if a, ok := out.(*apart); ok {
			io.WriteString(a.err, said)
		} else if out != nil {
			io.WriteString(out, said)
		}
		return 1
	}
	seen := func(where, got string) {
		t.Helper()
		if strings.Contains(got, "s3cr3t") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", where, got)
		}
	}
	upgradesBeside(e)()
	seen("status", errb.String())
	if err := indexFiles(e, []string{"a-1.0_1.noarch.xbps"}); err == nil {
		t.Error("indexFiles: no error")
	} else {
		seen("indexFiles", err.Error())
	}
	errb.Reset()
	if _, rv := orderOfSteps(e, &history.Plan{Install: []string{"a-0.9_1"}, Remove: []string{"b"}}, nil, nil, false); rv != exitFailure {
		t.Errorf("orderOfSteps: status %d", rv)
	}
	seen("going back", errb.String())
}
