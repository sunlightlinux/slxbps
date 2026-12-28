package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/settings"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// The tools have no limit for their downloads. They do take a proxy,
// SOCKS_PROXY, for every connection they make, one to an HTTP proxy
// included: with --bandwidth-limit slxbps is that proxy for the time of
// the command, and passes on what comes from the servers no faster than
// it was told; see apart for where it runs. It sees names, ports and bytes: TLS stays between the
// tool and the server, and what the tool checks is what it always was.
//
// Not as an HTTP proxy: libfetch keeps a connection through one under
// the name of the proxy, and takes the tunnel to one server for a
// request to another.

// relay is the proxy of the command that runs, nil for none.
var relay *bandwidthRelay

// bandwidthRelay is a SOCKS 5 proxy (RFC 1928) on the loopback, for the
// tools this command runs alone: it asks for a user and a password that
// only their environment has.
type bandwidthRelay struct {
	rate int64 // bytes a second, over all connections
	// failed is told why a host could not be connected to when SOCKS
	// has no word for that, and the tool cannot say it.
	failed func(host, why string)
	// inside has it serve from this process, and process is the other
	// one it serves from otherwise; nil with why, when there is none.
	inside  bool
	process *relayProcess
	why     error
	// dial connects to a server.
	dial func(ctx context.Context, addr string) (net.Conn, error)

	start    sync.Once
	startErr error
	ln       net.Listener
	password string
	ctx      context.Context
	cancel   context.CancelFunc

	mu    sync.Mutex
	next  time.Time // when what was let through so far is paid for
	conns map[net.Conn]bool

	// asking are the connections that have not said the password yet,
	// the oldest first.
	asking []asker
	// uidOf is whose a connection is, where that can be known.
	uidOf func(net.Conn) (uint32, bool)
}

// asker is a connection that has not said the password; stranger says
// that it is known to be another user's.
type asker struct {
	net.Conn
	stranger bool
	since    time.Time
}

// Another user's process can connect too, and hold what it connects: of
// the connections that have not said the password there are so many, and
// each has not long to say it. A tool, on the same machine, does so
// within some thousandths of a second. When there are too many it is
// never the new one that goes, which may be a tool: see admit.
const (
	maxAsking = 256
	askingFor = time.Second
	// atLeast is how long one that may be a tool has whoever comes.
	atLeast = 50 * time.Millisecond
	// requestFor is for the rest, the server it asks for.
	requestFor = 10 * time.Second
)

const relayUser = "slxbps"

func newRelay(rate int64, failed func(host, why string)) *bandwidthRelay {
	r := &bandwidthRelay{rate: rate, failed: failed, dial: xbps.FetchDial, conns: map[net.Conn]bool{}, uidOf: peerUID}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r
}

// relayedEnv says which variables are for the connections that the
// relay makes in the place of the tool, and not for the tool's to it.
var relayedEnv = []string{"SOCKS_PROXY", "FORCE_IPV4", "FORCE_IPV6", "FETCH_BIND_ADDRESS"}

// environ is env for a tool whose downloads go through the relay, which
// listens from the first call on.
func (r *bandwidthRelay) environ(env []string) ([]string, error) {
	r.start.Do(func() {
		var b [16]byte
		if _, r.startErr = rand.Read(b[:]); r.startErr != nil {
			return
		}
		r.password = hex.EncodeToString(b[:])
		if r.ln, r.startErr = net.Listen("tcp4", "127.0.0.1:0"); r.startErr != nil {
			return
		}
		if !r.inside {
			r.why = r.apart()
		}
		if r.process != nil {
			r.ln.Close() // the other process has it
		} else {
			go r.serve()
		}
	})
	if r.startErr != nil {
		return nil, r.startErr
	}
	set := func(name string) bool {
		return slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, name+"=") })
	}
	// Both leave no address at all, that of the relay included: the
	// tool then says so itself, in its own words.
	neither := set("FORCE_IPV4") && set("FORCE_IPV6")
	env = slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains(relayedEnv, name) && !(neither && strings.HasPrefix(name, "FORCE_"))
	})
	return append(env, "SOCKS_PROXY=socks5://"+relayUser+":"+r.password+"@"+r.ln.Addr().String()), nil
}

