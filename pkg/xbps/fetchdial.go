package xbps

import (
	"context"
	"errors"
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
// that is connected and slow is waited for.
func fetchConnect(ctx context.Context, _, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: connTimeout()}
	conn, err := d.DialContext(ctx, "tcp", addr)
	var dns *net.DNSError
	var ne net.Error
	var errno syscall.Errno
	switch {
	case err == nil:
		return conn, nil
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
