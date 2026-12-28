package xbps

import (
	"net"
	"net/http"
	"strings"
	"testing"
)

type fakeServer struct {
	status []int
	where  []string
	asked  []*http.Request
}

func (s *fakeServer) RoundTrip(req *http.Request) (*http.Response, error) {
	i := len(s.asked)
	s.asked = append(s.asked, req)
	res := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}
	if i < len(s.where) && s.status[i] != 0 {
		res.StatusCode = s.status[i]
		res.Header.Set("Location", s.where[i])
	}
	return res, nil
}

// hostNamedBy is the host a reader sees in a Location, as RFC 3986
// splits a reference: none when it is one of the host that was asked.
func hostNamedBy(where string) (string, bool) {
	where = strings.Trim(where, " \t")
	where, _, _ = strings.Cut(where, "#")
	if _, rest, colon := fetchCutScheme(where); colon {
		where = rest
	}
	if !strings.HasPrefix(where, "//") {
		return "", false
	}
	host := where[2:]
	if i := strings.IndexAny(host, "/?"); i >= 0 {
		host = host[:i]
	}
	host = host[strings.LastIndexByte(host, '@')+1:]
	if end := strings.IndexByte(host, ']'); strings.HasPrefix(host, "[") && end > 0 &&
		(end+1 == len(host) || host[end+1] == ':') {
		host = host[1:end]
	} else {
		host, _, _ = strings.Cut(host, ":")
	}
	return host[:min(len(host), fetchHostMax)], true
}

// FuzzRedirect: what a server writes as Location. The host asked next
// is the one a reader sees there, and the password of the URL goes to
// no other host, unless that URL names it, and not from https to http.
func FuzzRedirect(f *testing.F) {
	f.Add(true, "//other/p", "/q", "r?s", uint16(0))
	f.Add(false, "http://a@b@c:81/x", "//[::1]:8/", "https://start.example/y", uint16(1))
	f.Add(true, "http://start.example/p", "https://start.example/p", "x", uint16(2))
	f.Add(true, "//evil?@start.example/", "//start.example@evil", `https:\\evil`, uint16(3))
	f.Add(false, "HTTPS://START.EXAMPLE:443", "//u:p@other", "../..//x:y", uint16(4))
	saved := httpClient
	f.Cleanup(func() { httpClient = saved })
	const secret = "Sup3rS3cret"
	f.Fuzz(func(t *testing.T, tls bool, a, b, c string, codes uint16) {
		where := []string{a, b, c}
		for _, w := range where {
			if strings.ContainsAny(w, "\r\n\x00") || strings.Contains(w, secret) || len(w) > 600 {
				return
			}
		}
		t.Setenv("HTTP_PROXY", "")
		t.Setenv("NO_PROXY", "")
		t.Setenv("HTTP_AUTH", "")
		all := []int{301, 302, 303, 307, 308, 305}
		s := &fakeServer{where: where, status: make([]int, 3)}
		for i := range s.status {
			s.status[i] = all[int(codes>>(3*i))%len(all)]
		}
		client := &http.Client{Transport: s}
		httpClient = func() *http.Client { return client }
		scheme := "http"
		if tls {
			scheme = "https"
		}
		req, err := fetchRequest(scheme + "://user:" + secret + "@start.example/repo/x")
		if err != nil {
			t.Fatal(err)
		}
		want := req.Header.Get("Authorization")
		if resp, err := fetchDo(req); err == nil {
			resp.Body.Close()
		}
		host := "start.example"
		for i, r := range s.asked {
			if i > 0 {
				if named, ok := hostNamedBy(where[i-1]); ok {
					host = named
				}
			}
			if got := r.URL.Hostname(); !strings.EqualFold(got, host) {
				t.Fatalf("Location %q: asked %q, not %q", where[:i], got, host)
			}
			h := r.Host
			if n, _, err := net.SplitHostPort(h); err == nil {
				h = n
			} else {
				h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
			}
			if !strings.EqualFold(h, r.URL.Hostname()) {
				t.Fatalf("Location %q: connects to %q and asks for %q", where[:i], r.URL.Hostname(), r.Host)
			}
			if r.Header.Get("Authorization") == want {
				if !strings.EqualFold(r.URL.Hostname(), "start.example") {
					t.Fatalf("Location %q: the password goes to %q", where[:i], r.URL.Host)
				}
				if tls && r.URL.Scheme != "https" {
					t.Fatalf("Location %q: the password goes in clear text", where[:i])
				}
			}
			if i > 0 {
				// A path that starts with "//" is asked for with the
				// whole URL, whose host is as it was written.
				line := strings.Replace(r.URL.RequestURI(), "//"+r.Host, "//", 1)
				for _, c := range []byte(line) {
					if c <= ' ' || c >= 0x7f {
						t.Fatalf("Location %q: the request line has %q", where[:i], line)
					}
				}
			}
		}
	})
}
