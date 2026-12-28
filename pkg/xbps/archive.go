package xbps

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/ulikunitz/xz"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Archive reading. Upstream uses libarchive restricted to the tar
// format behind a gzip, bzip2, xz, lz4 or zstd filter (or none); the
// filter is detected from the stream, never from the file name.

// errArchiveClosed is what a read of an archive after its Close gives.
var errArchiveClosed = errors.New("archive is closed")

// Archive is an open tar stream.
type Archive struct {
	tr      *tar.Reader // not embedded: every read goes through closed
	in      *tarInput   // what tr reads from
	closers []io.Closer
	closed  bool
}

// Close releases the decompressor and the underlying file or
// connection. Nothing can be read after it: the decompressor may be
// another archive's by then. A second Close does nothing.
func (a *Archive) Close() error {
	if a.closed {
		return nil
	}
	a.closed = true
	var first error
	for i := len(a.closers) - 1; i >= 0; i-- {
		if err := a.closers[i].Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Next is the next member. A pax global header is not one: libarchive
// reads it as attributes and goes on, where archive/tar hands it over.
func (a *Archive) Next() (*tar.Header, error) {
	if a.closed {
		return nil, errArchiveClosed
	}
	for {
		hdr, err := a.tr.Next()
		if err != nil {
			return nil, a.in.endOfArchive(err)
		}
		if hdr.Typeflag != tar.TypeXGlobalHeader {
			a.in.member(hdr)
			return hdr, nil
		}
	}
}

// Read reads from the member Next returned last. libarchive goes over
// the padding behind the data when it is asked for more than there is,
// so that a member without it ends in an error and not in io.EOF.
func (a *Archive) Read(b []byte) (int, error) {
	if a.closed {
		return 0, errArchiveClosed
	}
	n, err := a.tr.Read(b)
	if err == io.EOF {
		err = a.in.endOfData()
	}
	return n, err
}

type closerFunc func()

func (f closerFunc) Close() error { f(); return nil }

// zstdReaders are the zstd decoders of the archives that were closed.
// One has some 400 kB of buffers, which "xbps-query -Ro" would make
// anew for every package of a repository.
var zstdReaders sync.Pool

// maxZstdWindow is the largest window of a zstd frame that libzstd, and
// with it xbps, takes: ZSTD_WINDOWLOG_LIMIT_DEFAULT, and one byte. The
// decoder holds the content of a frame of one segment against it too.
const maxZstdWindow = 1<<27 + 1

// inputBuffers are the read buffers of the archives that were closed.
var inputBuffers = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 64<<10) }}

// NewArchive wraps r, sniffing the compression filter.
func NewArchive(r io.Reader, closers ...io.Closer) (*Archive, error) {
	a := &Archive{closers: closers}
	br := inputBuffers.Get().(*bufio.Reader)
	br.Reset(r)
	a.closers = append(a.closers, closerFunc(func() {
		if br != nil {
			br.Reset(nil)
			inputBuffers.Put(br)
		}
		br = nil
	}))
	magic, _ := br.Peek(6)
	var src io.Reader = br
	block := 0 // how much libarchive's filter gives at a time
	switch {
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		zr, err := gzip.NewReader(br)
		if err != nil {
			a.Close()
			return nil, err
		}
		a.closers = append(a.closers, zr)
		zr.Multistream(false)
		src, block = &gzipMembers{zr, br}, 64<<10
	case bytes.HasPrefix(magic, []byte("BZh")):
		src, block = newBzip2Streams(br), 64<<10
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}):
		xr, err := xz.NewReader(br)
		if err != nil {
			a.Close()
			return nil, err
		}
		src, block = xr, 64<<10
	case bytes.HasPrefix(magic, []byte{0x04, 0x22, 0x4d, 0x18}):
		src = lz4.NewReader(br)
	case bytes.HasPrefix(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		zr, _ := zstdReaders.Get().(*zstd.Decoder)
		var err error
		if zr == nil {
			zr, err = zstd.NewReader(br, zstd.WithDecoderMaxWindow(maxZstdWindow),
				zstd.WithDecoderConcurrency(1))
		} else {
			err = zr.Reset(br)
		}
		if err != nil {
			a.Close()
			return nil, err
		}
		a.closers = append(a.closers, closerFunc(func() {
			// Once: two archives must not get the same one.
			if zr != nil && zr.Reset(nil) == nil {
				zstdReaders.Put(zr)
			}
			zr = nil
		}))
		src, block = zr, 128<<10
	}
	if block != 0 {
		b := newBlockReader(src, block)
		a.closers = append(a.closers, closerFunc(b.release))
		src = b
	}
	in, err := archiveBid(src)
	if err != nil {
		a.Close()
		return nil, err
	}
	a.in = &tarInput{r: in}
	a.tr = tar.NewReader(a.in)
	return a, nil
}

