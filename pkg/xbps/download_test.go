package xbps

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	fetchContent = bytes.Repeat([]byte("0123456789abcdef"), 1000) // 16000 bytes, several read buffers
	fetchMtime   = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

// fileServer serves fetchContent as a real server does: Range,
// If-Modified-Since and 416 are net/http's own (http.ServeContent).
// It records the request headers it saw.
func fileServer(t *testing.T, seen *http.Header) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.Header.Clone()
		}
		http.ServeContent(w, r, "f", fetchMtime, bytes.NewReader(fetchContent))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func checkFetched(t *testing.T, dest string, digest *[sha256.Size]byte) {
	t.Helper()
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, fetchContent) {
		t.Fatalf("file content differs: %d bytes, want %d", len(got), len(fetchContent))
	}
	if digest != nil && *digest != sha256.Sum256(fetchContent) {
		t.Error("digest is not that of the file")
	}
	if _, err := os.Stat(dest + ".part"); err == nil {
		t.Error(".part left behind")
	}
	if st, _ := os.Stat(dest); !st.ModTime().Equal(fetchMtime) {
		t.Errorf("mtime = %v, want the server's %v", st.ModTime().UTC(), fetchMtime)
	}
}

func TestFetchWholeFile(t *testing.T) {
	needLoopback(t)
	srv := fileServer(t, nil)
	dest := filepath.Join(t.TempDir(), "f")
	var events []FetchCbData
	h := &Handle{FetchCb: func(d FetchCbData) { events = append(events, d) }}
	var digest [sha256.Size]byte
	rv, err := h.FetchFileDestSHA256(srv.URL+"/f", dest, &digest)
	if rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	checkFetched(t, dest, &digest)
	if n := len(events); n < 3 || !events[0].Start || !events[n-1].End || !events[1].Update {
		t.Fatalf("progress events: %+v", events)
	}
	if events[0].FileSize != int64(len(fetchContent)) || events[len(events)-2].FileDloaded != int64(len(fetchContent)) {
		t.Errorf("progress sizes: first %+v, last update %+v", events[0], events[len(events)-2])
	}
}

func TestFetchUnchanged(t *testing.T) {
	needLoopback(t)
	var seen http.Header
	srv := fileServer(t, &seen)
	dest := filepath.Join(t.TempDir(), "f")
	h := &Handle{}
	if rv, err := h.FetchFileDest(srv.URL+"/f", dest); rv != FetchDone {
		t.Fatal(rv, err)
	}
	// The second run must send the time the first one stored, and
	// touch nothing.
	os.WriteFile(dest, []byte("local edit, same mtime"), 0o644)
	os.Chtimes(dest, fetchMtime, fetchMtime)
	rv, err := h.FetchFileDest(srv.URL+"/f", dest)
	if rv != FetchUnchanged || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if seen.Get("If-Modified-Since") != fetchMtime.Format(http.TimeFormat) {
		t.Errorf("If-Modified-Since = %q", seen.Get("If-Modified-Since"))
	}
	if b, _ := os.ReadFile(dest); string(b) != "local edit, same mtime" {
		t.Error("an unchanged file was rewritten")
	}
	// A copy of the epoch is not asked about, as libfetch's http.c
	// does (last_modified > 0): it is fetched whole, even from a
	// server whose file is of the epoch too.
	os.Chtimes(dest, time.Unix(0, 0), time.Unix(0, 0))
	if rv, err := h.FetchFileDest(srv.URL+"/f", dest); rv != FetchDone || err != nil {
		t.Fatalf("of the epoch: rv %d, err %v", rv, err)
	}
	if ims := seen.Get("If-Modified-Since"); ims != "" {
		t.Errorf("of the epoch: If-Modified-Since = %q", ims)
	}
	os.WriteFile(dest, []byte("local edit, same mtime"), 0o644)
	os.Chtimes(dest, fetchMtime, fetchMtime)
	// An older local file is replaced.
	old := fetchMtime.Add(-time.Hour)
	os.Chtimes(dest, old, old)
	if rv, err := h.FetchFileDest(srv.URL+"/f", dest); rv != FetchDone {
		t.Fatal(rv, err)
	}
	checkFetched(t, dest, nil)
}

func TestFetchResume(t *testing.T) {
	needLoopback(t)
	var seen http.Header
	srv := fileServer(t, &seen)
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", fetchContent[:5000], 0o644)
	var digest [sha256.Size]byte
	var first FetchCbData
	h := &Handle{FetchCb: func(d FetchCbData) {
		if d.Start {
			first = d
		}
	}}
	rv, err := h.FetchFileDestSHA256(srv.URL+"/f", dest, &digest)
	if rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if seen.Get("Range") != "bytes=5000-" {
		t.Errorf("Range = %q", seen.Get("Range"))
	}
	if first.FileOffset != 5000 || first.FileSize != int64(len(fetchContent)) {
		t.Errorf("start event %+v", first)
	}
	// The digest covers the resumed part too.
	checkFetched(t, dest, &digest)
}

// The .part already holds everything: the server answers 416 and the
// file is moved into place.
func TestFetchResumeComplete(t *testing.T) {
	needLoopback(t)
	srv := fileServer(t, nil)
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", fetchContent, 0o644)
	rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", dest)
	if rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(b, fetchContent) {
		t.Fatal("content differs")
	}
}

// A .part longer than the remote file cannot be a prefix of it.
func TestFetchPartLongerThanRemote(t *testing.T) {
	srv := fileServer(t, nil)
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", append(append([]byte{}, fetchContent...), "extra"...), 0o644)
	rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", dest)
	if rv != FetchFailed || err == nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("destination created")
	}
}

// A server that ignores Range sends the whole file with 200. Appending
// that to the .part, as upstream does, yields a file that is not the
// remote one; the transfer restarts instead (doc/divergences.md).
func TestFetchServerIgnoresRange(t *testing.T) {
	needLoopback(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Last-Modified", fetchMtime.Format(http.TimeFormat))
		w.Write(fetchContent)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", fetchContent[:5000], 0o644)
	var digest [sha256.Size]byte
	rv, err := (&Handle{}).FetchFileDestSHA256(srv.URL+"/f", dest, &digest)
	if rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	checkFetched(t, dest, &digest)
}

func TestFetchFailures(t *testing.T) {
	needLoopback(t)
	for name, handler := range map[string]http.HandlerFunc{
		"not found": http.NotFound,
		"truncated body": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "16000")
			w.Write(fetchContent[:100])
		},
		"range for another offset": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 10-15999/16000")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(fetchContent[10:])
		},
		"range of unknown total": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 5000-15999/*")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(fetchContent[5000:])
		},
		"416 for a file of another size": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes */99")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(handler)
			defer srv.Close()
			dest := filepath.Join(t.TempDir(), "f")
			os.WriteFile(dest+".part", fetchContent[:5000], 0o644)
			rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", dest)
			if rv != FetchFailed || err == nil {
				t.Fatalf("rv %d, err %v", rv, err)
			}
			if _, err := os.Stat(dest); err == nil {
				t.Fatal("a failed transfer left a file under the final name")
			}
		})
	}
	if rv, err := (&Handle{}).FetchFileDest("ftp://host/f", filepath.Join(t.TempDir(), "f")); rv != FetchFailed || err == nil {
		t.Error("ftp accepted")
	}
	if rv, err := (&Handle{}).FetchFileDest("http://127.0.0.1:1/f", filepath.Join(t.TempDir(), "f")); rv != FetchFailed || err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("connection refused: rv %d, err %v", rv, err)
	}
}

