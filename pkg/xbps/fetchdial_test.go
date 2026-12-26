package xbps

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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
	var from string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, _, _ = net.SplitHostPort(r.RemoteAddr)
	}))
	defer srv.Close()
	const none = "Non-recoverable resolver failure"
	for _, tc := range []struct{ env, from, text string }{
		{"FETCH_BIND_ADDRESS=127.0.0.5", "127.0.0.5", ""},
		{"FETCH_BIND_ADDRESS=", "127.0.0.1", ""},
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
