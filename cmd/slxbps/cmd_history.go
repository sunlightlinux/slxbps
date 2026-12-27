package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		dry:       true,
		downloads: true,
		name:      "history", alias: "hs", group: "History", operand: "[OPERATION]",
		summary: "Show the operations done, or go back to the state after one",
		long: "Without arguments, lists the operations recorded for this system, the\n" +
			"newest last: its number, when, what, and how many packages it installed\n" +
			"(+), changed the version or the build of (~), removed (-) and changed the\n" +
			"marks of (*). With the number of an operation, lists the packages it\n" +
			"changed. With --package NAME, lists every operation that changed that\n" +
			"package, and how: when it came, each version it went to, a hold or a\n" +
			"mark set, when it went.\n" +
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
			{"snapshot", 's', "", "Record the present state as an operation of its own"},
			{"takeback", 't', "N", "Go back to the state after operation N"},
			{"undo", 'u', "", "Go back to the state before the last change"},
			{"revert", 0, "N", "Take back what operation N did, and keep what was done since"},
			{"keep", 'k', "N", "Remove all but the newest N operations from the record"},
			{"since", 0, "N", "Show what changed between the state after operation N and now"},
			{"package", 'p', "NAME", "List the operations that changed this package (several: -p a -p b, or a,b)"},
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
		return packageHistory(e, st, cur)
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
	return listHistory(e, st, cur)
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
	e.printf("Since operation %d (%s, %s):\n\n%s\n", id, en.Type,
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
	e.printf("Recorded the present state as operation %d: %d packages.\n", entry.ID, len(cur))
	pruneBySetting(e, st, set)
	return exitOK
}

