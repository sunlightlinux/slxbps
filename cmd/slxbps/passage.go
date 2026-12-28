package main

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/internal/txn"
)

// passage passes on what a tool writes to places it does not have itself,
// one or two hops of it, in one goroutine. The order is what it is for:
// what the tool wrote to a hop comes out before what it wrote after that
// to a later one, so that no question is shown before the list it is
// about, which went to standard output, the first hop. Where both
// outputs are one terminal there is to be one hop for the two, and all
// of it is in order.
//
// The tool then depends on this process: see keep.
type passage struct {
	hops []hop
	ends []*os.File // the tool's ends
	tty  *os.File   // one of the hops that is a terminal, or nil
	like *os.File   // the terminal whose size it has
	done chan struct{}
	wake [2]*os.File

	flush  []func() // of the filters
	unseen func()   // called when the tool asks what nobody can see, or nil

	copying   sync.Mutex
	abandoned bool // the copies are read by now
}

type hop struct {
	from *os.File
	to   io.Writer
	copy io.Writer // gets the same, or nil
	// Where the output goes in the end, which a daemon has it to when
	// the tool has ended; nil when that is no file.
	place    *os.File
	filtered bool     // to is not simply place
	keeper   *os.File // tells the process that keep started, or nil

	ended bool   // nobody writes to it any more
	gone  bool   // to takes nothing any more
	last  []byte // of what was read then
}

// add makes a hop and returns the end for the tool: a terminal of its
// own, as large as ours, when the tool is to write as to one.
func (r *passage) add(h hop, terminal bool) (*os.File, error) {
	open := os.Pipe
	if terminal {
		open = term.OpenPair
	}
	here, tool, err := open()
	if err != nil {
		return nil, err
	}
	if terminal {
		r.tty = here
		r.like = os.Stdout
		if h.place != nil {
			r.like = h.place
		}
		term.CopySize(here, r.like)
	}
	h.from = here
	r.hops = append(r.hops, h)
	r.ends = append(r.ends, tool)
	return tool, nil
}

// ready has what start needs, for the hops there are.
func (r *passage) ready() (err error) {
	if len(r.hops) > 0 {
		r.wake[0], r.wake[1], err = os.Pipe()
	}
	return err
}

// start begins to pass on. The tool has been started, or could not be:
// its ends are its own now, so that they are seen to be closed.
func (r *passage) start() {
	for _, f := range r.ends {
		f.Close()
	}
	r.ends = nil
	if len(r.hops) > 0 {
		r.done = make(chan struct{})
		go r.pass()
	}
}

// finish returns when all that the tool wrote is passed on. The tool has
// ended. A daemon that a script of a package started may have its
// outputs still: it is not waited for, and goes on writing to them.
func (r *passage) finish() {
	if r.done != nil {
		r.wake[1].Close()
		<-r.done
		r.wake[0].Close()
	}
	for _, f := range r.flush {
		f()
	}
	for _, f := range r.ends {
		f.Close()
	}
	for i := range r.hops {
		h := &r.hops[i]
		if !h.ended && h.place != nil && h.keeper == nil && r.done != nil && h.keep() != nil {
			// Without a shell the daemon is waited for.
			io.Copy(h.place, h.from)
		}
		if h.keeper != nil {
			h.release()
		}
		h.from.Close()
	}
}

// abandon has what is still passed on, by a finish that is not waited
// for, stay out of the copies.
func (r *passage) abandon() {
	r.copying.Lock()
	defer r.copying.Unlock()
	r.abandoned = true
}

