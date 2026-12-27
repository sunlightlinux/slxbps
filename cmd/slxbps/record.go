package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/settings"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// database is handle with the package database read. A root without one
// has no packages; that is not an error here, the tools say so
// themselves when it matters. One that cannot be read is: taken for
// empty, it would be recorded as every package having been removed.
func (e *env) database() (*xbps.Handle, error) {
	h, err := e.handle()
	if err != nil {
		return nil, err
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		hint := ""
		if _, err := os.Lstat(filepath.Join(h.Rootdir, pkgdbCopyPath)); err == nil && rv == syscall.EINVAL {
			hint = "; \"slxbps rebuild-db\" can put back the copy slxbps has of it"
		}
		return nil, fmt.Errorf("cannot read the package database: %s%s", xbps.Strerror(rv), hint)
	}
	return h, nil
}

// snapshot reads the state of the packages as it is now.
func (e *env) snapshot() (history.State, string, error) {
	h, err := e.database()
	if err != nil {
		return nil, "", err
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

// toRecord is called before an operation is written down; the tests
// replace it.
var toRecord = func() {}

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
	if h, err := e.handle(); err == nil && !e.opts.has("download-only") {
		if rv := e.pkgdbLost(h); rv != exitOK {
			return rv
		}
	}
	// The settings say how the operation is recorded. A file that
	// cannot be understood stops it here, before anything changes.
	set, rv := e.settings()
	if rv != exitOK {
		return rv
	}
	if e.opts.has("no-history") {
		return op()
	}
	// From here a signal does not end this command before what was
	// changed is written down.
	defer recordStops()()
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
	var entry *history.Entry
	record := func(rv int, after history.State) error {
		if entry != nil {
			if entry.Status == rv && entry.State.Equal(after) {
				return nil
			}
			entry.Status, entry.State = rv, after
			return st.Replace(entry)
		}
		// The state before, which could not be written then (a full
		// disk, that a removal has relieved), goes in first. Without it
		// the entry of this operation would be compared with an older
		// state, or with none: it would stand for changes it did not
		// make, and --revert of it take those back.
		if caught != nil {
			if err := catchUp(st, before); err != nil {
				return err
			}
			caught = nil
		}
		toRecord()
		n := &history.Entry{Date: time.Now(), Type: kind, Command: redact(e.argv), Status: rv, State: after}
		if err := st.Add(n); err != nil {
			return err
		}
		entry = n
		return nil
	}
	e.recordFirst = func(rv int) {
		// What cannot be written now is tried again, and said, below.
		if after, _, err := e.snapshot(); err == nil {
			if after = withMarksOf(after, before); !after.Equal(before) {
				record(rv, after)
			}
		}
	}
	defer func() { e.recordFirst = nil }()
	rv = op()
	after, _, err := e.snapshot()
	if err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	// The entry first: a signal leaves little time, and the copy of the
	// database can be made by the next operation, the entry cannot.
	changed := entry != nil || !after.Equal(before)
	if changed {
		err = record(rv, after)
	}
	if h, err := e.handle(); err == nil {
		e.keepPkgdb(h)
	}
	if !changed {
		return rv
	}
	if err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	if stopAsked() != nil {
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

// beforeMarks is called by an operation that has changed packages, with
// its status, before it puts the marks back that it took off for that.
// When a signal has come the operation is written down now, with the
// marks as they are to be: the time for the end may run out while they
// are put back, and the next operation does that then, from the notes
// that holdFor and liftMarks left.
func (e *env) beforeMarks(rv int) {
	if e.recordFirst != nil && stopped() != nil {
		e.recordFirst(rv)
	}
}

// withMarksOf is the state s with the hold and the repository lock that
// the packages of it had before.
func withMarksOf(s, before history.State) history.State {
	s = maps.Clone(s)
	for name, p := range s {
		if b, was := before[name]; was {
			p.Hold, p.Repolock = b.Hold, b.Repolock
			s[name] = p
		}
	}
	return s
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

// redact returns the command line without the passwords a URL may
// carry: the history is readable by everybody. Each argument is taken
// as XBPS takes a URL: what stands between "://" and the "@" before
// the first "/" is the user and the password, whatever is in it, a
// "?", a "#" or a blank too. The last "@" there: more is hidden than
// XBPS sends, never less.
func redact(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = a
		scheme := strings.Index(a, "://")
		if scheme < 0 {
			continue
		}
		rest := a[scheme+3:]
		if end := strings.IndexByte(rest, '/'); end >= 0 {
			rest = rest[:end]
		}
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			out[i] = a[:scheme+3] + "***" + a[scheme+3+at:]
		}
	}
	return out
}

// userinfoRE finds, in a text, what a URL has before the "@" of its
// host: "user:password", the password with anything in it but a "/" or
// a blank, or a user or token alone, which ends at a "?" or a "#" as
// well: in a sentence, an "@" further on is more often an address.
var userinfoRE = regexp.MustCompile(`://(?:[^/?#\s:]*:[^/\s]*|[^/?#\s]*)@`)

// redactText is a text, an error or a line of the library, without the
// passwords of the URLs in it: of each of them. Where the text is known
// to be one URL, redactURL hides more.
func redactText(s string) string {
	return userinfoRE.ReplaceAllString(s, "://***@")
}

// redacted passes on what the library writes, a message at a time,
// without the password a URL in it may carry.
type redacted struct{ w io.Writer }

func (r redacted) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, redactText(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
