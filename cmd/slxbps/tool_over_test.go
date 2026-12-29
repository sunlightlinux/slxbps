package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// A signal that comes when the tool has ended, and slxbps still passes on
// what it wrote, is not lost: slxbps ends by it, as it does a moment
// later. One that ended the tool as well (Ctrl-C) is the tool's, and what
// the tool did is still written down. This test runs itself, to be ended.
func TestSignalWhenTheToolIsOver(t *testing.T) {
	const name = "SLXBPS_TEST_TOOL_OVER"
	if how := os.Getenv(name); how != "" {
		unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) // for SIGQUIT
		dir := os.Getenv(name + "_DIR")
		var nr int
		fmt.Sscan(os.Getenv(name+"_NR"), &nr)
		self := os.Getpid()
		if self <= 1 || nr <= 0 {
			os.Exit(99)
		}
		if how == "daemon" {
			keeperDirs = nil
		} else {
			passOnTime = time.Minute // a slow machine is not what is asked
		}
		hangupTaken()
		takeSignals()
		toolOver = func() {
			// Twice for the tool's: a hangup comes from the terminal and
			// from the shell.
			for range 2 {
				syscall.Kill(self, syscall.Signal(nr))
				time.Sleep(100 * time.Millisecond)
			}
		}
		run := func() (string, error) {
			rv := runFiltered("xbps-install", nil, &teeErr{}, upper)
			fmt.Printf("status %d", rv)
			os.Exit(0)
			return "", nil
		}
		if how == "guarded" {
			guarded(func() (string, error) { return dir, os.Mkdir(dir, 0o755) })
		}
		run()
	}
	const sick = "#!/nonexistent/interpreter\n"
	for _, c := range []struct{ how, tool string }{
		{"ended", "#!/bin/sh\necho done; exit 0\n"},
		{"guarded", "#!/bin/sh\nexit 0\n"},
		{"not started", sick},
		{"daemon", "#!/bin/sh\nsleep 20 &\nexit 0\n"},
		{"by the same", "#!/bin/sh\n(sleep 0.05; kill -$NR $$) &\nexec sleep 5\n"},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
			tools, dir := t.TempDir(), filepath.Join(t.TempDir(), "made")
			os.WriteFile(filepath.Join(tools, "xbps-install"), []byte(c.tool), 0o755)
			out, err := os.Create(filepath.Join(tools, "out"))
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestSignalWhenTheToolIsOver$")
			cmd.Env = append(os.Environ(), "SLXBPS_TOOLS="+tools, "NR="+fmt.Sprint(int(sig)), name+"="+c.how, name+"_DIR="+dir, name+"_NR="+fmt.Sprint(int(sig)))
			cmd.Stdout, cmd.Stderr = out, out
			start := time.Now()
			cmd.Run()
			out.Seek(0, io.SeekStart)
			said, _ := io.ReadAll(out)
			out.Close()
			ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if c.how == "by the same" {
				if want := fmt.Sprintf("status %d", 128+int(sig)); ws.Signaled() || !strings.HasSuffix(string(said), want) {
					t.Errorf("%s, %v: signaled %v, said %q, want %q", c.how, sig, ws.Signaled(), said, want)
				}
				continue
			}
			if !ws.Signaled() || ws.Signal() != sig {
				t.Errorf("%s, %v: signaled %v, status %d, said %q", c.how, sig, ws.Signaled(), ws.ExitStatus(), said)
			}
			if c.how == "ended" && string(said) != "DONE\n" {
				t.Errorf("%s, %v: what the tool wrote: %q", c.how, sig, said)
			}
			if c.how == "daemon" && time.Since(start) > 10*time.Second {
				t.Errorf("%s, %v: ended after %v", c.how, sig, time.Since(start))
			}
			if exists(dir) {
				t.Errorf("%s, %v: left", c.how, sig)
			}
		}
	}
}

