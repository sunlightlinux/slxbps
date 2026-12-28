package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/term"
)

// A signal sent to slxbps while a tool runs does not end slxbps: it
// waits for the tool, so that what the tool did can be recorded and
// cleaned up after. The tool gets the signal.
func TestSignalWhileAToolRuns(t *testing.T) {
	t.Cleanup(noToolEnded)
	dir := t.TempDir()
	got := filepath.Join(dir, "got")
	done := filepath.Join(dir, "done")
	script := "#!/bin/sh\ngot='" + got + "'\ntrap 'echo term >\"$got\"' TERM\n: >'" + filepath.Join(dir, "started") + "'\n" +
		"i=0; while [ $i -lt 100 ] && ! [ -s \"$got\" ]; do sleep 0.05; i=$((i+1)); done\nsleep 1\n: >'" + done + "'\nexit 7\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-install"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	go func() {
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	var by []syscall.Signal
	defer func(f func(syscall.Signal)) { dieBy = f }(dieBy)
	dieBy = func(s syscall.Signal) { by = append(by, s) }
	rv := runTool("xbps-install", nil, nil)
	if rv != 7 {
		t.Errorf("status %d", rv)
	}
	// The tool went on after it, and so does this command.
	if len(by) != 0 {
		t.Errorf("ended by %v", by)
	}
	if _, err := os.Stat(done); err != nil {
		t.Error("the tool was not waited for")
	}
	if data, _ := os.ReadFile(got); string(data) != "term\n" {
		t.Errorf("the tool did not get the signal: %q", data)
	}
}

// A signal slxbps was started to ignore (nohup) stays ignored in the
// tools it runs.
func TestIgnoredSignalStaysIgnoredInTools(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	t.Cleanup(func() {
		// Reset does not undo Ignore: Notify and Stop do, for what
		// signal.Ignored answers to the tests that follow.
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGHUP)
		signal.Stop(c)
	})
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	script := "#!/bin/sh\ngrep '^SigIgn:' /proc/self/status >'" + seen + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-install"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	if rv := runTool("xbps-install", nil, nil); rv != 0 {
		t.Fatalf("status %d", rv)
	}
	data, _ := os.ReadFile(seen)
	mask, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(string(data), "SigIgn:")), 16, 64)
	if err != nil || mask&(1<<(syscall.SIGHUP-1)) == 0 {
		t.Errorf("the tool does not ignore SIGHUP: %q", data)
	}
}

// A tool that is not where SLXBPS_TOOLS says is that for root as for a
// user, and nothing root refuses is taken for it.
func TestToolNotFound(t *testing.T) {
	old := asRoot
	t.Cleanup(func() { asRoot, rootUID = old, 0 })
	rootUID = uint32(os.Getuid())
	base := t.TempDir()
	if rootsAlone(base) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	open := filepath.Join(base, "open")
	os.Mkdir(open, 0o755)
	os.Chmod(open, 0o777)
	os.WriteFile(filepath.Join(base, "file"), nil, 0o644)
	os.Symlink("nowhere", filepath.Join(base, "xbps-install"))
	for _, root := range []bool{false, true} {
		asRoot = func() bool { return root }
		for dir, why := range map[string]string{
			"":              "no such file or directory", // a link to nothing
			"nosuch":        "no such file or directory",
			"nosuch/deeper": "no such file or directory",
			"file":          "not a directory",
			"open":          "no such file or directory",
			"open/nosuch":   "no such file or directory",
		} {
			dir := filepath.Join(base, dir)
			t.Setenv("SLXBPS_TOOLS", dir)
			tool := filepath.Join(dir, "xbps-install")
			want, status := "slxbps: cannot run "+tool+": fork/exec "+tool+": "+why+"\n", 126
			// Another user may put one there: that is said, and not
			// that there is none now.
			if root && strings.HasPrefix(dir, open) {
				want, status = "slxbps: xbps-install was found and is refused: SLXBPS_TOOLS: "+open+" may be changed by another user than root: not run as root. ", 127
			}
			var said bytes.Buffer
			rv := runTool("xbps-install", nil, &apart{Writer: io.Discard, err: &said})
			if rv != status || !strings.HasPrefix(said.String(), want) {
				t.Errorf("root %v, %s: status %d, %q; want %d, %q", root, dir, rv, said.String(), status, want)
			}
		}
	}
}

