package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
)

func init() {
	register(&command{
		dry:       true,
		lists:     true,
		downloads: true,
		name:      "history", alias: "hs", group: "History", operand: "[OPERATION]",
		summary: "Show the operations done, or go back to the state after one",
		long: "Without arguments, lists the operations recorded for this system, the\n" +
			"newest last: its number, when, what, and how many packages it installed\n" +
			"(+), changed the version or the build of (~), removed (-) and changed the\n" +
			"marks of or configured (*). With the number of an operation, lists the\n" +
			"packages it changed; with --long, those of each operation of the list, as\n" +
			"eopkg does. With --package NAME, lists every operation that changed that\n" +
			"package, and how: when it came, each version it went to, a hold or a\n" +
			"mark set, when it went. --type, --after and --before leave the others\n" +
			"out of either list: \"history --type install,upgrade --after 2026-12-01\".\n" +
			"\n" +
			"Operations done through slxbps are recorded as they happen. A change made\n" +
			"otherwise, with xbps-install say, is noticed at the next operation and\n" +
			"recorded as \"external\".\n" +
			"\n" +
			"An \"update-repo\" that found an index changed is listed too, as eopkg does:\n" +
			"how many packages came to the indexes (+), are at another version (~) and\n" +
			"are gone (-), and with its number, for each repository. It changed no\n" +
			"package, so there is nothing to go back to or to take back.\n" +
			"\n" +
			"--takeback N brings the packages back to what they were after operation N:\n" +
			"packages installed since are removed, packages removed since are installed,\n" +
			"and the others return to the version, and the build of it, they had.\n" +
			"--undo does that for the last change: it goes back to the newest recorded\n" +
			"state that is not the present one. --revert N takes back what operation N\n" +
			"did and nothing else, as dnf's \"history undo N\": what it installed is\n" +
			"removed, what it removed is installed, what it took to another version or\n" +
			"build goes back, a mark it changed is put back. What was done since stays:\n" +
			"a package changed again since, one it installed that was marked since or\n" +
			"that a package which stays needs, is left as it is and said.\n" +
			"\n" +
			"The old versions are taken from a package file slxbps kept (of a file that\n" +
			"was installed, or made by --repack), from the package cache, where a\n" +
			"signature made by a repository key you trust still stands for each, or\n" +
			"from the repositories when they still have them. If one version cannot be\n" +
			"had, nothing is changed. Configuration files and data are not part of\n" +
			"this: only which packages are installed, at which version, and their marks.\n" +
			"\n" +
			"Every entry holds the whole list of packages. --keep N removes the oldest\n" +
			"entries and leaves N, repository updates not counted, of which the newest\n" +
			"50 are kept; the states removed cannot be gone back to.\n" +
			"history-keep=N in /etc/slxbps.conf does that each time an operation is\n" +
			"recorded.",
		flags: []flag{
			{"last", 'l', "N", "List only the last N operations"},
			{"long", 0, "", "Show each operation of the list with the packages it changed"},
			{"snapshot", 's', "", "Record the present state as an operation of its own"},
			{"takeback", 't', "N", "Go back to the state after operation N"},
			{"undo", 'u', "", "Go back to the state before the last change"},
			{"revert", 0, "N", "Take back what operation N did, and keep what was done since"},
			{"keep", 'k', "N", "Remove all but the newest N operations from the record"},
			{"since", 0, "N", "Show what changed between the state after operation N and now"},
			{"package", 'p', "NAME", "List the operations that changed this package (several: -p a -p b, or a,b)"},
			{"type", 0, "OPERATION", "List only these operations, as the list names them: install, upgrade, ... (several: a,b)"},
			{"after", 0, "DATE", "List only those from this day (YYYY-MM-DD [HH:MM], local time) on"},
			{"before", 0, "DATE", "List only those before this day"},
			{"unverified", 0, "", "With --takeback, --undo or --revert: accept cached packages that have no valid signature"},
			{"repack", 0, "", "With --takeback, --undo or --revert: keep a package file of each version that goes, where there is none"},
			{"no-repack", 0, "", "Do not, though the settings say to repack"},
			{"ignore-safety", 0, "", "With --takeback, --undo or --revert: remove even the packages the system needs to work"},
		},
		max:  1,
		json: true,
		run:  runHistory,
	})
}