// close ends the relay and every connection through it.
func (r *bandwidthRelay) close() {
	r.cancel()
	if r.process != nil {
		r.process.close()
	}
	if r.ln != nil {
		r.ln.Close()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for c := range r.conns {
		c.Close()
	}
	r.conns = nil
}

// peerUID is the user at the other end of a connection from this machine.
func peerUID(c net.Conn) (uint32, bool) {
	peer, ok := c.RemoteAddr().(*net.TCPAddr)
	here, ok2 := c.LocalAddr().(*net.TCPAddr)
	if !ok || !ok2 {
		return 0, false
	}
	unmapped := func(a *net.TCPAddr) netip.AddrPort {
		ap := a.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	return socketUID(unmapped(peer), unmapped(here))
}

// admit puts a new connection among those that are to say the password.
// When that makes one too many, one goes: the oldest of another user's,
// or else, where whose they are is not known, the oldest, which had the
// most time to say it. That one has had enough of it: the new ones wait,
// in the queue of the kernel, until it has.
func (r *bandwidthRelay) admit(c net.Conn) {
	uid, known := r.uidOf(c)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asking = append(r.asking, asker{c, known && uid != uint32(os.Geteuid()), time.Now()})
	for len(r.asking) > maxAsking {
		i := slices.IndexFunc(r.asking, func(a asker) bool { return a.stranger })
		if i < 0 {
			i = 0
			if wait := atLeast - time.Since(r.asking[0].since); wait > 0 {
				r.mu.Unlock()
				time.Sleep(wait)
				r.mu.Lock()
				continue
			}
		}
		r.asking[i].Close()
		r.asking = slices.Delete(r.asking, i, i+1)
	}
}

// settled takes a connection from among those: it has said the password,
// or is over.
func (r *bandwidthRelay) settled(c net.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asking = slices.DeleteFunc(r.asking, func(a asker) bool { return a.Conn == c })
}

// keep notes a connection, for close to end; false when it is late.
func (r *bandwidthRelay) keep(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns == nil {
		c.Close()
		return false
	}
	r.conns[c] = true
	return true
}

func (r *bandwidthRelay) drop(c net.Conn) {
	c.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.conns, c)
}

func (r *bandwidthRelay) serve() {
	for {
		c, err := r.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// No file descriptor left, say: what waits is taken when
			// there is one.
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if !r.keep(c) {
			return
		}
		r.admit(c)
		go r.handle(c)
	}
}

// handle is one connection of a tool: the greeting, the server it asks
// for, and then what the two have to say.
func (r *bandwidthRelay) handle(client net.Conn) {
	defer r.drop(client)
	client.SetDeadline(time.Now().Add(askingFor))
	in := bufio.NewReader(client)
	addr, err := r.accept(in, client, func() {
		r.settled(client)
		client.SetDeadline(time.Now().Add(requestFor))
	})
	r.settled(client)
	if err != nil {
		return
	}
	client.SetDeadline(time.Time{})
	server, err := r.dial(r.ctx, addr)
	if err != nil {
		code, said := socksFault(err)
		if why := xbps.FetchErrorString(err); !said && why != "(null)" && r.ctx.Err() == nil {
			host, _, _ := net.SplitHostPort(addr)
			r.failed(host, why)
		}
		client.Write(socksReply(code))
		return
	}
	if !r.keep(server) {
		return
	}
	defer r.drop(server)
	if tcp, ok := server.(*net.TCPConn); ok && r.rate <= 400<<10 {
		// What the kernel takes ahead of what is read here comes at the
		// speed of the line: of a low limit it is to be little. (Of a
		// high one it is little beside it, and a buffer of a fixed size
		// would keep a server far away under the limit.)
		tcp.SetReadBuffer(int(max(r.rate/2, 4<<10)))
	}
	if _, err := client.Write(socksReply(0)); err != nil {
		return
	}
	go func() {
		io.Copy(server, in)
		// The tool has no more to say; the server may.
		if tcp, ok := server.(*net.TCPConn); ok {
			tcp.CloseWrite()
		}
	}()
	// A piece is a twentieth of a second's worth, so that it comes
	// steadily, within what is worth a call to the kernel.
	buf := make([]byte, min(max(r.rate/20, 512), 32<<10))
	for {
		n, err := server.Read(buf)
		if n > 0 {
			if !r.pay(n) {
				return
			}
			if _, werr := client.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pay waits until n more bytes may pass; false when the relay ends.
func (r *bandwidthRelay) pay(n int) bool {
	r.mu.Lock()
	now := time.Now()
	if r.next.Before(now) {
		r.next = now
	}
	r.next = r.next.Add(time.Duration(float64(n) / float64(r.rate) * float64(time.Second)))
	wait := r.next.Sub(now)
	r.mu.Unlock()
	select {
	case <-time.After(wait):
		return true
	case <-r.ctx.Done():
		return false
	}
}

var errSocks = errors.New("not a request this proxy takes")

// accept reads what a client of SOCKS 5 says before its data, answers
// it as far as the server asked for, and returns the address of that.
// known is called when the client has said the password.
func (r *bandwidthRelay) accept(in *bufio.Reader, out io.Writer, known func()) (addr string, err error) {
	take := func(n int) []byte {
		b := make([]byte, n)
		if err == nil {
			_, err = io.ReadFull(in, b)
		}
		return b
	}
	say := func(b ...byte) {
		if err == nil {
			_, err = out.Write(b)
		}
	}
	// The version, and the ways to say who one is that it offers.
	head := take(2)
	ways := take(int(head[1]))
	if err != nil || head[0] != 5 {
		return "", errSocks
	}
	const userPass = 2
	if !slices.Contains(ways, userPass) {
		say(5, 0xff)
		return "", errSocks
	}
	say(5, userPass)
	user := string(take(int(take(2)[1])))
	password := take(int(take(1)[0]))
	if err != nil {
		return "", err
	}
	if user != relayUser || subtle.ConstantTimeCompare(password, []byte(r.password)) != 1 {
		say(1, 1)
		return "", errSocks
	}
	known()
	say(1, 0)
	// "Connect to": a name, or an address by its number.
	req := take(4)
	if err != nil || req[0] != 5 || req[1] != 1 {
		return "", errSocks
	}
	var host string
	switch req[3] {
	case 1:
		host = net.IP(take(4)).String()
	case 3:
		host = string(take(int(take(1)[0])))
	case 4:
		host = net.IP(take(16)).String()
	default:
		return "", errSocks
	}
	port := take(2)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port[0])<<8|int(port[1]))), nil
}

// socksReply is the answer to a request, with no address of ours.
func socksReply(code byte) []byte { return []byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0} }

