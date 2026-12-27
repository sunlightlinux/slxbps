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
	case "nil":
		LikeC()
		go func() { println(*nilInt) }()
	case "recover":
		LikeC()
		defer os.Exit(7)
		defer func() { recover() }()
		println(*nilInt)
	case "survive":
		LikeC()
		for _, sig := range left {
			syscall.Kill(os.Getpid(), sig)
		}
		time.Sleep(200 * time.Millisecond)
		os.Exit(7)
	case "quit":
		LikeC()
		for range 2 {
			c := make(chan os.Signal, 1)
			stop := NotifyDefault(c, syscall.SIGQUIT)
			syscall.Kill(os.Getpid(), syscall.SIGQUIT)
			<-c
			stop()
		}
		println("taken")
		syscall.Kill(os.Getpid(), syscall.SIGQUIT)
	default:
		LikeC()
		sig, _ := strconv.Atoi(what)
		syscall.Kill(os.Getpid(), syscall.Signal(sig))
	}
	time.Sleep(10 * time.Second)
	os.Exit(99)
}

var nilInt *int

// left are the signals the runtime does nothing for, and LikeC neither.
var left = []syscall.Signal{
	syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGALRM, syscall.SIGVTALRM, syscall.SIGXCPU, syscall.SIGIO, syscall.SIGPWR,
	syscall.SIGPIPE, syscall.SIGXFSZ,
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
	for _, sig := range []syscall.Signal{
		syscall.SIGQUIT, syscall.SIGABRT, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGSTKFLT, syscall.SIGSYS, syscall.SIGTERM, syscall.SIGINT,
		syscall.SIGSEGV, syscall.SIGBUS, syscall.SIGFPE,
	} {
		ws, out := runSelf(t, strconv.Itoa(int(sig)))
		if !ws.Signaled() || ws.Signal() != sig || out != "" {
			t.Errorf("%v: wait status %#x, output %.60q", sig, ws, out)
		}
	}
}

// The caller may have had the tool ignore one of these, which cannot be
// known: they do not end it.
func TestSignalsLeft(t *testing.T) {
	if ws, out := runSelf(t, "survive"); !ws.Exited() || ws.ExitStatus() != 7 || out != "" {
		t.Errorf("wait status %#x, output %.60q", ws, out)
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

// So does a bad pointer in the program, which is a SIGSEGV that nobody
// sent; and it is a panic still, that can be recovered.
func TestFault(t *testing.T) {
	ws, out := runSelf(t, "nil")
	if !ws.Signaled() || ws.Signal() != syscall.SIGABRT || !strings.Contains(out, "nil pointer dereference") {
		t.Errorf("wait status %#x, want SIGABRT; output %.90q", ws, out)
	}
	if ws, out := runSelf(t, "recover"); !ws.Exited() || ws.ExitStatus() != 7 || out != "" {
		t.Errorf("recovered: wait status %#x, output %.90q", ws, out)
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

// SIGQUIT can be taken for a while, and ends the process again then.
func TestNotifyDefault(t *testing.T) {
	ws, out := runSelf(t, "quit")
	if !ws.Signaled() || ws.Signal() != syscall.SIGQUIT || out != "taken\n" {
		t.Errorf("wait status %#x, output %.60q", ws, out)
	}
}
