package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// packageEvent is what one recorded operation did to one package.
type packageEvent struct {
	ID      int
	Date    time.Time
	Type    string
	Status  int
	Command []string
	Name    string
	// Change is installed, upgraded, downgraded, rebuilt, removed or
	// marked; present when the entry is the oldest of the record and
	// what it changed is not known, only that the package was there.
	Change   string
	Old, New string // pkgvers; empty when absent
	// Marks, for marked, says what changed: manual or automatic,
	// hold or unhold, repolock or repounlock, a state "a -> b".
	Marks []string
}

// markChanges says what changed of a package whose version and build
// stayed.
func markChanges(o, n history.Pkg) []string {
	var out []string
	if o.Auto != n.Auto {
		if n.Auto {
			out = append(out, "automatic")
		} else {
			out = append(out, "manual")
		}
	}
	if o.Hold != n.Hold {
		if n.Hold {
			out = append(out, "hold")
		} else {
			out = append(out, "unhold")
		}
	}
	if o.Repolock != n.Repolock {
		if n.Repolock {
			out = append(out, "repolock")
		} else {
			out = append(out, "repounlock")
		}
	}
	if o.State != n.State {
		out = append(out, o.State+" -> "+n.State)
	}
	return out
}

// packageChange is what happened to name between prev and next, the
// way history.Diff tells it, or "" when nothing did.
func packageChange(name string, prev, next history.State) (change, old, new string, marks []string) {
	sub := func(s history.State) history.State {
		out := history.State{}
		if p, ok := s[name]; ok {
			out[name] = p
		}
		return out
	}
	c := history.Diff(sub(prev), sub(next))
	for _, k := range []struct {
		change string
		list   []history.Change
	}{
		{"installed", c.Installed}, {"upgraded", c.Upgraded}, {"downgraded", c.Downgraded},
		{"rebuilt", c.Rebuilt}, {"removed", c.Removed}, {"marked", c.Marked},
	} {
		if len(k.list) == 1 {
			if k.change == "marked" {
				marks = markChanges(prev[name], next[name])
			}
			return k.change, k.list[0].Old, k.list[0].New, marks
		}
	}
	return "", "", "", nil
}