func TestFetchErrorString(t *testing.T) {
	needLoopback(t)
	fetch := func(uri string) error {
		_, err := (&Handle{}).FetchFileDest(uri, filepath.Join(t.TempDir(), "f"))
		return err
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for uri, want := range map[string]string{
		srv.URL + "/f":           "Not Found",
		"http://127.0.0.1:1/f":   "Connection refused",
		"foo://bar/f":            "Invalid URL scheme",
		"http://host.invalid./f": "No address record",
	} {
		if got := FetchErrorString(fetch(uri)); got != want {
			t.Errorf("%s: %q, want %q", uri, got, want)
		}
	}
	if got := FetchErrorString(nil); got != "(null)" {
		t.Errorf("nil: %q", got)
	}
}

func TestParseContentRange(t *testing.T) {
	for in, want := range map[string][2]int64{
		"bytes 0-9/10":   {0, 10},
		"bytes 5-9/10":   {5, 10},
		"bytes */10":     {0, 10},
		"bytes 10-10/10": {10, 10},
	} {
		first, total, ok := parseContentRange(in)
		if !ok || first != want[0] || total != want[1] {
			t.Errorf("%q = %d, %d, %v", in, first, total, ok)
		}
	}
	for _, in := range []string{"", "bytes", "bytes 5-9", "bytes 5-9/*", "bytes -5/10", "bytes 11-12/10", "bytes a-b/10", "items 0-9/10", "bytes 0-9/-1"} {
		if first, total, ok := parseContentRange(in); ok {
			t.Errorf("%q accepted as %d, %d", in, first, total)
		}
	}
}

// A file: URL is libfetch's file scheme: a copy with the same .part,
// resume and "nothing newer" rules as a download.
func TestFetchFileScheme(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src file")
	dst := filepath.Join(dir, "dst")
	content := bytes.Repeat([]byte("0123456789"), 1000)
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1700000000, 0)
	os.Chtimes(src, when, when)
	uri := "file://" + strings.ReplaceAll(src, " ", "%20")
	h := &Handle{}

	var digest [32]byte
	rv, err := h.FetchFileDestSHA256(uri, dst, &digest)
	if rv != FetchDone || err != nil {
		t.Fatalf("first fetch: %d, %v", rv, err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, content) || digest != sha256.Sum256(content) {
		t.Error("the copy or its digest is not the source's")
	}
	if st, _ := os.Stat(dst); !st.ModTime().Equal(when) {
		t.Errorf("mtime %v, want the source's %v", st.ModTime(), when)
	}

	// Nothing newer: not fetched again.
	if rv, err := h.FetchFileDest(uri, dst); rv != FetchUnchanged || err != nil {
		t.Errorf("second fetch: %d, %v; want unchanged", rv, err)
	}
	// A newer source is.
	os.WriteFile(src, []byte("new"), 0o644)
	os.Chtimes(src, when.Add(time.Hour), when.Add(time.Hour))
	if rv, err := h.FetchFileDest(uri, dst); rv != FetchDone || err != nil {
		t.Errorf("fetch of a newer source: %d, %v", rv, err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Errorf("after refetch: %q", got)
	}

	// A .part is resumed, and the digest covers all of it.
	os.WriteFile(src, content, 0o644)
	dst2 := filepath.Join(dir, "dst2")
	os.WriteFile(dst2+".part", content[:4000], 0o644)
	var offsets []int64
	h.FetchCb = func(d FetchCbData) {
		if d.Start {
			offsets = append(offsets, d.FileOffset)
		}
	}
	rv, err = h.FetchFileDestSHA256(uri, dst2, &digest)
	if rv != FetchDone || err != nil {
		t.Fatalf("resumed fetch: %d, %v", rv, err)
	}
	if got, _ := os.ReadFile(dst2); !bytes.Equal(got, content) || digest != sha256.Sum256(content) {
		t.Error("the resumed copy or its digest is not the source's")
	}
	if len(offsets) != 1 || offsets[0] != 4000 {
		t.Errorf("resumed from %v, want 4000", offsets)
	}

	// What is not there.
	rv, err = h.FetchFileDest("file://"+filepath.Join(dir, "missing"), filepath.Join(dir, "x"))
	if rv != FetchFailed || FetchErrorString(err) != "No such file or directory" {
		t.Errorf("missing source: %d, %q", rv, FetchErrorString(err))
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("a failed fetch left its destination behind")
	}
}

// A copy of the epoch is fetched whole from a file: URL too, its
// source of the epoch as well: libfetch's file.c asks about none.
func TestFetchFileEpoch(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "src"), filepath.Join(dir, "dest")
	os.WriteFile(src, []byte("new"), 0o644)
	os.WriteFile(dest, []byte("old"), 0o644)
	epoch := time.Unix(0, 0)
	os.Chtimes(src, epoch, epoch)
	os.Chtimes(dest, epoch, epoch)
	h := &Handle{}
	if rv, err := h.FetchFileDest("file://"+src, dest); rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "new" {
		t.Errorf("dest is %q", b)
	}
	// Of a real date, the same as the source's: unchanged.
	now := time.Unix(1700000000, 0)
	os.Chtimes(src, now, now)
	os.WriteFile(dest, []byte("kept"), 0o644)
	os.Chtimes(dest, now, now)
	if rv, _ := h.FetchFileDest("file://"+src, dest); rv != FetchUnchanged {
		t.Errorf("same date: rv %d", rv)
	}
}

// The user and the password of a URL are what libfetch's
// fetchParseURL() takes them to be: all before an "@" that comes
// before the first "/", a "?" or a "#" in it or not, and they are sent.
func TestFetchUserinfo(t *testing.T) {
	needLoopback(t)
	var seen http.Header
	srv := fileServer(t, &seen)
	host := strings.TrimPrefix(srv.URL, "http://")
	for userinfo, want := range map[string][2]string{
		"user:secret":    {"user", "secret"},
		"user:se?cret":   {"user", "se?cret"},
		"user:se#cret":   {"user", "se#cret"},
		"to?ken":         {"to?ken", ""},
		"user:p%40ss":    {"user", "p@ss"},
		"us%65r:p%zz%00": {"user", "p%zz%00"},
		"user:a:b":       {"user", "a"},
		":only":          {"", "only"},
	} {
		seen = nil
		dest := filepath.Join(t.TempDir(), "f")
		rv, err := (&Handle{}).FetchFileDest("http://"+userinfo+"@"+host+"/f", dest)
		if rv != FetchDone || err != nil {
			t.Errorf("%s: rv %d, err %v", userinfo, rv, err)
			continue
		}
		req := &http.Request{Header: seen}
		if user, pwd, ok := req.BasicAuth(); !ok || user != want[0] || pwd != want[1] {
			t.Errorf("%s: sent %q, %q (%v), want %q, %q", userinfo, user, pwd, ok, want[0], want[1])
		}
	}
	// None, or an empty one: no credentials are sent; an "@" after the
	// first "/" is of the path.
	for _, uri := range []string{srv.URL + "/f", "http://@" + host + "/f", srv.URL + "/a@b"} {
		seen = nil
		if rv, err := (&Handle{}).FetchFileDest(uri, filepath.Join(t.TempDir(), "f")); rv != FetchDone || err != nil {
			t.Errorf("%s: rv %d, err %v", uri, rv, err)
		}
		if seen.Get("Authorization") != "" {
			t.Errorf("%s: sent %q", uri, seen.Get("Authorization"))
		}
	}
	for uri, want := range map[string][3]string{
		"https://u:p@h/x":       {"u", "p", "https://h/x"},
		"https://h/x@y":         {"", "", "https://h/x@y"},
		"https://u:p@s@h/x":     {"u", "p", "https://s@h/x"},
		"ftp://u:p@h/x":         {"", "", "ftp://u:p@h/x"},
		"/srv/u:p@h":            {"", "", "/srv/u:p@h"},
		"http://u@[::1]:8080/x": {"u", "", "http://[::1]:8080/x"},
	} {
		if user, pwd, rest, _ := fetchUserinfo(uri); user != want[0] || pwd != want[1] || rest != want[2] {
			t.Errorf("%s: %q, %q, %q", uri, user, pwd, rest)
		}
	}
}

// HTTP_AUTH is sent to a server that asks for credentials with 401,
// when the URL has none, and only then.
func TestFetchHTTPAuth(t *testing.T) {
	needLoopback(t)
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		sent = append(sent, r.URL.Path+" "+r.Header.Get("Range")+" "+auth)
		switch {
		case r.URL.Path == "/moved":
			http.Redirect(w, r, "/private", http.StatusFound)
		case r.URL.Path == "/private" && auth != "Basic dXNlcjpzOmVjcmV0": // user:s:ecret
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.ServeContent(w, r, "", fetchMtime, bytes.NewReader(fetchContent))
		}
	}))
	defer srv.Close()
	withUser := strings.Replace(srv.URL, "http://", "http://me:mine@", 1)
	for _, tc := range []struct {
		auth, url string
		want      int
		sent      []string
	}{
		{"basic:*:user:s:ecret", srv.URL + "/private", FetchDone,
			[]string{"/private bytes=100- ", "/private bytes=100- Basic dXNlcjpzOmVjcmV0"}},
		{"BASIC::user:s:ecret", srv.URL + "/moved", FetchDone,
			[]string{"/moved bytes=100- ", "/private bytes=100- ", "/private bytes=100- Basic dXNlcjpzOmVjcmV0"}},
		{"basic:*:user:s:ecret", srv.URL + "/open", FetchDone, []string{"/open bytes=100- "}},
		{"basic:*:user:other", srv.URL + "/private", FetchFailed,
			[]string{"/private bytes=100- ", "/private bytes=100- Basic dXNlcjpvdGhlcg=="}},
		// Refused, the request is made once more as it was: with the
		// user of the URL, or with nothing when HTTP_AUTH is not what
		// http_authorize() reads.
		{"basic:*:user:s:ecret", withUser + "/private", FetchFailed,
			[]string{"/private bytes=100- Basic bWU6bWluZQ==", "/private bytes=100- Basic bWU6bWluZQ=="}},
		{"basic:*:user", srv.URL + "/private", FetchFailed, []string{"/private bytes=100- ", "/private bytes=100- "}},
		{"ba\u017fic:*:user:s:ecret", srv.URL + "/private", FetchFailed, []string{"/private bytes=100- ", "/private bytes=100- "}},
		{"digest:*:user:s:ecret", srv.URL + "/private", FetchFailed, []string{"/private bytes=100- ", "/private bytes=100- "}},
		{"", srv.URL + "/private", FetchFailed, []string{"/private bytes=100- "}},
	} {
		t.Setenv("HTTP_AUTH", tc.auth)
		sent = nil
		dest := filepath.Join(t.TempDir(), "f")
		os.WriteFile(dest+".part", fetchContent[:100], 0o644)
		rv, err := (&Handle{}).FetchFileDest(tc.url, dest)
		if rv != tc.want {
			t.Errorf("%q, %s: rv %d, err %v, want %d", tc.auth, tc.url, rv, err, tc.want)
		}
		if rv == FetchFailed && FetchErrorString(err) != "Unauthorized" {
			t.Errorf("%q, %s: %q", tc.auth, tc.url, FetchErrorString(err))
		}
		if !slices.Equal(sent, tc.sent) {
			t.Errorf("%q, %s: the server got %q, want %q", tc.auth, tc.url, sent, tc.sent)
		}
	}
	// A package or an index read without a file too.
	t.Setenv("HTTP_AUTH", "basic:*:user:s:ecret")
	sent = nil
	if a, err := OpenArchive(srv.URL + "/private"); err == nil {
		a.Close()
	}
	if len(sent) != 2 || !strings.HasSuffix(sent[1], "Basic dXNlcjpzOmVjcmV0") {
		t.Errorf("OpenArchive: the server got %q", sent)
	}
}

