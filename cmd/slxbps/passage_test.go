package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// upper is a filter that is seen: it writes in capitals, and holds back
// the last byte until there is another or the end.
func upper(w io.Writer) (io.Writer, func()) {
	u := &upperWriter{w: w}
	return u, func() { w.Write(bytes.ToUpper(u.rest)) }
}

type upperWriter struct {
	w    io.Writer
	rest []byte
}

func (u *upperWriter) Write(p []byte) (int, error) {
	all := append(u.rest, p...)
	u.w.Write(bytes.ToUpper(all[:len(all)-1]))
	u.rest = []byte{all[len(all)-1]}
	return len(p), nil
}

// A filter of what the user sees does not change the order, takes the
// terminal from the tool, or gets into what slxbps reads.
func TestFilteredOutputInOrder(t *testing.T) {
	fakeTool(t, "[ -t 1 ] && echo terminal\ni=0; while [ $i -lt 200 ]; do echo out; echo err >&2; i=$((i+1)); done\n")
	all := strings.Repeat("OUT\nERR\n", 200)
	sorted := func(s string) string {
		b := []byte(s)
		slices.Sort(b)
		return string(b)
	}
	for _, terminal := range []bool{true, false} {
		for _, out := range []io.Writer{nil, &teeErr{}} {
			want := all
			got := shownIn(t, terminal, func() { runFiltered("xbps-install", nil, out, upper) })
			rest, ok := strings.CutPrefix(got, "TERMINAL\n")
			if !terminal {
				// Two streams, all of each.
				rest, want = sorted(rest), sorted(want)
			}
			if ok != terminal || rest != want {
				t.Errorf("terminal %v, %T: %.300q", terminal, out, got)
			}
			// Off a terminal the tools hold back standard output, and it
			// would come in the middle of an error.
			if b, ok := out.(*teeErr); ok && !(terminal && strings.Contains(b.String(), "out\nerr\n") || b.String() == strings.Repeat("err\n", 200)) {
				t.Errorf("terminal %v: the copy: %.300q", terminal, b.String())
			}
		}
	}
	var both both
	if got := shownIn(t, false, func() { runFiltered("xbps-install", nil, &both, upper) }); got != "" || both.String() != strings.ToLower(all) {
		t.Errorf("read, not shown: %q, %.300q", got, both.String())
	}
	// Held back, to be shown later: what is read is as it was written.
	var read, held bytes.Buffer
	runFiltered("xbps-install", nil, &apart{&read, &held}, upper)
	if read.String() != strings.Repeat("out\n", 200) || held.String() != strings.Repeat("ERR\n", 200) {
		t.Errorf("apart: %.100q, %.100q", read.String(), held.String())
	}
}