// socksFault is the code of SOCKS 5 that libfetch reads as err, so that
// a tool says of a server what it would say without the relay. Where
// there is none, said is false and the code is the nearest.
func socksFault(err error) (code byte, said bool) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.EACCES, syscall.EPERM:
			return 2, errno == syscall.EACCES
		case syscall.ENETUNREACH:
			return 3, true
		case syscall.EHOSTUNREACH:
			return 4, true
		case syscall.ECONNREFUSED:
			return 5, true
		case syscall.ETIMEDOUT:
			return 6, true
		}
	}
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return 4, false
	case xbps.IsNoAddress(err):
		return 3, false
	}
	return 1, false
}

// mayDownload says whether the command, with some options, may fetch
// something from a repository, an index or a package.
func (c *command) mayDownload() bool {
	return c.downloads || c.name == "update-repo" || findLong(c.flags, "sync") != nil || findLong(c.flags, "available") != nil
}

// usesRemote says whether a repository of this command is not on this
// system.
func (e *env) usesRemote() bool {
	h, err := e.handle()
	return err == nil && slices.ContainsFunc(h.Repositories, xbps.IsRemote)
}

// limitBandwidth has the downloads of the command limited, as
// --bandwidth-limit says, or else the setting: stop ends that. A limit
// of 0 is none.
func (e *env) limitBandwidth(c *command) (stop func(), rv int) {
	stop = func() {}
	kb := 0
	if e.opts.has("bandwidth-limit") {
		var ok bool
		if kb, ok = settings.ParseBandwidth(e.opts.last("bandwidth-limit", "")); !ok {
			e.errorf("--bandwidth-limit is a number of KB a second, from 0 to %d, not %q", settings.MaxBandwidthLimit, e.opts.last("bandwidth-limit", ""))
			return stop, exitUsage
		}
		// An option that would be ignored is a mistake to be told of.
		if !c.mayDownload() && !e.opts.has("memory-sync") {
			e.errorf("%s downloads nothing: --bandwidth-limit is for the commands that fetch indexes or packages", c.name)
			return stop, exitUsage
		}
	} else if c.mayDownload() || e.opts.has("memory-sync") {
		s, err := e.settingsQuiet()
		switch {
		case err == nil:
			kb = s.BandwidthLimit
		case !e.usesRemote():
			// Nothing comes over the network.
		case e.opts.has("memory-sync") || !e.opts.has("dry-run") && (e.fetchesIndexes() || c.name == "fetch"):
			// As an operation that changes the packages is not begun:
			// the limit there may be would be passed over. With
			// --memory-sync a dry run fetches the indexes too.
			e.errorf("%v\nnothing was fetched, as the limit for the downloads is not known; --bandwidth-limit KB, or 0, says it for one run", err)
			return stop, exitFailure
		case e.opts.has("available"):
			// What only reads goes on.
			e.errorf("%v; no limit for the downloads is applied", err)
		}
		// An operation that changes the packages reads the settings
		// itself, says what is wrong with them and stops.
	}
	if kb == 0 {
		return stop, exitOK
	}
	// Once for each host: a tool asks again for every file.
	var mu sync.Mutex
	told := map[[2]string]bool{}
	r := newRelay(int64(kb)<<10, func(host, why string) {
		mu.Lock()
		defer mu.Unlock()
		if !told[[2]string{host, why}] {
			told[[2]string{host, why}] = true
			e.errorf("%s: %s", visible(host), why)
		}
	})
	relay = r
	return func() { relay = nil; r.close() }, exitOK
}

// relayFor is the relay for a run of a tool, nil when there is no limit
// or the tool does not download.
func relayFor(tool string, args []string) *bandwidthRelay {
	switch tool {
	case "xbps-install":
		return relay
	case "xbps-query":
		// Of what is installed it asks nobody.
		if slices.ContainsFunc(toolOptions(args), func(a string) bool { return strings.HasPrefix(a, "-R") }) {
			return relay
		}
	}
	return nil
}

// limited is the environment for a run of a tool that may download: env,
// and with a limit the relay in it.
func limited(tool string, args, env []string) ([]string, error) {
	relay := relayFor(tool, args)
	if relay == nil {
		return env, nil
	}
	env, err := relay.environ(env)
	if err != nil {
		return nil, fmt.Errorf("cannot limit the downloads: %w", err)
	}
	return env, nil
}