// The proxy is the one libfetch takes: HTTP_PROXY for http and https
// both, only an "http://" one, port 3128 unless it says another, for
// the loopback too; NO_PROXY has the ends of names.
func TestFetchProxy(t *testing.T) {
	const both = "http://p:1"
	for _, tc := range []struct {
		env       string // NAME=VALUE, separated by "|"
		uri, want string
	}{
		{"HTTP_PROXY=" + both, "http://h/f", both},
		{"HTTP_PROXY=" + both, "https://h/f", both},
		{"HTTP_PROXY=" + both, "http://127.0.0.1/f", both},
		{"http_proxy=" + both, "https://localhost/f", both},
		{"HTTP_PROXY=" + both + "|http_proxy=http://q:2", "http://h/f", both},
		{"HTTP_PROXY=|http_proxy=" + both, "http://h/f", ""},
		{"HTTPS_PROXY=" + both + "|https_proxy=" + both + "|ALL_PROXY=" + both, "https://h/f", ""},
		{"HTTP_PROXY=http://p", "http://h/f", "http://p:3128"},
		{"HTTP_PROXY=http://p/", "http://h/f", "http://p:3128"},
		{"HTTP_PROXY=http://[::1]", "http://h/f", "http://[::1]:3128"},
		{"HTTP_PROXY=http://u:p%40w@p:1/x", "http://h/f", "http://u:p%40w@p:1"},
		{"HTTP_PROXY=p:1", "http://h/f", ""},
		{"HTTP_PROXY=https://p:1", "http://h/f", ""},
		{"HTTP_PROXY=socks5://p:1", "http://h/f", ""},
		{"HTTP_PROXY=http://p:x", "http://h/f", ""},
		{"HTTP_PROXY=" + both + "|NO_PROXY=.example.org", "http://a.example.org/f", ""},
		{"HTTP_PROXY=" + both + "|NO_PROXY=EXAMPLE.org", "http://a.example.org:80/f", ""},
		{"HTTP_PROXY=" + both + "|NO_PROXY=x, ample.org", "http://example.org/f", ""},
		{"HTTP_PROXY=" + both + "|NO_PROXY=example.org", "http://example.org/f", both},
		{"HTTP_PROXY=" + both + "|NO_PROXY=127.0.0.0/8", "http://127.0.0.1/f", both},
		{"HTTP_PROXY=" + both + "|no_proxy=*", "http://h/f", ""},
		{"HTTP_PROXY=" + both + "|NO_PROXY=*,x", "http://h/f", both},
		{"HTTP_PROXY=" + both + "|NO_PROXY=|no_proxy=*", "http://h/f", both},
	} {
		t.Run(tc.env+" "+tc.uri, func(t *testing.T) {
			for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "NO_PROXY", "no_proxy"} {
				t.Setenv(name, "") // put back at the end
				os.Unsetenv(name)
			}
			for _, kv := range strings.Split(tc.env, "|") {
				name, value, _ := strings.Cut(kv, "=")
				os.Setenv(name, value)
			}
			req, err := http.NewRequest(http.MethodGet, tc.uri, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if u, err := httpClient().Transport.(*http.Transport).Proxy(req); err != nil {
				t.Fatal(err)
			} else if u != nil {
				got = u.String()
			}
			if got != tc.want {
				t.Errorf("proxy %q, want %q", got, tc.want)
			}
		})
	}
}

// A server that is asked through the proxy: the request names it, and
// what it redirects to goes the way of the URL asked for.
func TestFetchThroughProxy(t *testing.T) {
	needLoopback(t)
	var sent []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.URL.String())
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "http://b.other/f", http.StatusFound)
			return
		}
		http.ServeContent(w, r, "", fetchMtime, bytes.NewReader(fetchContent))
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", ".other")
	dest := filepath.Join(t.TempDir(), "f")
	if rv, err := (&Handle{}).FetchFileDest("http://a.invalid/moved", dest); rv != FetchDone || err != nil {
		t.Fatalf("rv %d, err %v", rv, err)
	}
	if want := []string{"http://a.invalid/moved", "http://b.other/f"}; !slices.Equal(sent, want) {
		t.Errorf("the proxy got %q, want %q", sent, want)
	}
}

// A user or a password of more than 256 bytes, once decoded, is
// refused before anything is asked, and libfetch has no text for it.
func TestFetchUserinfoLength(t *testing.T) {
	needLoopback(t)
	var seen http.Header
	srv := fileServer(t, &seen)
	host := strings.TrimPrefix(srv.URL, "http://")
	long := strings.Repeat("a", 256)
	for userinfo, want := range map[string]int{
		long + ":" + long:                    FetchDone,
		long[1:] + "%40:" + long[1:] + "%40": FetchDone,
		long + "a:":                          FetchFailed,
		":" + long + "a":                     FetchFailed,
		"user:" + long + "%40":               FetchFailed,
	} {
		seen = nil
		uri := "http://" + userinfo + "@" + host + "/f"
		rv, err := (&Handle{}).FetchFileDest(uri, filepath.Join(t.TempDir(), "f"))
		if rv != want {
			t.Errorf("%s: rv %d, err %v, want %d", userinfo, rv, err, want)
		}
		if want != FetchFailed {
			continue
		}
		if seen != nil || FetchErrorString(err) != "(null)" {
			t.Errorf("%s: asked %v, error %q", userinfo, seen != nil, FetchErrorString(err))
		}
		if _, err := OpenArchive(uri); err != syscall.EINVAL {
			t.Errorf("%s: OpenArchive: %v", userinfo, err)
		}
		if name, ok := RemoteRepoString(uri); ok {
			t.Errorf("%s: RemoteRepoString: %q", userinfo, name)
		}
	}
}

// HTTP_PROXY_AUTH is for a proxy whose URL has no user and password,
// and for the proxy only: of an https URL it is in the CONNECT.
func TestFetchProxyAuth(t *testing.T) {
	needLoopback(t)
	var sent []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Method+" "+r.Header.Get("Proxy-Authorization")+r.Header.Get("Authorization"))
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusProxyAuthRequired)
		}
	}))
	defer proxy.Close()
	with := strings.Replace(proxy.URL, "http://", "http://me:mine@", 1)
	for _, tc := range []struct{ proxy, auth, uri, want string }{
		{proxy.URL, "basic:*:user:s:ecret", "http://h.invalid/f", "GET Basic dXNlcjpzOmVjcmV0"},
		{proxy.URL, "basic:*:user:s:ecret", "https://h.invalid/f", "CONNECT Basic dXNlcjpzOmVjcmV0"},
		{with, "basic:*:user:s:ecret", "http://h.invalid/f", "GET Basic bWU6bWluZQ=="},
		{proxy.URL, "basic:*:user", "http://h.invalid/f", "GET "},
		{"", "basic:*:user:s:ecret", proxy.URL + "/f", "GET "},
	} {
		t.Setenv("HTTP_PROXY", tc.proxy)
		t.Setenv("HTTP_PROXY_AUTH", tc.auth)
		sent = nil
		_, err := (&Handle{}).FetchFileDest(tc.uri, filepath.Join(t.TempDir(), "f"))
		if strings.HasPrefix(tc.want, "CONNECT") && FetchErrorString(err) != "Proxy Authentication Required" {
			t.Errorf("a refused CONNECT: %q", FetchErrorString(err))
		}
		if !slices.Equal(sent, []string{tc.want}) {
			t.Errorf("%q of %q for %s: the proxy got %q, want %q", tc.auth, tc.proxy, tc.uri, sent, tc.want)
		}
	}
}

