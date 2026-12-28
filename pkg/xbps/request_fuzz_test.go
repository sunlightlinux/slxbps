package xbps

import (
	"strings"
	"testing"
)

// FuzzFetchRequest: a URL as a repository is written. What becomes a
// request has a host with no blank or control character, a port there
// is, no such character in what it asks for, and a password only when
// the URL has a user.
func FuzzFetchRequest(f *testing.F) {
	for _, s := range []string{"http://u%40:p@[::1]:80/a b?c#d", "https://a:b:c@h:99999999999/x", "http://@h", "http://[::1]x/", "https://h?x@y/z", "http://h//%zz"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// Only http and https URLs come to be requests.
		if len(s) > 1000 || !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
			return
		}
		t.Setenv("HTTP_PROXY", "")
		t.Setenv("HTTP_AUTH", "")
		req, err := fetchRequest(s)
		if err != nil {
			return
		}
		blank := func(s string) bool {
			return strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
		}
		if blank(req.Host) || blank(req.URL.RequestURI()) {
			t.Fatalf("%q: host %q asks %q", s, req.Host, req.URL.RequestURI())
		}
		if p := req.URL.Port(); len(p) > 5 {
			t.Fatalf("%q: port %q", s, p)
		}
		if req.Header.Get("Authorization") != "" && !strings.Contains(s, "@") {
			t.Fatalf("%q: a password out of nothing", s)
		}
	})
}