// httpClient is used for every remote read. The timeout matches
// XBPS_FETCH_TIMEOUT as a bound on the TLS handshake and on waiting for
// response headers; body transfer is not bounded, packages are large.
var httpClient = sync.OnceValue(newHTTPClient)

func newHTTPClient() *http.Client {
	// The transport of Go writes with the log package what it finds
	// odd on a connection it keeps, "Unsolicited response received on
	// idle HTTP channel" when a server sends more than it announced.
	// That would be a line on the standard error of a tool, which
	// writes nothing of its own with that package.
	log.SetOutput(io.Discard)
	return &http.Client{
		Transport: &http.Transport{
			Proxy: fetchProxy,
			// A CONNECT of libfetch has no User-Agent, the one of
			// HTTP_USER_AGENT neither: the transport would give its
			// own, "Go-http-client/1.1", when the header is not there.
			ProxyConnectHeader: http.Header{"User-Agent": {""}},
			// A proxy that refuses a CONNECT is told by its status, as a
			// server is.
			OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
				if resp.StatusCode != http.StatusOK {
					return &FetchError{resp.StatusCode}
				}
				return nil
			},
			DialContext:           fetchDial,
			TLSClientConfig:       fetchTLSConfig(),
			ResponseHeaderTimeout: 30 * time.Second,
			TLSHandshakeTimeout:   30 * time.Second,
			ForceAttemptHTTP2:     true,
			// libfetch asks for no content encoding; the Go transport
			// would ask for gzip and undo it.
			DisableCompression: true,
		},
	}
}

// libfetchVer is _LIBFETCH_VER, the User-Agent of every xbps.
const libfetchVer = "xbps/2.0"

// setRequestHeaders gives req the headers libfetch's http_request()
// sends: mirrors tell xbps from other clients by them, and limit the
// others. HTTP_USER_AGENT replaces the User-Agent, or removes it when
// empty; HTTP_REFERER adds a Referer, "auto" meaning the document
// itself.
func setRequestHeaders(req *http.Request) {
	if p := os.Getenv("HTTP_REFERER"); p != "" {
		if strings.EqualFold(p, "auto") {
			p = req.URL.Scheme + "://" + req.Host + requestDocument(req)
		}
		req.Header.Set("Referer", p)
	}
	if p, ok := os.LookupEnv("HTTP_USER_AGENT"); !ok {
		req.Header.Set("User-Agent", libfetchVer)
	} else {
		// An empty value keeps the transport from adding its own.
		req.Header.Set("User-Agent", p)
	}
	req.Header.Set("Accept", "*/*")
}

// OpenArchive opens a local file or an http(s) URL as an archive, like
// xbps_archive_read_open() and xbps_archive_read_open_remote().
func OpenArchive(url string) (*Archive, error) {
	if !IsRemote(url) {
		f, err := os.Open(url)
		if err != nil {
			return nil, errno(err)
		}
		return NewArchive(f, f)
	}
	if strings.HasPrefix(url, "ftp://") {
		return nil, syscall.EPROTONOSUPPORT
	}
	req, err := fetchRequest(url)
	if err != nil {
		return nil, syscall.EINVAL
	}
	setRequestHeaders(req)
	resp, err := fetchDo(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", syscall.EIO, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, syscall.ENOENT
		}
		return nil, fmt.Errorf("%w: %s", syscall.EIO, resp.Status)
	}
	return NewArchive(resp.Body, resp.Body)
}

// maxPlistEntry bounds a metadata entry read into memory. The largest
// real ones (the main repository index, files.plist of a big package)
// are tens of megabytes.
const maxPlistEntry = 1 << 30

