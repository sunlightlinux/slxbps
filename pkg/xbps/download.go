package xbps

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// FetchCbData is struct xbps_fetch_cb_data: what a progress callback is
// told. Exactly one of Start, Update and End is set on each call.
type FetchCbData struct {
	FileSize    int64 // total size of the remote file, -1 when unknown
	FileOffset  int64 // where this transfer started in the file
	FileDloaded int64 // bytes of the file present so far
	Name        string
	Start       bool
	Update      bool
	End         bool
}

// Results of FetchFileDest, as upstream's return value.
const (
	FetchUnchanged = 0 // the local file is as new as the remote one
	FetchDone      = 1 // downloaded and moved into place
	FetchFailed    = -1
)

// FetchFileDest is xbps_fetch_file_dest(): see FetchFileDestSHA256.
func (h *Handle) FetchFileDest(uri, filename string) (int, error) {
	return h.FetchFileDestSHA256(uri, filename, nil)
}

// FetchFileDestSHA256 is xbps_fetch_file_dest_sha256(): download uri to
// filename.
//
// The data goes to "<filename>.part" and is renamed over filename only
// when the transfer is complete, so filename is never a partial file. A
// .part left by an interrupted run is resumed with a Range request. If
// filename exists, the request is conditional on its modification time
// and the result is FetchUnchanged when the server has nothing newer.
// On success the file gets the server's Last-Modified time, which is
// what makes that comparison work next time.
//
// With digest non-nil it receives the SHA-256 of the whole file, the
// resumed part included, computed from the bytes written.
//
// A file: URL is copied the same way, from the file it names.
//
// Two cases differ from upstream, both listed in doc/divergences.md: a
// server that answers a Range request with the whole file, and a ranged
// answer of unknown total size. Upstream writes a file that is not the
// remote one; here the first restarts the file and the second is an
// error.
func (h *Handle) FetchFileDestSHA256(uri, filename string, digest *[sha256.Size]byte) (int, error) {
	isFile := strings.HasPrefix(uri, "file:") || strings.HasPrefix(uri, "/")
	if !isFile && !strings.HasPrefix(uri, "http://") && !strings.HasPrefix(uri, "https://") {
		// A scheme fetchParseURL() knows, without the "//" it wants
		// after it, is a URL it cannot read; any other is not one of
		// its schemes.
		for _, scheme := range []string{"http:", "https:", "ftp:", "socks5:"} {
			if strings.HasPrefix(uri, scheme) && !strings.HasPrefix(uri[len(scheme):], "//") {
				return FetchFailed, errMalformedURL
			}
		}
		return FetchFailed, syscall.EPROTONOSUPPORT
	}
	// The URL is read before the file is looked for, and what is wrong
	// with it is what is said. That it has no host, or one that is no
	// name, is found later, by who is to connect to it; with no name
	// to write to nobody is to connect, and it is said here.
	if rest, ok := strings.CutPrefix(uri, "file:"); ok && !strings.HasPrefix(rest, "///") {
		return FetchFailed, errMalformedURL
	} else if !isFile {
		if _, err := fetchRequest(uri); err != nil {
			if !errors.As(err, new(*net.DNSError)) {
				return FetchFailed, fmt.Errorf("%w: %w", syscall.EINVAL, err)
			}
			if filename == "" {
				return FetchFailed, err
			}
		}
	}
	// No name to write to: a URL that ends in a slash, or -o ''.
	// Upstream makes the transfer all the same, to a file named
	// ".part" in the current directory, which it leaves there when
	// that cannot get the empty name. Nothing is asked for here and
	// nothing is left (doc/divergences.md).
	if filename == "" {
		return FetchFailed, errNoName
	}
	tempfile := filename + ".part"

	// Resume a transfer?
	var offset int64
	restart := false
	if st, err := os.Stat(tempfile); err == nil {
		offset = st.Size()
		restart = offset > 0
	} else if !errors.Is(err, os.ErrNotExist) {
		return FetchFailed, &outputError{err}
	}
	// Refetch a file we have?
	var localSize int64 = offset
	var since time.Time
	refetch := false
	if st, err := os.Stat(filename); err == nil {
		refetch = true
		since = st.ModTime()
		if !restart {
			localSize = st.Size()
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return FetchFailed, &outputError{err}
	}

	// What the answer covers: the body starts at bodyOffset of a file
	// of size bytes (-1 when the server does not say), last changed at
	// mtime.
	var (
		body       io.Reader
		bodyOffset int64
		size       int64 = -1
		atime      time.Time
		mtime      = time.Unix(0, 0) // no Last-Modified is the epoch, as upstream
		err        error
	)
	if isFile {
		src, st, err := openFileURL(uri)
		if err != nil {
			return FetchFailed, err
		}
		defer src.Close()
		// To the second, as libfetch compares them.
		mtime = time.Unix(st.ModTime().Unix(), 0)
		atime = time.Unix(fileAtime(st), 0)
		// A copy of the epoch is not asked about, as libfetch's
		// file.c has it (last_modified > 0).
		if refetch && since.Unix() > 0 && since.Unix() >= mtime.Unix() {
			return FetchUnchanged, nil
		}
		if _, err := src.Seek(offset, io.SeekStart); err != nil {
			return FetchFailed, err
		}
		body, bodyOffset, size = src, offset, st.Size()
	} else {
		var resp *http.Response
		resp, body, bodyOffset, size, err = h.httpGet(uri, offset, refetch, since)
		if resp != nil {
			defer resp.Body.Close()
		}
		var fe *FetchError
		if errors.As(err, &fe) && httpError(fe.Status).cat == fetchErrOK {
			return FetchFailed, &noTextError{err}
		}
		if err != nil {
			return FetchFailed, err
		}
		if body == nil {
			return FetchUnchanged, nil
		}
		for _, v := range resp.Header.Values("Last-Modified") {
			if t, ok := fetchParseMtime(v); ok {
				mtime = t
			}
		}
		atime = mtime
	}

	if size == -1 {
		Dbgf("Remote file size is unknown, resume not possible...\n")
		restart = false
	} else if localSize > size {
		Dbgf("Local file %s is greater than remote, removing local file and refetching...\n", filename)
		os.Remove(tempfile)
		restart = false
	}
	if restart && bodyOffset == 0 {
		// The server ignored the Range header and sent the whole file.
		Dbgf("%s: server sent the whole file, restarting\n", filename)
		restart = false
	}
	if !restart && bodyOffset != 0 && isFile && size == 0 {
		// A .part of an empty file: it is started again, and nothing
		// is all there is to copy.
		bodyOffset = 0
	}
	if !restart && bodyOffset != 0 && isFile {
		// A .part longer than the file it is a copy of. Upstream starts
		// the .part again and reads the file from where the old one
		// ended, which is past its end: nothing comes, and what it has
		// then is not the size the file has.
		f, err := os.OpenFile(tempfile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return FetchFailed, &outputError{err}
		}
		f.Close()
		return FetchFailed, &outputError{fmt.Errorf("%w: file %s is truncated", syscall.EIO, filename)}
	}
	if !restart && bodyOffset != 0 {
		// A tail without the head it belongs to.
		return FetchFailed, fmt.Errorf("%w: partial answer cannot be used", syscall.EIO)
	}

	var f *os.File
	if restart {
		f, err = os.OpenFile(tempfile, os.O_RDWR, 0)
	} else {
		f, err = os.OpenFile(tempfile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	}
	if err != nil {
		return FetchFailed, &outputError{err}
	}
	defer f.Close()

	var sum hash.Hash
	if digest != nil {
		sum = sha256.New()
	}
	if restart {
		if sum != nil {
			if _, err := io.Copy(sum, f); err != nil {
				return FetchFailed, &outputError{fmt.Errorf("%w: reading %s: %v", syscall.EIO, tempfile, err)}
			}
		}
		if _, err := f.Seek(0, io.SeekEnd); err != nil {
			return FetchFailed, &outputError{err}
		}
	}

	h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: bodyOffset, Name: filename, Start: true})
	var dloaded int64
	buf := make([]byte, 4096)
	for {
		// http_readfn() fills the buffer whatever the pieces are in which
		// the data arrives, and the callback is told of whole buffers.
		n, rerr := 0, error(nil)
		for n < len(buf) && rerr == nil {
			var m int
			m, rerr = body.Read(buf[n:])
			n += m
		}
		if n > 0 {
			if sum != nil {
				sum.Write(buf[:n])
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return FetchFailed, &outputError{err}
			}
			dloaded += int64(n)
			h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: bodyOffset + dloaded, Name: filename, Update: true})
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil && isFile {
			return FetchFailed, &fileReadError{rerr}
		}
		if rerr != nil {
			// libfetch records nothing for a read that fails, and
			// download.c makes EIO of it.
			return FetchFailed, &outputError{fmt.Errorf("%w: fetching %s: %v", syscall.EIO, filename, rerr)}
		}
	}
	if size > 0 && dloaded+bodyOffset != size {
		return FetchFailed, &outputError{fmt.Errorf("%w: file %s is truncated", syscall.EIO, filename)}
	}
	h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: dloaded, Name: filename, End: true})

	// The remote time on the local file, for the next conditional
	// request.
	if err := f.Sync(); err != nil {
		return FetchFailed, &outputError{err}
	}
	if err := f.Close(); err != nil {
		return FetchFailed, &outputError{err}
	}
	// In seconds, as futimens(2) is given them there: os.Chtimes()
	// counts nanoseconds, and has no number for a year after 2262.
	if err := syscall.UtimesNano(tempfile, []syscall.Timespec{fetchTimespec(atime), fetchTimespec(mtime)}); err != nil {
		return FetchFailed, &outputError{err}
	}
	// rename(2) itself: os.Rename has an error of its own for a
	// directory in the way.
	if err := syscall.Rename(tempfile, filename); err != nil {
		return FetchFailed, &outputError{err}
	}
	if digest != nil {
		sum.Sum(digest[:0])
	}
	return FetchDone, nil
}

