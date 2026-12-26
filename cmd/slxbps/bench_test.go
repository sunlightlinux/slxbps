package main

import (
	"fmt"
	"io"
	"maps"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// BenchmarkHistoryList lists a record of 100 operations on a system of
// 1000 packages.
func BenchmarkHistoryList(b *testing.B) {
	r := b.TempDir()
	st := history.Open(r)
	all := history.State{}
	for i := 0; i < 1000; i++ {
		n := fmt.Sprintf("package%04d", i)
		all[n] = history.Pkg{Pkgver: n + "-1.0_1", State: "installed", Auto: i%5 != 0, Build: fmt.Sprintf("%064x", i)}
	}
	for i := 0; i < 100; i++ {
		s := maps.Clone(all)
		delete(s, fmt.Sprintf("package%04d", i))
		if err := st.Add(&history.Entry{Date: time.Unix(int64(i), 0), Type: "install", State: s}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		e := &env{stdout: io.Discard, stderr: io.Discard, run: runTool}
		if rv := dispatch(e, []string{"history", "-r", r}); rv != exitOK {
			b.Fatal(rv)
		}
	}
}
