package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// needLoopback skips a test that connects to 127.0.0.1 where there is
// no such address to connect to: in a network namespace of its own, as
// a build without network has it, whose lo nobody has brought up.
func needLoopback(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback interface: %v", err)
	}
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Skipf("the loopback interface is down: %v", err)
	}
	c.Close()
}

// testRelay is a relay whose connections to servers are plain ones, and
// a way to connect through it as the tools do: libfetch's SOCKS 5, which
// takes the proxy from the environment.
func testRelay(t *testing.T, rate int64, with ...func(*bandwidthRelay)) (*bandwidthRelay, func(addr string) (net.Conn, error)) {
	t.Helper()
	r := newRelay(rate, func(host, why string) { t.Errorf("%s: %s", host, why) })
	r.inside = true
	r.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", addr)
	}
	for _, f := range with {
		f(r)
	}
	t.Cleanup(r.close)
	env, err := r.environ(nil)
	if err != nil {
		t.Fatal(err)
	}
	proxy, _ := strings.CutPrefix(env[0], "SOCKS_PROXY=")
	return r, func(addr string) (net.Conn, error) {
		t.Setenv("SOCKS_PROXY", proxy)
		return xbps.FetchDial(context.Background(), addr)
	}
}

// server sends data to whoever has sent it a line.
func server(t *testing.T, data []byte) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 4)
				if _, err := io.ReadFull(c, b); err == nil && string(b) == "GET\n" {
					c.Write(data)
				}
			}()
		}
	}()
	return l.Addr().String()
}

// What comes through the relay is what the server sent, and all the
// connections together get no more than the limit.
func TestRelayLimits(t *testing.T) {
	needLoopback(t)
	data := bytes.Repeat([]byte("0123456789abcdef"), 2<<10) // 32 KB
	addr := server(t, data)
	_, dial := testRelay(t, 128<<10)
	var conns []net.Conn
	for range 2 {
		c, err := dial(addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns = append(conns, c)
	}
	begin := time.Now()
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(func() {
			io.WriteString(c, "GET\n")
			if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, data) {
				t.Errorf("%d bytes came, %v", len(got), err)
			}
		})
	}
	wg.Wait()
	// 64 KB at 128 KB a second.
	if took := time.Since(begin); took < 490*time.Millisecond {
		t.Errorf("64 KB took %s", took)
	}
}

// Only the tools of this command are served: another process of the
// system does not have the password.
func TestRelayAsksForThePassword(t *testing.T) {
	needLoopback(t)
	addr := server(t, []byte("x"))
	r, _ := testRelay(t, 1<<20)
	proxy := r.ln.Addr().String()
	for name, url := range map[string]string{
		"none":     "socks5://" + proxy,
		"another":  "socks5://slxbps:guess@" + proxy,
		"no user":  "socks5://x:" + r.password + "@" + proxy,
		"a prefix": "socks5://slxbps:" + r.password[:31] + "@" + proxy,
	} {
		t.Setenv("SOCKS_PROXY", url)
		if c, err := xbps.FetchDial(context.Background(), addr); !errors.Is(err, syscall.EPERM) {
			t.Errorf("%s: %v, %v", name, c, err)
		}
	}
}

