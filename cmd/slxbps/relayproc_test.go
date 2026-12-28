package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// slxbps is killed while a tool downloads with a limit. The relay goes
// on for the tool, a new connection included, at the same speed; its
// port is nobody else's as long as the tool runs, and closed after. The
// test runs itself, as the slxbps to be killed and as the tool.
func TestRelayOutlivesSlxbps(t *testing.T) {
	const rate, size = 32 << 10, 48 << 10
	dir := os.Getenv("SLXBPS_TEST_RELAY")
	file := func(name string) string { return filepath.Join(dir, name) }
	switch {
	case dir != "" && os.Getenv("SOCKS_PROXY") != "":
		os.WriteFile(file("proxy"), []byte(os.Getenv("SOCKS_PROXY")), 0o600)
		addr, _ := os.ReadFile(file("addr"))
		get := func() (n int64, err error) {
			c, err := xbps.FetchDial(context.Background(), string(addr))
			if err != nil {
				return 0, err
			}
			defer c.Close()
			io.WriteString(c, "GET\n")
			if n, err = io.CopyN(io.Discard, c, 1); err != nil {
				return n, err
			}
			os.WriteFile(file("began"), nil, 0o600)
			within(t, file("killed"))
			rest, err := io.Copy(io.Discard, c)
			return n + rest, err
		}
		begin := time.Now()
		a, err := get()
		b, err2 := get()
		took := time.Since(begin)
		os.WriteFile(file("part"), fmt.Appendf(nil, "%d %v %d %v %v", a, err, b, err2, took >= 2*size*time.Second/rate*9/10), 0o600)
		os.Rename(file("part"), file("got"))
		within(t, file("end"))
		os.Exit(0)
	case dir != "":
		relay = newRelay(rate, func(string, string) {})
		runTool("xbps-install", []string{"-y"}, nil)
		os.Exit(0)
	}
	dir = t.TempDir()
	os.WriteFile(file("addr"), []byte(server(t, make([]byte, size))), 0o600)
	os.WriteFile(file("xbps-install"), fmt.Appendf(nil, "#!/bin/sh\nexec '%s' -test.run='^TestRelayOutlivesSlxbps$'\n", os.Args[0]), 0o755)
	cmd := exec.Command(os.Args[0], "-test.run=^TestRelayOutlivesSlxbps$")
	cmd.Env = append(os.Environ(), "SLXBPS_TEST_RELAY="+dir, "SLXBPS_TOOLS="+dir, "SOCKS_PROXY=")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	began := within(t, file("began"))
	cmd.Process.Kill()
	cmd.Wait()
	defer os.WriteFile(file("end"), nil, 0o600)
	if !began {
		t.Fatal("the tool did not download")
	}
	os.WriteFile(file("killed"), nil, 0o600)
	proxy, _ := os.ReadFile(file("proxy"))
	port := string(proxy[bytes.LastIndexByte(proxy, '@')+1:])
	if !within(t, file("got")) {
		t.Error("the tool did not end its downloads")
	}
	if got, _ := os.ReadFile(file("got")); string(got) != fmt.Sprintf("%d <nil> %d <nil> true", size, size) {
		t.Errorf("the tool got %q", got)
	}
	if l, err := net.Listen("tcp4", port); err == nil {
		l.Close()
		t.Error("the port is free while the tool runs")
	}
	os.WriteFile(file("end"), nil, 0o600)
	closed := false
	for range 500 {
		c, err := net.Dial("tcp4", port)
		if closed = errors.Is(err, syscall.ECONNREFUSED); closed {
			break
		} else if err == nil {
			c.Close()
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !closed {
		t.Error("the relay is left when the tool has ended")
	}
}

// What the relay is told to have slxbps say comes from its process, and
// before the tool has its answer; the end of the command ends it. What
// its process is started with does not have the password.
func TestRelayApart(t *testing.T) {
	var said []string
	r := newRelay(1<<20, func(host, why string) { said = append(said, host+": "+why) })
	t.Setenv("SOCKS_PROXY", "")
	t.Setenv("FORCE_IPV4", "1")
	t.Setenv("FORCE_IPV6", "1")
	t.Setenv("HTTP_AUTH", "basic:*:user:secret")
	t.Setenv("HTTP_PROXY", "http://user:secret@127.0.0.1:1")
	env, err := r.environ(nil)
	if err != nil || r.process == nil {
		t.Fatalf("%v, %v", err, r.why)
	}
	pid := r.process.cmd.Process.Pid
	for _, f := range []string{"cmdline", "environ"} {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, f))
		if err != nil || bytes.Contains(b, []byte(r.password)) {
			t.Errorf("%s: %v, %q", f, err, b)
		}
		if f == "environ" {
			for v := range strings.SplitSeq(strings.TrimSuffix(string(b), "\x00"), "\x00") {
				if name, _, _ := strings.Cut(v, "="); !slices.Contains(dialNames, name) {
					t.Errorf("its environment has %s", name)
				}
			}
		}
	}
	os.Unsetenv("FORCE_IPV4")
	os.Unsetenv("FORCE_IPV6")
	os.Setenv("SOCKS_PROXY", strings.TrimPrefix(env[0], "SOCKS_PROXY="))
	if _, err := xbps.FetchDial(context.Background(), "127.0.0.1:1"); err == nil {
		t.Error("connected")
	}
	if len(said) != 1 || said[0] != "127.0.0.1: Non-recoverable resolver failure" {
		t.Errorf("said %q", said)
	}
	r.close()
	if _, err := net.Dial("tcp4", r.ln.Addr().String()); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("after the end: %v", err)
	}
}

// Where it cannot have a process the relay serves from this one.
func TestRelayWithoutAProcess(t *testing.T) {
	was := relayProgram
	defer func() { relayProgram = was }()
	for _, relayProgram = range []string{"/nonexistent", "/bin/true"} {
		r := newRelay(1<<20, func(string, string) {})
		// (The proxy this test names would be the relay's own.)
		r.dial = func(ctx context.Context, addr string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", addr)
		}
		env, err := r.environ(nil)
		if err != nil || r.process != nil || r.why == nil {
			t.Fatalf("%s: %v, %v", relayProgram, err, r.why)
		}
		t.Setenv("SOCKS_PROXY", "")
		addr := server(t, []byte("x"))
		os.Setenv("SOCKS_PROXY", strings.TrimPrefix(env[0], "SOCKS_PROXY="))
		if c, err := xbps.FetchDial(context.Background(), addr); err != nil {
			t.Errorf("%s: %v", relayProgram, err)
		} else {
			c.Close()
		}
		r.close()
	}
}

// The process ends with slxbps whatever it was sent before: "said" that
// it did not ask for, and a tool whose pidfd did not arrive.
func TestRelayProcessEnds(t *testing.T) {
	for name, sent := range map[string][]string{
		"said":                  {"said", "said", "said"},
		"a tool, and no pidfd":  {"tool", "tool", "tool"},
		"nothing that is known": {"x", "y", "z"},
	} {
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		ours, err := unixConn(os.NewFile(uintptr(fds[0]), "ours"))
		if err != nil {
			t.Fatal(err)
		}
		theirs, err := unixConn(os.NewFile(uintptr(fds[1]), "theirs"))
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ended := make(chan int, 1)
		go func() { ended <- serveApart(theirs, ln) }()
		for _, s := range append([]string{"4096 password"}, sent...) {
			ours.Write([]byte(s))
		}
		ours.CloseWrite()
		select {
		case rv := <-ended:
			if rv != exitOK {
				t.Errorf("%s: status %d", name, rv)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: it goes on", name)
		}
		ln.Close()
		ours.Close()
	}
}
