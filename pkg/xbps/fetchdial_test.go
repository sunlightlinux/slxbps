package xbps

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// deafPort is a port of the loopback where a connection is neither made
// nor refused: the queue of its listener is full, and nobody accepts.
func deafPort(t *testing.T) int {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	port := sa.(*syscall.SockaddrInet4).Port
	for range 10 {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err != nil {
			return port
		}
		t.Cleanup(func() { c.Close() })
	}
	t.Fatal("the queue does not fill")
	return 0
}

// CONNECTION_TIMEOUT bounds the connecting, and not the wait for a
// server that is connected.
func TestFetchConnectionTimeout(t *testing.T) {
	needLoopback(t)
	t.Setenv("CONNECTION_TIMEOUT", "300")
	start := time.Now()
	_, err := (&Handle{}).FetchFileDest(fmt.Sprintf("http://127.0.0.1:%d/f", deafPort(t)), filepath.Join(t.TempDir(), "f"))
	if got := FetchErrorString(err); got != "Connection timed out" {
		t.Errorf("a connection that is not made: %q", got)
	}
	if got := libfetchCode(err); got != fetchErrTimeout {
		t.Errorf("its code: %d", got)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("after %v", d)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(700 * time.Millisecond)
	}))
	defer srv.Close()
	if rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", filepath.Join(t.TempDir(), "f")); rv != FetchDone {
		t.Errorf("a slow server: rv %d, err %v", rv, err)
	}
	for value, want := range map[string]time.Duration{
		"":                      300 * time.Second,
		"250":                   250 * time.Millisecond,
		" +250ms":               250 * time.Millisecond,
		"0":                     0,
		"-1":                    0,
		"-2":                    300 * time.Second,
		"x":                     300 * time.Second,
		"-":                     300 * time.Second,
		"99999999999999999999":  (1<<31 - 1) * time.Millisecond,
		"-99999999999999999999": 300 * time.Second,
	} {
		t.Setenv("CONNECTION_TIMEOUT", value)
		if got := connTimeout(); got != want {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
}

// What stands in the way of a connection has libfetch's text and code.
func TestFetchConnectErrors(t *testing.T) {
	needLoopback(t)
	for uri, want := range map[string]struct {
		text string
		code int
	}{
		"http://127.0.0.1:1/f":     {"Connection refused", fetchErrDown},
		"http://255.255.255.255/f": {"Non-recoverable resolver failure", fetchErrResolv},
	} {
		_, err := (&Handle{}).FetchFileDest(uri, filepath.Join(t.TempDir(), "f"))
		if text, code := FetchErrorString(err), libfetchCode(err); text != want.text || code != want.code {
			t.Errorf("%s: %q, %d; want %q, %d", uri, text, code, want.text, want.code)
		}
	}
}

// FETCH_BIND_ADDRESS is where a connection comes from, FORCE_IPV4 and
// FORCE_IPV6 the family it is made with.
func TestFetchBindForce(t *testing.T) {
	needLoopback(t)
	var from string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, _, _ = net.SplitHostPort(r.RemoteAddr)
	}))
	defer srv.Close()
	const none = "Non-recoverable resolver failure"
	for _, tc := range []struct{ env, from, text string }{
		{"FETCH_BIND_ADDRESS=127.0.0.5", "127.0.0.5", ""},
		{"FETCH_BIND_ADDRESS=", "127.0.0.1", ""},
		// As inet_aton(3) reads it, which getaddrinfo(3) asks first.
		{"FETCH_BIND_ADDRESS=127.5", "127.0.0.5", ""},
		{"FETCH_BIND_ADDRESS=0x7f000005", "127.0.0.5", ""},
		{"FETCH_BIND_ADDRESS=192.0.2.1", "", none},
		{"FETCH_BIND_ADDRESS=::1", "", none},
		{"FORCE_IPV4=", "127.0.0.1", ""},
		{"FORCE_IPV6=1", "", none},
		{"FORCE_IPV4=1 FORCE_IPV6=1", "", none},
	} {
		t.Run(tc.env, func(t *testing.T) {
			for _, kv := range strings.Fields(tc.env) {
				name, value, _ := strings.Cut(kv, "=")
				t.Setenv(name, value)
			}
			from = ""
			// A client of its own: no connection is used again.
			resp, err := newHTTPClient().Get(srv.URL)
			if err == nil {
				resp.Body.Close()
			}
			if text := FetchErrorString(err); from != tc.from || (err != nil || tc.text != "") && text != tc.text {
				t.Errorf("from %q, %q; want %q, %q", from, text, tc.from, tc.text)
			}
		})
	}
}

