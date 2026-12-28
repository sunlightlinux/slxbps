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

// hangupTaken has this process see SIGHUP although it was started with it
// ignored: under nohup, or by a test that comes after one that ignores it.
func hangupTaken() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGHUP)
	signal.Stop(c)
}