// httpGet asks an HTTP server for uri from offset on, conditionally on
// since when refetch is set. A nil body without an error means the
// server has nothing newer. The caller closes resp.Body.
func (h *Handle) httpGet(uri string, offset int64, refetch bool, since time.Time) (resp *http.Response, body io.Reader, bodyOffset, size int64, err error) {
	req, err := fetchRequest(uri)
	if err != nil {
		return nil, nil, 0, -1, fmt.Errorf("%w: %w", syscall.EINVAL, err)
	}
	setRequestHeaders(req)
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	// libfetch's http.c sends none for a copy of the epoch
	// (last_modified > 0): that copy is fetched whole.
	if refetch && since.Unix() > 0 {
		req.Header.Set("If-Modified-Since", since.UTC().Format(http.TimeFormat))
	}
	resp, err = fetchDo(req)
	if err != nil {
		return nil, nil, 0, -1, fmt.Errorf("%w: %w", syscall.EIO, err)
	}
	size = -1
	body = resp.Body
	switch resp.StatusCode {
	case http.StatusOK:
		size = resp.ContentLength
	case http.StatusPartialContent:
		first, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || first != offset {
			return resp, nil, 0, -1, fmt.Errorf("%w: unusable Content-Range %q", syscall.EPROTO, resp.Header.Get("Content-Range"))
		}
		bodyOffset, size = first, total
	case http.StatusNotModified:
		return resp, nil, 0, -1, nil
	case http.StatusRequestedRangeNotSatisfiable:
		// We asked for the bytes after the end: the .part is the whole
		// file, if the server says the file is that long.
		_, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || total != offset {
			return resp, nil, 0, -1, &FetchError{resp.StatusCode}
		}
		bodyOffset, size, body = offset, total, strings.NewReader("")
	default:
		return resp, nil, 0, -1, &FetchError{resp.StatusCode}
	}
	return resp, body, bodyOffset, size, nil
}

