package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A dry run with --exclude that a signal ends while no tool runs leaves
// nothing in var/tmp. It is a process of its own: this test again, with
// the root directory in its environment.
func TestDryRunEndedByASignal(t *testing.T) {
	const name = "SLXBPS_TEST_SIGNAL_ROOT"
	if r := os.Getenv(name); r != "" {
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: os.Stderr, run: func(string, []string, io.Writer) int {
			ents, _ := os.ReadDir(filepath.Join(r, "var/tmp"))
			self := os.Getpid()
			if len(ents) != 1 || self <= 1 {
				os.Exit(99)
			}
			syscall.Kill(self, syscall.SIGTERM)
			time.Sleep(10 * time.Second)
			return 0
		}}
		os.Exit(dispatch(e, []string{"-r", r, "-R", "/repo", "list-upgrades", "-x", "a"}))
	}
	r := root(t, "a-1.0_1", "b-1.0_1")
	os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDryRunEndedByASignal$")
	cmd.Env = append(os.Environ(), name+"="+r)
	out, err := cmd.CombinedOutput()
	if ents, _ := os.ReadDir(filepath.Join(r, "var/tmp")); len(ents) != 0 {
		t.Errorf("left: %v", ents)
	}
	if rv := cmd.ProcessState.ExitCode(); rv != 128+int(syscall.SIGTERM) {
		t.Errorf("status %d, %v\n%s", rv, err, out)
	}
}