// countEntries says how many operations the record has, and how many
// updates of repositories when there are any: --keep counts the first
// alone.
func countEntries(ops, updates int) string {
	count := func(n int, what string) string {
		if n != 1 {
			what += "s"
		}
		return fmt.Sprintf("%d %s", n, what)
	}
	s := count(ops, "operation")
	if updates > 0 {
		s += " and " + count(updates, "repository update")
	}
	return s
}

func runHistory(e *env, args []string) int {
	n := 0
	for _, o := range []string{"snapshot", "takeback", "undo", "revert", "keep", "since", "package"} {
		if e.opts.has(o) {
			n++
		}
	}
	if n+len(args) > 1 {
		e.errorf("history: one of --snapshot, --takeback, --undo, --revert, --keep, --since, --package and an operation number")
		return exitUsage
	}
	// An option that would be ignored is a mistake to be told of.
	if e.opts.has("last") && n+len(args) > 0 && !e.opts.has("package") {
		e.errorf("history: --last is for the list of operations and --package")
		return exitUsage
	}
	if e.opts.has("long") && n+len(args) > 0 {
		e.errorf("history: --long is for the list of operations; a number shows that one so")
		return exitUsage
	}
	filter, rv := e.historyFilter()
	if rv != exitOK {
		return rv
	}
	if filter.any() && n+len(args) > 0 && !e.opts.has("package") {
		e.errorf("history: --type, --after and --before are for the list of operations and --package")
		return exitUsage
	}
	for _, o := range []string{"unverified", "repack", "no-repack", "ignore-safety"} {
		if e.opts.has(o) && !e.opts.has("takeback") && !e.opts.has("undo") && !e.opts.has("revert") {
			e.errorf("history: --%s is for --takeback, --undo and --revert", o)
			return exitUsage
		}
	}
	if e.opts.has("json") && n > 0 && !e.opts.has("since") && !e.opts.has("package") {
		e.errorf("history: --json is for the list, one operation, --since and --package")
		return exitUsage
	}
	// What changes the packages or the record starts from the state
	// read under the lock.
	for _, o := range []string{"snapshot", "takeback", "undo", "revert", "keep"} {
		if e.opts.has(o) && !e.opts.has("dry-run") {
			unlock, rv := e.lockForChange()
			if rv != exitOK {
				return rv
			}
			defer unlock()
			break
		}
	}
	cur, rootdir, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	st := history.Open(rootdir)
	switch {
	case e.opts.has("package"):
		return packageHistory(e, st, cur, filter)
	case e.opts.has("since"):
		return changesSince(e, st, cur)
	case e.opts.has("snapshot"):
		return takeSnapshot(e, st, cur)
	case e.opts.has("undo"):
		return undoLast(e, st, cur)
	case e.opts.has("keep"):
		return keepNewest(e, st)
	case e.opts.has("revert"):
		id, rv := e.historyNumber("operation number", e.opts.last("revert", ""))
		if rv != exitOK {
			return rv
		}
		return revert(e, st, cur, id)
	case e.opts.has("takeback"):
		id, rv := e.historyNumber("operation number", e.opts.last("takeback", ""))
		if rv != exitOK {
			return rv
		}
		return takeback(e, st, cur, id)
	case len(args) == 1:
		id, rv := e.historyNumber("operation number", args[0])
		if rv != exitOK {
			return rv
		}
		return showOperation(e, st, id)
	}
	return listHistory(e, st, cur, filter)
}

// historyNumber reads a number the command was given, of an operation
// or of how many: 1 or more. what is what the message calls it.
func (e *env) historyNumber(what, value string) (int, int) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 {
		e.errorf("history: invalid %s %q", what, value)
		return 0, exitUsage
	}
	return n, exitOK
}

