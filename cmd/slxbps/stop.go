package main

import (
	"cmp"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/cproc"
)

// A signal that asks this command to stop is the tool's while one runs
// (see runTool). At any other time this command dies by it, as it would
// if it had taken none, after it has put away what must not stay:
//
//   - what guarded made is removed;
//   - an operation that has changed packages is written down first. The
//     system is changed, and a change that is not in the history is worse
//     than a signal that is answered a little later. The operation goes
//     to its end without another tool, but for the marks it has to put
//     back, and without what is only said to the user. That has recordTime.
//
// A tool that a signal ended, which came to this command too, is the last
// one, as a shell ends a list: Ctrl-C is for the command, not for one of
// its tools. It goes to its end without another, but for what puts marks
// back, and ends with the status of that tool. A tool that somebody ended
// by itself ends nothing else.
//
// All of them go through one place, answer, which decides by what runs
// when it has the signal: none is seen by two, or by nobody.
//
// stopping is what is known of that.
var stopping struct {
	sync.Mutex
	sigs   chan os.Signal    // as they come
	tools  map[*toolRun]bool // that run
	remove map[*func()]bool  // what guarded made
	pipe   chan os.Signal    // has SIGPIPE while there is any of that

	recording bool      // in recorded, whose end writes the history
	changed   bool      // a tool ran in it that changes packages
	asked     os.Signal // the end is by this one, when it is written
	keep      bool      // a signal is kept, by keepStops
	kept      os.Signal
	last      os.Signal // ended the last tool
	lastAt    time.Time
	lastMore  int       // so often that one may still come here
	told      os.Signal // ended a tool and came here too: no other is started
	restoring int       // marks are being put back
}

// dieBy ends this process by a signal, as it would have without a
// handler; tests replace it.
var dieBy = cproc.DieBySignal

// recordTime is how long the end of an operation may take, once a signal
// has come: a disk that does not answer is not waited for. The tests
// replace it.
var recordTime = 5 * time.Second

// sameSignal is how long after the end of a tool that a signal ended the
// same one is still taken for that: it was sent to both at once, and is
// seen here within moments. The tests replace it.
var sameSignal = 100 * time.Millisecond

// notifySignals takes a signal; the tests replace it.
var notifySignals = signal.Notify

// stopSignals are the signals that ask a run to stop.
var stopSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// takeSignals takes the signals that ask a run to stop, from here to the
// end of this command. A hangup or an interrupt that this command was
// started to ignore (nohup, a background job of a script) is left alone:
// taken, it would be at its default action in the tools, and end them.
// Only for SIGHUP and SIGINT does the Go runtime keep what it was started
// with; SIGQUIT and SIGTERM are never seen as ignored here. (SIGQUIT,
// which is Ctrl-\, would print the goroutines if it were not taken.)
func takeSignals() {
	stopping.Lock()
	defer stopping.Unlock()
	takeLocked()
}

func takeLocked() {
	if stopping.sigs == nil {
		sigs := make(chan os.Signal, 16)
		stopping.sigs = sigs
		go func() {
			for s := range sigs {
				stopping.Lock()
				answer(s)
				stopping.Unlock()
			}
		}()
	}
	for _, s := range stopSignals {
		if !signal.Ignored(s) {
			notifySignals(stopping.sigs, s)
		}
	}
}

// answerAll answers what has come by now, before what runs is changed.
func answerAll() {
	for {
		select {
		case s := <-stopping.sigs:
			answer(s)
		default:
			return
		}
	}
}