// packageEvents goes through the record, oldest first, and says what
// each operation did to the packages of names. An entry that cannot
// be read is passed over: the next one is compared with the last one
// read, as previousState does. last is the newest state read, of the
// entry lastID.
func packageEvents(st *history.Store, ids []int, names []string) (events []packageEvent, last history.State, lastID int, errs []error) {
	var prev history.State
	known := false
	for i, id := range ids {
		en, err := st.Load(id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if prev == nil {
			// The oldest entry read: what it changed is known only for
			// the first entry of a record that is not a snapshot.
			known = id == 1 && i == 0 && en.Type != "snapshot"
			prev = history.State{}
		}
		for _, name := range names {
			ev := packageEvent{ID: en.ID, Date: en.Date, Type: en.Type, Status: en.Status, Command: en.Command, Name: name}
			if !known {
				p, ok := en.State[name]
				if !ok {
					continue
				}
				ev.Change, ev.New = "present", p.Pkgver
			} else {
				ev.Change, ev.Old, ev.New, ev.Marks = packageChange(name, prev, en.State)
				if ev.Change == "" {
					continue
				}
			}
			events = append(events, ev)
		}
		prev, known, lastID = en.State, true, en.ID
	}
	return events, prev, lastID, errs
}

// changeText is the CHANGE column of history --package.
func (ev packageEvent) changeText() string {
	ver := func(pkgver string) string {
		v, _ := xbps.PkgVersion(pkgver)
		return v
	}
	switch ev.Change {
	case "upgraded", "downgraded":
		return fmt.Sprintf("%s %s -> %s", ev.Change, ver(ev.Old), ver(ev.New))
	case "removed":
		return "removed " + ver(ev.Old)
	case "marked":
		return fmt.Sprintf("marked %s: %s", ver(ev.New), strings.Join(ev.Marks, ", "))
	case "present":
		return "present " + ver(ev.New) + " (the record starts here)"
	}
	return ev.Change + " " + ver(ev.New)
}

type jsonPackageEvent struct {
	ID      int      `json:"id"`
	Date    string   `json:"date"` // RFC 3339, UTC
	Type    string   `json:"type"`
	Status  int      `json:"status"`
	Command []string `json:"command"`
	Name    string   `json:"name"`
	Change  string   `json:"change"`
	Old     string   `json:"old,omitempty"`
	New     string   `json:"new,omitempty"`
	Marks   []string `json:"marks,omitempty"`
}

// packageHistory is history --package: every recorded operation that
// changed one of the packages named, oldest first.
func packageHistory(e *env, st *history.Store, cur history.State) int {
	seen := map[string]bool{}
	var names []string
	for _, v := range e.opts["package"] {
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" && !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		e.errorf("history: --package needs a package name")
		return exitUsage
	}
	sort.Strings(names)
	// A usage error before anything else is said.
	keep := 0
	if e.opts.has("last") {
		n, err := strconv.Atoi(e.opts.last("last", ""))
		if err != nil || n < 1 {
			e.errorf("history: invalid number %q", e.opts.last("last", ""))
			return exitUsage
		}
		keep = n
	}
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if len(ids) == 0 && !e.opts.has("json") {
		e.printf("No operation is recorded yet. The first one done through slxbps starts the history;\n" +
			"\"slxbps history --snapshot\" starts it now.\n")
		return exitOK
	}
	events, last, lastID, errs := packageEvents(st, ids, names)
	for _, err := range errs {
		// One entry that cannot be read does not hide the others.
		e.errorf("history: %v", err)
	}
	// A name with nothing in the record nor installed is said, with
	// the names it is close to among those the record has.
	rv := exitOK
	found := map[string]bool{}
	for _, ev := range events {
		found[ev.Name] = true
	}
	for _, n := range names {
		if _, installed := cur[n]; found[n] || installed {
			continue
		}
		e.errorf("history: %s is in no recorded operation", n)
		if near := similarNames(n, recordedNames(st, ids), suggestMost); len(near) > 0 {
			e.errorf("%s: did you mean %s?", n, orList(near))
		}
		rv = int(syscall.ENOENT)
	}
	if keep > 0 && keep < len(events) {
		events = events[len(events)-keep:]
	}
	if e.opts.has("json") {
		out := []jsonPackageEvent{}
		for _, ev := range events {
			cmd := ev.Command
			if cmd == nil {
				cmd = []string{}
			}
			out = append(out, jsonPackageEvent{ev.ID, ev.Date.UTC().Format(time.RFC3339), ev.Type, ev.Status, cmd,
				ev.Name, ev.Change, ev.Old, ev.New, ev.Marks})
		}
		if r := e.jsonOut(out); r != exitOK {
			return r
		}
		return rv
	}
	if len(events) > 0 {
		head := []string{"NO", "DATE", "OPERATION", "CHANGE", "COMMAND"}
		if len(names) > 1 {
			head = []string{"NO", "DATE", "OPERATION", "PACKAGE", "CHANGE", "COMMAND"}
		}
		var rows [][]string
		for _, ev := range events {
			what := ev.Type
			if ev.Status != 0 {
				what += fmt.Sprintf(" (failed: %d)", ev.Status)
			}
			cmd := "-"
			if len(ev.Command) > 1 {
				cmd = strings.Join(ev.Command[1:], " ")
			}
			row := []string{strconv.Itoa(ev.ID), ev.Date.Local().Format("2006-01-02 15:04"), what}
			if len(names) > 1 {
				row = append(row, ev.Name)
			}
			rows = append(rows, append(row, ev.changeText(), cmd))
		}
		e.table(head, rows)
	} else if rv == exitOK {
		e.printf("No recorded operation changed %s.\n", orList(names))
	}
	// What changed since the last entry, outside slxbps, is not in the
	// record yet: said, so that the list does not look like the
	// present.
	if last != nil {
		for _, n := range names {
			if change, _, _, _ := packageChange(n, last, cur); change != "" {
				now := "not installed"
				if p, ok := cur[n]; ok {
					now = p.Pkgver
				}
				e.printf("\n%s changed outside slxbps since operation %d: now %s; the next operation records it.\n", n, lastID, now)
			}
		}
	}
	return rv
}

// recordedNames are the names of the packages of every entry that can
// be read, for the names a mistyped one is close to.
func recordedNames(st *history.Store, ids []int) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		en, err := st.Load(id)
		if err != nil {
			continue
		}
		for n := range en.State {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}