// fetchParseMtime is http_parse_mtime(): the time of a Last-Modified
// header as strptime(3) reads "%a, %d %b %Y %H:%M:%S GMT", or the same
// with UTC; what follows GMT is not looked at. Of several such headers
// the last one that can be read is taken.
//
// The two other forms HTTP has for a date, that of RFC 850 and that of
// asctime(3), are not read there: the file is of 1970 then, and is
// transferred again at every run. A client has to take all three (RFC
// 9110), and they are read here (doc/divergences.md).
func fetchParseMtime(v string) (time.Time, bool) {
	if t, ok := fetchParseMtimeC(v); ok {
		return t, true
	}
	// The zone of the first is GMT and no other: time.Parse() takes
	// any three letters there, for a zone it does not know.
	if t, err := time.Parse(time.RFC850, v); err == nil && strings.HasSuffix(v, " GMT") {
		return t, true
	}
	if t, err := time.Parse(time.ANSIC, v); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// fetchParseMtimeC is the form http_parse_mtime() reads.
func fetchParseMtimeC(v string) (time.Time, bool) {
	p := &strptime{s: v}
	p.name(weekdayNames[:])
	p.lit(",")
	p.blanks()
	day := p.num(2, 1, 31)
	p.blanks()
	mon := p.name(monthNames[:])
	p.blanks()
	year := p.num(4, 0, 9999)
	p.blanks()
	hour := p.num(2, 0, 23)
	p.lit(":")
	min := p.num(2, 0, 59)
	p.lit(":")
	sec := p.num(2, 0, 61)
	p.blanks()
	if p.bad || (!strings.HasPrefix(p.s, "GMT") && !strings.HasPrefix(p.s, "UTC")) {
		return time.Time{}, false
	}
	// timegm(3) carries what is too much, as time.Date() does.
	return time.Date(year, time.Month(mon/2+1), day, hour, min, sec, 0, time.UTC), true
}

// The names strptime(3) takes for %a and %b in the C locale, the long
// one before the short one of each.
var (
	weekdayNames = [...]string{"sunday", "sun", "monday", "mon", "tuesday", "tue", "wednesday", "wed",
		"thursday", "thu", "friday", "fri", "saturday", "sat"}
	monthNames = [...]string{"january", "jan", "february", "feb", "march", "mar", "april", "apr", "may", "may",
		"june", "jun", "july", "jul", "august", "aug", "september", "sep", "october", "oct", "november", "nov",
		"december", "dec"}
)

// strptime reads a string the way strptime(3) of glibc goes through
// its format: a blank in the format is any number of blanks, and a
// number may have blanks before it.
type strptime struct {
	s   string
	bad bool
}

func (p *strptime) blanks() { p.s = strings.TrimLeft(p.s, " \t\n\v\f\r") }

func (p *strptime) lit(c string) {
	if !strings.HasPrefix(p.s, c) {
		p.bad = true
	}
	p.s = strings.TrimPrefix(p.s, c)
}

// name is %a or %b: the index in names of the one the string starts
// with, whatever the case of its letters.
func (p *strptime) name(names []string) int {
	for i, n := range names {
		if len(p.s) >= len(n) && asciiEqualFold(p.s[:len(n)], n) {
			p.s = p.s[len(n):]
			return i
		}
	}
	p.bad = true
	return 0
}

// num is a number of at most that many digits, between lo and hi,
// with blanks before it or none.
func (p *strptime) num(most, lo, hi int) int {
	p.blanks()
	n, i := 0, 0
	for i < most && i < len(p.s) && isdigit(p.s[i]) {
		n = n*10 + int(p.s[i]-'0')
		i++
	}
	if i == 0 || n < lo || n > hi {
		p.bad = true
	}
	p.s = p.s[i:]
	return n
}

// fetchRequest makes the request for an http or https URL with its
// user and password taken as fetchParseURL() of libfetch takes them:
// when an "@" comes before the first "/", what is before it is the
// user, up to a ":", and after that the password, whatever characters
// they have ("?" and "#" too, which net/url would end the host at).
// They are sent as libfetch sends them, as basic authentication, when
// either is not empty.
func fetchRequest(uri string) (*http.Request, error) {
	return fetchRequestFrom(uri, nil)
}

// fetchRequestFrom is fetchRequest() for the URL that the answer to
// first, or to a request that came from first, redirects to.
func fetchRequestFrom(uri string, first *http.Request) (*http.Request, error) {
	user, pwd, rest, ok := fetchUserinfo(uri)
	if !ok {
		return nil, errUserinfoLength
	}
	scheme, rest, _ := strings.Cut(rest, "://")
	host, port, doc, err := fetchHostDoc(rest)
	if err != nil {
		return nil, err
	}
	req, err := fetchRequestOf(scheme, host, port, doc, first)
	if err == nil && (user != "" || pwd != "") {
		req.SetBasicAuth(user, pwd)
	}
	return req, err
}

// fetchRequestOf makes the request for the document doc of host, which
// is written as it is to be sent. A port of 0 is the one of the scheme.
func fetchRequestOf(scheme, host string, port int, doc string, first *http.Request) (*http.Request, error) {
	std := 80
	if scheme == "https" {
		std = 443
	}
	if port == 0 {
		port = std
	}
	if !fetchHostNamed(host) {
		// What getaddrinfo(3) says of it when it is asked.
		return nil, &net.DNSError{Err: "no host is named so", Name: host, IsNotFound: true}
	}
	req, err := http.NewRequest(http.MethodGet, scheme+"://localhost/", nil)
	if err != nil {
		return nil, err
	}
	if first != nil {
		// What fetchProxy() goes by.
		req.Response = &http.Response{Request: first}
	}
	// The name the server is asked by, as http_request() writes it: the
	// port is there when it is not the one of the scheme.
	req.Host = host
	if strings.Contains(host, ":") {
		req.Host = "[" + host + "]"
	}
	if port != std {
		req.Host += ":" + strconv.Itoa(port)
	}
	// getaddrinfo(3) takes of a port number what sixteen bits hold.
	req.URL.Host = net.JoinHostPort(host, strconv.Itoa(port&0xffff))
	proxy, _ := fetchProxy(req)
	if host == "" {
		// To Dial() that is this machine, to getaddrinfo(3) no name.
		// Upstream asks a proxy for it all the same, with an empty
		// Host; nobody is meant by that, and no proxy is asked here
		// (doc/divergences.md).
		return nil, &net.DNSError{Err: "the URL has no host", IsNotFound: true}
	}
	// The document goes out as it is written here: RawPath is for
	// that, and is taken when it is a way to write Path.
	path, query, asked := strings.Cut(doc, "?")
	req.URL.RawQuery, req.URL.ForceQuery = query, asked
	req.URL.Path, req.URL.RawPath = path, path
	if p, err := url.PathUnescape(path); err == nil {
		req.URL.Path = p
	}
	if req.URL.EscapedPath() != path {
		// Not a way to write a path, to net/http: a "%" with no two
		// digits after it, or what a redirection gave and nobody
		// quoted. It goes out all the same, as an opaque URL.
		req.URL.Opaque = path
		if (proxy != nil && scheme == "http") || strings.HasPrefix(path, "//") {
			// A proxy is asked for the whole URL, and net/http does
			// not make that of an opaque one. Nor can an opaque one
			// start with two slashes, which are where a host starts:
			// the server is asked for the whole URL then, which is
			// another way to ask for the same.
			req.URL.Opaque = "//" + req.Host + path
		}
	}
	return req, nil
}

// fetchHostNamed tells whether what fetchHostDoc() took for a host
// can be the name or the address of one. libfetch asks getaddrinfo(3)
// for whatever stands there and writes it into the Host header: a
// second "@" and what is before it, a backslash, a blank, a "#". No
// host is named so; net/http sends an empty Host for such a one, and a
// "*" would be compared with the names of a certificate. They are
// not asked for, by a proxy either (doc/divergences.md), as most of
// them were not before the URL was taken apart as libfetch takes it
// apart; the error is the one of a name nobody has. A "%" is of the zone of
// an IPv6 address only.
func fetchHostNamed(host string) bool {
	for i := 0; i < len(host); i++ {
		switch c := host[i]; {
		case c >= 0x80, c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == ':':
		case c == '%' && strings.Contains(host[:i], ":"):
		default:
			return false
		}
	}
	return true
}

// fetchHostDoc is the rest of fetchParseURL(), for what follows the
// user and the password: the host, up to a "/" or a ":", or between
// brackets; the port, which is digits up to the "/" (0 is none); and
// the document, which is all the rest, "?" and "#" and what follows
// them included, with every character that fetch_urlpath_safe() does
// not know written as %xx. A "%" is left as it is: the URL is taken to
// be quoted already.
func fetchHostDoc(rest string) (host string, port int, doc string, err error) {
	i := 0
	if end := strings.IndexByte(rest, ']'); strings.HasPrefix(rest, "[") && end > 0 &&
		(end+1 == len(rest) || rest[end+1] == '/' || rest[end+1] == ':') {
		host, i = rest[1:end], end+1
	} else {
		for i < len(rest) && rest[i] != '/' && rest[i] != ':' {
			i++
		}
		host = rest[:i]
	}
	if len(host) > fetchHostMax {
		host = host[:fetchHostMax]
	}
	if i < len(rest) && rest[i] == ':' {
		for i++; i < len(rest) && rest[i] != '/'; i++ {
			if !isdigit(rest[i]) {
				return "", 0, "", errInvalidPort
			}
			port = int(int32(port*10 + int(rest[i]-'0')))
		}
	}
	if i == len(rest) {
		return host, port, "/", nil
	}
	const hex = "0123456789abcdef"
	var b strings.Builder
	for _, c := range []byte(rest[i:]) {
		if fetchURLPathSafe(c) {
			b.WriteByte(c)
		} else {
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		}
	}
	return host, port, b.String(), nil
}

// fetchHostMax is URL_HOSTLEN of fetch.h.
const fetchHostMax = 255

// fetchURLPathSafe is fetch_urlpath_safe().
func fetchURLPathSafe(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		strings.IndexByte("$-_.+!*'(),?:@&=/;~%", c) >= 0
}

// requestDocument is the document of a request fetchRequest() made.
func requestDocument(req *http.Request) string {
	doc := req.URL.EscapedPath()
	if req.URL.Opaque != "" {
		doc = strings.TrimPrefix(req.URL.Opaque, "//"+req.Host)
	}
	if req.URL.ForceQuery || req.URL.RawQuery != "" {
		doc += "?" + req.URL.RawQuery
	}
	return doc
}

// fetchTimespec is t in whole seconds for utimensat(2). Where the
// seconds of a struct timespec have 32 bits (386, arm) a time after
// 2038 or before 1901 does not fit: it is the last or the first one
// that does, and never what is left of it when the upper bits are cut
// off, which would be some other day that the next If-Modified-Since
// then names.
func fetchTimespec(t time.Time) syscall.Timespec {
	var ts syscall.Timespec
	ts.Sec = clampSeconds(ts.Sec, t.Unix())
	return ts
}

// clampSeconds is sec as a number of the type of its first argument,
// or the nearest one that type has.
func clampSeconds[T int32 | int64](_ T, sec int64) T {
	if int64(T(sec)) == sec {
		return T(sec)
	}
	if sec < 0 {
		return T(math.MinInt32)
	}
	return T(math.MaxInt32)
}

// fetchMaxRequests is MAX_REDIRECT of http.c: the requests that are
// made for one URL, the first one and those for authorization
// included.
const fetchMaxRequests = 5

// fetchDo is the loop of http_request(): it sends req, sends it once
// more with the credentials of HTTP_AUTH when the answer is 401 (they
// go to whoever asks for them, and to nobody who does not), and
// follows a redirection of 301, 302, 303, 305, 307 or 308 to where
// its Location says. The request that follows has the Range of the
// first one.
//
// Three things of it are not libfetch's, which is the one that is
// wrong there (doc/divergences.md): 308 is followed, where
// http_redirect() does not know it and the transfer fails; a relative
// Location is resolved as RFC 3986 says, where only an absolute path
// or a whole URL with a scheme in small letters is read, and
// "//host/path" is taken for a path; and
// the If-Modified-Since of the first request goes along,
// where it is lost and a file that has not changed is transferred
// again.
//
// The user and the password of the URL go with a redirection that
// stays on the host, and does not leave https for http. Upstream
// sends them to any host it is redirected to, in clear text too
// (doc/divergences.md).
func fetchDo(req *http.Request) (*http.Response, error) {
	first := req
	urlAuth := req.Header.Get("Authorization")
	needAuth, last := false, 0
	for i := 0; i < fetchMaxRequests; i++ {
		if needAuth && urlAuth == "" {
			p := os.Getenv("HTTP_AUTH")
			if p == "" {
				return nil, &FetchError{http.StatusUnauthorized}
			}
			req = req.Clone(req.Context())
			if user, pwd, ok := fetchAuthorize(p); ok {
				req.SetBasicAuth(user, pwd)
			}
		}
		// Not Client.Do(), which reads Location before anybody is
		// asked, and fails on one that net/url cannot read.
		var handshake error
		ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			TLSHandshakeDone: func(_ tls.ConnectionState, err error) { handshake = err },
		})
		resp, err := httpClient().Transport.RoundTrip(req.WithContext(ctx))
		if err != nil && handshake != nil {
			// fetch_ssl() says what it is, and http.c knows no more
			// than that it failed.
			var roots *x509.CertPool
			if t, ok := httpClient().Transport.(*http.Transport); ok && t.TLSClientConfig != nil {
				roots = t.TLSClientConfig.RootCAs
			}
			for _, line := range tlsFailureLines(handshake, req.URL.Hostname(), roots) {
				fmt.Fprintln(fetchStderr, line)
			}
			err = &tlsError{err}
		}
		if err != nil {
			return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: err}
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			if needAuth {
				return resp, nil
			}
			needAuth, last = true, resp.StatusCode
			resp.Body.Close()
			continue
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusUseProxy, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		default:
			return resp, nil
		}
		where, there := resp.Header["Location"]
		resp.Body.Close()
		needAuth, last = false, resp.StatusCode
		// An empty one leads nowhere: as a reference it would be the
		// URL that was asked, five times over.
		// Blanks of ASCII around it are not of it; TrimSpace would
		// take a no-break space off as well, which is a byte of what
		// the server wrote.
		to := ""
		if there {
			to = strings.Trim(where[0], " \t")
		}
		if to == "" {
			break
		}
		next, err := fetchRedirect(req, to, first)
		if err != nil {
			return nil, err
		}
		if next.Header.Get("Authorization") != "" {
			urlAuth = next.Header.Get("Authorization")
		} else if urlAuth != "" && asciiEqualFold(next.URL.Hostname(), req.URL.Hostname()) &&
			!(req.URL.Scheme == "https" && next.URL.Scheme == "http") {
			// Not from https to http: what was written for a
			// connection nobody reads does not go over one that
			// anybody on the way reads.
			next.Header.Set("Authorization", urlAuth)
		} else {
			urlAuth = ""
		}
		req = next
	}
	return nil, &FetchError{last}
}