// maxPreallocate is what is set aside for a metadata entry on the word
// of its header; a larger one grows as it is read.
const maxPreallocate = 64 << 20

// truncatedTar is libarchive's text for an archive that ends inside a
// member. Its error number for it is ARCHIVE_ERRNO_MISC, which
// xbps_archive_errno() turns into EINVAL.
const truncatedTar = "Truncated tar archive detected while reading data"

// readEntry is xbps_archive_get_file(): the contents of the member
// hdr, which r is at.
func readEntry(r io.Reader, hdr *tar.Header) (string, error) {
	if hdr.Size < 0 || hdr.Size > maxPlistEntry {
		return "", syscall.EOVERFLOW
	}
	var b strings.Builder
	b.Grow(int(min(hdr.Size, maxPreallocate)))
	if _, err := io.CopyN(&b, r, hdr.Size); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF || errno(err) == syscall.EINVAL {
			// The archive ends here, or its filter gave up.
			Errorf("failed to read archive entry: %s: %s\n", hdr.Name, truncatedTar)
			return "", syscall.EINVAL
		}
		Errorf("failed to read archive entry: %s: could not read enough data: %s\n",
			hdr.Name, Strerror(syscall.EIO))
		return "", syscall.EIO
	}
	return b.String(), nil
}

// entryName is the member name with the single leading '.' that binary
// packages carry ("./files.plist") removed, as upstream compares it.
func entryName(name string) string {
	return strings.TrimPrefix(name, ".")
}

// ArchiveFetchFile is xbps_archive_fetch_file(): the contents of the
// member fname ("/files.plist") of the archive at url.
func ArchiveFetchFile(url, fname string) ([]byte, error) {
	s, err := archiveFetch(url, fname)
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

func archiveFetch(url, fname string) (string, error) {
	a, err := OpenArchive(url)
	if err != nil {
		Errorf("failed to open archive: %s: %s\n", url, Strerror(errno(err)))
		return "", err
	}
	defer a.Close()
	for {
		hdr, err := a.Next()
		if err != nil {
			// End of archive and a damaged archive are the same
			// to upstream here: the member was not found.
			return "", syscall.ENOENT
		}
		if entryName(hdr.Name) == fname {
			return readEntry(a, hdr)
		}
	}
}

// ArchiveFetchPlist is xbps_archive_fetch_plist().
func ArchiveFetchPlist(url, fname string) (*plist.Dict, error) {
	b, err := archiveFetch(url, fname)
	if err != nil {
		return nil, err
	}
	d, err := plist.InternalizeDict(b)
	if err != nil {
		return nil, syscall.EINVAL
	}
	return d, nil
}

// HasEmptyData says whether a data of no bytes is anywhere in o, which
// xbps-create makes of an empty INSTALL.msg. The C library writes it as
// "<data/>", and does not read a property list with that in it: the
// metadata of such a package, and all of a repository index or stage
// that it gets into.
func HasEmptyData(o plist.Object) bool {
	switch o := o.(type) {
	case plist.Data:
		return len(o) == 0
	case *plist.Array:
		return slices.ContainsFunc(o.Items(), HasEmptyData)
	case *plist.Dict:
		return slices.ContainsFunc(o.Keys(), func(k string) bool { return HasEmptyData(o.Get(k)) })
	}
	return false
}

// ArchiveFetchFileInto is xbps_archive_fetch_file_into_fd(): copy the
// member fname to w. A missing member is not an error, as upstream.
func ArchiveFetchFileInto(url, fname string, w io.Writer) syscall.Errno {
	a, err := OpenArchive(url)
	if err != nil {
		Errorf("failed to open archive: %s: %s\n", url, Strerror(errno(err)))
		return syscall.EINVAL
	}
	defer a.Close()
	for {
		hdr, err := a.Next()
		if errors.Is(err, io.EOF) {
			return 0
		}
		if err != nil {
			Errorf("Reading archive entry from: %s: %s\n", url, err)
			return errno(err)
		}
		if entryName(hdr.Name) == fname {
			if _, err := io.Copy(w, a); err != nil {
				return errno(err)
			}
			return 0
		}
	}
}