// Such a signal after a tool that changed packages ends slxbps when the
// operation is in the history, with its result, and what else is to be
// done for the state to be true: the hold of --exclude is released. No
// other tool runs, and nothing is waited for that takes too long. This
// test runs itself too.
func TestSignalAfterAChange(t *testing.T) {
	const name = "SLXBPS_TEST_AFTER_CHANGE"
	if how := os.Getenv(name); how != "" {
		unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
		r := os.Getenv(name + "_ROOT")
		var nr int
		fmt.Sscan(os.Getenv(name+"_NR"), &nr)
		self := os.Getpid()
		if self <= 1 || nr <= 0 {
			os.Exit(99)
		}
		hangupTaken()
		takeSignals()
		stop := func() {
			syscall.Kill(self, syscall.Signal(nr))
			time.Sleep(100 * time.Millisecond)
		}
		switch how {
		case "recording":
			toRecord = stop
		case "stuck":
			recordTime = 300 * time.Millisecond
			toRecord = func() { time.Sleep(time.Minute) }
			toolOver = stop
		case "exclude, stuck":
			recordTime = 2 * time.Second
			toolOver = func() {
				if exists(filepath.Join(r, "changed")) {
					stop()
				}
			}
		case "about to exit", "exclude, killed":
			recordTime = time.Minute
			exitTime = time.Minute // a slow machine is not what is asked
		default:
			recordTime = time.Minute
			toolOver = func() {
				if exists(filepath.Join(r, "changed")) {
					stop()
				}
			}
		}
		// The tools of the test change the database as xbps-install
		// does, for this command to see.
		modeSet = func(*env, string, []string) int { return exitOK }
		mayWrite = func(string) error { return nil }
		e := &env{stdin: strings.NewReader(""), stdout: os.Stdout, stderr: os.Stderr, run: runTool}
		args := []string{"-r", r, "-y", "install", "b"}
		if strings.HasPrefix(how, "exclude") {
			args = []string{"-r", r, "-R", "/repo", "-y", "upgrade", "-x", "a"}
		}
		rv := dispatch(e, args)
		if s := stopAsked(); s != nil {
			endBy(s)
		}
		fmt.Printf("status %d", rv)
		os.Exit(0)
	}
	install := func(rv int) string {
		return "#!/bin/sh\necho \"install $*\" >>\"$R\"/calls\ncase \" $* \" in *' -n '*) exit 0;; esac\n" +
			"cp \"$R\"/after \"$R\"/var/db/xbps/pkgdb-0.38.plist; : >\"$R\"/changed; exit " + fmt.Sprint(rv) + "\n"
	}
	// The relay reaches a tool that will not end by it any more, and one
	// that puts the hold back, with a signal of its own group.
	const outlives = "#!/bin/sh\ntrap '' $NR\ncase \" $* \" in *' -n '*) ;; *) kill -$NR $PPID; sleep 0.3;; esac\n"
	const again = "#!/bin/sh\ncase \" $* \" in *' unhold '*) [ $(cut -d' ' -f5 /proc/$$/stat) = $$ ] && kill -1 $PPID && kill -15 $PPID && sleep 0.3 && echo own group >>\"$R\"/calls;; esac\n"
	pkgdb := "#!/bin/sh\necho \"pkgdb $*\" >>\"$R\"/calls\nexit 0\n"
	for _, c := range []struct {
		how    string
		rv     int
		writes bool
	}{{"ended", 0, true}, {"ended", 7, true}, {"exclude", 0, true}, {"recording", 0, true}, {"stuck", 0, false},
		{"about to exit", 0, true}, {"about to exit", 7, true}, {"exclude, again", 0, true},
		{"exclude, stuck", 0, true}, {"exclude, stuck", 7, true}, {"exclude, killed", 0, true}} {
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
			r, after := root(t, "a-1.0_1"), root(t, "a-1.0_1", "b-1.0_1")
			data, err := os.ReadFile(filepath.Join(after, "var/db/xbps/pkgdb-0.38.plist"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(c.how, "exclude") {
				data = bytes.Replace(data, []byte("<key>a</key><dict>"), []byte("<key>a</key><dict><key>hold</key><true/>"), 1)
			}
			os.WriteFile(filepath.Join(r, "after"), data, 0o644)
			tools := t.TempDir()
			tool, marks := install(c.rv), pkgdb
			switch c.how {
			case "about to exit":
				tool = outlives + tool
			case "exclude, again":
				marks = again + marks
			case "exclude, killed":
				// The signal ends the tool, and others come while the
				// hold is released.
				marks = again + marks
				tool = strings.Replace(tool, "exit 0\n", "(exec >/dev/null 2>&1; sleep 0.05; kill -$NR $PPID) &\nexec sleep 20\n", 1)
			case "exclude, stuck":
				marks = strings.Replace(marks, "exit 0", "case \" $* \" in *' unhold '*) exec sleep 10 >/dev/null 2>&1;; esac", 1)
			}
			os.WriteFile(filepath.Join(tools, "xbps-install"), []byte(tool), 0o755)
			os.WriteFile(filepath.Join(tools, "xbps-pkgdb"), []byte(marks), 0o755)
			cmd := exec.Command(os.Args[0], "-test.run=^TestSignalAfterAChange$")
			cmd.Env = append(os.Environ(), "SLXBPS_TOOLS="+tools, "R="+r, "NR="+fmt.Sprint(int(sig)), name+"="+c.how, name+"_ROOT="+r, name+"_NR="+fmt.Sprint(int(sig)))
			start := time.Now()
			said, _ := cmd.CombinedOutput()
			what := fmt.Sprintf("%s, a tool that ends with %d, %v", c.how, c.rv, sig)
			rv, ends := c.rv, []syscall.Signal{sig}
			if c.how == "exclude, killed" {
				// The two that come later are sent one right after the
				// other, and each may be given to another thread of
				// slxbps: on a busy machine the second may be seen first.
				rv, ends = 128+int(sig), []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM}
			}
			if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || !slices.Contains(ends, ws.Signal()) {
				t.Errorf("%s: %v, want an end by one of %v, said %q", what, cmd.ProcessState, ends, said)
			}
			if d := time.Since(start); d > 30*time.Second {
				t.Errorf("%s: ended after %v", what, d)
			}
			last, err := history.Open(r).Last()
			if err != nil || last == nil {
				t.Fatalf("%s: %v, no history: %q", what, err, said)
			}
			if wrote := last.State["b"].Pkgver == "b-1.0_1"; wrote != c.writes || wrote && last.Status != rv {
				t.Errorf("%s: written down: %v, as %s with status %d", what, wrote, last.Type, last.Status)
			}
			calls, _ := os.ReadFile(filepath.Join(r, "calls"))
			// Written before the hold is released, the entry has the
			// state without it; and written again, for these tools
			// release none, the one that there is.
			if held := last.State["a"].Hold; held != (c.how != "exclude, stuck" && strings.HasPrefix(c.how, "exclude")) {
				t.Errorf("%s: a on hold in the history: %v", what, held)
			}
			if ids, err := history.Open(r).IDs(); err != nil || c.writes && len(ids) != 2 {
				t.Errorf("%s: entries %v, %v", what, ids, err)
			}
			if c.how == "exclude, stuck" {
				if got := notedNames(filepath.Join(r, heldNotePath)); !slices.Equal(got, []string{"a"}) {
					t.Errorf("%s: noted %q", what, got)
				}
				continue
			}
			if strings.HasPrefix(c.how, "exclude") && (!strings.HasSuffix(string(calls), "-m unhold -- a\n") || exists(filepath.Join(r, heldNotePath))) {
				t.Errorf("%s: ran %q", what, calls)
			}
			if (c.how == "exclude, again" || c.how == "exclude, killed") && !strings.Contains(string(calls), "own group") {
				t.Errorf("%s: what puts the hold back was ended: %q", what, calls)
			}
		}
	}
}

