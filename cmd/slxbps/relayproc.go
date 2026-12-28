package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The relay serves from a process of its own, which is this program
// again. A tool goes on when slxbps is killed (see passage.keep), and
// downloads by the environment it was started with: were the relay gone,
// it would fail, and were its port free, another user could listen there
// and be the proxy of root's tool. The process ends when slxbps has
// ended, however that was, and the tool that ran then has too.
//
// The two talk over a pair of sockets, in packets. slxbps sends the
// limit and the password first (not as arguments, which all may read),
// then "tool" with a pidfd of every one it starts. The process answers
// the first with a word, and sends why a host could not be connected to when that
// is for slxbps to say; it has "said" back when that was, so that it
// stands before what the tool says of it.

// relayName is that process, for who reads the list of processes.
const relayName = "slxbps-relay"

// relayProgram is this program, also when its file was replaced since:
// slxbps may be what is upgraded. The tests replace it.
var relayProgram = "/proc/self/exe"

// relayProcess is what slxbps has of that process.
type relayProcess struct {
	cmd  *exec.Cmd
	conn *net.UnixConn
	said chan struct{} // closed when nothing more comes from it
}

// apart has the relay, which listens already, serve from a process of
// its own.
func (r *bandwidthRelay) apart() (err error) {
	ln, err := r.ln.(*net.TCPListener).File()
	if err != nil {
		return err
	}
	defer ln.Close()
	defer func() {
		if err != nil {
			// Given to a process, the socket was made one that is
			// waited on, here too: it could not be closed then.
			unix.SetNonblock(int(ln.Fd()), true)
		}
	}()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	theirs := os.NewFile(uintptr(fds[1]), "relay")
	defer theirs.Close()
	conn, err := unixConn(os.NewFile(uintptr(fds[0]), "relay"))
	if err != nil {
		return err
	}
	cmd := exec.Command(relayProgram)
	cmd.Args = []string{relayName}
	cmd.Dir, cmd.Env = "/", dialEnv(os.Environ())
	cmd.ExtraFiles = []*os.File{theirs, ln}
	// Not of this terminal's session, whose Ctrl-C is not for it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		conn.Close()
		return err
	}
	theirs.Close() // so that its end is seen here
	fmt.Fprintf(conn, "%d %s", r.rate, r.password)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 4096)
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != relayName {
		conn.Close()
		cmd.Process.Kill()
		cmd.Wait()
		return errors.New("its process did not start")
	}
	conn.SetReadDeadline(time.Time{})
	r.process = &relayProcess{cmd, conn, make(chan struct{})}
	go func() {
		defer close(r.process.said)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return
			}
			host, why, _ := strings.Cut(string(buf[:n]), "\x00")
			r.failed(host, why)
			conn.Write([]byte("said"))
		}
	}()
	return nil
}

// dialEnv is what the process has of env: it connects as that says, in
// the place of the tool, and has no use for the rest, which may have
// passwords (HTTP_AUTH). Never nil, which would be all of it.
func dialEnv(env []string) []string {
	return slices.DeleteFunc(append([]string{}, env...), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return !slices.Contains(dialNames, name)
	})
}

// dialNames are the variables of xbps.FetchDial, and those of the
// lookup of names.
var dialNames = []string{"SOCKS_PROXY", "CONNECTION_TIMEOUT", "FORCE_IPV4", "FORCE_IPV6", "FETCH_BIND_ADDRESS", "LOCALDOMAIN", "RES_OPTIONS"}

// serves tells the process of a tool that was given the relay. slxbps
// killed before this, right after the tool was started, leaves the tool
// without the relay: it has downloaded nothing then.
func (r *bandwidthRelay) serves(pidfd int) {
	if r.process != nil {
		r.process.conn.WriteMsgUnix([]byte("tool"), unix.UnixRights(pidfd), nil)
	}
}

// close ends the process, whose tools have ended, and returns when the
// port is closed.
func (p *relayProcess) close() {
	p.conn.CloseWrite()
	late := time.AfterFunc(5*time.Second, func() { p.cmd.Process.Kill() })
	p.cmd.Wait()
	late.Stop()
	<-p.said
	p.conn.Close()
}

// unixConn is the connection of f, which it closes.
func unixConn(f *os.File) (*net.UnixConn, error) {
	defer f.Close()
	c, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a socket of this system")
	}
	return u, nil
}

// relayMain is main of that process, and returns in any other.
func relayMain() {
	if len(os.Args) != 1 || os.Args[0] != relayName {
		return
	}
	conn, err := unixConn(os.NewFile(3, "slxbps"))
	if err != nil {
		os.Exit(exitFailure)
	}
	f := os.NewFile(4, "listener")
	ln, err := net.FileListener(f)
	f.Close()
	if err != nil {
		os.Exit(exitFailure)
	}
	os.Exit(serveApart(conn, ln))
}

func serveApart(conn *net.UnixConn, ln net.Listener) int {
	buf, rights := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
	n, err := conn.Read(buf)
	if err != nil {
		return exitFailure
	}
	var rate int64
	var password string
	if _, err := fmt.Sscanf(string(buf[:n]), "%d %s", &rate, &password); err != nil || rate <= 0 {
		return exitFailure
	}
	var telling sync.Mutex
	said := make(chan struct{}, 1)
	r := newRelay(rate, func(host, why string) {
		telling.Lock()
		defer telling.Unlock()
		// With slxbps gone there is nobody to say it.
		if _, err := conn.Write([]byte(host + "\x00" + why)); err == nil {
			<-said
		}
	})
	r.ln, r.password = ln, password
	go r.serve()
	conn.Write([]byte(relayName))
	var tools sync.WaitGroup
	for {
		n, oobn, _, _, err := conn.ReadMsgUnix(buf, rights)
		if err != nil {
			break
		}
		if string(buf[:n]) != "tool" {
			select {
			case said <- struct{}{}:
			default: // not asked for: that is not waited on
			}
			continue
		}
		// Without its pidfd, for which there was no room here, the tool
		// is not known, and this ends with slxbps.
		msgs, _ := unix.ParseSocketControlMessage(rights[:oobn])
		for _, m := range msgs {
			fds, _ := unix.ParseUnixRights(&m)
			for _, fd := range fds {
				tools.Go(func() { ended(fd) })
			}
		}
	}
	close(said)
	tools.Wait()
	return exitOK
}

// ended returns when the process of the pidfd has.
func ended(pidfd int) {
	defer unix.Close(pidfd)
	for {
		if _, err := unix.Poll([]unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}, -1); err != unix.EINTR {
			return
		}
	}
}
