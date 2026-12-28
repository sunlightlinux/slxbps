package xbps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// connectError is a connection that could not be made: errno is what
// fetch_syserr() of libfetch has for it.
type connectError struct{ errno syscall.Errno }

func (e *connectError) Error() string {
	if e.errno == 0 {
		return "(null)" // no error is set, and there is no text
	}
	return Strerror(e.errno)
}
func (e *connectError) Unwrap() error { return e.errno }

// errNoAddress is libfetch's EAI_FAIL: there was no address that could
// be tried.
var errNoAddress = errors.New("Non-recoverable resolver failure")

// errInvalidPort is libfetch's URL_BAD_PORT.
var errInvalidPort = errors.New("Invalid server port")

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
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if ip, ok := inetAton(host); ok {
			addr = net.JoinHostPort(ip, port)
		}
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

// inetAton is inet_aton(3) as getaddrinfo(3) calls it, for a host that
// is an IPv4 address written in a way the resolver of Go does not read:
// one to four numbers with dots between them, each decimal, octal with
// a 0 before it or hexadecimal with 0x, of which the last one fills
// the bytes that are left ("127.1", "0x7f000001", "010.0.0.1", "0").
func inetAton(host string) (string, bool) {
	if _, err := netip.ParseAddr(host); err == nil {
		return "", false
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return "", false
	}
	var addr uint32
	for i, p := range parts {
		base, digits := 10, p
		switch {
		case len(p) > 2 && (p[1] == 'x' || p[1] == 'X') && p[0] == '0':
			base, digits = 16, p[2:]
		case len(p) > 1 && p[0] == '0':
			base, digits = 8, p[1:]
		}
		if p == "" || !isdigit(p[0]) {
			return "", false
		}
		v, err := strconv.ParseUint(digits, base, 32)
		if err != nil || strings.ContainsAny(digits, "_+-") {
			return "", false
		}
		if i < len(parts)-1 {
			if v > 0xff {
				return "", false
			}
			addr |= uint32(v) << (24 - 8*i)
			continue
		}
		if v > 0xffffffff>>(8*i) {
			return "", false
		}
		addr |= uint32(v)
	}
	return netip.AddrFrom4([4]byte{byte(addr >> 24), byte(addr >> 16), byte(addr >> 8), byte(addr)}).String(), true
}

// fetchBind is fetch_bind(): the socket gets the first address of the
// name or number from, of the family of network, that it can have. The
// message is not one of the trace: it is always printed.
func fetchBind(ctx context.Context, c syscall.RawConn, network, from string) error {
	// getaddrinfo(3) reads an address inet_aton(3) reads.
	name := from
	if ip, ok := inetAton(from); ok {
		name = ip
	}
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, network, name)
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