// keep starts a process of its own that holds the outputs of the tool
// open too, and reads them when this command does not any more. When
// this command is killed the tool would else find its output broken, and
// so would the scripts of packages, whose status is that of an echo
// often enough: a transaction would stop half-way. What is written then
// goes on to the place, or, when it was to be filtered, is not shown.
//
// release tells it that this command has finished; what a daemon still
// writes it then passes on to the place, or drops when that takes
// nothing any more. The filter, which is for what the tool says, is not
// there for that.
func (h *hop) keep() error {
	// A shell without it would end at once.
	if !slices.ContainsFunc(keeperDirs, func(dir string) bool { return unix.Access(dir+"/cat", unix.X_OK) == nil }) {
		return errors.New("there is no cat in " + strings.Join(keeperDirs, " or "))
	}
	life, ours, err := os.Pipe()
	if err != nil {
		return err
	}
	defer life.Close()
	rest := "show"
	if h.filtered {
		rest = "drop"
	}
	cmd := exec.Command(keeperShell, "-c", `trap "" HUP PIPE; if read -r x <&3 || [ "$1" = show ]; then cat; fi; exec cat >/dev/null`,
		"slxbps-keeper", rest) // for who reads the list of processes
	cmd.Dir, cmd.Env = "/", []string{"PATH=" + strings.Join(keeperDirs, ":")}
	cmd.Stdin, cmd.Stdout, cmd.ExtraFiles = h.from, h.place, []*os.File{life}
	// Not of this terminal's session, whose Ctrl-C is not for it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		ours.Close()
		return err
	}
	h.keeper = ours
	go cmd.Wait()
	return nil
}

// What keep runs; the tests replace these.
var (
	keeperShell = "/bin/sh"
	keeperDirs  = []string{"/usr/bin", "/bin"}
)

// keep starts the keepers of the hops, each of which leads to a place.
// The first error is returned; the tool can run without, and only a
// killed slxbps then stops it.
func (r *passage) keep() (err error) {
	for i := range r.hops {
		if h := &r.hops[i]; h.place != nil {
			err = cmp.Or(err, h.keep())
		}
	}
	return err
}

func (h *hop) release() {
	h.keeper.Write([]byte("\n"))
	h.keeper.Close()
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
				for r.waits(&fds[j]) && r.give(j, first[:r.read(j, &fds[j], first)]) {
				}
			}
			r.give(i, buf[:n])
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
		p.Fd = -1
		r.hops[i].ended = true
		return 0
	}
	return n
}

// give passes on what was read of the hop i, and reports whether there
// was something. When its place takes nothing any more (| head), the
// tool is not to stop in the middle of a transaction: what it writes is
// read all the same. Only a question is not left to be answered by
// somebody who does not see it.
func (r *passage) give(i int, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	h := &r.hops[i]
	r.copying.Lock()
	if h.copy != nil && !r.abandoned {
		h.copy.Write(b)
	}
	r.copying.Unlock()
	if !h.gone {
		_, err := h.to.Write(b)
		h.gone = err != nil
	}
	if r.unseen != nil {
		h.last = append(h.last, b...)
		if h.gone && (bytes.HasSuffix(h.last, []byte(askImport)) || bytes.HasSuffix(h.last, []byte(askContinue))) {
			r.unseen()
		}
		if bytes.Contains(h.last, []byte(askContinue)) {
			r.unseen = nil
		}
		h.last = h.last[max(0, len(h.last)-len(askImport)):]
	}
	return true
}

// The questions of the tools, both those in C and those of slxbps. The
// second is asked once, and nothing is changed before it is answered:
// what looks like a question after it is a script's of a package, for
// which the tool is not stopped.
const (
	askImport   = "Do you want to import this public key? [Y/n] "
	askContinue = "Do you want to continue? [Y/n] "
)

// mayAsk says whether the tool asks before it changes something. With
// "-y" it does not; it asks about a key then too, but what a script
// writes could not be told from that by the order. A run that fetches the
// indexes and does nothing else runs no script, and asks about keys only.
func mayAsk(tool string, args []string) bool {
	options := map[string]txn.Options{"xbps-install": txn.InstallOptions, "xbps-remove": txn.RemoveOptions}
	o, ok := options[tool]
	if !ok {
		return false
	}
	p := getopt.New(append([]string{tool}, args...), o.Short, o.Long)
	p.Err = io.Discard
	given := map[int]bool{}
	c, _ := p.Next()
	for ; c != -1; c, _ = p.Next() {
		given[c] = true
	}
	return !given['y'] || given['S'] && !given['u'] && len(p.Args()) == 0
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