// changesSince is history --since: what is not as it was after an
// operation.
func changesSince(e *env, st *history.Store, cur history.State) int {
	// The difference a takeback to N would undo.
	id, rv := e.historyNumber("number", e.opts.last("since", ""))
	if rv != exitOK {
		return rv
	}
	en, err := st.Load(id)
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	c := history.Diff(en.State, cur)
	if e.opts.has("json") {
		return e.jsonOut(toJSONChanges(c))
	}
	lines := changeLines(c)
	if len(lines) == 0 {
		e.printf("The packages are as they were after operation %d.\n", id)
		return exitOK
	}
	e.sayf("Since operation %d (%s, %s):\n\n%s\n", id, en.Type,
		en.Date.Local().Format("2006-01-02 15:04"), strings.Join(lines, "\n"))
	return exitOK
}

// takeSnapshot is history --snapshot.
func takeSnapshot(e *env, st *history.Store, cur history.State) int {
	if e.opts.has("dry-run") {
		return exitOK
	}
	// As what records an operation: not with settings that
	// cannot be understood, and nothing is recorded then.
	set, rv := e.settings()
	if rv != exitOK {
		return rv
	}
	// On an empty record this snapshot is the first entry itself.
	if ids, err := st.IDs(); err != nil || len(ids) > 0 {
		if err == nil {
			err = catchUp(st, cur)
		}
		if err != nil {
			e.errorf("history: %v", err)
			return exitFailure
		}
	}
	entry := &history.Entry{Date: time.Now(), Type: "snapshot", Command: redact(e.argv), State: cur}
	if err := st.Add(entry); err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if h, err := e.handle(); err == nil {
		e.keepPkgdb(h)
	}
	e.printf("Recorded the present state as operation %d: %d packages.\n", entry.ID, len(cur))
	pruneBySetting(e, st, set)
	return exitOK
}

// undoLast is history --undo.
func undoLast(e *env, st *history.Store, cur history.State) int {
	// The last change is the last operation, or what was done
	// since without a record.
	en, err := undoTarget(st, cur, e.unsettled)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if en == nil {
		e.errorf("history: nothing to undo: the record has no state other than the present one")
		return exitFailure
	}
	return takeback(e, st, cur, en.ID)
}

// keepNewest is history --keep.
func keepNewest(e *env, st *history.Store) int {
	keep, rv := e.historyNumber("number", e.opts.last("keep", ""))
	if rv != exitOK {
		return rv
	}
	old, err := st.Old(keep)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if len(old) == 0 {
		ops, updates, err := st.Count()
		if err != nil {
			e.errorf("history: %v", err)
			return exitFailure
		}
		e.printf("The record has %s: nothing to remove.\n", countEntries(ops, updates))
		return exitOK
	}
	if e.opts.has("dry-run") {
		e.printf("Operations %d to %d would be removed from the record.\n", old[0], old[len(old)-1])
		return exitOK
	}
	gone, err := st.Prune(keep)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	ops, updates, err := st.Count()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	are := "are"
	if ops+updates == 1 {
		are = "is"
	}
	e.printf("Removed operations %d to %d from the record; %s %s kept.\n", gone[0], gone[len(gone)-1], countEntries(ops, updates), are)
	return exitOK
}