// A tool that answers a signal itself and goes on, as xbps-rindex does at
// its question for a passphrase, is not the end of this command: the next
// step runs.
func TestSignalThatAToolAnswers(t *testing.T) {
	if os.Getpid() <= 1 {
		t.Fatal("this process is the first of its namespace")
	}
	hangupTaken()
	var by []syscall.Signal
	defer func(f func(syscall.Signal)) { dieBy = f }(dieBy)
	dieBy = func(s syscall.Signal) { by = append(by, s) }
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(t.TempDir(), "key.pem")
	os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}), 0o600)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
		dir, tools := t.TempDir(), t.TempDir()
		binpkg(t, filepath.Join(dir, "a-1.0_1.x86_64.xbps"), "a-1.0_1", "x86_64")
		calls := filepath.Join(tools, "calls")
		os.WriteFile(filepath.Join(tools, "xbps-rindex"), []byte("#!/bin/sh\necho \"$*\" >>'"+calls+"'\n"+
			fmt.Sprintf("trap : %d\nkill -%d $PPID\nsleep 1\nexit 0\n", sig, sig)), 0o755)
		t.Setenv("SLXBPS_TOOLS", tools)
		var out bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &out, run: runTool}
		rv := dispatch(e, []string{"-r", root(t), "index", "--sign-key", key, "--signed-by", "Me", dir})
		data, _ := os.ReadFile(calls)
		if len(by) != 0 || strings.Count(string(data), "\n") < 2 {
			t.Errorf("%v: ended by %v, status %d, ran %q, said %q", sig, by, rv, data, out.String())
		}
		by = nil
	}
}

