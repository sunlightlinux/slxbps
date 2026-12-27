package main

import (
	"io"
	"os"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/term"
)

// passage passes on what a tool writes to places it does not have itself,
// one or two hops of it, in one goroutine. The order is what it is for:
// what the tool wrote to a hop comes out before what it wrote after that
// to a later one, so that no question is shown before the list it is
// about, which went to standard output, the first hop. Where both
// outputs are one place there is to be one hop for the two, and all of
// it is in order.
type passage struct {
	hops []hop
	ends []*os.File // the tool's ends
	tty  *os.File   // one of these that is a terminal, or nil
	done chan struct{}
	wake [2]*os.File

	flush []func() // of the filters
}

type hop struct {
	from *os.File
	to   io.Writer
}

// add makes a hop to w and returns the end for the tool: a terminal of
// its own, as large as ours, when the tool is to write as to one.
func (r *passage) add(w io.Writer, terminal bool) (*os.File, error) {
	open := os.Pipe
	if terminal {
		open = term.OpenPair
	}
	here, tool, err := open()
	if err != nil {
		return nil, err
	}
	if terminal {
		r.tty = tool
		term.CopySize(tool, os.Stdout)
	}
	r.hops = append(r.hops, hop{here, w})
	r.ends = append(r.ends, tool)
	return tool, nil
}

// start begins to pass on.
func (r *passage) start() error {
	if len(r.hops) == 0 {
		return nil
	}
	var err error
	if r.wake[0], r.wake[1], err = os.Pipe(); err != nil {
		r.close()
		return err
	}
	r.done = make(chan struct{})
	go r.pass()
	return nil
}

// finish returns when all that the tool wrote is passed on. The tool has
// ended; a daemon that a script of a package started may have its
// outputs still, and is not waited for.
func (r *passage) finish() {
	if r.done != nil {
		r.wake[1].Close()
		<-r.done
		r.wake[0].Close()
	}
	for _, f := range r.flush {
		f()
	}
	r.close()
}

func (r *passage) close() {
	for _, f := range r.ends {
		f.Close()
	}
	for _, h := range r.hops {
		h.from.Close()
	}
}

func (r *passage) pass() {
	defer close(r.done)
	fds := make([]unix.PollFd, len(r.hops)+1)
	for i, h := range r.hops {
		fds[i] = unix.PollFd{Fd: int32(h.from.Fd()), Events: unix.POLLIN}
	}
	fds[len(r.hops)] = unix.PollFd{Fd: int32(r.wake[0].Fd()), Events: unix.POLLIN}
	buf, first := make([]byte, 32<<10), make([]byte, 32<<10)
	// What is read once the tool has ended: more than a terminal or a
	// pipe holds is not the tool's.
	after := 1 << 20
	for after > 0 && !allClosed(fds[:len(r.hops)]) {
		if _, err := unix.Poll(fds, -1); err == unix.EINTR {
			continue
		} else if err != nil {
			return
		}
		ready, ended := false, fds[len(r.hops)].Revents != 0
		for i := range r.hops {
			if fds[i].Fd < 0 || fds[i].Revents == 0 {
				continue
			}
			ready = true
			n := r.read(i, &fds[i], buf)
			// What of the hops before was written before this is there
			// by now; what is there now may not have been before this
			// was read.
			for j := range i {
				for r.waits(&fds[j]) && r.give(j, &fds[j], first[:r.read(j, &fds[j], first)]) {
				}
			}
			r.give(i, &fds[i], buf[:n])
			if ended {
				after -= n
			}
		}
		if ended && !ready {
			return
		}
	}
}

func allClosed(fds []unix.PollFd) bool {
	return !slices.ContainsFunc(fds, func(p unix.PollFd) bool { return p.Fd >= 0 })
}

// waits says whether something is there to be read now.
func (r *passage) waits(p *unix.PollFd) bool {
	if p.Fd < 0 {
		return false
	}
	one := []unix.PollFd{{Fd: p.Fd, Events: unix.POLLIN}}
	n, err := unix.Poll(one, 0)
	return n > 0 && err == nil
}

// read reads once from the hop i, nothing when it has ended or was
// interrupted.
func (r *passage) read(i int, p *unix.PollFd, buf []byte) int {
	n, err := unix.Read(int(p.Fd), buf)
	if err == unix.EINTR {
		return 0
	}
	if n <= 0 {
		r.end(i, p)
		return 0
	}
	return n
}

// give passes on what was read of the hop i, and reports whether there
// was something and its place took it. A place that takes nothing any
// more ends the hop: the tool then finds its output closed as if it had
// that place itself, and does not go on to ask what nobody sees.
func (r *passage) give(i int, p *unix.PollFd, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	if _, err := r.hops[i].to.Write(b); err != nil {
		r.end(i, p)
		return false
	}
	return true
}

func (r *passage) end(i int, p *unix.PollFd) {
	p.Fd = -1
	r.hops[i].from.Close()
}

// onePlace reports whether two open files are one, the same terminal
// say.
func onePlace(a, b *os.File) bool {
	x, err := a.Stat()
	if err != nil {
		return false
	}
	y, err := b.Stat()
	return err == nil && os.SameFile(x, y)
}