// undoTarget is the entry "history --undo" goes back to: the newest
// whose state is not the present one, or nil. One that differs only
// in what going back does not touch, a package unpacked then and
// configured now, is not a state to go back to. An entry that cannot
// be read may be the one: what is before it is more than the last
// change, and is gone back to by its number only. unsettled is the state
// that an interrupted slxbps left, whose marks were put right now, or nil:
// its entry is that of the present state.
func undoTarget(st *history.Store, cur, unsettled history.State) (*history.Entry, error) {
	ids, err := st.IDs()
	if err != nil {
		return nil, err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		en, err := st.Load(ids[i])
		if err != nil {
			return nil, fmt.Errorf("operation %d cannot be read, so the state before the last change is not known (\"slxbps history --takeback N\" goes back to another): %w", ids[i], err)
		}
		// The operation before an update of repositories has its state.
		// (An entry with a package half removed, which is as now, is not
		// one to go back to either.)
		if unsettled != nil && en.State.Equal(unsettled) {
			// The present one but for the marks put right just now.
			continue
		}
		if en.Type != history.UpdateRepo && !en.State.Equal(cur) && !history.MakePlan(cur, en.State).Empty() {
			return en, nil
		}
	}
	return nil, nil
}

// previousState is the state before the entry en, at index i of ids:
// that of the nearest entry before it that can be read. For the first
// entry of a record that is nothing, the root having been empty,
// unless the entry is a snapshot of what was there. For the oldest
// entry left after others were removed it is not known.
func previousState(st *history.Store, ids []int, i int, en *history.Entry) (history.State, bool) {
	for j := i - 1; j >= 0; j-- {
		if prev, err := st.Load(ids[j]); err == nil {
			return prev.State, true
		}
	}
	return history.State{}, ids[0] == 1 && i == 0 && en.Type != "snapshot"
}

// sayNoHistory is what a list of a record without an entry says.
func sayNoHistory(e *env) int {
	e.printf("No operation is recorded yet. The first one done through slxbps starts the history;\n" +
		"\"slxbps history --snapshot\" starts it now.\n")
	return exitOK
}

// operationCells are the first cells of an operation in the tables of
// the history, NO, DATE and OPERATION, and the last one, COMMAND.
func operationCells(id int, date time.Time, kind string, status int, command []string) (first []string, cmd string) {
	if status != 0 {
		kind += fmt.Sprintf(" (failed: %d)", status)
	}
	cmd = "-"
	if len(command) > 1 {
		cmd = strings.Join(command[1:], " ")
	}
	return []string{strconv.Itoa(id), date.Local().Format("2006-01-02 15:04"), kind}, cmd
}

// listHistory lists the operations, or those filter has: of these the
// last N with --last.
func listHistory(e *env, st *history.Store, cur history.State, filter historyFilter) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	first := 0
	if e.opts.has("last") {
		n, rv := e.historyNumber("number", e.opts.last("last", ""))
		if rv != exitOK {
			return rv
		}
		first = filter.lastOf(st, ids, n)
	}
	if len(ids) == 0 && !e.opts.has("json") {
		return sayNoHistory(e)
	}
	var rows [][]string
	ops := []jsonOperation{}
	// With --long each is shown as it is read: an entry has the whole
	// list of packages, and all of a record are not to be held at once.
	long, shown := e.opts.has("long"), 0
	next := func() {
		if shown++; shown > 1 {
			e.printf("\n")
		}
	}
	var last *history.Entry
	for i := first; i < len(ids); i++ {
		en, err := st.Load(ids[i])
		if err != nil {
			// One entry that cannot be read does not hide the others.
			e.errorf("history: %v", err)
			if filter.any() {
				continue
			}
			switch {
			case e.opts.has("json"):
				ops = append(ops, jsonOperation{ID: ids[i], Type: "unreadable", Command: []string{}})
			case long:
				next()
				e.printf("Operation %d: unreadable\n", ids[i])
			default:
				rows = append(rows, []string{strconv.Itoa(ids[i]), "-", "unreadable", "-", "-"})
			}
			continue
		}
		if !filter.has(en.Type, en.Date) {
			last = en
			continue
		}
		// The entry read before this one is the nearest before it that
		// can be read; only the first of the list is looked for.
		var prev history.State
		known := true
		if last != nil {
			prev = last.State
		} else {
			prev, known = previousState(st, ids, i, en)
		}
		if e.opts.has("json") {
			ops = append(ops, jsonOp(en, prev, known))
			last = en
			continue
		}
		if long {
			next()
			e.showEntry(en, prev, known, i == 0)
			last = en
			continue
		}
		c := history.Diff(prev, en.State)
		changes := fmt.Sprintf("+%d ~%d -%d", len(c.Installed), len(c.Upgraded)+len(c.Downgraded)+len(c.Rebuilt), len(c.Removed))
		// One configured and marked is one package.
		others := len(c.Marked)
		for _, ch := range c.Configured {
			if !slices.Contains(c.Marked, ch) {
				others++
			}
		}
		if others > 0 {
			changes += fmt.Sprintf(" *%d", others)
		}
		if en.Type == "snapshot" || !known {
			changes = fmt.Sprintf("%d packages", len(en.State))
		}
		if en.Type == history.UpdateRepo {
			changes = repoChanges(en.Repos)
		}
		op, cmd := operationCells(en.ID, en.Date, en.Type, en.Status, en.Command)
		rows = append(rows, append(op, changes, cmd))
		last = en
	}
	if e.opts.has("json") {
		return e.jsonOut(ops)
	}
	if len(rows)+shown == 0 {
		filter.sayNone(e, st, ids)
		return exitOK
	}
	if !long {
		e.table([]string{"NO", "DATE", "OPERATION", "CHANGES", "COMMAND"}, rows)
	}
	if last != nil && !last.State.Equal(cur) {
		e.printf("\nThe packages have changed since operation %d, outside slxbps; the next operation records that.\n", last.ID)
	}
	return exitOK
}