// Those that connect and do not say the password hold no more than so
// many connections, and not for long; a connection that is served has no
// place among them.
func TestRelayHoldsFewStrangers(t *testing.T) {
	needLoopback(t)
	addr := server(t, []byte("x"))
	r, dial := testRelay(t, 1<<20)
	const more = 40
	for range more {
		c, err := dial(addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	closed := make(chan int, maxAsking+more)
	begin := time.Now()
	for i := range maxAsking + more {
		c, err := net.Dial("tcp4", r.ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		go func() {
			c.SetReadDeadline(begin.Add(10 * askingFor))
			if _, err := c.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("stranger %d is still connected after %s", i, time.Since(begin))
			}
			closed <- i
		}()
	}
	// The oldest go for the new ones, and the others in their time.
	for n := range maxAsking + more {
		if i := <-closed; n < more && i >= more {
			t.Errorf("stranger %d went before the oldest %d", i, more)
		}
	}
}

// Strangers that keep every place taken, each connecting again as soon as
// it is closed, do not keep a tool out: not where the kernel says whose a
// connection is, nor where it does not.
func TestRelayServesToolsBesideStrangers(t *testing.T) {
	needLoopback(t)
	addr := server(t, []byte("x"))
	for _, known := range []bool{true, false} {
		r, dial := testRelay(t, 1<<20, func(r *bandwidthRelay) {
			r.uidOf = func(c net.Conn) (uint32, bool) {
				if c.RemoteAddr().(*net.TCPAddr).IP.String() == "127.0.0.2" {
					return uint32(os.Geteuid()) + 1, known
				}
				return uint32(os.Geteuid()), known
			}
		})
		var stop atomic.Bool
		var wg sync.WaitGroup
		stranger := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)}}
		for range maxAsking + 64 {
			wg.Go(func() {
				for !stop.Load() {
					c, err := stranger.Dial("tcp4", r.ln.Addr().String())
					if err != nil {
						time.Sleep(time.Millisecond)
						continue
					}
					c.Read(make([]byte, 1)) // until the relay closes it
					c.Close()
				}
			})
		}
		full := func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.asking) == maxAsking }
		for begin := time.Now(); !full(); time.Sleep(time.Millisecond) {
			if time.Since(begin) > 10*time.Second {
				t.Fatal("the places are not taken")
			}
		}
		refused := 0
		for range 30 {
			c, err := dial(addr)
			if err != nil {
				refused++
				t.Logf("whose they are known: %v: %v", known, err)
				continue
			}
			c.Close()
			time.Sleep(10 * time.Millisecond)
		}
		if refused > 0 {
			t.Errorf("whose they are known: %v: %d of 30 connections of a tool refused", known, refused)
		}
		stop.Store(true)
		r.close()
		wg.Wait()
	}
}

// The user of a socket is what the kernel says, and nothing when it is
// closed or was never there.
func TestSocketUID(t *testing.T) {
	needLoopback(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	uid, ok := peerUID(s)
	if !ok {
		t.Skip("the kernel does not say whose a socket is here")
	}
	if uid != uint32(os.Geteuid()) {
		t.Errorf("user %d, not %d", uid, os.Geteuid())
	}
	c.Close()
	if uid, ok := peerUID(s); ok {
		t.Errorf("a closed socket is of user %d", uid)
	}
	a := l.Addr().(*net.TCPAddr).AddrPort()
	if uid, ok := socketUID(a, netip.AddrPortFrom(a.Addr(), 1)); ok {
		t.Errorf("a connection nobody made is of user %d", uid)
	}
}

// A server that cannot be reached is the same failure through the relay,
// and a name nobody has is said, which SOCKS cannot.
func TestRelayFailures(t *testing.T) {
	needLoopback(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	r, dial := testRelay(t, 1<<20)
	if _, err := dial(closed); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("a closed port: %v", err)
	}
	said := make(chan string, 1)
	r.failed = func(host, why string) { said <- host + ": " + why }
	r.dial = func(context.Context, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "nowhere.example"}
	}
	if _, err := dial("nowhere.example:80"); !errors.Is(err, syscall.EHOSTUNREACH) {
		t.Errorf("a name nobody has: %v", err)
	}
	if got := <-said; got != "nowhere.example: No address record" {
		t.Errorf("said %q", got)
	}
	// No address of the family asked for, or none to come from.
	r.dial = xbps.FetchDial
	for _, c := range [][2]string{{"FORCE_IPV6", "1"}, {"FETCH_BIND_ADDRESS", "192.0.2.1"}} {
		r.dial = func(ctx context.Context, addr string) (net.Conn, error) {
			t.Setenv("SOCKS_PROXY", "")
			t.Setenv(c[0], c[1])
			defer os.Unsetenv(c[0])
			return xbps.FetchDial(ctx, addr)
		}
		if _, err := dial("127.0.0.1:9"); !errors.Is(err, syscall.ENETUNREACH) {
			t.Errorf("%s: %v", c[0], err)
		}
		if got := <-said; got != "127.0.0.1: Non-recoverable resolver failure" {
			t.Errorf("%s: said %q", c[0], got)
		}
	}
}

