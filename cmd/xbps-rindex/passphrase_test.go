package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/term"
)

// The tool of TestPassphraseSignals, on a terminal of its own.
func TestPassphraseAsked(t *testing.T) {
	if os.Getenv("SLXBPS_ASK_TEST") == "" {
		t.Skip("run by TestPassphraseSignals")
	}
	ccrash.LikeC()
	if os.Getenv("SLXBPS_ASK_TEST") == "twice" {
		// TestStopAfterPassphrase, without a terminal.
		readPassphrase(os.Stdin, os.Stdout)
		readPassphrase(os.Stdin, os.Stdout)
		fmt.Println("done")
		io.Copy(io.Discard, os.Stdin)
		os.Exit(7)
	}
	line, ok := askPassphrase()
	fmt.Printf("got %q %v\n", line, ok)
	os.Exit(7)
}

// A signal at the question does not end the tool, as OpenSSL has it: the
// terminal has its echo again after it, and the passphrase is asked for
// once more. After the second question the signals are what they were.
func TestPassphraseSignals(t *testing.T) {
	const asked = "Enter PEM pass phrase:"
	for _, c := range []struct {
		what  string
		keys  []string // typed, one at each question
		sig   syscall.Signal
		want  string
		again bool
	}{
		{"a line", []string{"secret\n"}, 0, `got "secret" true`, false},
		{"Ctrl-C", []string{"sec\x03", "secret\n"}, 0, `got "secret" true`, true},
		{"Ctrl-\\", []string{"\x1c", "secret\n"}, 0, `got "secret" true`, true},
		{"Ctrl-Z", []string{"\x1a", "secret\n"}, 0, `got "secret" true`, true},
		{"Ctrl-C twice", []string{"\x03", "\x03"}, 0, `got "" false`, true},
		{"Ctrl-\\ twice", []string{"\x1c", "\x1c"}, 0, `got "" false`, true},
		{"SIGTERM", []string{"", "secret\n"}, syscall.SIGTERM, `got "secret" true`, true},
		{"SIGHUP", []string{"", "secret\n"}, syscall.SIGHUP, `got "secret" true`, true},
	} {
		t.Run(c.what, func(t *testing.T) {
			here, tool, err := term.OpenPair()
			if err != nil {
				t.Skip(err)
			}
			defer here.Close()
			fd := int(here.Fd()) // it is of both ends
			tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
			if err != nil {
				t.Skip(err)
			}
			tio.Lflag |= unix.ECHO
			unix.IoctlSetTermios(fd, unix.TCSETS, tio)
			echo := func() bool {
				tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
				return err == nil && tio.Lflag&unix.ECHO != 0
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestPassphraseAsked$")
			cmd.Env = append(os.Environ(), "SLXBPS_ASK_TEST=1")
			cmd.Stdin, cmd.Stdout, cmd.Stderr = tool, tool, tool
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
			cmd.Dir = t.TempDir() // for a core file
			if err := cmd.Start(); err != nil {
				t.Skip(err)
			}
			tool.Close()
			var out strings.Builder
			ended := make(chan struct{})
			questions := make(chan bool, 9)
			go func() {
				defer close(ended)
				b := make([]byte, 4096)
				for {
					n, err := here.Read(b)
					was := strings.Count(out.String(), asked)
					out.Write(b[:n])
					for range strings.Count(out.String(), asked) - was {
						questions <- true
					}
					if err != nil {
						return
					}
				}
			}()
			late := time.AfterFunc(10*time.Second, func() { cmd.Process.Kill() })
			defer late.Stop()
		keys:
			for i, k := range c.keys {
				select {
				case <-questions:
				case <-ended:
					break keys
				}
				// The question is written before the echo is taken off.
				for n := 0; echo() && n < 200; n++ {
					time.Sleep(10 * time.Millisecond)
				}
				if echo() {
					t.Error("the passphrase would be shown")
				}
				here.WriteString(k)
				if i == 0 && c.sig != 0 {
					cmd.Process.Signal(c.sig)
				}
			}
			<-ended
			cmd.Wait()
			got := out.String()
			if cmd.ProcessState.ExitCode() != 7 || !strings.Contains(got, c.want) || strings.Count(got, asked) != 1+map[bool]int{true: 1}[c.again] {
				t.Errorf("%v, said %q; want %s", cmd.ProcessState, got, c.want)
			}
			if !echo() {
				t.Error("the terminal was left without echo")
			}
		})
	}
}

// Once the passphrase was read Ctrl-Z stops the tool again, while it signs
// a large repository say, and it goes on when it is told to.
func TestStopAfterPassphrase(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestPassphraseAsked$")
	cmd.Env = append(os.Environ(), "SLXBPS_ASK_TEST=twice")
	// A job of its own, as a shell makes it: one that nobody could tell
	// to go on is not stopped.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	pid := cmd.Process.Pid
	late := time.AfterFunc(10*time.Second, func() { cmd.Process.Kill() })
	defer late.Stop()
	io.WriteString(in, "one\ntwo\n")
	for r := bufio.NewReader(out); ; {
		if line, err := r.ReadString('\n'); line == "done\n" {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	cmd.Process.Signal(syscall.SIGTSTP)
	var ws syscall.WaitStatus
	stopped := false
	for range 100 {
		if got, _ := syscall.Wait4(pid, &ws, syscall.WNOHANG|syscall.WUNTRACED, nil); got == pid {
			stopped = ws.Stopped() && ws.StopSignal() == syscall.SIGTSTP
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !stopped {
		t.Error("SIGTSTP does not stop it")
	}
	cmd.Process.Signal(syscall.SIGCONT)
	in.Close()
	cmd.Wait()
	if cmd.ProcessState.ExitCode() != 7 {
		t.Errorf("it did not go on: %v", cmd.ProcessState)
	}
}