// The passphrase of a signing key reaches xbps-rindex when it signs,
// and no other run: not the tools that run the scripts of packages.
func TestPassphraseOnlyToSigning(t *testing.T) {
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	for _, tool := range []string{"xbps-install", "xbps-reconfigure", "xbps-rindex"} {
		script := "#!/bin/sh\necho \"${0##*/} ${XBPS_PASSPHRASE-none} $HOME\" >>'" + seen + "'\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	t.Setenv("XBPS_PASSPHRASE", "secret")
	t.Setenv("HOME", "/home/of/the/test")
	runTool("xbps-install", []string{"-y", "foo"}, nil)
	runTool("xbps-reconfigure", []string{"-a"}, nil)
	runTool("xbps-rindex", []string{"-a", "--", "/srv/repo/foo-1_1.noarch.xbps"}, nil)
	runTool("xbps-rindex", []string{"--privkey", "key.pem", "--signedby", "Me", "-s", "/srv/repo"}, nil)
	// The rest of the environment goes to all.
	want := "xbps-install none /home/of/the/test\nxbps-reconfigure none /home/of/the/test\nxbps-rindex none /home/of/the/test\nxbps-rindex secret /home/of/the/test\n"
	if data, _ := os.ReadFile(seen); string(data) != want {
		t.Errorf("got\n%swant\n%s", data, want)
	}
}

// A tool that is given a terminal of its own finds it as large as the
// one this command has, and is told when that changes.
func TestSizeOfTheToolsTerminal(t *testing.T) {
	here, ours, err := term.OpenPair()
	if err != nil {
		t.Skip("no terminal to be had here:", err)
	}
	defer here.Close()
	defer ours.Close()
	size := func(cols uint16) {
		if err := unix.IoctlSetWinsize(int(ours.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 33, Col: cols}); err != nil {
			t.Fatal(err)
		}
	}
	size(101)
	stdout := os.Stdout
	os.Stdout = ours
	defer func() { os.Stdout = stdout }()
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	// The tool is told once at its start as well, for a change that came
	// before it could be: with the same size, that is not the one waited
	// for.
	script := "#!/bin/sh\nexec 3<&1\nfirst=$(stty size <&3); echo \"$first\"\n" +
		"trap 'now=$(stty size <&3); [ \"$now\" = \"$first\" ] || { echo \"$now\"; exit 5; }' WINCH\n: >'" + started + "'\n" +
		"i=0; while [ $i -lt 100 ]; do sleep 0.05; i=$((i+1)); done\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-query"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	told := make(chan struct{})
	go func() {
		defer close(told)
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(started); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		unix.IoctlSetWinsize(int(ours.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 33, Col: 77})
		syscall.Kill(os.Getpid(), syscall.SIGWINCH)
	}()
	var out strings.Builder
	if rv := runTool("xbps-query", nil, live{&out}); rv != 5 || out.String() != "33 101\n33 77\n" {
		t.Errorf("status %d, %q", rv, out.String())
	}
	<-told
}

// On a terminal search-file shows what is found as it is found: the
// tool writes to a terminal, by line, and not to a pipe, by block. Its
// lines are plain there all the same, and as they are in a pipe.
func TestSearchFileAsItComes(t *testing.T) {
	if here, tool, err := term.OpenPair(); err != nil {
		t.Skip("no terminal to be had here:", err)
	} else {
		here.Close()
		tool.Close()
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ -t 1 ] && to=terminal || to=pipe\nprintf 'a-1_1: /%s\\033[2J (regular file)\\nb-1_1: /x (link)\\n' $to\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-query"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	search := func() (string, int) {
		var out, errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: runTool}
		rv := dispatch(e, []string{"-r", t.TempDir(), "search-file", "x"})
		return out.String(), rv
	}
	if out, rv := search(); out != "a-1_1: /pipe\033[2J (regular file)\nb-1_1: /x (link)\n" || rv != 3 {
		t.Errorf("in a pipe: %q, status %d", out, rv)
	}
	onTerminal(t, 80)
	if out, rv := search(); out != "a-1_1: /terminal?[2J (regular file)\nb-1_1: /x (link)\n" || rv != 3 {
		t.Errorf("on a terminal: %q, status %d", out, rv)
	}
}

// fakeTool puts a script in the place of xbps-install.
func fakeTool(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xbps-install"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
}

