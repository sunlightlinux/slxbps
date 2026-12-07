package xbps

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"os"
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
// Two cases differ from upstream, both listed in doc/divergences.md: a
// server that answers a Range request with the whole file, and a ranged
// answer of unknown total size. Upstream writes a file that is not the
// remote one; here the first restarts the file and the second is an
// error.
func (h *Handle) FetchFileDestSHA256(uri, filename string, digest *[sha256.Size]byte) (int, error) {
	if filename == "" {
		return FetchFailed, syscall.EINVAL
	}
	if !strings.HasPrefix(uri, "http://") && !strings.HasPrefix(uri, "https://") {
		return FetchFailed, syscall.EPROTONOSUPPORT
	}
	tempfile := filename + ".part"

	// Resume a transfer?
	var offset int64
	restart := false
	if st, err := os.Stat(tempfile); err == nil {
		offset = st.Size()
		restart = offset > 0
	} else if !errors.Is(err, os.ErrNotExist) {
		return FetchFailed, err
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
		return FetchFailed, err
	}

	req, err := http.NewRequest(http.MethodGet, uri, nil)
	if err != nil {
		return FetchFailed, fmt.Errorf("%w: %v", syscall.EINVAL, err)
	}
	req.Header.Set("User-Agent", "xbps/"+UpstreamVersion+" ("+Revision+")")
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	if refetch {
		req.Header.Set("If-Modified-Since", since.UTC().Format(http.TimeFormat))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return FetchFailed, fmt.Errorf("%w: %w", syscall.EIO, err)
	}
	defer resp.Body.Close()

	// What the answer covers: the body starts at bodyOffset of a file
	// of size bytes (-1 when the server does not say).
	var bodyOffset, size int64 = 0, -1
	body := io.Reader(resp.Body)
	switch resp.StatusCode {
	case http.StatusOK:
		size = resp.ContentLength
	case http.StatusPartialContent:
		first, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || first != offset {
			return FetchFailed, fmt.Errorf("%w: unusable Content-Range %q", syscall.EPROTO, resp.Header.Get("Content-Range"))
		}
		bodyOffset, size = first, total
	case http.StatusNotModified:
		return FetchUnchanged, nil
	case http.StatusRequestedRangeNotSatisfiable:
		// We asked for the bytes after the end: the .part is the whole
		// file, if the server says the file is that long.
		_, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || total != offset {
			return FetchFailed, &FetchError{resp.StatusCode}
		}
		bodyOffset, size, body = offset, total, strings.NewReader("")
	default:
		return FetchFailed, &FetchError{resp.StatusCode}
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
		return FetchFailed, err
	}
	defer f.Close()

	var sum hash.Hash
	if digest != nil {
		sum = sha256.New()
	}
	if restart {
		if sum != nil {
			if _, err := io.Copy(sum, f); err != nil {
				return FetchFailed, fmt.Errorf("%w: reading %s: %v", syscall.EIO, tempfile, err)
			}
		}
		if _, err := f.Seek(0, io.SeekEnd); err != nil {
			return FetchFailed, err
		}
	}

	h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: bodyOffset, Name: filename, Start: true})
	var dloaded int64
	buf := make([]byte, 4096)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if sum != nil {
				sum.Write(buf[:n])
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return FetchFailed, err
			}
			dloaded += int64(n)
			h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: bodyOffset + dloaded, Name: filename, Update: true})
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return FetchFailed, fmt.Errorf("%w: fetching %s: %v", syscall.EIO, filename, rerr)
		}
	}
	if size > 0 && dloaded+bodyOffset != size {
		return FetchFailed, fmt.Errorf("%w: file %s is truncated", syscall.EIO, filename)
	}
	h.fetchCb(FetchCbData{FileSize: size, FileOffset: bodyOffset, FileDloaded: dloaded, Name: filename, End: true})

	// The remote time on the local file, for the next conditional
	// request. No Last-Modified is the epoch, as upstream.
	mtime := time.Unix(0, 0)
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		mtime = t
	}
	if err := f.Sync(); err != nil {
		return FetchFailed, err
	}
	if err := f.Close(); err != nil {
		return FetchFailed, err
	}
	if err := os.Chtimes(tempfile, mtime, mtime); err != nil {
		return FetchFailed, err
	}
	if err := os.Rename(tempfile, filename); err != nil {
		return FetchFailed, err
	}
	if digest != nil {
		sum.Sum(digest[:0])
	}
	return FetchDone, nil
}

func (h *Handle) fetchCb(d FetchCbData) {
	if h.FetchCb != nil {
		h.FetchCb(d)
	}
}

// FetchError is a refusal by the server.
type FetchError struct{ Status int }

func (e *FetchError) Error() string {
	if t := http.StatusText(e.Status); t != "" {
		return t
	}
	return "HTTP status " + strconv.Itoa(e.Status)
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

// FetchErrorString is xbps_fetch_error_string() for an error of
// FetchFileDest: the text libfetch has for it.
func FetchErrorString(err error) string {
	var fe *FetchError
	var dns *net.DNSError
	var errno syscall.Errno
	switch {
	case err == nil:
		return "(null)"
	case errors.As(err, &fe):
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
	// Go's text, without the wrapping errno.
	s := err.Error()
	if _, rest, ok := strings.Cut(s, ": "); ok {
		return rest
	}
	return s
}