// SSL_CA_CERT_FILE and SSL_CA_CERT_PATH name the authorities a server
// is verified against. What cannot be used trusts nobody, and the
// variables of libfetch that turn the verification off do not.
func TestFetchCACert(t *testing.T) {
	needLoopback(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("ca.pem", ca)
	bad := write("bad.pem", []byte("no certificate"))
	hash, ok := nameHash(srv.Certificate().RawSubject)
	if !ok {
		t.Fatal("no hash")
	}
	otherCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: selfSigned(t, "other")})
	hashed := filepath.Dir(write("hashed/"+hash+".0", ca))
	write("second/"+hash+".0", otherCA)
	second := filepath.Dir(write("second/"+hash+".1", ca))
	write("unusable/"+hash+".0", []byte("no certificate"))
	unusable := filepath.Dir(write("unusable/"+hash+".1", ca))
	gap := filepath.Dir(write("gap/"+hash+".1", ca))
	wrong := filepath.Dir(write("wrong/deadbeef.0", ca))
	plain := filepath.Dir(write("plain/ca.pem", ca))
	names := []string{"SSL_CA_CERT_FILE", "SSL_CA_CERT_PATH", "SSL_NO_VERIFY_PEER", "SSL_NO_VERIFY_HOSTNAME"}
	for _, tc := range []struct {
		env  string
		want bool
	}{
		{"", false},
		{"SSL_CA_CERT_FILE=" + good, true},
		{"SSL_CA_CERT_FILE=" + bad, false},
		{"SSL_CA_CERT_FILE=" + dir + "/none", false},
		{"SSL_CA_CERT_FILE=", false},
		{"SSL_CA_CERT_PATH=" + hashed, true},
		{"SSL_CA_CERT_PATH=" + plain + ":" + hashed, true},
		{"SSL_CA_CERT_PATH=" + plain, false},
		{"SSL_CA_CERT_PATH=" + second, true},
		{"SSL_CA_CERT_PATH=" + unusable, true},
		{"SSL_CA_CERT_PATH=" + gap, false},
		{"SSL_CA_CERT_PATH=" + wrong, false},
		{"SSL_CA_CERT_FILE=" + good + "|SSL_CA_CERT_PATH=" + plain, true},
		{"SSL_CA_CERT_FILE=" + bad + "|SSL_CA_CERT_PATH=" + hashed, false},
		{"SSL_NO_VERIFY_PEER=1|SSL_NO_VERIFY_HOSTNAME=1", false},
	} {
		for _, name := range names {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
		for _, kv := range strings.Split(tc.env, "|") {
			if name, value, ok := strings.Cut(kv, "="); ok {
				os.Setenv(name, value)
			}
		}
		resp, err := newHTTPClient().Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		if (err == nil) != tc.want {
			t.Errorf("%q: %v, want accepted %v", tc.env, err, tc.want)
		}
		// Another name than the certificate's is refused all the same.
		if _, err := newHTTPClient().Get(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)); err == nil {
			t.Errorf("%q: accepted for localhost", tc.env)
		}
	}
}

// SSL_CLIENT_CERT_FILE is the certificate a server that asks for one
// gets, its key in SSL_CLIENT_KEY_FILE or in the same file. One that
// cannot be read stops the connection.
func TestFetchClientCert(t *testing.T) {
	needLoopback(t)
	var got []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "client"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	dir := t.TempDir()
	file := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ca := file("ca", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	cert, keyFile := file("cert", certPEM), file("key", keyPEM)
	both := file("both", append(certPEM, keyPEM...))

	get := func() error {
		resp, err := newHTTPClient().Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	t.Setenv("SSL_CA_CERT_FILE", ca)
	if get() == nil {
		t.Error("no certificate: accepted")
	}
	t.Setenv("SSL_CLIENT_CERT_FILE", both)
	if err := get(); err != nil {
		t.Errorf("certificate and key in one file: %v", err)
	}
	refused := func(what, want string) {
		t.Helper()
		if err := get(); err == nil || !strings.Contains(err.Error(), want+": ") {
			t.Errorf("%s: %v, want %q", what, err, want)
		}
	}
	t.Setenv("SSL_CLIENT_CERT_FILE", dir+"/none")
	refused("no such certificate", "could not load client certificate "+dir+"/none")
	t.Setenv("SSL_CLIENT_CERT_FILE", cert)
	refused("a certificate without its key", "could not load client key "+cert)
	t.Setenv("SSL_CLIENT_KEY_FILE", dir+"/none")
	refused("no such key", "could not load client key "+dir+"/none")
	t.Setenv("SSL_CLIENT_KEY_FILE", keyFile)
	if err := get(); err != nil {
		t.Errorf("certificate and key: %v", err)
	}
	if !slices.Equal(got, []string{"client", "client"}) {
		t.Errorf("the server got the certificates of %q", got)
	}
}

// selfSigned is the DER of a certificate of that name.
func selfSigned(t *testing.T, name string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// The progress is told by whole buffers of 4096 bytes, however small
// the pieces are in which the server sends the file; and a body that
// ends too early is an error, with a length or in chunks.
func TestFetchProgressBuffers(t *testing.T) {
	needLoopback(t)
	for _, c := range []struct {
		name         string
		chunked, cut bool
	}{{"length", false, false}, {"chunked", true, false}, {"length, cut", false, true}, {"chunked, cut", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Last-Modified", fetchMtime.Format(http.TimeFormat))
				if !c.chunked {
					w.Header().Set("Content-Length", "5000")
				}
				for i := 0; i < 5000; i += 500 {
					if c.cut && i == 4500 {
						panic(http.ErrAbortHandler)
					}
					w.Write(fetchContent[:500])
					w.(http.Flusher).Flush()
					time.Sleep(2 * time.Millisecond)
				}
			}))
			defer srv.Close()
			var got []int64
			h := &Handle{FetchCb: func(d FetchCbData) {
				if d.Update {
					got = append(got, d.FileDloaded)
				}
			}}
			rv, err := h.FetchFileDest(srv.URL+"/f", filepath.Join(t.TempDir(), "f"))
			want := []int64{4096, 5000}
			if c.cut {
				want[1] = 4500
			}
			if !slices.Equal(got, want) {
				t.Errorf("updates at %v, want %v", got, want)
			}
			if ok := rv == FetchDone && err == nil; ok == c.cut {
				t.Errorf("rv %d, err %v", rv, err)
			}
		})
	}
}

// What goes wrong with the file a transfer is written to is not
// libfetch's: it has no text for it, and the code is the errno.
func TestFetchOutputErrors(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "isdir.part", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "taken"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1000000000, 0)
	if err := os.Chtimes(filepath.Join(dir, "taken"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "longer.part"), []byte("more than the content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		errno syscall.Errno
	}{
		{filepath.Join(dir, "missing", "out"), syscall.ENOENT},
		{filepath.Join(dir, "isdir"), syscall.EISDIR},
		{filepath.Join(dir, "src", "out"), syscall.ENOTDIR},
		{filepath.Join(dir, "taken"), syscall.EISDIR},
		{filepath.Join(dir, strings.Repeat("n", 300)), syscall.ENAMETOOLONG},
		{filepath.Join(dir, "longer"), syscall.EIO},
	} {
		rv, err := (&Handle{}).FetchFileDest("file://"+src, tc.name)
		if rv != FetchFailed {
			t.Errorf("%s: rv %d", tc.name, rv)
			continue
		}
		if got := FetchErrorString(err); got != "(null)" {
			t.Errorf("%s: libfetch's text is %q, want (null)", tc.name, got)
		}
		if got, want := fetchFailureString(err), Strerror(tc.errno); got != want {
			t.Errorf("%s: the library says %q, want %q", tc.name, got, want)
		}
		if got := libfetchCode(err); got != int(tc.errno) {
			t.Errorf("%s: code %d, want %d", tc.name, got, int(tc.errno))
		}
	}
	// The .part that was too long is started again, as upstream leaves it.
	if st, err := os.Stat(filepath.Join(dir, "longer.part")); err != nil || st.Size() != 0 {
		t.Errorf("longer.part: %v, %v", st, err)
	}
	// Of an empty file nothing is missing.
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, nil, 0o644)
	os.WriteFile(filepath.Join(dir, "blank.part"), []byte("left behind\n"), 0o644)
	if rv, err := (&Handle{}).FetchFileDest("file://"+empty, filepath.Join(dir, "blank")); rv != FetchDone {
		t.Errorf("empty source over a .part: rv %d, %v", rv, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "blank")); err != nil || st.Size() != 0 {
		t.Errorf("empty source over a .part: %v, %v", st, err)
	}
	// The source is libfetch's: its text and its category stay.
	_, err := (&Handle{}).FetchFileDest("file://"+filepath.Join(dir, "none"), filepath.Join(dir, "out"))
	if got := FetchErrorString(err); got != "No such file or directory" {
		t.Errorf("missing source: %q", got)
	}
	if got := libfetchCode(err); got != fetchErrUnavail {
		t.Errorf("missing source: code %d", got)
	}
}

// A URL that ends in a slash, or an empty -o, leaves no name to write
// to. Upstream makes the transfer, to ".part", and leaves that there;
// here nobody is asked and nothing is written. What is wrong with the
// URL is still said first.
func TestFetchEmptyName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	t.Chdir(work)
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		io.WriteString(w, "inside")
	}))
	defer srv.Close()
	for uri, want := range map[string]string{
		"file://" + src:       "invalid argument",
		srv.URL + "/":         "invalid argument",
		"http://127.0.0.1:1/": "invalid argument",
		"file:x/":             "Malformed URL",
		"foo://bar/":          "Invalid URL scheme",
		// No host, or one that is no name: nobody could be asked.
		"http://":       "No address record",
		"http:///":      "No address record",
		"https://":      "No address record",
		"https:///x":    "No address record",
		"http://:80/":   "No address record",
		"http://@/":     "No address record",
		"http://u:p@/":  "No address record",
		"http://[]/":    "No address record",
		"http://[/":     "No address record",
		"http://a@b@c/": "No address record",
		"http://a@@b/":  "No address record",
		"http://a b/":   "No address record",
		"http://%41/":   "No address record",
		"http://?q":     "No address record",
		"http://:x/":    "Invalid server port",
		// A scheme of libfetch without its "//".
		"http:":       "Malformed URL",
		"http:/":      "Malformed URL",
		"https:/x":    "Malformed URL",
		"http:\\\\h/": "Malformed URL",
		"ftp:x":       "Malformed URL",
		"socks5:x":    "Malformed URL",
		"ftp://h/":    "Invalid URL scheme",
		"Http:x":      "Invalid URL scheme",
		"foo:":        "Invalid URL scheme",
	} {
		rv, err := (&Handle{}).FetchFileDest(uri, "")
		if rv != FetchFailed {
			t.Errorf("%s: rv %d", uri, rv)
		}
		if got := FetchErrorString(err); got != want {
			t.Errorf("%s: %q, want %q", uri, got, want)
		}
	}
	// With a name to write to the scheme is read the same way.
	for uri, want := range map[string]string{
		"http:":    "Malformed URL",
		"http:/x":  "Malformed URL",
		"https:x":  "Malformed URL",
		"ftp:x":    "Malformed URL",
		"socks5:":  "Malformed URL",
		"Http:x":   "Invalid URL scheme",
		"foo:x":    "Invalid URL scheme",
		"ftp://h/": "Invalid URL scheme",
	} {
		_, err := (&Handle{}).FetchFileDest(uri, "out")
		if got := FetchErrorString(err); got != want {
			t.Errorf("%s to a file: %q, want %q", uri, got, want)
		}
	}
	if asked != 0 {
		t.Errorf("the server was asked %d times", asked)
	}
	if left, _ := os.ReadDir(work); len(left) != 0 {
		t.Errorf("left in the directory: %v", left)
	}
}