// undoLast is history --undo.
func undoLast(e *env, st *history.Store, cur history.State) int {
	// The last change is the last operation, or what was done
	// since without a record.
	en, err := undoTarget(st, cur)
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
// configured now, is not a state to go back to.
func undoTarget(st *history.Store, cur history.State) (*history.Entry, error) {
	ids, err := st.IDs()
	if err != nil {
		return nil, err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		en, err := st.Load(ids[i])
		if err != nil {
			continue
		}
		// The operation before an update of repositories has its state.
		if en.Type != history.UpdateRepo && !history.MakePlan(cur, en.State).Empty() {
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

func listHistory(e *env, st *history.Store, cur history.State) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if len(ids) == 0 && !e.opts.has("json") {
		return sayNoHistory(e)
	}
	first := 0
	if e.opts.has("last") {
		n, rv := e.historyNumber("number", e.opts.last("last", ""))
		if rv != exitOK {
			return rv
		}
		if n < len(ids) {
			first = len(ids) - n
		}
	}
	var rows [][]string
	ops := []jsonOperation{}
	var last *history.Entry
	for i := first; i < len(ids); i++ {
		en, err := st.Load(ids[i])
		if err != nil {
			// One entry that cannot be read does not hide the others.
			e.errorf("history: %v", err)
			rows = append(rows, []string{strconv.Itoa(ids[i]), "-", "unreadable", "-", "-"})
			ops = append(ops, jsonOperation{ID: ids[i], Type: "unreadable", Command: []string{}})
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
		c := history.Diff(prev, en.State)
		changes := fmt.Sprintf("+%d ~%d -%d", len(c.Installed), len(c.Upgraded)+len(c.Downgraded)+len(c.Rebuilt), len(c.Removed))
		if len(c.Marked) > 0 {
			changes += fmt.Sprintf(" *%d", len(c.Marked))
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
	e.table([]string{"NO", "DATE", "OPERATION", "CHANGES", "COMMAND"}, rows)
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
	e.printf("Operation %d: %s, %s\n", en.ID, en.Type, en.Date.Local().Format("2006-01-02 15:04:05"))
	if len(en.Command) > 0 {
		e.printf("Command:   %s\n", strings.Join(en.Command, " "))
	}
	if en.Status != 0 {
		e.printf("Status:    failed with %d\n", en.Status)
	}
	e.printf("Packages:  %d afterwards\n", len(en.State))
	if en.Type == history.UpdateRepo {
		e.showRepoUpdates(en.Repos)
		return exitOK
	}
	if !known {
		if idx == 0 {
			e.printf("\nThe oldest entry of the record: it has the packages that were there, not what changed.\n")
		} else {
			e.printf("\nWhat it changed is not known: no entry before it can be read.\n")
		}
		return exitOK
	}
	lines := changeLines(history.Diff(prev, en.State))
	if len(lines) == 0 {
		e.printf("\nNo package changed.\n")
		return exitOK
	}
	e.printf("\n%s\n", strings.Join(lines, "\n"))
	return exitOK
}

// confirm asks a question whose default answer is no.
func confirm(e *env, question string) bool {
	if e.opts.has("yes") {
		return true
	}
	e.printf("%s [y/N] ", question)
	line, _ := bufio.NewReader(e.stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// cachedPackage finds the binary package of pkgver in the cache.
func cachedPackage(h *xbps.Handle, pkgver string) string {
	for _, arch := range []string{h.Arch(), "noarch"} {
		p := filepath.Join(h.Cachedir, pkgver+"."+arch+".xbps")
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// signedByTrustedKey reports whether file has, beside it, a signature
// made with the key of one of the configured repositories, that key
// being one the user has accepted. This is the check an installation
// from a remote repository makes; here it is made again, on a file
// that has been lying in the cache.
func signedByTrustedKey(h *xbps.Handle, file string) bool {
	if _, err := os.Stat(file + ".sig2"); err != nil {
		return false
	}
	ok := false
	h.RpoolForeach(func(r *xbps.Repo, done *bool) int {
		if r.IsSigned && r.VerifyFileSignature(file) {
			ok = true
			*done = true
		}
		return 0
	})
	return ok
}

func takeback(e *env, st *history.Store, cur history.State, id int) int {
	target, err := st.Load(id)
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if target.Type == history.UpdateRepo {
		return e.noWayBack(st, target)
	}
	return goTo(e, cur, target.State, wayTo{
		record: "takeback",
		same:   fmt.Sprintf("The packages are as they were after operation %d: nothing to do.", id),
		intro: fmt.Sprintf("Going back to the state after operation %d (%s, %s):", id, target.Type,
			target.Date.Local().Format("2006-01-02 15:04")),
		ask: "Do you want to go back?",
		had: fmt.Sprintf("operation %d had", target.ID),
	})
}

// revert takes back what operation id did, as dnf's "history undo":
// the state before it and the one after say what it changed, and that
// is undone on the state as it is now. It needs the entry before the
// operation; with one in between that cannot be read, what the
// operation did is not known.
func revert(e *env, st *history.Store, cur history.State, id int) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	i := slices.Index(ids, id)
	if i < 0 {
		e.errorf("history: no operation %d in the history", id)
		return exitFailure
	}
	en, err := st.Load(id)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if en.Type == history.UpdateRepo {
		return e.noWayBack(st, en)
	}
	var before history.State
	switch {
	case i > 0:
		prev, err := st.Load(ids[i-1])
		if err != nil {
			e.errorf("history: operation %d cannot be read, so what %d changed is not known: %v", ids[i-1], id, err)
			return exitFailure
		}
		before = prev.State
	case id == 1 && en.Type != "snapshot":
		before = history.State{}
	default:
		e.errorf("history: operation %d starts the record: what it changed is not known", id)
		return exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	revdeps := func(name string) []string {
		var names []string
		for _, pv := range h.PkgdbGetPkgRevdeps(name).Strings() {
			if n, ok := xbps.PkgName(pv); ok {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		return names
	}
	target, kept := history.Revert(before, en.State, cur, revdeps)
	for _, k := range kept {
		switch {
		case k.NeededBy != "":
			e.errorf("%s, which operation %d installed, is needed by %s: left as it is", k.Name, id, k.NeededBy)
		case k.Marked:
			e.errorf("%s, which operation %d installed, was marked or held since: left as it is", k.Name, id)
		case k.Now == "":
			e.errorf("%s was removed since operation %d: left as it is", k.Name, id)
		case k.Then == "":
			e.errorf("%s was installed again since operation %d (%s): left as it is", k.Name, id, k.Now)
		case k.Then == k.Now:
			e.errorf("%s was installed again since operation %d, another build of %s: left as it is", k.Name, id, k.Now)
		default:
			e.errorf("%s is at %s since operation %d left it at %s: left as it is", k.Name, k.Now, id, k.Then)
		}
	}
	return goTo(e, cur, target, wayTo{
		record: "revert",
		same:   fmt.Sprintf("Nothing of what operation %d did is left to take back.", id),
		intro: fmt.Sprintf("Taking back what operation %d (%s, %s) did:", id, en.Type,
			en.Date.Local().Format("2006-01-02 15:04")),
		ask: "Do you want to take it back?",
		had: fmt.Sprintf("operation %d had before it", id),
	})
}

// wayTo is what goTo says of the state it brings the packages to, and
// how the operation is recorded.
type wayTo struct {
	record string // the operation of the history
	same   string // said when the packages are in that state
	intro  string // said ahead of the changes
	ask    string // the question before anything is changed
	had    string // "operation N had": what a build was wanted from
}

// goTo brings the installed packages to the state target: the
// versions (from the repositories, the cache or the files slxbps kept,
// each verified), the packages there and not, and their marks. It is
// the way back of history --takeback and of downgrade.
func goTo(e *env, cur, target history.State, w wayTo) int {
	// Going back removes and replaces versions as any operation does,
	// and the way forward again is kept the same way.
	repacking, rv := e.wantRepack()
	if rv != exitOK {
		return rv
	}
	plan := history.MakePlan(cur, target)
	if plan.Empty() {
		e.printf("%s\n", w.same)
		return exitOK
	}
	e.printf("%s\n\n%s\n\n", w.intro, strings.Join(changeLines(history.Diff(cur, target)), "\n"))

	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	src := findSources(e, h, plan.Install, plan.Builds, true)
	if len(src.missing) > 0 {
		e.errorf("these versions are neither in the repositories nor in the cache (%s):\n  %s\nNothing was changed. (An operation given --repack keeps the versions it replaces.)",
			h.Cachedir, strings.Join(src.missing, "\n  "))
		return exitFailure
	}
	if len(src.unsigned) > 0 {
		return src.refuseUnsigned(e)
	}
	// After what cannot be done at all: --ignore-safety would not
	// help with that.
	if rv := safeToGoBack(e, h, plan.Remove, target); rv != exitOK {
		return rv
	}
	if e.opts.has("dry-run") {
		if len(plan.Install) > 0 {
			src.sayAvailable(e, len(plan.Install))
		}
		e.printf("Nothing was changed.\n")
		return exitOK
	}
	if rv := e.writable(h.Metadir); rv != exitOK {
		return rv
	}
	if !confirm(e, w.ask) {
		e.printf("Nothing was changed.\n")
		return exitOK
	}

	return e.recorded(w.record, func() int {
		// The packages are answered for above; the tools need not ask.
		e.opts["yes"] = []string{""}
		install, clean, rv := src.installArgs(e, plan.Install)
		defer clean()
		if rv != exitOK {
			return rv
		}
		remove := append(e.toolArgs("xbps-remove", "--"), plan.Remove...)
		// An old version may replace a package, which XBPS then removes.
		if len(plan.Install) > 0 {
			// EBUSY: the run says why it stops.
			if install, rv = safeToInstall(e, install); rv != exitOK && rv != int(syscall.EBUSY) {
				return rv
			}
		}

		steps, rv := orderOfSteps(e, plan, install, remove)
		if rv != exitOK {
			return rv
		}

		// Before a mark is taken off: this is done here and not by a
		// tool, a large package takes its time, and a signal then ends
		// slxbps where it is, with nothing to put a mark back.
		if repacking {
			for _, name := range plan.Remove {
				repackSaying(e, h, name)
			}
			for _, pkgver := range plan.Install {
				if name, _ := xbps.PkgName(pkgver); cur[name].Pkgver != "" {
					repackSaying(e, h, name)
				}
			}
		}

		// A package on hold or locked to its repository is not put at
		// another version by XBPS. Those marks are taken off the ones
		// whose version changes; the marks of the target are set at the
		// end, and these are put back if the way there fails.
		held, locked := marked(cur, plan.Install)
		// Noted first: killed from here on, slxbps leaves the names
		// for the next operation to put the marks back.
		putBack, marksSet, rv := liftMarks(e, h.Rootdir, held, locked)
		if rv != 0 {
			return rv
		}
		for i, tool := range steps {
			args, n := install, len(plan.Install)
			if tool == "xbps-remove" {
				args, n = remove, len(plan.Remove)
			}
			if n == 0 {
				continue
			}
			if rv := runTransaction(e, tool, args); rv != 0 {
				putBack()
				if i > 0 {
					e.errorf("%s failed with %d after %s had been run: the packages are part of the way back.\n"+
						"The state as it is now is recorded; \"slxbps history\" shows it.", tool, rv, steps[0])
				}
				return rv
			}
		}
		// The marks, from the state as it is now: installing set some.
		now, _, err := e.snapshot()
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		// A version taken from the repositories is the build they
		// have. Where that is not the one recorded, it is said: the
		// versions are back and the files of these are not.
		other := otherBuilds(now, plan.Install, plan.Builds)
		modes := history.MakePlan(now, target).Modes
		for _, m := range []string{"auto", "manual", "hold", "unhold", "repolock", "repounlock"} {
			if rv := e.setMode(m, modes[m]); rv != 0 {
				e.errorf("the versions are back; setting the marks failed with %d", rv)
				return rv
			}
		}
		marksSet()
		if len(other) > 0 {
			return sayOtherBuilds(e, h, plan, other, w.had)
		}
		return exitOK
	})
}

// orderOfSteps says which tool of a way back runs first, with what
// install and remove have for them, and the status to end with when
// neither can.
func orderOfSteps(e *env, plan *history.Plan, install, remove []string) ([]string, int) {
	// Which goes first depends on the packages. Installing first
	// is refused when a package to be removed needs one of the
	// newer versions; removing first, when one of the newer
	// versions needs a package to be removed. A dry run of each
	// says which can be done.
	installFirst := []string{"xbps-install", "xbps-remove"}
	if len(plan.Install) == 0 || len(plan.Remove) == 0 {
		return installFirst, exitOK
	}
	probe := func(tool string, args []string) (string, int) {
		var out both
		rv := e.run(tool, append([]string{"-n"}, args...), &out)
		return out.String(), rv
	}
	msg, rv := probe("xbps-install", install)
	switch {
	case rv == 0:
		return installFirst, exitOK
	case rv == int(syscall.EBUSY):
		// While the xbps package has an update, XBPS installs
		// nothing else: removing first would leave the way back
		// half gone.
		e.errorf("the xbps package has an update, which XBPS installs before anything else, and the old versions cannot be installed until it is:\n" +
			"\"slxbps upgrade xbps\", then go back again. Nothing was changed.")
		return nil, rv
	}
	if _, rv := probe("xbps-remove", remove); rv != 0 {
		e.errorf("the old versions cannot be installed while the packages to remove are there,\n"+
			"and those cannot be removed while the present versions are:\n%s\nNothing was changed.",
			strings.TrimSpace(msg))
		return nil, exitFailure
	}
	return []string{"xbps-remove", "xbps-install"}, exitOK
}

// sayOtherBuilds says that a way back brought the versions of the plan
// and, of those in other, another build than the one that had names.
func sayOtherBuilds(e *env, h *xbps.Handle, plan *history.Plan, other []string, had string) int {
	hint := "Going back to a build needs a file of it, in the cache or kept by --repack."
	for _, pkgver := range other {
		if f := cachedPackage(h, pkgver); f != "" && buildOf(f) == plan.Builds[pkgver] && !e.opts.has("unverified") {
			hint = "The cache has that build, without a signature that stands: --unverified takes it."
		}
	}
	e.errorf("the versions are back, but what was installed of these is another build than the one\n"+
		"%s:\n  %s\n%s", had, strings.Join(other, "\n  "), hint)
	return exitFailure
}

// cacheRepository makes a repository of package files of the cache
// and of those slxbps kept, for xbps-install to install them from. A
// repository of a directory is not verified by XBPS: what is in it is
// what gets installed. A file of the cache that root alone may change
// is linked to, as a kept file is (they are root's, under
// var/db/slxbps). One another user may change (a -c DIR of a user's,
// say) is copied, and the signature of the copy checked again: that
// user cannot put another file in its place, nor take its signature
// away, between the check and the installation. With --unverified no
// signature is asked of the cache.
func cacheRepository(e *env, fromCache, fromKept []string) (string, error) {
	h, err := e.handle()
	if err != nil {
		return "", err
	}
	state := filepath.Join(h.Rootdir, statePath)
	if err := os.MkdirAll(state, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(state, fmt.Sprintf("%s%d-", tempRepoPrefix, os.Getpid()))
	if err != nil {
		return "", err
	}
	e.tempRepos = append(e.tempRepos, dir)
	var files []string
	add := func(f string, copied bool) error {
		// A kept file of a build set aside goes by the plain name
		// of its version, which is what XBPS looks for.
		name := filepath.Base(f)
		if pkgver, arch, ok := keptName(name); ok {
			name = pkgver + "." + arch + ".xbps"
		}
		dest := filepath.Join(dir, name)
		files = append(files, dest)
		if !copied {
			return os.Symlink(f, dest)
		}
		if err := copyAs(dir, f, dest); err != nil {
			return err
		}
		if e.opts.has("unverified") {
			return nil
		}
		if err := copyAs(dir, f+".sig2", dest+".sig2"); err != nil {
			return fmt.Errorf("%s: its signature is gone: it was changed while it was used", f)
		}
		if !signedByTrustedKey(h, dest) {
			return fmt.Errorf("%s: its signature does not stand any more: it was changed while it was used", f)
		}
		return nil
	}
	for _, f := range fromCache {
		if err := add(f, rootsAlone(f) != nil); err != nil {
			return dir, err
		}
	}
	for _, f := range fromKept {
		if err := add(f, false); err != nil {
			return dir, err
		}
	}
	return dir, indexFiles(e, files)
}

// indexFiles makes the index of a repository of package files, which
// are in its directory.
func indexFiles(e *env, files []string) error {
	if out, rv := e.capture("xbps-rindex", append(e.toolArgs("xbps-rindex", "-a", "--"), files...)); rv != 0 {
		return fmt.Errorf("xbps-rindex failed with %d: %s", rv, strings.TrimSpace(out))
	}
	return nil
}

// copyAs copies the file at path to dest, through a new file of dir.
func copyAs(dir, path, dest string) error {
	tmp, err := copyInto(dir, path)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// linkRepository makes a repository in a new directory: links, each a
// name and the package file it points to, indexed by xbps-rindex. The
// directory is returned with an error too, where there is one to
// remove.
func linkRepository(e *env, named [][2]string) (string, error) {
	dir, err := os.MkdirTemp("", "slxbps-repo-")
	if err != nil {
		return "", err
	}
	e.tempRepos = append(e.tempRepos, dir)
	var links []string
	for _, n := range named {
		l := filepath.Join(dir, n[0])
		if err := os.Symlink(n[1], l); err != nil {
			return dir, err
		}
		links = append(links, l)
	}
	return dir, indexFiles(e, links)
}

// sources says where versions to install come from: package files of
// the cache and files slxbps kept, to be given to xbps-install as a
// repository; what is in neither list and not missing or unsigned
// comes from the repositories.
type sources struct {
	fromCache, fromKept []string // files
	missing, unsigned   []string // pkgvers
}

// findSources looks for each of pkgvers: in the repositories, if they
// have exactly it, else in the cache and among the kept files. builds
// has the build wanted of a pkgver, where that is known. leaving says
// that the versions installed now are being left: a repository whose
// package is the file an installed version came from then has the
// build that is there, and not another one that is wanted.
func findSources(e *env, h *xbps.Handle, pkgvers []string, builds map[string]string, leaving bool) sources {
	var src sources
	for _, pkgver := range pkgvers {
		// Where the build of the version is known, a file of another
		// build is not that version: it is as if it were not there. A
		// file that is the build is taken before the repositories,
		// whose package of that version cannot be looked into from
		// here and may be another build.
		build := builds[pkgver]
		file := cachedPackage(h, pkgver)
		if file != "" && build != "" && buildOf(file) != build {
			file = ""
		}
		kept := keptPackage(h, pkgver, build)
		known := build != "" && (kept != "" || (file != "" && (e.opts.has("unverified") || signedByTrustedKey(h, file))))
		if !known && !(leaving && build != "" && repoHasInstalledBuild(h, pkgver)) {
			out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-R", "-p", "pkgver", "--", pkgver))
			if rv == 0 && strings.TrimSpace(out) == pkgver {
				continue
			}
		}
		// What is signed comes first. A file slxbps kept is the one
		// that was installed, on the word of whoever gave it, and is
		// taken on that word again: before a cached package that
		// nothing vouches for.
		switch {
		case file != "" && signedByTrustedKey(h, file):
			src.fromCache = append(src.fromCache, file)
		case kept != "":
			src.fromKept = append(src.fromKept, kept)
		case file == "":
			src.missing = append(src.missing, pkgver)
		case !e.opts.has("unverified"):
			src.unsigned = append(src.unsigned, pkgver)
		default:
			src.fromCache = append(src.fromCache, file)
		}
	}
	return src
}

// refuseUnsigned says which versions are only in the cache, and there
// without a signature that stands.
func (src sources) refuseUnsigned(e *env) int {
	e.errorf("these cached packages have no signature by a repository key you trust:\n  %s\n"+
		"Nothing was changed. --unverified installs them as they are.", strings.Join(src.unsigned, "\n  "))
	return exitFailure
}

// sayAvailable says, for a dry run, where each of the n versions looked
// for comes from.
func (src sources) sayAvailable(e *env, n int) {
	e.printf("Every version is available: %d from the cache, %d from the repositories",
		len(src.fromCache), n-len(src.fromCache)-len(src.fromKept))
	if len(src.fromKept) > 0 {
		e.printf(", %d from the package files slxbps kept", len(src.fromKept))
	}
	e.printf(".\n")
}

// installArgs are the arguments of the xbps-install that puts pkgvers
// there, over what is installed: from the repositories, and from one
// made of the files of the cache and of those kept, which clean
// removes. clean is to be called whatever the status is.
func (src sources) installArgs(e *env, pkgvers []string) (args []string, clean func(), rv int) {
	args, clean = e.toolArgs("xbps-install", "-f"), func() {}
	if len(src.fromCache)+len(src.fromKept) > 0 {
		repo, err := cacheRepository(e, src.fromCache, src.fromKept)
		if repo != "" {
			clean = func() { os.RemoveAll(repo) }
		}
		if err != nil {
			e.errorf("%v", err)
			return nil, clean, exitFailure
		}
		args = append(args, "--repository="+repo)
	}
	return append(append(args, "--"), pkgvers...), clean, exitOK
}

// marked are the packages of pkgvers that st has on hold, and those it
// has locked to their repository, by their names.
func marked(st history.State, pkgvers []string) (held, locked []string) {
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		if st[name].Hold {
			held = append(held, name)
		}
		if st[name].Repolock {
			locked = append(locked, name)
		}
	}
	return held, locked
}

// otherBuilds are those of pkgvers that are installed now and are
// another build of that version than the one wanted, where that is
// known: a version taken from the repositories is the build they have.
func otherBuilds(now history.State, pkgvers []string, builds map[string]string) []string {
	var other []string
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		if p := now[name]; p.Pkgver == pkgver && !p.SameBuild(history.Pkg{Build: builds[pkgver]}) {
			other = append(other, pkgver)
		}
	}
	return other
}