// fetchRedirect makes the request for where the answer to req
// redirects to, with the headers of first that a request has whatever
// its URL is.
func fetchRedirect(req *http.Request, where string, first *http.Request) (*http.Request, error) {
	var next *http.Request
	var err error
	// What follows a "#" is for whoever shows the document, and a
	// blank or a byte that is not ASCII cannot stand in the line of
	// a request: the one is left out and the others quoted, where
	// libfetch sends all as they came (doc/divergences.md).
	where, _, _ = strings.Cut(where, "#")
	scheme, rest, colon := fetchCutScheme(where)
	if !colon {
		rest = where
	}
	// Not the host, which is no part of that line: it stays as it
	// came, for fetchHostNamed() and for the resolver.
	//
	// Where the host ends is found first, and as RFC 3986 has it for
	// a reference: at the first "/" or "?" ("#" is gone). Only then is
	// an "@" looked for, in what stands before. fetchParseURL(), which
	// reads what somebody wrote, takes "host?@other/x" for a user and
	// the host "other"; a server must not be able to send the user
	// to a host that is not the one a reader sees.
	host := ""
	if strings.HasPrefix(rest, "//") {
		end := 2 + strings.IndexAny(rest[2:]+"/", "/?")
		host, rest = rest[:end], rest[end:]
		// A backslash is a "/" to some readers and to others not: no
		// host is named with one, before an "@" or after.
		// Nor without a name ("///host/b"), which a proxy would be
		// asked for all the same.
		if strings.Contains(host, "\\") || host[strings.LastIndexByte(host, '@')+1:] == "" || host == "//" {
			return nil, &net.DNSError{Err: "no host is named so", Name: host[2:], IsNotFound: true}
		}
		// Nor is a user written with a blank, a control character or
		// a byte that is not ASCII.
		if at := strings.LastIndexByte(host, '@'); at >= 0 && fetchQuoteRaw(host[:at]) != host[:at] {
			return nil, errMalformedURL
		}
		if strings.HasPrefix(rest, "?") {
			rest = "/" + rest
		}
	}
	where = host + fetchQuoteRaw(rest)
	if colon {
		rest = where
		where = scheme + ":" + rest
	}
	switch {
	case strings.HasPrefix(where, "//"):
		// The host of another URL with the scheme of this one, as RFC
		// 3986 has it; to libfetch a path of this host. What is said
		// of another host holds for it: it gets no password.
		next, err = fetchRequestFrom(req.URL.Scheme+":"+where, first)
	case strings.HasPrefix(where, "/"):
		// fetchMakeURL(): the path is not looked at, and goes out as
		// the server wrote it.
		port, _ := strconv.Atoi(req.URL.Port())
		next, err = fetchRequestOf(req.URL.Scheme, req.URL.Hostname(), port, where, first)
	case scheme == "http" || scheme == "https":
		if !strings.HasPrefix(rest, "//") {
			return nil, errMalformedURL
		}
		next, err = fetchRequestFrom(where, first)
	case !colon:
		// A relative one, which fetchParseURL() cannot read and RFC
		// 9110 allows: it is resolved against the URL that was asked.
		ref, perr := url.Parse(where)
		if perr != nil {
			return nil, syscall.EPROTONOSUPPORT
		}
		to := req.URL.ResolveReference(ref)
		doc := to.EscapedPath()
		if to.RawQuery != "" || to.ForceQuery {
			doc += "?" + to.RawQuery
		}
		port, _ := strconv.Atoi(req.URL.Port())
		next, err = fetchRequestOf(req.URL.Scheme, req.URL.Hostname(), port, doc, first)
	case scheme == "file" && !strings.HasPrefix(rest, "///"), (scheme == "ftp" || scheme == "socks5") && !strings.HasPrefix(rest, "//"):
		return nil, errMalformedURL
	case scheme == "file":
		// http_request() goes on with it, and has no host to ask.
		return nil, &net.DNSError{Err: "redirected to a file", IsNotFound: true}
	default:
		// ftp too: upstream goes on as an FTP client there
		// (doc/divergences.md).
		return nil, syscall.EPROTONOSUPPORT
	}
	if err != nil {
		return nil, err
	}
	next = next.WithContext(first.Context())
	auth := next.Header.Get("Authorization")
	for k, v := range first.Header {
		if k != "Authorization" {
			next.Header[k] = v
		}
	}
	// The Referer of HTTP_REFERER=auto is the URL asked for.
	setRequestHeaders(next)
	if auth != "" {
		next.Header.Set("Authorization", auth)
	}
	return next, nil
}

