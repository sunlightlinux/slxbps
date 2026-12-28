package main

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// FuzzRelayPackets: whatever packets the process of the relay is sent,
// after the limit or in its place, it ends once they end.
func FuzzRelayPackets(f *testing.F) {
	f.Add("4096 password", "tool\nsaid\nmore", uint8(1))
	f.Add("-1 x", "tool", uint8(0))
	f.Add("99999999999999999999 p", "said\nsaid\nsaid", uint8(3))
	f.Add("1", strings.Repeat("t", 5000), uint8(2))
	f.Fuzz(func(t *testing.T, first, rest string, fds uint8) {
		if len(first)+len(rest) > 8192 {
			return
		}
		pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Skip(err)
		}
		ours, err := unixConn(os.NewFile(uintptr(pair[0]), "ours"))
		if err != nil {
			t.Fatal(err)
		}
		defer ours.Close()
		theirs, err := unixConn(os.NewFile(uintptr(pair[1]), "theirs"))
		if err != nil {
			t.Fatal(err)
		}
		defer theirs.Close()
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Skip(err)
		}
		defer ln.Close()
		done := make(chan int, 1)
		go func() { done <- serveApart(theirs, ln) }()
		ours.Write([]byte(first))
		for _, s := range strings.SplitN(rest, "\n", 16) {
			if s != "tool" || fds%4 == 0 {
				ours.Write([]byte(s))
				continue
			}
			// The pidfds: ends of pipes, which are over at once. More
			// than there is room for, too.
			var pipes []int
			for range fds % 4 {
				var p [2]int
				if unix.Pipe2(p[:], unix.O_CLOEXEC) == nil {
					pipes = append(pipes, p[0])
					unix.Close(p[1])
				}
			}
			ours.WriteMsgUnix([]byte(s), unix.UnixRights(pipes...), nil)
			for _, fd := range pipes {
				unix.Close(fd)
			}
		}
		ours.CloseWrite()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q then %q: it goes on", first, rest)
		}
	})
}
