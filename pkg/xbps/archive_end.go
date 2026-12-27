package xbps

import (
	"archive/tar"
	"bufio"
	"fmt"
	"io"
	"syscall"
)

// tarInput is what the tar reader of an archive reads from. It knows
// where the header after the current member has to be, which decides
// how an archive ends: archive/tar and libarchive do not agree on that.
type tarInput struct {
	r     *bufio.Reader
	n     int64 // bytes read
	data  int64 // where the data of the current member starts
	next  int64 // where the next header is, -1 when that is not known
	zeros bool  // nothing but zeros was read from next on, up to a block
}

func (t *tarInput) Read(b []byte) (int, error) {
	n, err := t.r.Read(b)
	if t.zeros && t.next >= 0 {
		// The part of b that is in the block at next.
		lo, hi := max(t.next-t.n, 0), min(t.next+512-t.n, int64(n))
		for ; lo < hi; lo++ {
			if b[lo] != 0 {
				t.zeros = false
				break
			}
		}
	}
	t.n += int64(n)
	return n, err
}

// member is told the header that was read last.
func (t *tarInput) member(hdr *tar.Header) {
	t.data, t.next, t.zeros = t.n, t.n, true
	switch hdr.Typeflag {
	case tar.TypeLink, tar.TypeSymlink, tar.TypeChar, tar.TypeBlock, tar.TypeDir, tar.TypeFifo:
		// No data, whatever the size says.
	case tar.TypeGNUSparse:
		t.next = -1
	default:
		for k := range hdr.PAXRecords {
			if len(k) > 11 && k[:11] == "GNU.sparse." {
				t.next = -1
				return
			}
		}
		t.next += (hdr.Size + 511) &^ 511
	}
}

// endOfData is what a read at the end of the data of the member gives:
// io.EOF, or an error when the archive ends in the padding behind it.
func (t *tarInput) endOfData() error {
	pad := t.next - t.n
	if pad <= 0 || pad >= 512 {
		return io.EOF
	}
	if b, err := t.r.Peek(int(pad)); err == io.EOF {
		return t.truncated(t.n + int64(len(b)))
	}
	return io.EOF
}

// truncated is the error for an archive that ends at end, before the
// next header. The numbers are those of libarchive for a member that it
// has in one piece.
func (t *tarInput) truncated(end int64) error {
	return &archiveError{fmt.Sprintf("Truncated input file (needed %d bytes, only %d available)",
		t.next-t.data, end-t.data)}
}

// endOfArchive is what libarchive makes of err, with which archive/tar
// did not find another member.
//
// An archive that ends in the padding behind the data of a member is a
// truncated one: archive/tar takes that for the end of the archive. A
// block of zeros is the end, whatever comes after it: archive/tar wants
// two of them, or nothing after the one.
func (t *tarInput) endOfArchive(err error) error {
	switch {
	case t.next < 0:
		if err == io.EOF && t.n%512 != 0 {
			return &archiveError{truncatedHeader}
		}
	case t.n < t.next:
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return t.truncated(t.n)
		}
	case t.zeros && t.n >= t.next+512:
		if err == tar.ErrHeader || err == io.ErrUnexpectedEOF {
			return io.EOF
		}
	case err == io.ErrUnexpectedEOF:
		return &archiveError{truncatedHeader}
	}
	return err
}

// truncatedHeader is libarchive's text for an archive that ends inside
// a header.
const truncatedHeader = "Truncated tar archive detected while reading next header"

// archiveError is an error of the archive with libarchive's text. Its
// number is ARCHIVE_ERRNO_MISC, which xbps_archive_errno() turns into
// EINVAL.
type archiveError struct{ text string }

func (e *archiveError) Error() string { return e.text }
func (e *archiveError) Unwrap() error { return syscall.EINVAL }