// What the relay says is said once a host, however often it is asked.
func TestRelaySaysItOnce(t *testing.T) {
	r := root(t, "a-1.0_1")
	var errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(string, []string, io.Writer) int {
		for range 2 {
			relay.failed("e.org", "No address record")
			relay.failed("f.org", "No address record")
		}
		return 0
	}}
	dispatch(e, []string{"-r", r, "-R", "/r", "-L", "9", "--no-history", "update-repo"})
	if got := errb.String(); got != "slxbps: e.org: No address record\nslxbps: f.org: No address record\n" {
		t.Errorf("said %q", got)
	}
}

// The end of the command ends what is under way.
func TestRelayCloses(t *testing.T) {
	needLoopback(t)
	addr := server(t, make([]byte, 64<<10))
	r, dial := testRelay(t, 1<<10)
	c, err := dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "GET\n")
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	r.close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, c); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the connection is still open")
	}
}

// The tools that download get the relay for a proxy, in the place of
// what says how to connect, and the others their environment.
func TestLimitedEnvironment(t *testing.T) {
	r, _ := testRelay(t, 1<<10)
	relay = r
	defer func() { relay = nil }()
	env := []string{"HOME=/root", "SOCKS_PROXY=socks5://office:1080", "FORCE_IPV4=", "HTTP_PROXY=http://p:3128", "FETCH_BIND_ADDRESS=10.0.0.1"}
	want := []string{"HOME=/root", "HTTP_PROXY=http://p:3128", "SOCKS_PROXY=socks5://slxbps:" + r.password + "@" + r.ln.Addr().String()}
	// Both families left out: the tool, told so, fails as without the
	// limit, before it asks the relay.
	both, err := limited("xbps-install", nil, []string{"FORCE_IPV4=", "FORCE_IPV6=1"})
	if err != nil || len(both) != 3 || both[0] != "FORCE_IPV4=" || both[1] != "FORCE_IPV6=1" {
		t.Errorf("both families: %q, %v", both, err)
	}
	for _, c := range []struct {
		tool    string
		args    []string
		limited bool
	}{
		{"xbps-install", []string{"-S"}, true},
		{"xbps-query", []string{"-R", "-f", "--", "a"}, true},
		{"xbps-query", []string{"-Rs", "a"}, true},
		{"xbps-query", []string{"-s", "--", "-R"}, false},
		{"xbps-remove", []string{"-R", "--", "a"}, false},
		{"xbps-reconfigure", []string{"-a"}, false},
	} {
		got, err := limited(c.tool, c.args, env)
		if err != nil || (c.limited && !slices.Equal(got, want)) || (!c.limited && !slices.Equal(got, env)) {
			t.Errorf("%s %q: %q, %v", c.tool, c.args, got, err)
		}
	}
}