// The server is asked for the document as libfetch writes it: all that
// follows the host, with what fetch_urlpath_safe() does not know as
// %xx in small letters, and a "%" as it came.
func TestFetchRequestLine(t *testing.T) {
	// Not net/http's server, which answers a document it cannot read
	// before anybody sees it.
	var mu sync.Mutex
	var line, host string
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(c)
			mu.Lock()
			first, _ := r.ReadString('\n')
			if f := strings.Fields(first); len(f) == 3 {
				line = f[1]
			}
			for {
				h, err := r.ReadString('\n')
				if err != nil || h == "\r\n" {
					break
				}
				if v, ok := strings.CutPrefix(h, "Host: "); ok {
					host = strings.TrimSpace(v)
				}
			}
			mu.Unlock()
			io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			c.Close()
		}
	}()
	addr := ln.Addr().String()
	_, port, _ := strings.Cut(addr, ":")
	for _, tc := range []struct{ rest, line, host string }{
		{addr + "/x#frag", "/x%23frag", addr},
		{addr + "/a?b#c?d", "/a?b%23c?d", addr},
		{addr + "/sp ace?b c", "/sp%20ace?b%20c", addr},
		{addr + "/a%41b/%2F%2e", "/a%41b/%2F%2e", addr},
		{addr + "/\xc3\xbc\"<>\\^`{|}[]", "/%c3%bc%22%3c%3e%5c%5e%60%7b%7c%7d%5b%5d", addr},
		{addr + "/a'b(c)*!$&+,=~;@:", "/a'b(c)*!$&+,=~;@:", addr},
		{addr + "/a%zz", "/a%zz", addr},
		{addr + "/a%?q%", "/a%?q%", addr},
		{addr + "/a?", "/a?", addr},
		{addr + "//d//e", "//d//e", addr},
		{addr, "/", addr},
		{"[127.0.0.1]:" + port + "/x", "/x", addr},
		{"127.0.0.1:0" + port + "/x", "/x", addr},
		{"LocalHost:" + port + "/x", "/x", "LocalHost:" + port},
	} {
		mu.Lock()
		line, host = "", ""
		mu.Unlock()
		(&Handle{}).FetchFileDest("http://"+tc.rest, filepath.Join(t.TempDir(), "f"))
		mu.Lock()
		if line != tc.line || host != tc.host {
			t.Errorf("%s: asked %q for %q, want %q for %q", tc.rest, host, line, tc.host, tc.line)
		}
		mu.Unlock()
	}
	// What libfetch does not take for a host and a port.
	for uri, want := range map[string]string{
		"http://":                  "No address record",
		"https://":                 "No address record",
		"http:///x":                "No address record",
		"http://:1/x":              "No address record",
		"http://u:p@:1/x":          "No address record",
		"http://a b/x":             "No address record",
		"http://[]:1/x":            "No address record",
		"http://127.0.0.1:1x/x":    "Invalid server port",
		"http://127.0.0.1:1?q":     "Invalid server port",
		"http://[::1/x":            "Invalid server port",
		"http://127.0.0.1:/x":      "Connection refused", // port 80, where nobody listens for the tests
		"http://127.0.0.1:65537/x": "Connection refused", // port 1
	} {
		_, err := (&Handle{}).FetchFileDest(uri, filepath.Join(t.TempDir(), "f"))
		if got := FetchErrorString(err); got != want {
			t.Errorf("%s: %q, want %q", uri, got, want)
		}
	}
}

// A host that is no name and no address is not asked for, not even of
// a proxy, which would be given it as it stands: libfetch asks, and
// net/http writes an empty Host for it.
func TestFetchHostNamed(t *testing.T) {
	asked := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		io.WriteString(w, "data")
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	for _, host := range []string{"a@b@c.test", "good.test\\.evil.test", "good.test#.evil.test", "good.test ", "go od.test", "good.test\t", "*.example.org", "a.*.example.org", "good%2etest", "[a@b]"} {
		rv, err := (&Handle{}).FetchFileDest("http://"+host+"/f", filepath.Join(t.TempDir(), "f"))
		if rv != FetchFailed || FetchErrorString(err) != "No address record" {
			t.Errorf("%q: rv %d, %q; want No address record", host, rv, FetchErrorString(err))
		}
	}
	if asked != 0 {
		t.Errorf("the proxy was asked %d times", asked)
	}
	for _, host := range []string{"good.test", "a_b.test", "GOOD.test", "127.1", "[fe80::1%lo]", "caf\xc3\xa9.test"} {
		asked = 0
		(&Handle{}).FetchFileDest("http://"+host+"/f", filepath.Join(t.TempDir(), "f"))
		if asked != 1 {
			t.Errorf("%q: the proxy was asked %d times, want once", host, asked)
		}
	}
}

func TestFetchHostDoc(t *testing.T) {
	for _, tc := range []struct {
		rest, host string
		port       int
		doc        string
	}{
		{"host", "host", 0, "/"},
		{"host/", "host", 0, "/"},
		{"host:8080", "host", 8080, "/"},
		{"host:/x", "host", 0, "/x"},
		{"host:0080/x y", "host", 80, "/x%20y"},
		{"[::1]:8080/x", "::1", 8080, "/x"},
		{"[::1]", "::1", 0, "/"},
		{"[::1]x/y", "[", 0, "/y"}, // the brackets are no address: up to the first ":"
		{"host?q", "host?q", 0, "/"},
		{"host#f/x", "host#f", 0, "/x"},
		{strings.Repeat("h", 300) + "/x", strings.Repeat("h", 255), 0, "/x"},
		{"", "", 0, "/"},
	} {
		host, port, doc, err := fetchHostDoc(tc.rest)
		if tc.rest == "[::1]x/y" {
			// ":" ends the host and what follows is no port.
			if err != errInvalidPort {
				t.Errorf("%s: %v", tc.rest, err)
			}
			continue
		}
		if err != nil || host != tc.host || port != tc.port || doc != tc.doc {
			t.Errorf("%s: %q, %d, %q, %v", tc.rest, host, port, doc, err)
		}
	}
}

// What is wrong with the URL is said before what is wrong with the
// file: fetchParseURL() comes first.
func TestFetchURLBeforeFile(t *testing.T) {
	// A name that stat(2) refuses.
	out := filepath.Join(t.TempDir(), strings.Repeat("n", 300))
	for uri, want := range map[string]string{
		"file://localhost/etc/hostname": "Malformed URL",
		"file:/etc/hostname":            "Malformed URL",
		"http://127.0.0.1:1x/f":         "Invalid server port",
		"foo://bar/f":                   "Invalid URL scheme",
		// A URL to read: the file is next, and nobody is connected to.
		"http://127.0.0.1:1/f": "(null)",
		"http:///f":            "(null)",
		"file:///etc/hostname": "(null)",
	} {
		_, err := (&Handle{}).FetchFileDest(uri, out)
		if got := FetchErrorString(err); got != want {
			t.Errorf("%s: %q, want %q", uri, got, want)
		}
	}
}

