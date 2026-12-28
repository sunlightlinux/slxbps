package xbps

import (
	"strings"
	"testing"
	"time"
)

// FuzzLastModified: no header makes a panic; a date that is read is
// put on the file as the nearest second its time has, on 32 bits too,
// and written again in the usual form it is read as itself.
func FuzzLastModified(f *testing.F) {
	for _, s := range []string{"Tue, 14 Nov 2023 22:13:20 GMT", "Tuesday, 14-Nov-23 22:13:20 GMT", "Tue Nov 14 22:13:20 2023", "tue,1feb2040 0:0:0 UTC x", "Fri, 13 Dec 1901 20:45:51 GMT", "Sun, 31 Feb 9999 23:59:61 GMT", "Mon, 1 Jan 0 0:0:0 GMT"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		at, ok := fetchParseMtime(v)
		if !ok {
			return
		}
		sec, want := int64(fetchTimespec(at).Sec), at.Unix()
		if sec != want && !(want > 1<<31-1 && sec == 1<<31-1) && !(want < -1<<31 && sec == -1<<31) {
			t.Fatalf("%q: %d is put as %d", v, want, sec)
		}
		if y := at.UTC().Year(); y < 1 || y > 9999 {
			return
		}
		again, ok := fetchParseMtime(at.UTC().Format("Mon, 02 Jan 2006 15:04:05") + " GMT")
		if !ok || !again.Equal(at.Truncate(time.Second)) && !strings.Contains(v, ".") {
			t.Fatalf("%q: read as %v, and that as %v", v, at, again)
		}
	})
}