// answer does what a signal asks for. The lock is held.
func answer(s os.Signal) {
	if stopping.asked != nil {
		// The end is on its way, and has its time. The tool that puts
		// marks back is not to be ended by who asks again.
		return
	}
	if stopping.keep {
		stopping.kept = cmp.Or(stopping.kept, s)
	}
	// (Ctrl-C ended the tool, and may be seen here a moment after that,
	// when the marks are being put back already: it is the tool's, and
	// the next one is for this command.)
	late := s == stopping.last && stopping.lastMore > 0 && time.Since(stopping.lastAt) < sameSignal
	if len(stopping.tools) > 0 {
		// (One that puts marks back is looked for first: a map has no
		// order, and the others would be told or not as it falls.)
		for t := range stopping.tools {
			if t.alone && late {
				stopping.lastMore--
				stopping.told = s
				return
			}
			if t.alone {
				// Who asks again does not wait for that tool, which
				// goes on: only what is to be written down is done.
				stopLocked(s)
				return
			}
		}
		for t := range stopping.tools {
			t.take(s)
		}
		return
	}
	if late {
		stopping.lastMore--
		stopping.told = s
		return
	}
	stopLocked(s)
}

// stopLocked ends this command by a signal, or has it end so when the
// operation that runs is written down; it returns only then. The lock is
// held.
func stopLocked(s os.Signal) {
	switch {
	case stopping.asked != nil:
	case stopping.keep:
		stopping.kept = cmp.Or(stopping.kept, s)
	case stopping.recording && stopping.changed:
		stopping.asked = s
		time.AfterFunc(recordTime, func() { endBy(s) })
	default:
		// The lock is held: no tool is started any more.
		removeGuarded()
		dieBy(s.(syscall.Signal))
	}
}

// pipeBroken ends this command when what it writes goes nowhere any more
// (| head) as the signal for that would have, which has to wait while
// there is something that guarded made: see guarded. Where that signal
// was not taken, this command is gone already.
func pipeBroken() {
	stopping.Lock()
	defer stopping.Unlock()
	// While a tool runs its output matters, not this command's.
	if len(stopping.remove) > 0 && len(stopping.tools) == 0 {
		stopLocked(syscall.SIGPIPE)
	}
}

func removeGuarded() {
	for _, remove := range slices.Collect(maps.Keys(stopping.remove)) {
		(*remove)()
	}
}

// endBy ends this command by s now.
func endBy(s os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	removeGuarded()
	dieBy(s.(syscall.Signal))
}

// stopAsked is the signal that this command is to end by, or nil: what
// is not needed for the end is left out then.
func stopAsked() os.Signal {
	stopping.Lock()
	defer stopping.Unlock()
	return stopping.asked
}

// stopped is the signal that has this command go to its end, or nil: the
// one it is to end by, or that ended a tool. What runs several tools, or
// goes on by itself after one, looks at it where a refused tool would not
// be enough.
func stopped() os.Signal {
	stopping.Lock()
	defer stopping.Unlock()
	awaitSignal()
	return cmp.Or(stopping.asked, stopping.told)
}

// stoppedStatus is the status of a tool that is not started for that, 0
// when there is no such signal.
func stoppedStatus() int {
	if s := stopped(); s != nil {
		return 128 + int(s.(syscall.Signal))
	}
	return exitOK
}

// unanswered says whether the tool that ran last, with the status rv, was
// ended by a signal, this command's or one that only the tool got: a
// question that it was to answer has no answer then. The status alone does
// not tell: one above 128 is that of a signal, and also an error number
// that XBPS exits with, EKEYREJECTED say, or what a wrapper around a tool
// made of a signal. That is a tool that ended by itself, and its status is
// its answer.
func unanswered(rv int) bool {
	if stopped() != nil {
		return true
	}
	stopping.Lock()
	defer stopping.Unlock()
	s, _ := stopping.last.(syscall.Signal)
	return s != 0 && rv == 128+int(s)
}

// restoreMarks is what startTool lets run after a signal: the marks are
// put back that this command, or an interrupted one, has changed for its
// run.
func restoreMarks() (leave func()) {
	stopping.Lock()
	defer stopping.Unlock()
	stopping.restoring++
	return func() {
		stopping.Lock()
		defer stopping.Unlock()
		stopping.restoring--
	}
}