// fetchQuoteRaw writes the bytes of a reference that a URL cannot
// have as they are, a blank, a control character and whatever is not
// ASCII, as "%" and two digits. What is quoted already stays.
func fetchQuoteRaw(ref string) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(ref); i++ {
		if c := ref[i]; c <= ' ' || c >= 0x7f {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// fetchCutScheme takes the scheme off a reference, in small letters:
// a letter and then letters, digits, "+", "-" and ".", up to a colon
// (RFC 3986). A colon after anything else is one of a relative
// reference, of its path ("sub/a:b") or of what is asked in it
// ("x?t=12:30").
func fetchCutScheme(ref string) (scheme, rest string, ok bool) {
	for i := 0; i < len(ref); i++ {
		switch c := ref[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		case i > 0 && c == ':':
			return strings.ToLower(ref[:i]), ref[i+1:], true
		default:
			return "", ref, false
		}
	}
	return "", ref, false
}

// fetchAuthorize is http_authorize(): the user and the password of
// "basic:REALM:USER:PASSWORD", the form of HTTP_AUTH and of
// HTTP_PROXY_AUTH. They are taken as written, the password up to the
// end; the realm is not looked at.
func fetchAuthorize(p string) (user, pwd string, ok bool) {
	scheme, p, _ := strings.Cut(p, ":")
	if !asciiEqualFold(scheme, "basic") {
		return "", "", false
	}
	_, p, _ = strings.Cut(p, ":")
	return strings.Cut(p, ":")
}

// fetchProxy is http_get_proxy(): the proxy of HTTP_PROXY, or of
// http_proxy where that is not set, for http and https URLs both. It
// has to be an "http://" URL, its port 3128 when it names none;
// anything else is no proxy. HTTPS_PROXY is not looked at, and a URL of
// the loopback goes through the proxy like any other: this is not what
// net/http's ProxyFromEnvironment does. A proxy whose URL has no user
// and no password gets those of HTTP_PROXY_AUTH.
func fetchProxy(req *http.Request) (*url.URL, error) {
	// The URL asked for decides, not the ones it is redirected to.
	for req.Response != nil {
		req = req.Response.Request
	}
	if fetchNoProxyMatch(req.URL.Hostname()) {
		return nil, nil
	}
	p, ok := os.LookupEnv("HTTP_PROXY")
	if !ok {
		p = os.Getenv("http_proxy")
	}
	user, pwd, rest, ok := fetchUserinfo(p)
	if !ok || !strings.HasPrefix(rest, "http://") {
		return nil, nil
	}
	// The host is what fetchParseURL() takes for one, a second "@"
	// and what is before it included.
	host, port, _, err := fetchHostDoc(strings.TrimPrefix(rest, "http://"))
	if err != nil {
		return nil, nil
	}
	if host == "" {
		// To Dial() that is this machine, to getaddrinfo(3) no name.
		return nil, &net.DNSError{Err: "the proxy has no host", IsNotFound: true}
	}
	if port == 0 {
		port = 3128
	}
	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port&0xffff))}
	if user != "" || pwd != "" {
		proxy.User = url.UserPassword(user, pwd)
	} else if user, pwd, ok := fetchAuthorize(os.Getenv("HTTP_PROXY_AUTH")); ok {
		proxy.User = url.UserPassword(user, pwd)
	}
	return proxy, nil
}

