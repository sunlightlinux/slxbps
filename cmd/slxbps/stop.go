package main

import (
	"maps"
	"os"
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
// stopping is what is known of that.
var stopping struct {
	sync.Mutex
	remove map[*func()]bool // what guarded made

	recording bool      // in recorded, whose end writes the history
	changed   bool      // a tool ran in it that changes packages
	asked     os.Signal // the end is by this one, when it is written
	last      os.Signal // ended the last tool
	lastAt    time.Time
}

// dieBy ends this process by a signal, as it would have without a
// handler; tests replace it.
var dieBy = cproc.DieBySignal

// recordTime is how long the end of an operation may take, once a signal
// has come: a disk that does not answer is not waited for. The tests
// replace it.
var recordTime = 5 * time.Second

// stopBy ends this command by a signal that it had taken, or has it end
// so when the operation that runs is written down; it returns only then.
func stopBy(s os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	stopLocked(s)
}

func stopLocked(s os.Signal) {
	switch {
	case stopping.asked != nil:
	case stopping.recording && stopping.changed:
		stopping.asked = s
		time.AfterFunc(recordTime, func() { endBy(s) })
	default:
		// The lock is held: no tool is started any more.
		removeGuarded()
		dieBy(s.(syscall.Signal))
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

// askStop has the command end by s when it is at its end.
func askStop(s os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	if stopping.asked == nil {
		stopping.asked = s
	}
}

// startTool counts a tool as running, with its signals taken by sigs, and
// says whether it may run: a signal that came is answered first.
func startTool(sigs chan<- os.Signal, tool string, args []string) os.Signal {
	stopping.Lock()
	defer stopping.Unlock()
	marks := tool == "xbps-pkgdb" && slices.Contains(toolOptions(args), "-m")
	if stopping.asked != nil && !marks {
		return stopping.asked
	}
	switch tool {
	case "xbps-install", "xbps-remove", "xbps-pkgdb", "xbps-reconfigure", "xbps-alternatives":
		if !slices.Contains(toolOptions(args), "-n") {
			stopping.changed = true
		}
	}
	notifyStop(sigs)
	toolsRunning.Add(1)
	return nil
}

// toolEnded is told by which signal a tool ended, nil for none.
func toolEnded(s os.Signal) {
	stopping.Lock()
	defer stopping.Unlock()
	stopping.last, stopping.lastAt = s, time.Now()
}

// takeStops takes the signals until leave is called, for what is not over
// at once when one comes and no tool runs.
func takeStops() (leave func()) {
	sigs, done := make(chan os.Signal, 4), make(chan struct{})
	notifyStop(sigs)
	go func() {
		for {
			select {
			case s := <-sigs:
				stopping.Lock()
				// (Ctrl-C ended the tool, and is seen here a moment after
				// that: it is the tool's.)
				tools := toolsRunning.Load() > 0 || s == stopping.last && time.Since(stopping.lastAt) < time.Second/2
				if !tools {
					stopLocked(s)
				}
				stopping.Unlock()
			case <-done:
				return
			}
		}
	}()
	return sync.OnceFunc(func() {
		leaveStop(sigs)
		close(done)
	})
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
	leaveSignals := takeStops()
	return func() {
		leaveSignals()
		stopping.Lock()
		defer stopping.Unlock()
		stopping.recording = false
	}
}

// guarded has make make a directory, and gives it with what removes it.
// A signal that would end this command in between removes it first. While
// a tool runs the signal is the tool's, as runTool has it, and this
// command goes on to its end and removes it there; runTool ends it, by
// stopBy, for one that comes when the tool is over.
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
	stopping.Unlock()
	leave := takeStops()
	remove = sync.OnceFunc(func() {
		leave()
		gone()
		stopping.Lock()
		defer stopping.Unlock()
		delete(stopping.remove, &gone)
	})
	dir, err = create()
	return dir, remove, err
}
