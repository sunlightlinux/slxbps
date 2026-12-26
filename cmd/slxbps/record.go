package main

import (
	"fmt"
	"io"
	"regexp"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/settings"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// snapshot reads the state of the packages as it is now.
func (e *env) snapshot() (history.State, string, error) {
	h, err := e.handle()
	if err != nil {
		return nil, "", err
	}
	// A root without a package database has no packages; that is not
	// an error here, the tools say so themselves when it matters. One
	// that cannot be read is: taken for empty, it would be recorded as
	// every package having been removed.
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		return nil, "", fmt.Errorf("cannot read the package database: %s", xbps.Strerror(rv))
	}
	return history.FromPkgdb(h.Pkgdb()), h.Rootdir, nil
}

// catchUp brings the record up to the state cur before something new
// is recorded: the first entry of a root is a snapshot of what was
// there, and a state that is not the one of the last entry was made by
// something that keeps no record.
func catchUp(st *history.Store, cur history.State) error {
	last, err := st.Last()
	if err != nil {
		// The newest entry cannot be read, so what changed since is
		// not known. The state as it is goes into a new entry and the
		// record carries on from there.
		return st.Add(&history.Entry{Date: time.Now(), Type: "external", State: cur})
	}
	switch {
	case last == nil:
		if len(cur) == 0 {
			return nil
		}
		return st.Add(&history.Entry{Date: time.Now(), Type: "snapshot", State: cur})
	case !last.State.Equal(cur):
		return st.Add(&history.Entry{Date: time.Now(), Type: "external", State: cur})
	}
	return nil
}

// recorded runs an operation that changes the packages and records it
// in the history, when it changed anything. One such operation runs
// at a time on a root directory: see lock. A failure to record is
// reported and does not change the status of the operation: the
// packages matter more than their record, and the next operation finds
// the change and records it as external.
func (e *env) recorded(kind string, op func() int) int {
	if e.opts.has("dry-run") {
		return op()
	}
	// What a change writes is the package database; a download
	// writes the cache alone, which may be the user's own (-c), and
	// XBPS lets anybody do it.
	if h, err := e.handle(); err == nil {
		dir := h.Metadir
		if e.opts.has("download-only") {
			dir = h.Cachedir
		}
		if rv := e.writable(dir); rv != exitOK {
			return rv
		}
	}
	unlock, rv := e.lockForChange()
	if rv != exitOK {
		return rv
	}
	defer unlock()
	// The settings say how the operation is recorded. A file that
	// cannot be understood stops it here, before anything changes.
	set, rv := e.settings()
	if rv != exitOK {
		return rv
	}
	if e.opts.has("no-history") {
		return op()
	}
	before, rootdir, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	st := history.Open(rootdir)
	caught := catchUp(st, before)
	if caught != nil {
		e.errorf("history: %v", caught)
	}
	// What runs replaced files already is not this operation's doing:
	// looked at before it, for the note after it.
	var running *restartState
	if isTerminal(e.stdout) && !e.opts.has("json") {
		running = stillRunning(rootdir)
	}
	rv = op()
	after, _, err := e.snapshot()
	if err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	if after.Equal(before) {
		return rv
	}
	// The state before, which could not be written then (a full disk,
	// that a removal has relieved), goes in first. Without it the
	// entry of this operation would be compared with an older state,
	// or with none: it would stand for changes it did not make, and
	// --revert of it take those back.
	if caught != nil {
		if err := catchUp(st, before); err != nil {
			e.errorf("history: %v", err)
			return rv
		}
	}
	entry := &history.Entry{Date: time.Now(), Type: kind, Command: redact(e.argv), Status: rv, State: after}
	if err := st.Add(entry); err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	// On a terminal, where it is read by somebody and not by a
	// script, the way back is told.
	if isTerminal(e.stdout) && !e.opts.has("json") {
		e.printf("%s\n", e.paint(e.stdout, sgrFaint, fmt.Sprintf("Recorded as operation %d: \"slxbps history %d\" shows it, \"slxbps history --undo\" takes it back.", entry.ID, entry.ID)))
		e.restartNote(rootdir, running)
	}
	pruneBySetting(e, st, set)
	return rv
}

// pruneBySetting leaves the newest history-keep entries, when the
// settings have that, after one was added. That it could not be done
// is said and fails nothing: the operation is over.
func pruneBySetting(e *env, st *history.Store, set settings.Settings) {
	if set.HistoryKeep < 1 {
		return
	}
	if _, err := st.Prune(set.HistoryKeep); err != nil {
		e.errorf("history: %v", err)
	}
}

// userinfoRE finds what a URL has before the "@" of its host: a user,
// a user and a password, or a token.
var userinfoRE = regexp.MustCompile(`://[^/?#\s]*@`)

// redact returns the command line without the passwords a URL may
// carry: the history is readable by everybody. Every URL of an
// argument, which may be a sentence that names several.
func redact(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = userinfoRE.ReplaceAllString(a, "://***@")
	}
	return out
}

// redacted passes on what the library writes, a message at a time,
// without the password a URL in it may carry.
type redacted struct{ w io.Writer }

func (r redacted) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, redactURL(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