// A limit that cannot be read is not passed over: what fetches to the
// disk is not begun, unless the option says the limit, and what only
// reads says that there is none.
func TestBandwidthLimitUnreadable(t *testing.T) {
	const wrong = "slxbps.conf: line 1: bandwidth-limit is a number"
	for _, c := range []struct {
		line string
		rv   int
		ran  bool
		says string
	}{
		{"update-repo", exitFailure, false, "nothing was fetched"},
		{"list-upgrades --sync", exitFailure, false, "nothing was fetched"},
		{"-y upgrade", exitFailure, false, "nothing was fetched"},
		{"fetch a", exitFailure, false, "nothing was fetched"},
		{"-y install a", exitFailure, false, ""},
		{"-L 0 update-repo", exitOK, true, "-"},
		{"files -a a", exitOK, true, "no limit for the downloads is applied"},
		{"-n install a", exitFailure, false, ""},
		{"files a", exitOK, true, "-"},
		{"--memory-sync list-upgrades", exitFailure, false, "nothing was fetched"},
		{"--memory-sync search a", exitFailure, false, "nothing was fetched"},
		{"--memory-sync -L 0 list-upgrades", exitOK, true, "what its exclude would leave out is listed too"},
		// A repository that is a directory of this system is not
		// downloaded from.
		{"--ignore-conf-repos -R /r update-repo", exitOK, true, "-"},
		{"--ignore-conf-repos -R /r fetch a", exitOK, true, "-"},
		{"--ignore-conf-repos -R /r files -a a", exitOK, true, "-"},
		{"--ignore-conf-repos -R /r --memory-sync search a", exitOK, true, "-"},
	} {
		r := root(t, "a-1.0_1")
		os.MkdirAll(filepath.Join(r, "etc"), 0o755)
		os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("bandwidth-limit=x\n"), 0o644)
		f := &fake{}
		args := []string{"-r", r, "--no-history"}
		if !strings.Contains(c.line, "-R /r") {
			args = append(args, "-R", "https://e.org/r", "-R", "/r")
		}
		_, stderr, rv := slx(t, f, append(args, strings.Fields(c.line)...)...)
		said := strings.Count(stderr, wrong) == 1 && strings.Contains(stderr, c.says)
		if c.says == "-" {
			said = stderr == ""
		}
		if rv != c.rv || (len(f.calls) > 0) != c.ran || !said {
			t.Errorf("%s: status %d, ran %q, %q", c.line, rv, f.calls, stderr)
		}
	}
}

// --bandwidth-limit is for the commands that download, the setting for
// them alone, and 0 is no limit.
func TestBandwidthLimitOption(t *testing.T) {
	for _, c := range []struct {
		name, conf string
		args       []string
		rate       int64 // -1: refused
		says       string
	}{
		{"none", "", []string{"install", "a"}, 0, ""},
		{"install", "", []string{"install", "--bandwidth-limit", "500", "a"}, 500 << 10, ""},
		{"-L", "", []string{"-L", "20", "update-repo"}, 20 << 10, ""},
		{"files", "", []string{"files", "-L1", "-a", "a"}, 1 << 10, ""},
		{"the setting", "bandwidth-limit=30\n", []string{"install", "a"}, 30 << 10, ""},
		{"0 over the setting", "bandwidth-limit=30\n", []string{"-L", "0", "install", "a"}, 0, ""},
		{"the setting, nothing to download", "bandwidth-limit=30\n", []string{"hold", "a"}, 0, ""},
		{"nothing to download", "", []string{"-L", "20", "hold", "a"}, -1, "hold downloads nothing: --bandwidth-limit is for the commands that fetch indexes or packages"},
		{"a unit", "", []string{"-L", "20M", "install", "a"}, -1, "from 0 to 10000000, not \"20M\""},
	} {
		r := root(t, "a-1.0_1")
		os.MkdirAll(filepath.Join(r, "etc"), 0o755)
		os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte(c.conf), 0o644)
		ran, rate := 0, int64(0)
		var errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(string, []string, io.Writer) int {
			ran++
			if relay != nil {
				rate = relay.rate
			}
			return 0
		}}
		rv := dispatch(e, append([]string{"-r", r, "-R", "/r", "-y", "--no-history"}, c.args...))
		if c.rate < 0 {
			if rv != exitUsage || ran != 0 || !strings.Contains(errb.String(), c.says) {
				t.Errorf("%s: status %d, %d runs, %q", c.name, rv, ran, &errb)
			}
		} else if rv != 0 || ran == 0 || rate != c.rate || errb.Len() != 0 {
			t.Errorf("%s: status %d, %d runs at %d, %q", c.name, rv, ran, rate, &errb)
		}
		if relay != nil {
			t.Fatalf("%s: the relay is left", c.name)
		}
	}
}