// awaitSignal waits, after a tool that a signal ended, for the same one
// to come here, where it may still: from Ctrl-C both have it, and which is
// first is not known. It decides whether the next tool is started. The
// lock is held, and not while it waits.
func awaitSignal() {
	for stopping.told == nil && stopping.asked == nil && stopping.lastMore > 0 && time.Since(stopping.lastAt) < sameSignal {
		if !slices.Contains(stopSignals, stopping.last) || signal.Ignored(stopping.last) {
			return
		}
		stopping.Unlock()
		time.Sleep(2 * time.Millisecond)
		stopping.Lock()
		answerAll()
	}
}

// keepStops has a signal wait until release is called, for a tool that
// runs beside this command: it gets the signal, and what it said is shown
// first. release returns the signal that came, or nil; the command is to
// go to its end then, where it ends by it.
func keepStops() (release func() os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	takeLocked()
	stopping.keep = true
	return func() os.Signal {
		stopping.Lock()
		defer stopping.Unlock()
		answerAll()
		s := stopping.kept
		stopping.keep, stopping.kept = false, nil
		if stopping.asked == nil {
			stopping.asked = s
		}
		return s
	}
}

// toolRun is a tool that runs, and what it has to do with the signals
// that come. The lock of stopping is held for all of it.
type toolRun struct {
	alone bool // it puts marks back, and a signal to this command is not its

	proc   *os.Process // nil until it is started
	got    []gotSignal // while it ran
	over   bool
	died   os.Signal // that ended it, or nil
	again  int       // so often that signal came after its end
	late   os.Signal // too late for the tool: this command's
	timer  *time.Timer
	giveUp chan struct{} // closed when what it wrote takes too long
}

type gotSignal struct {
	os.Signal
	at time.Time
}

// exitTime is how soon after a signal a tool has to end, by itself, for
// the signal to have come too late for it. The tools leave the signals at
// their default action: one that does not die by a signal was exiting
// already, which takes no more than moments. But for a time a tool may
// have a handler, as xbps-rindex has while it asks for a passphrase and,
// after Ctrl-C, asks again: it has answered the signal, goes on, and ends
// when its work is done, much later. That signal is over. The tests
// replace it.
var exitTime = 250 * time.Millisecond

// startTool has a tool count as running, or says by which signal this
// command is to end instead.
func startTool(tool string, args []string) (*toolRun, os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	takeLocked()
	answerAll()
	marks := tool == "xbps-pkgdb" && slices.Contains(toolOptions(args), "-m")
	if stopping.asked != nil && !marks {
		return nil, stopping.asked
	}
	if stopping.restoring == 0 {
		awaitSignal()
		if s := stopping.told; s != nil && !(marks && stopping.asked != nil) {
			return nil, s
		}
	}
	switch tool {
	case "xbps-install", "xbps-remove", "xbps-pkgdb", "xbps-reconfigure", "xbps-alternatives":
		if !slices.Contains(toolOptions(args), "-n") {
			stopping.changed = true
		}
	}
	t := &toolRun{alone: stopping.restoring > 0 || cmp.Or(stopping.asked, stopping.told) != nil, giveUp: make(chan struct{})}
	if stopping.tools == nil {
		stopping.tools = map[*toolRun]bool{}
	}
	stopping.tools[t] = true
	return t, nil
}

// started has the tool get what came since startTool, and from now on.
func (t *toolRun) started(p *os.Process) {
	stopping.Lock()
	defer stopping.Unlock()
	t.proc = p
	for _, s := range t.got {
		p.Signal(s.Signal)
	}
}

func (t *toolRun) take(s os.Signal) {
	if t.over {
		if s == t.died {
			t.again++
		} else {
			t.late = s
		}
		t.hurry()
		return
	}
	// From a terminal the whole foreground group has it already, and the
	// tool gets it twice: the first one ends it.
	t.got = append(t.got, gotSignal{s, time.Now()})
	if t.proc != nil {
		t.proc.Signal(s)
	}
}