// A signal that ended a tool comes to this command as well, at times a
// moment later: it is not another one. One that is, the same signal sent
// again to a command that goes on after its tool, ends it.
func TestSignalAgainAfterAToolDied(t *testing.T) {
	t.Cleanup(noToolEnded)
	self := os.Getpid()
	if self <= 1 {
		t.Skip("this process is the first of its namespace")
	}
	var mu sync.Mutex
	var by []syscall.Signal
	defer func(f func(syscall.Signal)) { dieBy = f }(dieBy)
	dieBy = func(s syscall.Signal) {
		mu.Lock()
		defer mu.Unlock()
		by = append(by, s)
	}
	defer func(d time.Duration) { sameSignal = d }(sameSignal)
	hangupTaken()
	takeSignals()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		for _, c := range []struct {
			what   string
			passed bool // the signal came here first, and was passed on
			late   bool // the others are sent when it is over
			sent   int
			ends   int
		}{
			{"passed on to the tool, and again", true, false, 1, 1},
			{"to the tool, and here a moment later", false, false, 1, 0},
			{"to the tool, here, and again", false, false, 2, 1},
			{"to the tool alone, and again later", false, true, 1, 1},
		} {
			if sig == syscall.SIGHUP {
				// A hangup comes twice: of the session, and of the group.
				if c.passed {
					c.sent++
				} else if c.sent == 2 {
					c.sent++
				}
			}
			// Not the clock of a slow machine is asked.
			sameSignal = time.Minute
			if c.late {
				sameSignal = time.Millisecond
			}
			noToolEnded()
			mu.Lock()
			by = nil
			mu.Unlock()
			dir := t.TempDir()
			started := filepath.Join(dir, "started")
			script := fmt.Sprintf("#!/bin/sh\n[ $2 = b-1.0_1 ] && exit 0\n: >'%s'\nkill -%d $$\n", started, sig)
			if c.passed {
				script = fmt.Sprintf("#!/bin/sh\n[ $2 = b-1.0_1 ] && exit 0\n: >'%s'\nexec sleep 10\n", started)
			}
			fakeTool(t, script)
			if c.passed {
				go func() {
					if within(t, started) {
						syscall.Kill(self, sig)
					}
				}()
			}
			if rv := runTool("xbps-install", []string{"--", "a-1.0_1"}, io.Discard); rv != 128+int(sig) {
				t.Fatalf("%v, %s: status %d", sig, c.what, rv)
			}
			time.Sleep(10 * time.Millisecond)
			for range c.sent {
				syscall.Kill(self, sig)
				time.Sleep(30 * time.Millisecond) // else two are one
			}
			// The command goes on, and all that came is answered first.
			runTool("xbps-install", []string{"--", "b-1.0_1"}, io.Discard)
			mu.Lock()
			if len(by) != c.ends || len(by) > 0 && by[0] != sig {
				t.Errorf("%v, %s: ended by %v, want %d", sig, c.what, by, c.ends)
			}
			mu.Unlock()
		}
	}
}