func showOperation(e *env, st *history.Store, id int) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	idx := -1
	for i, v := range ids {
		if v == id {
			idx = i
		}
	}
	if idx < 0 {
		e.errorf("no operation %d in the history", id)
		return exitFailure
	}
	en, err := st.Load(id)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	prev, known := previousState(st, ids, idx, en)
	if e.opts.has("json") {
		return e.jsonOut(jsonOp(en, prev, known))
	}
	e.showEntry(en, prev, known, idx == 0)
	return exitOK
}

// showEntry shows an operation with the packages it changed, prev being
// the state before it, when that is known; oldest says that it is the
// first of the record.
func (e *env) showEntry(en *history.Entry, prev history.State, known, oldest bool) {
	e.printf("Operation %d: %s, %s\n", en.ID, en.Type, en.Date.Local().Format("2006-01-02 15:04:05"))
	if len(en.Command) > 0 {
		e.sayf("Command:   %s\n", strings.Join(en.Command, " "))
	}
	if en.Status != 0 {
		e.printf("Status:    failed with %d\n", en.Status)
	}
	e.printf("Packages:  %d afterwards\n", len(en.State))
	if en.Type == history.UpdateRepo {
		e.showRepoUpdates(en.Repos)
		return
	}
	if !known {
		if oldest {
			e.printf("\nThe oldest entry of the record: it has the packages that were there, not what changed.\n")
		} else {
			e.printf("\nWhat it changed is not known: no entry before it can be read.\n")
		}
		return
	}
	lines := changeLines(history.Diff(prev, en.State))
	if len(lines) == 0 {
		e.printf("\nNo package changed.\n")
		return
	}
	e.sayf("\n%s\n", strings.Join(lines, "\n"))
}

// confirm asks a question whose default answer is no: on standard error,
// as the tools do, where it is seen when the output goes to a file.
func confirm(e *env, question string) bool {
	if e.opts.has("yes") {
		return true
	}
	fmt.Fprintf(e.stderr, "%s [y/N] ", question)
	switch strings.ToLower(strings.TrimSpace(readLine(e.stdin))) {
	case "y", "yes":
		return true
	}
	return false
}

// readLine reads up to the end of the line and not a byte more: what is
// behind it answers the next question, which may be one of a tool.
func readLine(r io.Reader) string {
	var line []byte
	for c := make([]byte, 1); ; line = append(line, c[0]) {
		if _, err := io.ReadFull(r, c); err != nil || c[0] == '\n' {
			return string(line)
		}
	}
}
