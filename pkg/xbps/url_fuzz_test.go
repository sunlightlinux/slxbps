package xbps

import (
	"strings"
	"testing"
)

// FuzzURLs: repository URLs come from configuration files and from the
// command line, Content-Range from the server. The directory a
// repository's index is cached in is a single name under the metadata
// directory, whatever the URL.
func FuzzURLs(f *testing.F) {
	for _, s := range [][2]string{
		{"http://host:8080/repo/x86_64", "bytes 0-1/2"}, {"https://u:p%40@h/x", "bytes */10"},
		{"socks5://[::1]:1/..//.", "bytes 9223372036854775807-/9223372036854775807"},
		{"http://@", "bytes -1-2/3"}, {"ftp://h:99999999999999999999", ""},
		{"file:///a%20b?c", "bytes 1-1/1"}, {"http://%00:%2F@[", "bytes 5-4/4"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, uri, cr string) {
		if dir, ok := RemoteRepoString(uri); ok {
			if strings.ContainsAny(dir, "./:") && !strings.Contains(dir, "\x00") {
				t.Fatalf("RemoteRepoString(%q) = %q", uri, dir)
			}
		}
		if first, total, ok := parseContentRange(cr); ok && (first < 0 || total < 0 || first > total) {
			t.Fatalf("parseContentRange(%q) = %d, %d", cr, first, total)
		}
		user, pwd, _, ok := fetchUserinfo(uri)
		if ok && (len(user) > fetchUserinfoMax || len(pwd) > fetchUserinfoMax) {
			t.Fatalf("fetchUserinfo(%q): %d and %d bytes", uri, len(user), len(pwd))
		}
		fetchRequest(uri)
		fetchAuthorize(uri)
	})
}