// fetchNoProxyMatch is fetch_no_proxy_match(): host is not to be asked
// for through the proxy. The words of NO_PROXY, or of no_proxy where
// that is not set, are the ends of such names, whatever character
// comes before; a name does not match itself, only what is longer.
func fetchNoProxyMatch(host string) bool {
	p, ok := os.LookupEnv("NO_PROXY")
	if !ok {
		p = os.Getenv("no_proxy")
	}
	if p == "*" {
		return true
	}
	for _, end := range strings.FieldsFunc(p, func(c rune) bool { return strings.ContainsRune(", \t\n\v\f\r", c) }) {
		if n := len(host) - len(end); n > 0 && asciiEqualFold(host[n:], end) {
			return true
		}
	}
	return false
}

// asciiEqualFold is strcasecmp(3) == 0: only the letters of ASCII have
// two cases.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		return c
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

// fetchTLSConfig has the authorities, the revocation lists and the
// client certificate the environment names, as fetch_ssl_setup_peer_verification() and
// fetch_ssl_setup_client_certificate() take them. The variables that
// turn verification off are not taken: with them set a connection is
// verified as without.
func fetchTLSConfig() *tls.Config {
	cfg := &tls.Config{}
	caFile, hasFile := os.LookupEnv("SSL_CA_CERT_FILE")
	caPath, hasPath := os.LookupEnv("SSL_CA_CERT_PATH")
	if hasFile || hasPath {
		cfg.RootCAs = fetchRootCAs(caFile, hasFile, caPath, hasPath)
	} else if sys, err := systemCertPool(); err == nil {
		// What crypto/tls takes by itself with no RootCAs.
		cfg.RootCAs = sys
	}
	// What is looked at once crypto/x509 has found its chains, in the
	// order of OpenSSL.
	store := fetchTrustStore(caFile, hasFile, caPath, hasPath)
	checks := []func(tls.ConnectionState) error{
		checkServerUsage,
		checkAnyUsage,
		checkKeyLevel,
	}
	if file, ok := os.LookupEnv("SSL_CRL_FILE"); ok {
		crls, err := loadCRLs(file)
		if err != nil {
			err = &tlsSetupError{"Could not load CRL file " + file, err}
		}
		checks = append(checks, func(cs tls.ConnectionState) error {
			if err != nil {
				return err
			}
			return checkRevocation(cs.VerifiedChains, crls, time.Now())
		})
	}
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		chains, err := store.fullChains(cs)
		if err != nil {
			return err
		}
		cs.VerifiedChains = chains
		for _, check := range checks {
			if err := check(cs); err != nil {
				return err
			}
		}
		return nil
	}
	certFile, ok := os.LookupEnv("SSL_CLIENT_CERT_FILE")
	if !ok {
		return cfg
	}
	keyFile, ok := os.LookupEnv("SSL_CLIENT_KEY_FILE")
	if !ok {
		keyFile = certFile
	}
	cert, err := loadClientCert(certFile, keyFile)
	if err != nil {
		// No connection is made without it, asked for or not.
		cfg.VerifyConnection = func(tls.ConnectionState) error { return err }
		return cfg
	}
	// Sent to any server that asks for one, as OpenSSL does; with
	// Certificates only to one that names its issuer.
	cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return &cert, nil
	}
	return cfg
}

