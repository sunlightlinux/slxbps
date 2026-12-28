package main

import (
	"slices"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// historyFilter says which operations history lists, and which it looks
// through for --package: --type, --after and --before.
type historyFilter struct {
	kinds         []string
	after, before time.Time
	// Whether the day was given: the zero time.Time is one that can be,
	// 0001-01-01.
	hasAfter, hasBefore bool
}

// historyFilter reads the options. rv is exitUsage for a day that is
// none, and for two with nothing between them.
func (e *env) historyFilter() (f historyFilter, rv int) {
	for _, v := range e.opts["type"] {
		for _, k := range strings.Split(v, ",") {
			if k = strings.TrimSpace(k); k != "" {
				f.kinds = append(f.kinds, k)
			}
		}
	}
	if e.opts.has("type") && len(f.kinds) == 0 {
		e.errorf("history: --type needs an operation, as in the list: install, upgrade, remove, ...")
		return f, exitUsage
	}
	for _, o := range []struct {
		name string
		t    *time.Time
		has  *bool
	}{{"after", &f.after, &f.hasAfter}, {"before", &f.before, &f.hasBefore}} {
		if !e.opts.has(o.name) {
			continue
		}
		t, err := parseDay(e.opts.last(o.name, ""))
		if err != nil {
			e.errorf("history: --%s %s: not a day, as 2026-12-01 or 2026-12-01 18:00", o.name, e.opts.last(o.name, ""))
			return f, exitUsage
		}
		*o.t, *o.has = t, true
	}
	// No operation is ever between them: they are the wrong way round,
	// or one day is meant, which ends with the next.
	if f.hasAfter && f.hasBefore && !f.after.Before(f.before) {
		e.errorf("history: --after %s is not before --before %s: --after is the day the list begins with, --before the first one it has no more",
			e.opts.last("after", ""), e.opts.last("before", ""))
		return f, exitUsage
	}
	return f, exitOK
}

// any says whether there is something to filter by.
func (f historyFilter) any() bool {
	return len(f.kinds) > 0 || f.hasAfter || f.hasBefore
}

// has says whether an operation is one of those asked for.
func (f historyFilter) has(kind string, date time.Time) bool {
	return (len(f.kinds) == 0 || slices.Contains(f.kinds, kind)) &&
		(!f.hasAfter || !date.Before(f.after)) &&
		(!f.hasBefore || date.Before(f.before))
}

// lastOf is the index in ids from which on there are the last n
// operations asked for. One that cannot be read is none of a kind or a
// time.
func (f historyFilter) lastOf(st *history.Store, ids []int, n int) int {
	if !f.any() {
		return max(0, len(ids)-n)
	}
	for i := len(ids) - 1; i >= 0; i-- {
		if en, err := st.Load(ids[i]); err != nil || !f.has(en.Type, en.Date) {
			continue
		}
		if n--; n == 0 {
			return i
		}
	}
	return 0
}

// sayNone says that no operation is what was asked for: with the kinds
// that the record has, when one was asked for that it has not, which
// may be a word mistyped.
func (f historyFilter) sayNone(e *env, st *history.Store, ids []int) {
	var kinds []string
	for _, id := range ids {
		if en, err := st.Load(id); err == nil && !slices.Contains(kinds, en.Type) {
			kinds = append(kinds, en.Type)
		}
	}
	slices.Sort(kinds)
	for _, k := range f.kinds {
		if !slices.Contains(kinds, k) {
			e.sayf("No operation in the record is %q; there are: %s.\n", k, strings.Join(kinds, ", "))
			return
		}
	}
	e.printf("No recorded operation is of that time and type.\n")
}