// Ctrl-C is for the command, not for one of its tools: when a signal ended
// a tool, and came to slxbps too, before that or after, no other is
// started, and the status is that of the tool. When somebody ended the
// tool alone, the command goes on. This test runs itself, as the command.
func TestSignalEndsAListOfTools(t *testing.T) {
	const name = "SLXBPS_TEST_LIST"
	if line := os.Getenv(name); line != "" {
		unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
		hangupTaken()
		sameSignal = time.Minute // a slow machine is not what is asked
		if os.Getenv("TO") == "tool" {
			sameSignal = 50 * time.Millisecond
		}
		takeSignals()
		if os.Getenv("TO") == "over" {
			// As the tool that is to be ended has ended by itself.
			over := func() {
				if _, err := os.Stat(filepath.Join(os.Getenv("R"), "once")); err != nil {
					return
				}
				toolOver = func() {}
				nr, _ := strconv.Atoi(os.Getenv("NR"))
				syscall.Kill(os.Getpid(), syscall.Signal(nr))
				for came := false; !came; time.Sleep(time.Millisecond) {
					stopping.Lock()
					answerAll()
					came = stopping.asked != nil
					for run := range stopping.tools {
						came = came || run.late != nil
					}
					stopping.Unlock()
				}
			}
			toolOver = over
		}
		mayWrite = func(string) error { return nil }
		modeSet = func(*env, string, []string) int { return exitOK }
		sleep = func(time.Duration) { fmt.Print("waited") }
		e := &env{stdin: strings.NewReader("y\ny\n"), stdout: os.Stdout, stderr: os.Stderr, run: runTool}
		rv := dispatch(e, strings.Split(line, "|"))
		if s := stopAsked(); s != nil {
			endBy(s)
		}
		os.Exit(rv)
	}
	// Each run is written down, and the one that has $WHEN in its
	// arguments is ended: by the signal passed on to it, or by itself,
	// with slxbps getting it a moment later or not at all.
	const tool = `#!/bin/sh
echo "${0##*/} $*" >>$R/calls
case " ${0##*/} $* " in
*"$WHEN"*)
	[ -e $R/once ] && exit 0
	: >$R/once
	echo "$SAYS" >&2
	case $TO in
	slxbps) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $PPID) & ;;
	both) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $$; sleep 0.1; kill -$NR $PPID) & ;;
	tool) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $$) & ;;
	esac
	exec sleep 20 ;;
esac
# The signal comes to slxbps while the marks are put back.
case " $* " in *" -m unhold "*) sleep 0.3 ;; esac
exit 0
`
	for _, c := range []struct {
		what, line, when, says string
		stopped, goesOn        []string // the tools run, by a word of each
	}{
		{"info", "info|a|b|c", " a ", "", []string{"a"}, []string{"a", "b", "c"}},
		{"search-file", "search-file|-a|/a|/b|/c", " /a ", "", []string{"/a"}, []string{"/a", "/b", "/c"}},
		{"blame", "blame|a|b", " a ", "", []string{"a"}, nil},
		{"check that installs again", "check|--reinstall", " -a ", "ERROR: a: files check FAILED.", []string{"-a"}, nil},
		{"a download that is tried again", "-R|/repo|--retry|3|-y|install|b", "install", "ERROR: [trans] failed to download `b-1.0_1' package from repository `/repo': Operation timed out", []string{"b"}, nil},
		{"upgrade, and its hold", "-R|/repo|-y|--no-history|upgrade|-x|a", " -u ", "", []string{"hold", "-u", "unhold"}, []string{"hold", "-u", "unhold"}},
		{"upgrade, while it holds", "-R|/repo|-y|--no-history|upgrade|-x|a", " hold ", "", []string{"hold", "unhold"}, []string{"hold", "unhold"}},
		{"cache", "delete-cache|--all", " -O ", "", []string{"-O"}, []string{"-O"}},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
			for _, to := range []string{"slxbps", "both", "tool"} {
				if to == "tool" && c.goesOn == nil {
					continue
				}
				r, tools := root(t, "a-1.0_1"), t.TempDir()
				os.MkdirAll(filepath.Join(r, "var/cache/xbps"), 0o755)
				os.WriteFile(filepath.Join(r, "var/cache/xbps/z-1.0_1.noarch.xbps"), nil, 0o644)
				kept := filepath.Join(r, keptPath, "z-1.0_1.noarch.xbps")
				os.MkdirAll(filepath.Dir(kept), 0o755)
				os.WriteFile(kept, nil, 0o644)
				for _, n := range []string{"xbps-query", "xbps-install", "xbps-remove", "xbps-pkgdb"} {
					os.WriteFile(filepath.Join(tools, n), []byte(tool), 0o755)
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestSignalEndsAListOfTools$")
				cmd.Env = append(os.Environ(), name+"=-r|"+r+"|"+c.line, "SLXBPS_TOOLS="+tools, "R="+r,
					"NR="+fmt.Sprint(int(sig)), "WHEN="+c.when, "SAYS="+c.says, "TO="+to)
				start := time.Now()
				said, _ := cmd.CombinedOutput()
				what := fmt.Sprintf("%s, %v to %s", c.what, sig, to)
				data, _ := os.ReadFile(filepath.Join(r, "calls"))
				calls := strings.Split(strings.TrimSpace(string(data)), "\n")
				want := c.stopped
				if to == "tool" {
					want = c.goesOn
				}
				right := len(calls) == len(want)
				for i := 0; right && i < len(calls); i++ {
					right = slices.Contains(strings.Fields(calls[i]), want[i])
				}
				if !right {
					t.Errorf("%s: ran %q, want %q; said %q", what, calls, want, said)
				}
				if rv := cmd.ProcessState.ExitCode(); rv != 128+int(sig) {
					t.Errorf("%s: %v, said %q", what, cmd.ProcessState, said)
				}
				if to != "tool" && (strings.Contains(string(said), "waited") || strings.Contains(string(said), "[Y/n]") || strings.Contains(string(said), "no package")) {
					t.Errorf("%s: said %q", what, said)
				}
				// The files kept for a way back go after those of the cache.
				if _, err := os.Lstat(kept); c.what == "cache" && (err == nil) != (to != "tool") {
					t.Errorf("%s: the file kept: %v", what, err)
				}
				if d := time.Since(start); d > 15*time.Second {
					t.Errorf("%s: ended after %v", what, d)
				}
			}
		}
	}
}