// shownIn is what run shows with both outputs of this command in one
// place, a terminal or a pipe.
func shownIn(t *testing.T, terminal bool, run func()) string {
	t.Helper()
	open := os.Pipe
	if terminal {
		open = term.OpenPair
	}
	here, ours, err := open()
	if err != nil {
		t.Skip("no terminal to be had here:", err)
	}
	defer here.Close()
	seen := make(chan string)
	go func() {
		data, _ := io.ReadAll(here)
		seen <- string(data)
	}()
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = ours, ours
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	run()
	ours.Close()
	return <-seen
}

// Without a filter the standard output of a tool is that of this
// command, not something this command passes on: a transaction goes on
// when slxbps is killed. (Its standard error is passed on, to be read.)
func TestToolHasOurOutput(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	fakeTool(t, "exec 3>&1; stat -Lc %d:%i /proc/self/fd/3 >'"+seen+"'\n")
	for _, terminal := range []bool{true, false} {
		for _, out := range []io.Writer{nil, &teeErr{}} {
			var want string
			shownIn(t, terminal, func() {
				var st unix.Stat_t
				if err := unix.Fstat(int(os.Stdout.Fd()), &st); err != nil {
					t.Fatal(err)
				}
				want = fmt.Sprintf("%d:%d\n", st.Dev, st.Ino)
				runTool("xbps-install", nil, out)
			})
			if got, _ := os.ReadFile(seen); string(got) != want {
				t.Errorf("terminal %v, %T: standard output is %q, not ours, %q", terminal, out, got, want)
			}
		}
	}
}

// What that guarantees of the order, and no more: a question, on
// standard error, is not shown before the list that the tool wrote ahead
// of it. An error may be shown behind what came after it.
func TestQuestionAfterItsList(t *testing.T) {
	fakeTool(t, "i=0; while [ $i -lt 30 ]; do echo pkg$i; i=$((i+1)); done\nprintf 'Do you want to continue? [Y/n] ' >&2; exit 5\n")
	for range 20 {
		var w teeErr
		got := shownIn(t, true, func() {
			if rv := runTool("xbps-install", nil, &w); rv != 5 {
				t.Errorf("status %d", rv)
			}
		})
		if !strings.HasSuffix(got, "\npkg29\nDo you want to continue? [Y/n] ") || w.String() != "Do you want to continue? [Y/n] " {
			t.Fatalf("%q, the copy %q", got, w.String())
		}
	}
}

// A daemon that a script of a package started has the outputs of the
// tool still. It is not waited for, and it can go on writing. What it
// wrote to one output keeps its order; that between the two is nobody's,
// as each may be passed on by a process of its own.
func TestDaemonIsNotWaitedFor(t *testing.T) {
	dir := t.TempDir()
	alive, back := filepath.Join(dir, "alive"), filepath.Join(dir, "back")
	// The daemon goes on when runFiltered is back, or after ten seconds:
	// it is not the clock that tells whether it was waited for.
	fakeTool(t, "(i=0; while [ ! -e '"+back+"' ] && [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done\n"+
		"echo late; echo later >&2; echo end >&2; echo yes >'"+alive+"') &\necho done; echo last >&2; exit 5\n")
	same := func(w io.Writer) (io.Writer, func()) { return w, func() {} }
	for _, f := range []filter{nil, same} {
		for _, terminal := range []bool{true, false} {
			os.Remove(alive)
			os.Remove(back)
			got := shownIn(t, terminal, func() {
				rv := runFiltered("xbps-install", nil, &teeErr{}, f)
				if _, err := os.Stat(alive); rv != 5 || err == nil {
					t.Errorf("filter %v, terminal %v: status %d, waited for the daemon: %v", f != nil, terminal, rv, err == nil)
				}
				os.WriteFile(back, nil, 0o644)
			})
			for _, l := range []string{"done\n", "last\n", "late\n", "later\n", "end\n"} {
				if !strings.Contains(got, l) {
					t.Errorf("filter %v, terminal %v: no %q in %q", f != nil, terminal, l, got)
				}
			}
			if strings.Index(got, "later\n") > strings.Index(got, "end\n") {
				t.Errorf("filter %v, terminal %v: one output out of order: %q", f != nil, terminal, got)
			}
			if _, err := os.Stat(alive); err != nil {
				t.Errorf("filter %v, terminal %v: the daemon was ended", f != nil, terminal)
			}
		}
	}
}