// Where the two are not one place, what went to standard output comes
// before what was written to standard error after it: no question is
// shown before its list.
func TestListBeforeQuestion(t *testing.T) {
	fakeTool(t, "i=0; while [ $i -lt 300 ]; do echo list; printf '?' >&2; i=$((i+1)); done\n")
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	other, err := os.Create(t.TempDir() + "/stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	os.Stdout, os.Stderr = null, other
	var got bytes.Buffer
	runFiltered("xbps-install", nil, nil, func(io.Writer) (io.Writer, func()) { return &got, func() {} })
	lists, questions := 0, 0
	for _, c := range got.String() {
		switch c {
		case '\n':
			lists++
		case '?':
			if questions++; questions > lists {
				t.Fatalf("question %d is shown after %d lists", questions, lists)
			}
		}
	}
	if questions != 300 || lists != 300 {
		t.Errorf("%d questions, %d lists", questions, lists)
	}
}

// nobodyReads runs f with outputs that nobody reads any more (| head).
func nobodyReads(t *testing.T, f func()) {
	t.Helper()
	here, ours, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	here.Close()
	defer ours.Close()
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	os.Stdout, os.Stderr = ours, ours
	f()
}

// The tool finds that out by itself, with a signal. With a filter it is
// slxbps that does: the tool is not stopped in the middle of what it
// does, but does not get to ask what nobody sees.
func TestOutputNobodyReads(t *testing.T) {
	fakeTool(t, "i=0; while [ $i -lt 20000 ]; do echo out; echo err >&2; i=$((i+1)); done; exit 5\n")
	nobodyReads(t, func() {
		if rv := runTool("xbps-install", nil, &teeErr{}); rv != 141 {
			t.Errorf("no filter: status %d, want that of SIGPIPE", rv)
		}
		var w teeErr
		if rv := runFiltered("xbps-install", nil, &w, upper); rv != 5 || strings.Count(w.String(), "err\n") != 20000 {
			t.Errorf("a filter: status %d, %d bytes read", rv, w.Len())
		}
	})
	fakeTool(t, "echo list; printf 'Do you want to continue?' >&2; printf ' [Y/n] ' >&2; exec sleep 20\n")
	nobodyReads(t, func() {
		same := func(w io.Writer) (io.Writer, func()) { return w, func() {} }
		if rv := runFiltered("xbps-install", nil, &teeErr{}, same); rv != 128+int(syscall.SIGTERM) {
			t.Errorf("a question nobody sees: status %d", rv)
		}
	})
}

// What a script of a package writes, or the tool after its question was
// answered, does not stop it, whatever it looks like.
func TestScriptThatAsks(t *testing.T) {
	const asks = "printf 'Do you want to continue? [Y/n] ' >&2; sleep 0.3"
	same := func(w io.Writer) (io.Writer, func()) { return w, func() {} }
	for script, args := range map[string][]string{
		asks:                                {"-y", "foo"},
		asks + "; :":                        {"-uy"},
		"printf 'Go on? [Y/n] '; sleep 0.3": nil,
	} {
		fakeTool(t, script+"; exit 5\n")
		nobodyReads(t, func() {
			if rv := runFiltered("xbps-install", args, &teeErr{}, same); rv != 5 {
				t.Errorf("%s, %q: status %d", script, args, rv)
			}
		})
	}
	for args, want := range map[string]bool{
		"xbps-reconfigure foo": false, "xbps-install foo": true, "xbps-install -y foo": false, "xbps-install --yes foo": false,
		"xbps-install -Suy": false, "xbps-install foo -Sy": false, "xbps-remove -Ry foo": false, "xbps-remove -R foo": true,
		// A "y" that is not the option.
		"xbps-install -r/my foo": true, "xbps-install -r -y foo": true, "xbps-install -Sc/y/z foo": true, "xbps-remove -- -y": true,
		// Nothing but the indexes is fetched.
		"xbps-install -y -S": true, "xbps-install -r /my -iy --repository=/x --sync": true, "xbps-install -yS -- foo": false,
	} {
		if a := strings.Fields(args); mayAsk(a[0], a[1:]) != want {
			t.Errorf("%s: asks %v, want %v", args, !want, want)
		}
	}
	fakeTool(t, "printf 'Do you want to import this public key? [Y/n] ' >&2; exec sleep 5\n")
	nobodyReads(t, func() {
		if rv := runFiltered("xbps-install", []string{"-y", "-S"}, &teeErr{}, same); rv != 128+int(syscall.SIGTERM) {
			t.Errorf("a key nobody is asked about, with -y -S: status %d", rv)
		}
	})

	// The reader goes when it has seen the question.
	left := filepath.Join(t.TempDir(), "left")
	fakeTool(t, "printf 'Do you want to continue? [Y/n] ' >&2; while [ ! -e '"+left+"' ]; do sleep 0.02; done; "+asks+"; exit 5\n")
	here, ours, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ours.Close()
	go func() {
		var got []byte
		for buf := make([]byte, 100); !bytes.HasSuffix(got, []byte("[Y/n] ")); {
			n, err := here.Read(buf)
			if err != nil {
				break
			}
			got = append(got, buf[:n]...)
		}
		here.Close()
		os.WriteFile(left, nil, 0o644)
	}()
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	os.Stdout, os.Stderr = ours, ours
	if rv := runFiltered("xbps-install", nil, &teeErr{}, same); rv != 5 {
		t.Errorf("after the question: status %d", rv)
	}
}

// Without what a keeper needs the tool runs all the same, which is said
// to who wants to know, and a daemon is waited for.
func TestNoKeeper(t *testing.T) {
	fakeTool(t, "(sleep 0.5; echo late >&2) & echo last >&2; exit 5\n")
	shell, dirs := keeperShell, keeperDirs
	defer func() { keeperShell, keeperDirs = shell, dirs }()
	for _, without := range []func(){
		func() { keeperShell, keeperDirs = "/nonexistent/sh", dirs },
		func() { keeperShell, keeperDirs = shell, []string{"/nonexistent"} },
	} {
		without()
		for _, f := range []filter{nil, upper} {
			for _, args := range [][]string{nil, {"-v"}} {
				got := strings.ToLower(shownIn(t, false, func() {
					if rv := runFiltered("xbps-install", args, &teeErr{}, f); rv != 5 {
						t.Errorf("status %d", rv)
					}
				}))
				if !strings.Contains(got, "last\n") || !strings.Contains(got, "late\n") || strings.Count(got, "would not outlive") != len(args) {
					t.Errorf("filter %v, %q: %q", f != nil, args, got)
				}
			}
		}
	}
}

// A tool whose output is passed on finishes what it does when slxbps is
// killed, and its writes do not fail: a script of a package would. What
// it writes then is shown, but for what was to be filtered. This test
// runs itself, to be killed.
func TestToolOutlivesSlxbps(t *testing.T) {
	switch os.Getenv("SLXBPS_TEST_KILLED") {
	case "filter":
		runFiltered("xbps-install", nil, &teeErr{}, upper)
		return
	case "none":
		runTool("xbps-install", nil, &teeErr{})
		return
	}
	for _, mode := range []string{"filter", "none"} {
		for _, terminal := range []bool{true, false} {
			dir := t.TempDir()
			// More than a pipe holds, too, on both.
			fakeTool(t, "set -e; echo pid; : >'"+dir+"/pid'; i=0; while [ $i -lt 40 ]; do sleep 0.02; printf '%04000d\\n' 1; printf '%04000d\\n' 2 >&2; i=$((i+1)); done; echo end >&2; : >'"+dir+"/done'\n")
			got := shownIn(t, terminal, func() {
				cmd := exec.Command(os.Args[0], "-test.run=TestToolOutlivesSlxbps")
				cmd.Env = append(os.Environ(), "SLXBPS_TEST_KILLED="+mode)
				cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				if !within(t, filepath.Join(dir, "pid")) {
					t.Error("the tool did not start")
				}
				cmd.Process.Kill()
				cmd.Wait()
				if !within(t, filepath.Join(dir, "done")) {
					t.Errorf("%s, terminal %v: the tool ended with slxbps", mode, terminal)
				}
			})
			if strings.Contains(got, "end\n") != (mode == "none") {
				t.Errorf("%s, terminal %v: what came after: %.50q", mode, terminal, got[max(0, len(got)-50):])
			}
		}
	}
}

// within waits for a file to be there.
func within(t *testing.T, file string) bool {
	t.Helper()
	for range 600 {
		if _, err := os.Stat(file); err == nil {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
