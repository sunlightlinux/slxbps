package ccrash

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary is the tool, when it is told what to do.
func TestMain(m *testing.M) {
	switch what := os.Getenv("SLXBPS_CCRASH_TEST"); what {
	case "":
		os.Exit(m.Run())
	case "panic":
		LikeC()
		go func() { panic("a fault") }()
	default:
		LikeC()
		sig, _ := strconv.Atoi(what)
		syscall.Kill(os.Getpid(), syscall.Signal(sig))
	}
	time.Sleep(10 * time.Second)
	os.Exit(99)
}

func runSelf(t *testing.T, what string) (syscall.WaitStatus, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "SLXBPS_CCRASH_TEST="+what)
	cmd.Dir = t.TempDir() // for a core file
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Run()
	return cmd.ProcessState.Sys().(syscall.WaitStatus), out.String()
}

// The signals end the process, as they do a C program, and nothing is
// printed: Ctrl-\ is SIGQUIT.
func TestLikeC(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGQUIT, syscall.SIGABRT, syscall.SIGSYS, syscall.SIGUSR1, syscall.SIGALRM, syscall.SIGTERM, syscall.SIGINT} {
		ws, out := runSelf(t, strconv.Itoa(int(sig)))
		if !ws.Signaled() || ws.Signal() != sig || out != "" {
			t.Errorf("%v: wait status %#x, output %.60q", sig, ws, out)
		}
	}
}

// A panic says what and where, and the status is that of abort().
func TestPanic(t *testing.T) {
	ws, out := runSelf(t, "panic")
	if !ws.Signaled() || ws.Signal() != syscall.SIGABRT {
		t.Errorf("wait status %#x, want SIGABRT", ws)
	}
	if !strings.HasPrefix(out, "panic: a fault\n") {
		t.Errorf("output %.60q", out)
	}
}

// Every tool begins with it; the two that wait for a command have
// handlers of their own for the signals.
func TestEveryTool(t *testing.T) {
	mains, err := filepath.Glob("../../cmd/xbps-*/main.go")
	if err != nil || len(mains) != 16 {
		t.Fatalf("%d tools, %v", len(mains), err)
	}
	for _, name := range mains {
		want := "\nfunc main() {\n\tccrash.LikeC()\n"
		switch filepath.Base(filepath.Dir(name)) {
		case "xbps-uchroot", "xbps-uunshare":
			want = "\nfunc main() {\n\tccrash.Panics()\n"
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), want) {
			t.Errorf("%s: main does not begin with%q", name, strings.TrimPrefix(want, "\nfunc main() {"))
		}
	}
}
