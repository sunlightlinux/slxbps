package main

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A dry run with --exclude that a signal ends while no tool runs leaves
// nothing in var/tmp, and ends by that signal, which who waits for it can
// tell from a status of its own. It is a process of its own: this test again, with
// the root directory in its environment.
func TestDryRunEndedByASignal(t *testing.T) {
	const name = "SLXBPS_TEST_SIGNAL_ROOT"
	if r := os.Getenv(name); r != "" {
		hangupTaken()
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: os.Stderr, run: func(string, []string, io.Writer) int {
			ents, _ := os.ReadDir(filepath.Join(r, "var/tmp"))
			self := os.Getpid()
			if len(ents) != 1 || self <= 1 {
				os.Exit(99)
			}
			unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) // for SIGQUIT
			sig, _ := strconv.Atoi(os.Getenv(name + "_NR"))
			syscall.Kill(self, syscall.Signal(sig))
			time.Sleep(10 * time.Second)
			return 0
		}}
		os.Exit(dispatch(e, []string{"-r", r, "-R", "/repo", "list-upgrades", "-x", "a"}))
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP} {
		r := root(t, "a-1.0_1", "b-1.0_1")
		os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
		cmd := exec.Command(os.Args[0], "-test.run=^TestDryRunEndedByASignal$")
		cmd.Env = append(os.Environ(), name+"="+r, name+"_NR="+strconv.Itoa(int(sig)))
		out, err := cmd.CombinedOutput()
		if ents, _ := os.ReadDir(filepath.Join(r, "var/tmp")); len(ents) != 0 {
			t.Errorf("%v: left: %v", sig, ents)
		}
		if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != sig {
			t.Errorf("%v: %v\n%s", sig, err, out)
		}
	}
}

// A dry run whose reader has gone (| head) ends by SIGPIPE, as any
// command, and leaves nothing either; so does one that gives its answer
// as JSON.
func TestDryRunIntoABrokenPipe(t *testing.T) {
	const name = "SLXBPS_TEST_PIPE_ROOT"
	if r := os.Getenv(name); r != "" {
		e := &env{stdin: strings.NewReader(""), stdout: os.Stdout, stderr: os.Stderr, run: func(_ string, _ []string, w io.Writer) int {
			if ents, _ := os.ReadDir(filepath.Join(r, "var/tmp")); len(ents) != 1 {
				os.Exit(99)
			}
			io.WriteString(w, "b-1.1_1 update noarch /repo 10 5\n")
			return 0
		}}
		os.Exit(dispatch(e, append([]string{"-r", r, "-R", "/repo"}, strings.Fields(os.Getenv(name+"_LINE"))...)))
	}
	for _, line := range []string{"list-upgrades -x a", "--json list-upgrades -x a", "-n upgrade --no-sync -x a"} {
		r := root(t, "a-1.0_1", "b-1.0_1")
		os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
		cmd := exec.Command(os.Args[0], "-test.run=^TestDryRunIntoABrokenPipe$")
		cmd.Env = append(os.Environ(), name+"="+r, name+"_LINE="+line)
		var errb strings.Builder
		cmd.Stderr = &errb
		rd, wr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		rd.Close()
		cmd.Stdout = wr
		err = cmd.Run()
		wr.Close()
		if ents, _ := os.ReadDir(filepath.Join(r, "var/tmp")); len(ents) != 0 {
			t.Errorf("%s: left: %v", line, ents)
		}
		if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != syscall.SIGPIPE || errb.Len() != 0 {
			t.Errorf("%s: %v, %q", line, err, &errb)
		}
	}
}

// hangupTaken has this process see SIGHUP although it was started with it
// ignored: under nohup, or by a test that comes after one that ignores it.
func hangupTaken() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGHUP)
	signal.Stop(c)
}
