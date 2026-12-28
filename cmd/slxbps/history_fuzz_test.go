package main

import (
	"io"
	"testing"
	"time"
)

// FuzzHistoryFilter: what --after, --before and --type are given is
// refused, or is a filter that holds to it: nothing before the first
// day, nothing from the second on, and no other kind.
func FuzzHistoryFilter(f *testing.F) {
	f.Add("2026-12-01", "2026-12-01 18:00", "install, upgrade", int64(1796083200))
	f.Add("2026-09-06", "9999-12-31", ",", int64(0))
	f.Add("2026-13-01", "-001-01-01", "remove,,x", int64(-1))
	f.Add("0000-01-01", "0001-01-01", "0", int64(1796083200))
	f.Fuzz(func(t *testing.T, after, before, kinds string, at int64) {
		e := &env{stdout: io.Discard, stderr: io.Discard, opts: options{"after": {after}, "before": {before}, "type": {kinds}}}
		h, rv := e.historyFilter()
		if rv != exitOK {
			if rv != exitUsage {
				t.Fatalf("status %d", rv)
			}
			return
		}
		a, aerr := parseDay(after)
		b, berr := parseDay(before)
		if aerr != nil || berr != nil || !h.after.Equal(a) || !h.before.Equal(b) || len(h.kinds) == 0 {
			t.Fatalf("%q %q %q: %+v", after, before, kinds, h)
		}
		when := time.Unix(at%(1<<40), 0)
		for _, k := range h.kinds {
			if k == "" || h.has(k, when) != (!when.Before(a) && when.Before(b)) {
				t.Fatalf("%q %q %q at %v: %q", after, before, kinds, when, k)
			}
		}
	})
}