// isOver is told by which signal the tool ended, nil for none. One
// that it got when it was about to exit is this command's: see exitTime.
func (t *toolRun) isOver(died os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	answerAll()
	t.over, t.died = true, died
	for _, s := range t.got {
		if s.Signal != died && time.Since(s.at) < exitTime {
			t.late = s.Signal
		}
	}
	t.hurry()
}

// hurry bounds what is still to be done for a tool that is over. To pass
// on what it wrote takes as long as its reader does, or a daemon that is
// waited for, and somebody who asks this command to stop, or asks again,
// does not want that. The signal that ended the tool may come here twice:
// a hangup does.
func (t *toolRun) hurry() {
	if t.timer != nil || t.late == nil && t.again < 2 {
		return
	}
	t.timer = time.AfterFunc(passOnTime, func() {
		stopping.Lock()
		defer stopping.Unlock()
		t.late = cmp.Or(t.late, t.died)
		close(t.giveUp)
	})
}

// ended has the tool count as running no more. A signal that was too late
// for it is answered.
func (t *toolRun) ended() {
	stopping.Lock()
	defer stopping.Unlock()
	answerAll()
	if t.timer != nil {
		t.timer.Stop()
	}
	stopping.last, stopping.lastAt, stopping.lastMore = t.died, time.Now(), t.unseen()
	if t.again > 0 || slices.ContainsFunc(t.got, func(s gotSignal) bool { return s.Signal == t.died }) {
		stopping.told = t.died
	}
	delete(stopping.tools, t)
	if t.late != nil && len(stopping.tools) == 0 {
		stopLocked(t.late)
	}
}

// unseen is how often the signal that ended the tool may still come to
// this command: sent to both it comes once, and a hangup twice, for the
// end of the session and for that of its foreground group. What came
// while the tool ran, or was passed on, has been seen.
func (t *toolRun) unseen() int {
	n := 1 - t.again
	if t.died == syscall.SIGHUP {
		n++
	}
	for _, s := range t.got {
		if s.Signal == t.died {
			n--
		}
	}
	return n
}

// recordStops has the signals wait, until leave is called, for the
// operation that recorded runs to be written down. One recorded in
// another is part of that.
func recordStops() (leave func()) {
	stopping.Lock()
	defer stopping.Unlock()
	if stopping.recording {
		return func() {}
	}
	stopping.recording, stopping.changed = true, false
	takeLocked()
	return func() {
		stopping.Lock()
		defer stopping.Unlock()
		answerAll()
		stopping.recording = false
	}
}

// guarded has make make a directory, and gives it with what removes it.
// A signal that would end this command in between removes it first. While
// a tool runs the signal is the tool's, as runTool has it, and this
// command goes on to its end and removes it there, or is ended after the
// tool.
func guarded(create func() (string, error)) (dir string, remove func(), err error) {
	// Held while the directory is made or removed: what is half made
	// is removed when it is whole.
	var mu sync.Mutex
	gone := func() {
		mu.Lock()
		defer mu.Unlock()
		if dir != "" {
			os.RemoveAll(dir)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	stopping.Lock()
	if stopping.remove == nil {
		stopping.remove = map[*func()]bool{}
	}
	stopping.remove[&gone] = true
	takeLocked()
	// Untaken, it ends a Go program in the middle of the write. Taken,
	// the write fails, and who writes calls pipeBroken.
	if stopping.pipe == nil {
		stopping.pipe = make(chan os.Signal, 1)
	}
	signal.Notify(stopping.pipe, syscall.SIGPIPE)
	stopping.Unlock()
	remove = sync.OnceFunc(func() {
		gone()
		stopping.Lock()
		defer stopping.Unlock()
		delete(stopping.remove, &gone)
		if len(stopping.remove) == 0 {
			signal.Stop(stopping.pipe)
		}
	})
	dir, err = create()
	return dir, remove, err
}