// fetchDial makes every connection of the HTTP client, to a server or
// to the proxy of HTTP_PROXY: through SOCKS_PROXY when that is set, as
// fetch_connect() has it. What cannot be used as one is an error, not
// a reason to go past it.
func fetchDial(ctx context.Context, network, addr string) (net.Conn, error) {
	p := os.Getenv("SOCKS_PROXY")
	if p == "" {
		return fetchConnect(ctx, network, addr)
	}
	proxy, user, pwd, err := socksProxy(p)
	if err != nil {
		return nil, err
	}
	conn, err := fetchConnect(ctx, network, proxy)
	if err != nil {
		return nil, err
	}
	// libfetch waits for the proxy's answers without a limit.
	if limit := connTimeout(); limit > 0 {
		conn.SetDeadline(time.Now().Add(limit))
	}
	if err := fetchSocks5(conn, addr, user, pwd); err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

// FetchDial connects to the host and port of addr as a download does,
// with what the environment says of connections: SOCKS_PROXY,
// CONNECTION_TIMEOUT, FORCE_IPV4, FORCE_IPV6 and FETCH_BIND_ADDRESS.
func FetchDial(ctx context.Context, addr string) (net.Conn, error) {
	return fetchDial(ctx, "tcp", addr)
}

// IsNoAddress says whether err, of FetchDial, is that there was no
// address that could be tried: none of the family that FORCE_IPV4 or
// FORCE_IPV6 leaves, or none that FETCH_BIND_ADDRESS can go with.
func IsNoAddress(err error) bool { return errors.Is(err, errNoAddress) }

// errNoReason is a failure libfetch has no error for.
var errNoReason = &connectError{0}

// socksProxy is fetchParseURL() of SOCKS_PROXY: the address, the user
// and the password of "socks5://[USER:PASSWORD@]HOST[:PORT]".
func socksProxy(p string) (addr, user, pwd string, err error) {
	scheme, rest, _ := strings.Cut(p, ":")
	switch {
	case strings.HasPrefix(p, "/"):
		return "", "", "", errNoReason // a file, which is no proxy
	case scheme != "socks5" && scheme != "http" && scheme != "https" && scheme != "ftp" && scheme != "file":
		return "", "", "", syscall.EPROTONOSUPPORT
	case !strings.HasPrefix(rest, "//"):
		return "", "", "", errMalformedURL
	case scheme != "socks5":
		return "", "", "", errNoReason
	}
	user, pwd, rest, ok := fetchUserinfo("http:" + rest)
	if !ok {
		return "", "", "", errUserinfoLength
	}
	hostport, _, _ := strings.Cut(strings.TrimPrefix(rest, "http://"), "/")
	host, port, _ := strings.Cut(hostport, ":")
	if i := strings.IndexByte(hostport, ']'); strings.HasPrefix(hostport, "[") && i > 0 {
		host, port = hostport[1:i], strings.TrimPrefix(hostport[i+1:], ":")
	}
	n := 0
	if port != "" {
		if n, err = strconv.Atoi(port); err != nil || !isdigit(port[0]) {
			return "", "", "", errInvalidPort
		}
	}
	if n == 0 {
		n = 1080
	}
	if host == "" { // to Dial() that is this machine, to getaddrinfo(3) no name
		return "", "", "", &net.DNSError{Err: "SOCKS_PROXY has no host", IsNotFound: true}
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), user, pwd, nil
}

// fetchSocks5 is fetch_socks5(): ask the SOCKS 5 proxy at the other end
// of conn for a connection to addr. The proxy gets the name and looks
// it up; nothing is resolved here.
func fetchSocks5(conn net.Conn, addr, user, pwd string) error {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil || len(host) > 255 || len(user) > 255 || len(pwd) > 255 {
		return &connectError{syscall.EINVAL}
	}
	// ask writes req and reads an answer of n bytes.
	ask := func(req []byte, n int) ([]byte, error) {
		if _, err := conn.Write(req); err != nil {
			return nil, socksError(err)
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			return nil, socksError(err)
		}
		return b, nil
	}

	const noAuth, userPass, noMethod = 0, 2, 0xff
	method := byte(noAuth)
	if user != "" && pwd != "" {
		method = userPass
	}
	b, err := ask([]byte{5, 1, method}, 2)
	switch {
	case err != nil:
		return err
	case b[0] != 5:
		return &connectError{syscall.EINVAL}
	case b[1] == noMethod:
		return &connectError{syscall.EPERM}
	case b[1] == userPass:
		req := append([]byte{1, byte(len(user))}, user...)
		req = append(append(req, byte(len(pwd))), pwd...)
		b, err := ask(req, 2)
		switch {
		case err != nil:
			return err
		case b[0] != 1:
			return &connectError{syscall.EINVAL}
		case b[1] != 0:
			return &connectError{syscall.EPERM}
		}
	}

	// A connection, to a name, whatever the host is.
	req := append([]byte{5, 1, 0, 3, byte(len(host))}, host...)
	b, err = ask(append(req, byte(port>>8), byte(port)), 4)
	switch {
	case err != nil:
		return err
	case b[0] != 5:
		return &connectError{syscall.EINVAL}
	}
	switch b[1] {
	case 0:
	case 2:
		return &connectError{syscall.EACCES}
	case 3:
		return &connectError{syscall.ENETUNREACH}
	case 4:
		return &connectError{syscall.EHOSTUNREACH}
	case 5:
		return &connectError{syscall.ECONNREFUSED}
	case 6:
		return &connectError{syscall.ETIMEDOUT}
	case 7, 8:
		return &connectError{syscall.ENOTSUP}
	default:
		return errNoReason
	}
	// The address the proxy uses, and its port, are of no interest.
	n := 0
	switch b[3] {
	case 1:
		n = 4
	case 3:
		if b, err = ask(nil, 1); err != nil {
			return err
		}
		n = int(b[0])
	case 4:
		n = 16
	default:
		return errNoReason
	}
	_, err = ask(nil, n+2)
	return err
}

// socksError is a failure to read from the proxy or to write to it.
// One that ends the connection leaves no errno.
func socksError(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return &connectError{syscall.ETIMEDOUT}
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return &connectError{errno}
	}
	return errNoReason
}