// A URL without a host is asked of nobody, a proxy included: there is
// no host the proxy could ask.
func TestFetchNoHostThroughProxy(t *testing.T) {
	var mu sync.Mutex
	asked := []string{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.RequestURI)
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	work := t.TempDir()
	t.Chdir(work)
	for _, uri := range []string{"http://", "http:///x", "http://:80/x", "http://:/x", "http://@/x", "http://u:p@/x", "https:///x", "https://:8080/x"} {
		for _, name := range []string{"f", ""} {
			_, err := (&Handle{}).FetchFileDest(uri, name)
			if got := FetchErrorString(err); got != "No address record" {
				t.Errorf("%s to %q: %q, want %q", uri, name, got, "No address record")
			}
		}
	}
	// One with a host is the proxy's to answer.
	_, err := (&Handle{}).FetchFileDest("http://host.invalid/x", "f")
	if got := FetchErrorString(err); got != "Not Found" {
		t.Errorf("with a host: %q, want the proxy's answer", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "GET http://host.invalid/x" {
		t.Errorf("the proxy was asked: %q", asked)
	}
	if left, _ := os.ReadDir(work); len(left) != 0 {
		t.Errorf("left in the directory: %v", left)
	}
}

// A path without "file:" before it is not a quoted one: "%41" in it is
// those three characters.
func TestFetchBarePath(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a%41b"), []byte("percent\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "aAb"), []byte("letter\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "x#y"), []byte("hash\n"), 0o644)
	for uri, want := range map[string]string{
		dir + "/a%41b":             "percent\n",
		"file://" + dir + "/a%41b": "letter\n",
		dir + "/a%41b?q":           "percent\n",
		dir + "/x#y":               "hash\n",
		"file://" + dir + "/x#y":   "hash\n",
		"file://" + dir + "/x%23y": "hash\n",
	} {
		out := filepath.Join(t.TempDir(), "out")
		rv, err := (&Handle{}).FetchFileDest(uri, out)
		if b, _ := os.ReadFile(out); rv != FetchDone || string(b) != want {
			t.Errorf("%s: rv %d, %v, %q, want %q", uri, rv, err, b, want)
		}
	}
	if _, err := (&Handle{}).FetchFileDest(dir+"/x%23y", filepath.Join(t.TempDir(), "out")); FetchErrorString(err) != "No such file or directory" {
		t.Errorf("x%%23y as a bare path: %v", err)
	}
}

// A status is called what lib/fetch/http.errors calls it, and is of
// the category it has there: one that is not in that list is unknown.
func TestFetchStatusText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		w.WriteHeader(code)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		status int
		text   string
		code   int
	}{
		{302, "Moved Temporarily", 8},  // no Location: nowhere to go
		{308, "Permanent Redirect", 8}, // no Location either
		{306, "Unknown HTTP error", 17},
		{403, "Forbidden", 2},
		{404, "Not Found", 16},
		{408, "Request Time-out", 15},
		{414, "Request-URI Too Large", 11},
		{418, "Unknown HTTP error", 17},
		{429, "Unknown HTTP error", 17},
		{451, "Unknown HTTP error", 17},
		{504, "Gateway Time-out", 15},
		{505, "HTTP Version not supported", 11},
		{507, "Unknown HTTP error", 17},
		{203, "Non-Authoritative Information", 6},
		{204, "(null)", 10},
	} {
		_, err := (&Handle{}).FetchFileDest(srv.URL+"/"+strconv.Itoa(tc.status), filepath.Join(t.TempDir(), "f"))
		if got := FetchErrorString(err); got != tc.text {
			t.Errorf("%d: %q, want %q", tc.status, got, tc.text)
		}
		if got := libfetchCode(err); got != tc.code {
			t.Errorf("%d: category %d, want %d", tc.status, got, tc.code)
		}
	}
}

// An answer that is no error and gives no file has no text of
// libfetch: "(null)" for xbps-fetch, and for the library, which then
// asks strerror(3) with an errno nothing has set, "Success".
func TestFetchFailureStringNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", filepath.Join(t.TempDir(), "f"))
	if rv != FetchFailed {
		t.Fatalf("rv %d, %v", rv, err)
	}
	if got := FetchErrorString(err); got != "(null)" {
		t.Errorf("FetchErrorString: %q, want (null)", got)
	}
	if got := fetchFailureString(err); got != "Success" {
		t.Errorf("fetchFailureString: %q, want Success", got)
	}
}