// socksServer is a SOCKS 5 proxy that connects to target whatever it is
// asked for, and says in the log what that was. It wants the user and
// the password "me:mine" when auth is set, and answers status.
func socksServer(t *testing.T, target string, auth bool, status byte, log chan<- string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	serve := func(c net.Conn) {
		defer c.Close()
		read := func(n int) []byte {
			b := make([]byte, n)
			io.ReadFull(c, b)
			return b
		}
		b := read(2)
		said := fmt.Sprintf("methods %v", read(int(b[1])))
		if auth {
			c.Write([]byte{5, 2})
			user := read(int(read(2)[1]))
			pwd := read(int(read(1)[0]))
			said += fmt.Sprintf(" %s:%s", user, pwd)
			if string(user)+":"+string(pwd) != "me:mine" {
				// Before the answer: who gets it looks at the log.
				log <- said
				c.Write([]byte{1, 1})
				return
			}
			c.Write([]byte{1, 0})
		} else {
			c.Write([]byte{5, 0})
		}
		b = read(5)
		host := read(int(b[4]))
		port := read(2)
		log <- said + fmt.Sprintf(" type %d %s:%d", b[3], host, int(port[0])<<8|int(port[1]))
		c.Write([]byte{5, status, 0, 3, 2, 'a', 'b', 0, 0})
		if status != 0 {
			return
		}
		out, err := net.Dial("tcp", target)
		if err != nil {
			return
		}
		defer out.Close()
		go io.Copy(out, c)
		io.Copy(c, out)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return ln.Addr().String()
}

// With SOCKS_PROXY no connection is made but to it, for a server and
// for the proxy of HTTP_PROXY, and it is it that looks the name up.
func TestFetchSocksProxy(t *testing.T) {
	needLoopback(t)
	srv := fileServer(t, nil)
	target := strings.TrimPrefix(srv.URL, "http://")
	log := make(chan string, 10)
	open := socksServer(t, target, false, 0, log)
	auth := socksServer(t, target, true, 0, log)
	refuses := socksServer(t, target, false, 5, log)
	fails := socksServer(t, target, false, 1, log)
	// Something that is no SOCKS proxy.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			io.ReadFull(c, make([]byte, 3))
			c.Write([]byte("no"))
			c.Close()
		}
	}()
	other := ln.Addr().String()
	for _, tc := range []struct{ socks, http, said, text string }{
		{"socks5://" + open, "", "methods [0] type 3 host.invalid:80", ""},
		{"socks5://" + open + "/x", "http://proxy.invalid", "methods [0] type 3 proxy.invalid:3128", ""},
		{"socks5://me:mine@" + auth, "", "methods [2] me:mine type 3 host.invalid:80", ""},
		{"socks5://me:other@" + auth, "", "methods [2] me:other", "Operation not permitted"},
		{"socks5://me@" + open, "", "methods [0] type 3 host.invalid:80", ""},
		{"socks5://" + refuses, "", "methods [0] type 3 host.invalid:80", "Connection refused"},
		{"socks5://" + fails, "", "methods [0] type 3 host.invalid:80", "(null)"},
		{"socks5://" + other, "", "", "Invalid argument"},
		{"socks5://127.0.0.1:1", "", "", "Connection refused"},
		{"socks5://127.0.0.1:x", "", "", "Invalid server port"},
		{"socks5://", "", "", "No address record"},
		{"socks5://me:mine@:1080/x", "", "", "No address record"},
		{"socks5://[]:1080", "", "", "No address record"},
		{"socks5:" + open, "", "", "Malformed URL"},
		{open, "", "", "Invalid URL scheme"},
		{"http://" + open, "", "", "(null)"},
	} {
		t.Run(tc.socks, func(t *testing.T) {
			t.Setenv("SOCKS_PROXY", tc.socks)
			t.Setenv("HTTP_PROXY", tc.http)
			_, err := newHTTPClient().Get("http://host.invalid/f")
			if text := FetchErrorString(err); (err != nil || tc.text != "") && text != tc.text {
				t.Errorf("%q, want %q", text, tc.text)
			}
			said := ""
			select {
			case said = <-log:
			default:
			}
			if said != tc.said {
				t.Errorf("the proxy got %q, want %q", said, tc.said)
			}
		})
	}
	for p, want := range map[string]string{
		"socks5://h":          "h:1080",
		"socks5://h:0":        "h:1080",
		"socks5://h:/":        "h:1080",
		"socks5://[::1]:9/x":  "[::1]:9",
		"socks5://u:p@[::1]":  "[::1]:1080",
		"socks5://u:p@h:9999": "h:9999",
	} {
		if got, _, _, err := socksProxy(p); got != want || err != nil {
			t.Errorf("%s: %q, %v, want %q", p, got, err, want)
		}
	}
}