// loadClientCert is tls.LoadX509KeyPair() with an error that names the
// file to look at. A key that is not the certificate's is the key's
// fault, as there.
func loadClientCert(certFile, keyFile string) (cert tls.Certificate, err error) {
	certPEM, err := os.ReadFile(certFile)
	if err == nil && !x509.NewCertPool().AppendCertsFromPEM(certPEM) {
		err = errors.New("no certificate in it")
	}
	if err != nil {
		return cert, &tlsSetupError{"Could not load client certificate " + certFile,
			fmt.Errorf("could not load client certificate %s: %w", certFile, err)}
	}
	keyPEM, err := os.ReadFile(keyFile)
	if err == nil {
		cert, err = tls.X509KeyPair(certPEM, keyPEM)
	}
	if err != nil {
		return cert, &tlsSetupError{"Could not load client key " + keyFile,
			fmt.Errorf("could not load client key %s: %w", keyFile, err)}
	}
	return cert, nil
}

// fetchRootCAs is SSL_CTX_load_verify_locations(): the certificates of
// caFile and those of the directories of caPath, which without
// SSL_CA_CERT_PATH is the system's. A file that cannot be used leaves
// nothing trusted, as there.
func fetchRootCAs(caFile string, hasFile bool, caPath string, hasPath bool) *x509.CertPool {
	pool := x509.NewCertPool()
	if !hasPath {
		if sys, err := systemCertPool(); err == nil {
			pool = sys
		}
	}
	if hasFile {
		if b, err := os.ReadFile(caFile); err != nil || !pool.AppendCertsFromPEM(b) {
			return x509.NewCertPool()
		}
	}
	for _, dir := range filepath.SplitList(caPath) {
		for _, c := range readCADir(dir) {
			pool.AddCert(c)
		}
	}
	return pool
}

// fetchUserinfo is the find_user part of fetchParseURL(): the user and
// the password of uri, and uri without them. It is not ok when one of
// the two has more than 256 bytes.
func fetchUserinfo(uri string) (user, pwd, rest string, ok bool) {
	i := strings.Index(uri, "://")
	if i < 0 || (uri[:i] != "http" && uri[:i] != "https") {
		return "", "", uri, true
	}
	body := uri[i+3:]
	at := strings.IndexAny(body, "/@")
	if at < 0 || body[at] != '@' {
		return "", "", uri, true
	}
	user, n := fetchPctdecode(body)
	if len(user) > fetchUserinfoMax {
		return "", "", "", false
	}
	if body[n] == ':' {
		// The password ends at a second ":" as well; what follows it,
		// up to the "@", is dropped, as libfetch drops it.
		pwd, _ = fetchPctdecode(body[n+1:])
		if len(pwd) > fetchUserinfoMax {
			return "", "", "", false
		}
	}
	return user, pwd, uri[:i+3] + body[at+1:], true
}

// fetchUserinfoMax is URL_USERLEN and URL_PWDLEN of fetch.h.
const fetchUserinfoMax = 256

// errUserinfoLength is a user or a password longer than that.
// fetchParseURL() refuses the URL and records no error for it, so
// upstream has no text to show.
var errUserinfoLength = errors.New("user or password too long")

// fetchPctdecode is fetch_pctdecode(): s up to its end, an "@" or a
// ":", with %XX decoded where XX are hexadecimal digits and not 00,
// and how much of s that was.
func fetchPctdecode(s string) (string, int) {
	hex := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c >= 'a' && c <= 'f':
			return int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			return int(c-'A') + 10
		}
		return -1
	}
	var out []byte
	i := 0
	for ; i < len(s) && s[i] != '@' && s[i] != ':'; i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			if d1, d2 := hex(s[i+1]), hex(s[i+2]); d1 >= 0 && d2 >= 0 && (d1 > 0 || d2 > 0) {
				c = byte(d1<<4 | d2)
				i += 2
			}
		}
		out = append(out, c)
	}
	return string(out), i
}

// errNoName is a transfer with no name for the file it is to write.
var errNoName = fmt.Errorf("no name for the file: %w", syscall.EINVAL)

// errMalformedURL is libfetch's URL_MALFORMED.
var errMalformedURL = errors.New("Malformed URL")

// fileReadError is a failure to read a file: source once it is open.
// libfetch records no error for it, so upstream has no text to show.
type fileReadError struct{ err error }

func (e *fileReadError) Error() string { return e.err.Error() }
func (e *fileReadError) Unwrap() error { return syscall.EIO }

// outputError is a failure that upstream's download.c finds itself: on
// the file the transfer is written to, the .part file or the name it
// gets at the end, or in a transfer that ends before all of it came,
// which it makes EIO of. libfetch has recorded nothing then: there is
// no text of its own for them, and the code is the errno.
type outputError struct{ err error }

func (e *outputError) Error() string { return e.err.Error() }
func (e *outputError) Unwrap() error { return e.err }

// openFileURL opens what a file: URL, or a bare absolute path, names,
// as libfetch reads one: "file:" must be followed by three slashes and
// %XX in its path is decoded; in a bare path it is not; and a '?' ends
// either.
func openFileURL(uri string) (*os.File, os.FileInfo, error) {
	doc := uri
	rest, quoted := strings.CutPrefix(uri, "file:")
	if quoted {
		if !strings.HasPrefix(rest, "///") {
			return nil, nil, errMalformedURL
		}
		doc = rest[2:]
	}
	var path []byte
	for i := 0; i < len(doc) && doc[i] != '?'; i++ {
		// A bare path is taken not to be quoted: its "%" is one.
		if quoted && doc[i] == '%' && i+2 < len(doc) && isXdigit(doc[i+1]) && isXdigit(doc[i+2]) {
			v, _ := strconv.ParseUint(doc[i+1:i+3], 16, 8)
			path = append(path, byte(v))
			i += 2
			continue
		}
		path = append(path, doc[i])
	}
	f, err := os.Open(string(path))
	if err != nil {
		return nil, nil, errno(err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, errno(err)
	}
	return f, st, nil
}

func isXdigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// fileAtime is st_atime, in seconds.
func fileAtime(st os.FileInfo) int64 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return int64(sys.Atim.Sec)
	}
	return st.ModTime().Unix()
}

func (h *Handle) fetchCb(d FetchCbData) {
	if h.FetchCb != nil {
		h.FetchCb(d)
	}
}

// FetchError is a refusal by the server.
type FetchError struct{ Status int }

func (e *FetchError) Error() string { return httpError(e.Status).text }