// A redirection is followed as http_request() of libfetch follows one:
// five requests at the most, with the Range of the first request and
// with no Referer that nobody asked for. Three things are better than
// there: 308 is followed, a relative Location is, and the
// If-Modified-Since of the first request goes along.
func TestFetchRedirect(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		line := r.Host + " " + r.RequestURI
		for _, h := range []string{"Range", "If-Modified-Since", "Referer", "Authorization"} {
			if v := r.Header.Get(h); v != "" {
				line += " " + h
			}
		}
		got = append(got, strings.ReplaceAll(line, r.Host, "H"))
		mu.Unlock()
		code, where, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/to/"), "/")
		switch n, err := strconv.Atoi(code); {
		case strings.HasPrefix(r.URL.RawQuery, "stop"):
			io.WriteString(w, "0123456789")
		case strings.HasPrefix(r.URL.Path, "/to/") && err == nil:
			if where, _ = url.PathUnescape(where); where != "" {
				w.Header().Set("Location", where)
			}
			w.WriteHeader(n)
		case r.URL.Path == "/empty":
			w.Header().Set("Location", "")
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/blank":
			w.Header().Set("Location", "  ")
			w.WriteHeader(http.StatusMovedPermanently)
		case strings.HasPrefix(r.URL.Path, "/loop"):
			w.Header().Set("Location", r.URL.Path+"x")
			w.WriteHeader(http.StatusFound)
		default:
			w.Header().Set("Last-Modified", "Tue, 14 Nov 2023 22:13:20 GMT")
			io.WriteString(w, "0123456789")
		}
	}))
	defer srv.Close()
	withUser := strings.Replace(srv.URL, "://", "://me:mine@", 1)
	q := url.PathEscape
	for _, tc := range []struct {
		url, why string
		want     []string
	}{
		{srv.URL + "/to/302/" + q("/file"), "", []string{"H /to/302/%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/301/" + q(srv.URL+"/file"), "", []string{"H /to/301/http:%2F%2FH%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/303/" + q("/x#frag"), "", []string{"H /to/303/%2Fx%23frag Range If-Modified-Since", "H /x Range If-Modified-Since"}},
		// What a server or a CDN sends: a colon that is of no scheme, a
		// scheme in capitals, a blank.
		{srv.URL + "/to/302/" + q("x?stop&t=12:30"), "", []string{"H /to/302/x%3Fstop&t=12:30 Range If-Modified-Since", "H /to/302/x?stop&t=12:30 Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("../sub/a:b"), "", []string{"H /to/302/..%2Fsub%2Fa:b Range If-Modified-Since", "H /to/sub/a:b Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("../a:b"), "", []string{"H /to/302/..%2Fa:b Range If-Modified-Since", "H /to/a:b Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q(strings.Replace(srv.URL, "http", "HTTP", 1)+"/file"), "", []string{"H /to/302/HTTP:%2F%2FH%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q(strings.Replace(srv.URL, "http", "Http", 1)+"/file#frag"), "", []string{"H /to/302/Http:%2F%2FH%2Ffile%23frag Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("/a b"), "", []string{"H /to/302/%2Fa%20b Range If-Modified-Since", "H /a%20b Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("/\u00fc\tx"), "", []string{"H /to/302/%2F%C3%BC%09x Range If-Modified-Since", "H /%C3%BC%09x Range If-Modified-Since"}},
		// The host of a Location is not quoted: this one is no address
		// with a zone.
		{srv.URL + "/to/302/" + q("//[::1\xc3]/x"), "No address record", []string{"H /to/302/%2F%2F%5B::1%C3%5D%2Fx Range If-Modified-Since"}},
		// A no-break space before it is a byte of it, and makes it a path.
		{srv.URL + "/to/302/" + q("\u00a0//other.invalid/stop?stop"), "", []string{"H /to/302/%C2%A0%2F%2Fother.invalid%2Fstop%3Fstop Range If-Modified-Since", "H /to/302/%C2%A0//other.invalid/stop?stop Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("../d/\u00fc?stop=\u00e9"), "", []string{"H /to/302/..%2Fd%2F%C3%BC%3Fstop=%C3%A9 Range If-Modified-Since", "H /to/d/%C3%BC?stop=%C3%A9 Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("./a:b?stop"), "", []string{"H /to/302/.%2Fa:b%3Fstop Range If-Modified-Since", "H /to/302/a:b?stop Range If-Modified-Since"}},
		// No scheme and no path either: a first part with a colon.
		{srv.URL + "/to/302/" + q("1x:/y"), "Invalid URL scheme", []string{"H /to/302/1x:%2Fy Range If-Modified-Since"}},
		{srv.URL + "/to/305/" + q("/file"), "", []string{"H /to/305/%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/307/" + q("/file"), "", []string{"H /to/307/%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		// Not libfetch's: 308, and a Location that is relative.
		{srv.URL + "/to/308/" + q("/file"), "", []string{"H /to/308/%2Ffile Range If-Modified-Since", "H /file Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("../file"), "", []string{"H /to/302/..%2Ffile Range If-Modified-Since", "H /to/file Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("sub/f?stop"), "", []string{"H /to/302/sub%2Ff%3Fstop Range If-Modified-Since", "H /to/302/sub/f?stop Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("a%20b/c?stop#frag"), "", []string{"H /to/302/a%2520b%2Fc%3Fstop%23frag Range If-Modified-Since", "H /to/302/a%20b/c?stop Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("?stop"), "", []string{"H /to/302/%3Fstop Range If-Modified-Since", "H /to/302/%3Fstop?stop Range If-Modified-Since"}},
		// One that leads to itself is asked five times, as any other.
		{srv.URL + "/to/302/file", "Moved Temporarily", []string{"H /to/302/file Range If-Modified-Since", "H /to/302/file Range If-Modified-Since", "H /to/302/file Range If-Modified-Since", "H /to/302/file Range If-Modified-Since", "H /to/302/file Range If-Modified-Since"}},
		{srv.URL + "/to/300/" + q("/file"), "Multiple Choices", []string{"H /to/300/%2Ffile Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("http:/file"), "Malformed URL", []string{"H /to/302/http:%2Ffile Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("ftp://127.0.0.1/file"), "Invalid URL scheme", []string{"H /to/302/ftp:%2F%2F127.0.0.1%2Ffile Range If-Modified-Since"}},
		{srv.URL + "/to/302/" + q("file:///etc/hostname"), "No address record", []string{"H /to/302/file:%2F%2F%2Fetc%2Fhostname Range If-Modified-Since"}},
		{srv.URL + "/to/302/", "Moved Temporarily", []string{"H /to/302/ Range If-Modified-Since"}},
		// A Location with nothing in it: asked once.
		{srv.URL + "/empty", "Moved Temporarily", []string{"H /empty Range If-Modified-Since"}},
		{srv.URL + "/blank", "Moved Permanently", []string{"H /blank Range If-Modified-Since"}},
		{srv.URL + "/loop", "Moved Temporarily", []string{"H /loop Range If-Modified-Since", "H /loopx Range If-Modified-Since", "H /loopxx Range If-Modified-Since", "H /loopxxx Range If-Modified-Since", "H /loopxxxx Range If-Modified-Since"}},
		// The user of the URL goes where the server sends, on its host.
		{withUser + "/to/302/" + q("/file"), "", []string{"H /to/302/%2Ffile Range If-Modified-Since Authorization", "H /file Range If-Modified-Since Authorization"}},
	} {
		mu.Lock()
		got = nil
		mu.Unlock()
		dest := filepath.Join(t.TempDir(), "f")
		os.WriteFile(dest, []byte("old"), 0o644)
		old := time.Unix(1600000000, 0)
		os.Chtimes(dest, old, old)
		os.WriteFile(dest+".part", []byte("01234"), 0o644)
		rv, err := (&Handle{}).FetchFileDest(tc.url, dest)
		if tc.why == "" && rv != FetchDone {
			t.Errorf("%s: rv %d, %v", tc.url, rv, err)
		}
		if tc.why != "" && (rv != FetchFailed || FetchErrorString(err) != tc.why) {
			t.Errorf("%s: rv %d, %q, want %q", tc.url, rv, FetchErrorString(err), tc.why)
		}
		mu.Lock()
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: the server got\n\t%q, want\n\t%q", tc.url, got, tc.want)
		}
		mu.Unlock()
	}
}

// The user and the password of an https URL do not go in clear text
// because its server redirects to http, on the same host or not.
func TestFetchRedirectNoClearCredentials(t *testing.T) {
	var mu sync.Mutex
	var got []string
	seen := func(r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen(r) }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen(r)
		switch r.URL.Path {
		case "/clear":
			w.Header().Set("Location", plain.URL+"/file")
			w.WriteHeader(http.StatusFound)
		case "/stay":
			w.Header().Set("Location", "/file")
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer secure.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CA_CERT_FILE", ca)
	t.Setenv("SSL_CA_CERT_PATH", dir)
	old := httpClient
	httpClient = sync.OnceValue(newHTTPClient)
	defer func() { httpClient = old }()
	withUser := strings.Replace(secure.URL, "://", "://me:mine@", 1)
	for from, want := range map[string][]string{
		"/clear": {"/clear Basic bWU6bWluZQ==", "/file "},
		"/stay":  {"/stay Basic bWU6bWluZQ==", "/file Basic bWU6bWluZQ=="},
	} {
		mu.Lock()
		got = nil
		mu.Unlock()
		if rv, err := (&Handle{}).FetchFileDest(withUser+from, filepath.Join(dir, "f")); rv == FetchFailed {
			t.Errorf("%s: %v", from, err)
		}
		mu.Lock()
		if !slices.Equal(got, want) {
			t.Errorf("%s: the servers got %q, want %q", from, got, want)
		}
		mu.Unlock()
	}
}

// The host of a Location is the name the server wrote, and is not
// quoted as its path is: a proxy is asked for that host. And it is the
// host a reader sees, what stands before the first "/" or "?": nothing
// after that, and no backslash, makes another one of it.
func TestFetchRedirectHost(t *testing.T) {
	var mu sync.Mutex
	var got []string
	where := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			w.Header()["Location"] = []string{where}
			w.WriteHeader(http.StatusFound)
			return
		}
		mu.Lock()
		line := r.Host + " " + r.RequestURI[strings.Index(r.RequestURI[8:], "/")+8:]
		if r.Header.Get("Authorization") != "" {
			line += " Authorization"
		}
		got = append(got, line)
		mu.Unlock()
		io.WriteString(w, "data")
	}))
	defer srv.Close()
	t.Setenv("HTTP_PROXY", srv.URL)
	t.Setenv("NO_PROXY", "")
	for _, c := range []struct{ where, want, why string }{
		{"http://caf\u00e9.invalid/\u00fc x", "xn--caf-dma.invalid /%C3%BC%20x", ""},
		{"//caf\u00e9.invalid/\u00fc x", "xn--caf-dma.invalid /%C3%BC%20x", ""},
		// A "?" ends the host.
		{"http://first.invalid?@evil.invalid/x", "first.invalid /?@evil.invalid/x Authorization", ""},
		{"HTTP://other.invalid?a@b/c", "other.invalid /?a@b/c", ""},
		{"http://other.invalid?x=1", "other.invalid /?x=1", ""},
		{"//other.invalid?x=1", "other.invalid /?x=1", ""},
		{"//first.invalid?@evil.invalid/x", "first.invalid /?@evil.invalid/x Authorization", ""},
		// A backslash names no host, with a user before it or not.
		{"//first.invalid\\@evil.invalid/x", "", "No address record"},
		{"//first.invalid:80\\@evil.invalid/x", "", "No address record"},
		{"http://first.invalid\\@evil.invalid/x", "", "No address record"},
		{"http://evil.invalid\\.first.invalid/x", "", "No address record"},
		// No host at all.
		{"///other.invalid/b", "", "No address record"},
		// A user that could not be written so.
		{"//u\tv@evil.invalid/x", "", "Malformed URL"},
		{"//u:p\xe9@evil.invalid/x", "", "Malformed URL"},
		{"http://u v@evil.invalid/x", "", "Malformed URL"},
		// One that could goes to its host, and that of the first URL does not.
		{"//you:yours@other.invalid/x", "other.invalid /x Authorization", ""},
	} {
		where = c.where
		mu.Lock()
		got = nil
		mu.Unlock()
		rv, err := (&Handle{}).FetchFileDest("http://me:mine@first.invalid/start", filepath.Join(t.TempDir(), "f"))
		mu.Lock()
		switch {
		case c.why != "" && (rv != FetchFailed || FetchErrorString(err) != c.why || len(got) != 0):
			t.Errorf("%q: rv %d, %q, asked for %q; want %q and nobody asked", c.where, rv, FetchErrorString(err), got, c.why)
		case c.why == "" && (rv != FetchDone || !slices.Equal(got, []string{c.want})):
			t.Errorf("%q: rv %d, %v; asked for %q, want %q", c.where, rv, err, got, c.want)
		}
		mu.Unlock()
	}
}

// A file that has not changed is not transferred again because the
// server redirects to it: the If-Modified-Since of the first request
// goes to where the file is, which libfetch forgets.
func TestFetchRedirectUnchanged(t *testing.T) {
	served := 0
	when := time.Unix(1700000000, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			w.Header().Set("Location", "/file")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.Header.Get("If-Modified-Since") == "" {
			served++
		}
		http.ServeContent(w, r, "file", when, strings.NewReader("0123456789"))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	for i, want := range []int{FetchDone, FetchUnchanged} {
		rv, err := (&Handle{}).FetchFileDest(srv.URL+"/moved", dest)
		if rv != want || err != nil {
			t.Errorf("fetch %d: rv %d, %v; want %d", i+1, rv, err, want)
		}
	}
	if served != 1 {
		t.Errorf("the file was transferred %d times, want once", served)
	}
}

// The user and the password of a URL do not go to another host than
// the one they were written for, wherever that one redirects to.
func TestFetchRedirectKeepsCredentials(t *testing.T) {
	var mu sync.Mutex
	var got []string
	var other string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Host+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		switch r.URL.Path {
		case "/away":
			w.Header().Set("Location", other+"/file")
			w.WriteHeader(http.StatusFound)
		case "/away2":
			// The host of another URL, and no path of this one.
			w.Header().Set("Location", strings.TrimPrefix(other, "http:")+"/file")
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	other = "http://localhost:" + port
	for _, from := range []string{"/away", "/away2"} {
		mu.Lock()
		got = nil
		mu.Unlock()
		(&Handle{}).FetchFileDest("http://me:mine@127.0.0.1:"+port+from, filepath.Join(t.TempDir(), "f"))
		mu.Lock()
		want := []string{"127.0.0.1:" + port + from + " Basic bWU6bWluZQ==", "localhost:" + port + "/file "}
		if !slices.Equal(got, want) {
			t.Errorf("the servers got %q, want %q", got, want)
		}
		mu.Unlock()
	}
}

// A transfer that ends before all of it came is no error of libfetch:
// it has no text for it, and the library says EIO.
func TestFetchCutTransfer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		switch r.URL.Path {
		case "/short":
			buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 40\r\n\r\n0123456789")
		case "/chunk":
			buf.WriteString("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\na\r\n0123456789\r\n14\r\n0123")
		case "/length":
			buf.WriteString("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\na\r\n0123456789\r\nzz\r\n")
		}
		buf.Flush()
	}))
	defer srv.Close()
	for _, path := range []string{"/short", "/chunk", "/length"} {
		dest := filepath.Join(t.TempDir(), "f")
		rv, err := (&Handle{}).FetchFileDest(srv.URL+path, dest)
		if rv != FetchFailed {
			t.Errorf("%s: rv %d", path, rv)
			continue
		}
		if got := FetchErrorString(err); got != "(null)" {
			t.Errorf("%s: libfetch's text is %q, want (null)", path, got)
		}
		if got := fetchFailureString(err); got != "Input/output error" {
			t.Errorf("%s: the library says %q", path, got)
		}
		if got := libfetchCode(err); got != int(syscall.EIO) {
			t.Errorf("%s: code %d, want %d", path, got, int(syscall.EIO))
		}
		if b, _ := os.ReadFile(dest + ".part"); string(b) != "0123456789" && string(b) != "01234567890123" {
			t.Errorf("%s: .part has %q", path, b)
		}
	}
}

// The time of the file is the one http_parse_mtime() reads in
// Last-Modified, or the one of the two other forms HTTP has for a
// date.
func TestFetchLastModified(t *testing.T) {
	const at = 1700000000
	// Where a struct timespec has 32 bits for the seconds, the last
	// second it has.
	far := int64(13597020800)
	if unsafe.Sizeof(syscall.Timespec{}.Sec) == 4 {
		far = math.MaxInt32
	}
	for _, c := range []struct {
		headers []string
		want    int64
	}{
		{[]string{"Tue, 14 Nov 2023 22:13:20 GMT"}, at},
		{[]string{"Tue, 14 Nov 2023 22:13:20 UTC"}, at},
		// The two other forms of HTTP, which libfetch does not read.
		{[]string{"Tuesday, 14-Nov-23 22:13:20 GMT"}, at},
		{[]string{"Tue Nov 14 22:13:20 2023"}, at},
		{[]string{"Tue Nov  4 02:03:04 2023"}, 1699063384},
		{[]string{"Tuesday, 14-Nov-23 22:13:20 PST"}, 0},
		// strptime(3): any case, long names, blanks or none, a day
		// of the week that is another one, and what follows GMT.
		{[]string{"tuesday,14 november 2023 22:13:20GMTxyz"}, at},
		{[]string{"Mon,   4 Nov 2023 2:3:4 \tGMT"}, 1699063384},
		{[]string{"Tue, 14 Nov 2023 22: 13:20 GMT"}, at},
		{[]string{"Tue, 14 Nov 2023 22:13:20 gmt"}, 0},
		{[]string{"Tue, 14 Nov 2023 22:13:20 +0000"}, 0},
		{[]string{"14 Nov 2023 22:13:20 GMT"}, 0},
		{[]string{"Tue , 14 Nov 2023 22:13:20 GMT"}, 0},
		{[]string{"Tue, 14 Nov 2023 24:13:20 GMT"}, 0},
		{[]string{"Tue, 32 Nov 2023 22:13:20 GMT"}, 0},
		// timegm(3) carries the day there is none of.
		{[]string{"Tue, 31 Feb 2023 22:13:20 GMT"}, 1677881600},
		{[]string{"Tue, 14 Nov 2023 22:13:61 GMT"}, at + 41},
		// A year os.Chtimes() has no number for.
		{[]string{"Tue, 14 Nov 2400 22:13:20 GMT"}, far},
		{[]string{"Wed, 31 Dec 1969 23:59:59 GMT"}, -1},
		// Of several, the last one that is read.
		{[]string{"Tue, 14 Nov 2023 22:13:20 GMT", "Wed, 15 Nov 2023 22:13:20 GMT"}, at + 86400},
		{[]string{"Tue, 14 Nov 2023 22:13:20 GMT", "junk"}, at},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, h := range c.headers {
				w.Header().Add("Last-Modified", h)
			}
			io.WriteString(w, "data")
		}))
		dest := filepath.Join(t.TempDir(), "f")
		rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", dest)
		srv.Close()
		if rv != FetchDone || err != nil {
			t.Errorf("%q: rv %d, %v", c.headers, rv, err)
			continue
		}
		st, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.ModTime().Unix(); got != c.want {
			t.Errorf("%q: the file is of %d, want %d", c.headers, got, c.want)
		}
	}
}

// A time that the seconds of a struct timespec do not hold is the
// nearest one they hold, and not what is left when bits are cut off:
// 2400 would be 1992 on a machine of 32 bits.
func TestClampSeconds(t *testing.T) {
	for _, c := range []struct{ sec, want32 int64 }{
		{0, 0}, {1700000000, 1700000000}, {-1, -1},
		{math.MaxInt32, math.MaxInt32}, {math.MaxInt32 + 1, math.MaxInt32},
		{13597020800, math.MaxInt32}, {math.MinInt32, math.MinInt32}, {-13597020800, math.MinInt32},
	} {
		if got := int64(clampSeconds(int32(0), c.sec)); got != c.want32 {
			t.Errorf("%d in 32 bits: %d, want %d", c.sec, got, c.want32)
		}
		if got := clampSeconds(int64(0), c.sec); got != c.sec {
			t.Errorf("%d in 64 bits: %d", c.sec, got)
		}
	}
}

// What a server sends after the body it announced is left unread, and
// nothing is said of it: the transport of Go would write a line with
// the log package, to the standard error of the tool.
func TestFetchMoreThanAnnounced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 20\r\n\r\n012345678901234567890123456789")
		buf.Flush()
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()
	var said bytes.Buffer
	var mu sync.Mutex
	was := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return said.Write(p)
	}))
	defer log.SetOutput(was)
	// The client is made anew, as a tool makes it when it starts.
	old := httpClient
	httpClient = sync.OnceValue(newHTTPClient)
	defer func() { httpClient = old }()

	dest := filepath.Join(t.TempDir(), "f")
	if rv, err := (&Handle{}).FetchFileDest(srv.URL+"/f", dest); rv != FetchDone || err != nil {
		t.Fatalf("rv %d, %v", rv, err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "01234567890123456789" {
		t.Errorf("the file has %q", b)
	}
	time.Sleep(400 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if said.Len() != 0 {
		t.Errorf("written with the log package: %q", said.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// The host of HTTP_PROXY is the one fetchParseURL() finds: what
// follows the first "@", a second one included, and none at all is no
// name of this machine.
func TestFetchProxyHost(t *testing.T) {
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		io.WriteString(w, "data")
	}))
	defer proxy.Close()
	at := strings.TrimPrefix(proxy.URL, "http://")
	_, port, _ := net.SplitHostPort(at)
	for _, c := range []struct {
		proxy string
		asked int32
		want  string
	}{
		{"http://" + at, 1, ""},
		{"http://u:p@" + at, 1, ""},
		{"http://u:p@x@" + at, 0, "No address record"},
		{"http://x@y@" + at, 0, "No address record"},
		{"http://", 0, "No address record"},
		{"http://:" + port, 0, "No address record"},
		{"http://u:p@:" + port, 0, "No address record"},
	} {
		t.Setenv("HTTP_PROXY", c.proxy)
		t.Setenv("NO_PROXY", "")
		asked.Store(0)
		dest := filepath.Join(t.TempDir(), "f")
		_, err := (&Handle{}).FetchFileDest("http://host.invalid/f", dest)
		if got := asked.Load(); got != c.asked {
			t.Errorf("HTTP_PROXY=%s: the proxy was asked %d times, want %d", c.proxy, got, c.asked)
		}
		got := ""
		if err != nil {
			got = FetchErrorString(err)
		}
		if got != c.want {
			t.Errorf("HTTP_PROXY=%s: %q, want %q", c.proxy, got, c.want)
		}
	}
}

// The CONNECT a proxy gets for an https URL says who asks no more
// than libfetch does: no User-Agent, not the one of the Go library and
// not the one of HTTP_USER_AGENT.
func TestFetchConnectHeaders(t *testing.T) {
	var got http.Header
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			got = r.Header.Clone()
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	for _, agent := range []string{"", "mine/1"} {
		if agent != "" {
			t.Setenv("HTTP_USER_AGENT", agent)
		}
		got = nil
		(&Handle{}).FetchFileDest("https://h.invalid/f", filepath.Join(t.TempDir(), "f"))
		if got == nil {
			t.Fatal("no CONNECT")
		}
		if ua, ok := got["User-Agent"]; ok {
			t.Errorf("HTTP_USER_AGENT=%q: the CONNECT has User-Agent %q", agent, ua)
		}
	}
}

// A connection the server resets before it answers is libfetch's
// "Connection reset by peer", an aborted transfer, and not the text of
// the Go library.
func TestFetchConnectionReset(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 4096)
			c.Read(buf)
			c.(*net.TCPConn).SetLinger(0)
			c.Close()
		}
	}()
	_, err = (&Handle{}).FetchFileDest("http://"+ln.Addr().String()+"/f", filepath.Join(t.TempDir(), "f"))
	if got := FetchErrorString(err); got != "Connection reset by peer" {
		t.Errorf("libfetch's text is %q", got)
	}
	if got := libfetchCode(err); got != fetchErrAbort {
		t.Errorf("code %d, want %d", got, fetchErrAbort)
	}
}