// CONNECTION_TIMEOUT is for what the SOCKS proxy says too, and for
// nothing after it.
func TestFetchSocksTimeout(t *testing.T) {
	needLoopback(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0") // connects, and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond)
	}))
	defer slow.Close()
	log := make(chan string, 1)
	t.Setenv("CONNECTION_TIMEOUT", "300")
	for _, tc := range []struct{ what, proxy, text string }{
		{"mute proxy", ln.Addr().String(), "Connection timed out"},
		{"slow server", socksServer(t, strings.TrimPrefix(slow.URL, "http://"), false, 0, log), "(null)"},
	} {
		t.Setenv("SOCKS_PROXY", "socks5://"+tc.proxy)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://host.invalid/f", nil)
		resp, err := newHTTPClient().Do(req)
		if err == nil {
			resp.Body.Close()
		}
		cancel()
		if text := FetchErrorString(err); text != tc.text {
			t.Errorf("%s: %q, want %q", tc.what, text, tc.text)
		}
	}
}

// A host that is an IPv4 address as inet_aton(3) reads one is an
// address, as it is to getaddrinfo(3).
func TestFetchNumericHost(t *testing.T) {
	for _, host := range []string{"127.1", "0x7f.1", "2130706433", "0x7f000001", "0177.0.0.01", "0"} {
		_, err := (&Handle{}).FetchFileDest("http://"+host+":1/f", filepath.Join(t.TempDir(), "f"))
		if got := FetchErrorString(err); got != "Connection refused" {
			t.Errorf("%s: %q, want the refusal of the address", host, got)
		}
	}
}

func TestInetAton(t *testing.T) {
	for in, want := range map[string]string{
		"127.1":           "127.0.0.1",
		"127.0.1":         "127.0.0.1",
		"0x7f.1":          "127.0.0.1",
		"0X7F.0.0.1":      "127.0.0.1",
		"2130706433":      "127.0.0.1",
		"0":               "0.0.0.0",
		"00":              "0.0.0.0",
		"010.0.0.1":       "8.0.0.1",
		"127.000.000.001": "127.0.0.1",
		"1.2.65535":       "1.2.255.255",
		"0xffffffff":      "255.255.255.255",
	} {
		if got, ok := inetAton(in); !ok || got != want {
			t.Errorf("%s: %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "127.0.0.1", "::1", "1.2.3.4.5", "08", "0x", "256.1", "1.2.65536", "4294967296",
		"127.0.0.1.", ".1", "1..2", "1e3", "+1", "-1", "1_0", "0x7g", "127.0.0.1 ", "host", "0x1_0"} {
		if got, ok := inetAton(in); ok {
			t.Errorf("%q is taken for %s", in, got)
		}
	}
}