// httpErrors is lib/fetch/http.errors: what libfetch calls a status,
// and the category it puts it in.
var httpErrors = map[int]struct {
	cat  int
	text string
}{
	100: {fetchErrOK, "Continue"},
	101: {fetchErrOK, "Switching Protocols"},
	200: {fetchErrOK, "OK"},
	201: {fetchErrOK, "Created"},
	202: {fetchErrOK, "Accepted"},
	203: {fetchErrInfo, "Non-Authoritative Information"},
	204: {fetchErrOK, "No Content"},
	205: {fetchErrOK, "Reset Content"},
	206: {fetchErrOK, "Partial Content"},
	300: {fetchErrMoved, "Multiple Choices"},
	301: {fetchErrMoved, "Moved Permanently"},
	302: {fetchErrMoved, "Moved Temporarily"},
	303: {fetchErrMoved, "See Other"},
	304: {fetchErrUnchanged, "Not Modified"},
	305: {fetchErrInfo, "Use Proxy"},
	307: {fetchErrMoved, "Temporary Redirect"},
	308: {fetchErrMoved, "Permanent Redirect"},
	400: {fetchErrProto, "Bad Request"},
	401: {fetchErrAuth, "Unauthorized"},
	402: {fetchErrAuth, "Payment Required"},
	403: {fetchErrAuth, "Forbidden"},
	404: {fetchErrUnavail, "Not Found"},
	405: {fetchErrProto, "Method Not Allowed"},
	406: {fetchErrProto, "Not Acceptable"},
	407: {fetchErrAuth, "Proxy Authentication Required"},
	408: {fetchErrTimeout, "Request Time-out"},
	409: {fetchErrExists, "Conflict"},
	410: {fetchErrUnavail, "Gone"},
	411: {fetchErrProto, "Length Required"},
	412: {fetchErrServer, "Precondition Failed"},
	413: {fetchErrProto, "Request Entity Too Large"},
	414: {fetchErrProto, "Request-URI Too Large"},
	415: {fetchErrProto, "Unsupported Media Type"},
	416: {fetchErrUnavail, "Requested Range Not Satisfiable"},
	417: {fetchErrServer, "Expectation Failed"},
	500: {fetchErrServer, "Internal Server Error"},
	501: {fetchErrProto, "Not Implemented"},
	502: {fetchErrServer, "Bad Gateway"},
	503: {fetchErrTemp, "Service Unavailable"},
	504: {fetchErrTimeout, "Gateway Time-out"},
	505: {fetchErrProto, "HTTP Version not supported"},
	999: {fetchErrProto, "Protocol error"},
}

// httpError is fetch_finderr() on that table: a status that is not in
// it is unknown, whatever the server calls it.
func httpError(status int) (e struct {
	cat  int
	text string
}) {
	if e, ok := httpErrors[status]; ok {
		return e
	}
	e.cat, e.text = fetchErrUnknown, "Unknown HTTP error"
	return e
}

// parseContentRange reads "bytes first-last/total" and "bytes */total".
func parseContentRange(v string) (first, total int64, ok bool) {
	v, found := strings.CutPrefix(v, "bytes ")
	if !found {
		return 0, 0, false
	}
	rng, tot, found := strings.Cut(v, "/")
	if !found {
		return 0, 0, false
	}
	total, err := strconv.ParseInt(tot, 10, 64)
	if err != nil || total < 0 {
		return 0, 0, false
	}
	if rng == "*" {
		return 0, total, true
	}
	a, _, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, false
	}
	first, err = strconv.ParseInt(a, 10, 64)
	if err != nil || first < 0 || first > total {
		return 0, 0, false
	}
	return first, total, true
}

// fetchFailureString is what the library says of a failed transfer:
// libfetch's text, or the one of errno where it has none.
func fetchFailureString(err error) string {
	if errors.As(err, new(*outputError)) {
		return Strerror(errno(err))
	}
	if errors.As(err, new(*noTextError)) {
		return Strerror(0)
	}
	return FetchErrorString(err)
}

// noTextError is an answer libfetch has no complaint about and that
// gave no file, 204 for one. It has no text for it, which is "(null)"
// in xbps-fetch; the library says what strerror(3) makes of errno
// then, which nothing has set: "Success", or what an earlier call
// that failed has left there, on another machine
// (doc/divergences.md).
type noTextError struct{ err error }

func (e *noTextError) Error() string { return e.err.Error() }
func (e *noTextError) Unwrap() error { return e.err }

// transportErrno is the errno a request broke with after its
// connection was made: a write or a read that failed, which
// fetch_syserr() of libfetch records as it is ("Connection reset by
// peer"). It is behind the EIO FetchFileDest puts before the error of
// a request.
func transportErrno(err error) (syscall.Errno, bool) {
	var ue *url.Error
	var errno syscall.Errno
	if errors.As(err, &ue) && errors.As(ue.Err, &errno) {
		return errno, true
	}
	return 0, false
}

// FetchErrorString is xbps_fetch_error_string() for an error of
// FetchFileDest: the text libfetch has for it, "(null)" where it has
// none, which is what upstream's xbps-fetch and xbps-uhelper print
// then.
func FetchErrorString(err error) string {
	var fe *FetchError
	var ce *connectError
	var dns *net.DNSError
	var errno syscall.Errno
	switch {
	case err == nil, errors.As(err, new(*fileReadError)), errors.As(err, new(*outputError)), errors.Is(err, errUserinfoLength):
		return "(null)"
	case errors.As(err, new(*tlsError)):
		return Strerror(syscall.EPERM)
	case errors.Is(err, errMalformedURL):
		return errMalformedURL.Error()
	case errors.Is(err, errNoAddress):
		return errNoAddress.Error()
	case errors.Is(err, errInvalidPort):
		return errInvalidPort.Error()
	case errors.As(err, &ce):
		return ce.Error()
	case errors.As(err, &fe):
		// A status libfetch has no complaint about is no error of its
		// own, whatever was made of the answer.
		if httpError(fe.Status).cat == fetchErrOK {
			return "(null)"
		}
		return fe.Error()
	case errors.As(err, &dns):
		return "No address record"
	case errors.Is(err, syscall.EPROTONOSUPPORT):
		return "Invalid URL scheme"
	case errors.Is(err, syscall.ECONNREFUSED):
		return Strerror(syscall.ECONNREFUSED)
	case errors.As(err, &errno) && errno != syscall.EIO && errno != syscall.EINVAL:
		return Strerror(errno)
	}
	if errno, ok := transportErrno(err); ok {
		return Strerror(errno)
	}
	// Go's text, without the wrapping errno.
	s := err.Error()
	if _, rest, ok := strings.Cut(s, ": "); ok {
		return rest
	}
	return s
}