// The tool that puts marks back is not told of a signal, a first one or a
// second, and gets to its end; without the history this command does not
// wait for it.
func TestSignalWhileMarksArePutBack(t *testing.T) {
	const tool = `#!/bin/sh
echo "${0##*/} $*" >>$R/calls
case " $* " in *" -m unhold "*)
	(exec >/dev/null 2>&1; sleep 0.1; kill -$NR $PPID; [ "$TWICE" ] && sleep 0.2 && kill -$NR $PPID) &
	sleep 0.6
	echo ended >>$R/calls ;;
esac
exit 0
`
	for _, history := range []string{"", "--no-history|"} {
		for _, twice := range []string{"", "yes"} {
			for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
				r, tools := root(t, "a-1.0_1"), t.TempDir()
				for _, n := range []string{"xbps-query", "xbps-install", "xbps-pkgdb"} {
					os.WriteFile(filepath.Join(tools, n), []byte(tool), 0o755)
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestSignalEndsAListOfTools$")
				cmd.Env = append(os.Environ(), "SLXBPS_TEST_LIST=-r|"+r+"|-R|/repo|-y|"+history+"upgrade|-x|a", "SLXBPS_TOOLS="+tools, "R="+r,
					"NR="+fmt.Sprint(int(sig)), "TWICE="+twice, "TO=slxbps")
				said, _ := cmd.CombinedOutput()
				what := fmt.Sprintf("%v, %q, twice %q", sig, history, twice)
				if st := cmd.ProcessState.Sys().(syscall.WaitStatus); !st.Signaled() || st.Signal() != sig {
					t.Errorf("%s: %v, said %q", what, cmd.ProcessState, said)
				}
				for i := 0; i < 500; i++ {
					if data, _ := os.ReadFile(filepath.Join(r, "calls")); strings.HasSuffix(string(data), "ended\n") {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if data, _ := os.ReadFile(filepath.Join(r, "calls")); !strings.HasSuffix(string(data), " -m unhold -- a\nended\n") {
					t.Errorf("%s: the marks are not back: %q", what, data)
				}
			}
		}
	}
}

// Of two tools that run at once the one that puts marks back decides, and
// not which of them the map has first.
func TestSignalWithARestoreBesideATool(t *testing.T) {
	t.Cleanup(noToolEnded)
	release := keepStops()
	defer release()
	other, alone := &toolRun{}, &toolRun{alone: true}
	stopping.Lock()
	defer stopping.Unlock()
	was := stopping.tools
	defer func() { stopping.tools = was }()
	for i := 0; i < 50; i++ {
		stopping.tools = map[*toolRun]bool{other: true, alone: true}
		answer(syscall.SIGTERM)
	}
	if len(other.got)+len(alone.got) != 0 || stopping.kept != syscall.SIGTERM {
		t.Errorf("passed on %d and %d times, kept %v", len(other.got), len(alone.got), stopping.kept)
	}
	stopping.kept = nil
}
