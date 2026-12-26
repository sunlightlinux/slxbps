package xbps

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// connectError is a connection that could not be made: errno is what
// fetch_syserr() of libfetch has for it.
type connectError struct{ errno syscall.Errno }

func (e *connectError) Error() string { return Strerror(e.errno) }
func (e *connectError) Unwrap() error { return e.errno }

// errNoAddress is libfetch's EAI_FAIL: there was no address that could
// be tried.
var errNoAddress = errors.New("Non-recoverable resolver failure")

// fetchConnTimeout is fetchConnTimeout of libfetch, five minutes.
const fetchConnTimeout = 300 * 1000

// connTimeout is get_conn_timeout(): CONNECTION_TIMEOUT in
// milliseconds, as strtol(3) reads it: what follows the digits is not
// looked at. 0 is no limit but the kernel's, for a value of 0 or -1.
func connTimeout() time.Duration {
	p := strings.TrimLeft(os.Getenv("CONNECTION_TIMEOUT"), " \t\n\v\f\r")
	end := 0
	if p != "" && (p[0] == '-' || p[0] == '+') {
		end = 1
	}
	digits := end
	for end < len(p) && isdigit(p[end]) {
		end++
	}
	// Out of range is the largest value or the smallest, as there.
	ms, _ := strconv.ParseInt(p[:end], 10, 64)
	if end == digits || ms < -1 {
		ms = fetchConnTimeout
	}
	return time.Duration(min(max(ms, 0), math.MaxInt32)) * time.Millisecond
}

// fetchConnect connects to the host and port of addr, as fetch_connect()
// does. CONNECTION_TIMEOUT bounds that and nothing after it: a server
// that is connected and slow is waited for. FORCE_IPV4 and FORCE_IPV6,
// set to anything, leave the addresses of the other family out, and
// FETCH_BIND_ADDRESS is where the connection comes from.
func fetchConnect(ctx context.Context, _, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: connTimeout()}
	if from := os.Getenv("FETCH_BIND_ADDRESS"); from != "" {
		d.ControlContext = func(ctx context.Context, network, _ string, c syscall.RawConn) error {
			return fetchBind(ctx, c, "ip"+strings.TrimPrefix(network, "tcp"), from)
		}
	}
	network := "tcp"
	_, v4 := os.LookupEnv("FORCE_IPV4")
	_, v6 := os.LookupEnv("FORCE_IPV6")
	switch {
	case v4 && v6:
		return nil, errNoAddress
	case v4:
		network = "tcp4"
	case v6:
		network = "tcp6"
	}
	conn, err := d.DialContext(ctx, network, addr)
	var none *net.AddrError
	var dns *net.DNSError
	var ne net.Error
	var errno syscall.Errno
	switch {
	case err == nil:
		return conn, nil
	case errors.Is(err, errNoAddress), errors.As(err, &none):
		return nil, errNoAddress
	case errors.As(err, &dns):
		return nil, err
	case errors.As(err, &errno):
		// Not an errno there: no address is left to be tried.
		if errno == syscall.ENETUNREACH {
			return nil, errNoAddress
		}
		return nil, &connectError{errno}
	case errors.As(err, &ne) && ne.Timeout():
		return nil, &connectError{syscall.ETIMEDOUT}
	}
	return nil, err
}

// fetchBind is fetch_bind(): the socket gets the first address of the
// name or number from, of the family of network, that it can have. The
// message is not one of the trace: it is always printed.
func fetchBind(ctx context.Context, c syscall.RawConn, network, from string) error {
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, network, from)
	bound := false
	c.Control(func(fd uintptr) {
		for _, ip := range ips {
			var sa syscall.Sockaddr = &syscall.SockaddrInet6{Addr: ip.As16()}
			if network == "ip4" {
				sa = &syscall.SockaddrInet4{Addr: ip.Unmap().As4()}
			}
			if syscall.Bind(int(fd), sa) == nil {
				bound = true
				return
			}
		}
	})
	if !bound {
		fmt.Fprintf(os.Stderr, "failed to bind to '%s'\n", from)
		return errNoAddress
	}
	return nil
}
