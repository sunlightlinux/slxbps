package xbps

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
)

// tarInput is what the tar reader of an archive reads from. It follows
// the headers, those too that the tar reader keeps to itself, because
// archive/tar and libarchive do not agree on how an archive ends.
type tarInput struct {
	r    *bufio.Reader
	n    int64 // bytes read
	err  error // of a read, other than io.EOF
	data int64 // where the data of the current member starts

	next int64     // where the next header is, -1 when that is not known
	hdr  [512]byte // what was read of it
	got  int
	end  bool // it is a block of zeros

	extra             byte  // the type of the extended header that next is behind
	extraAt, extraEnd int64 // where the text of that is
	extraMust         bool  // a member has to follow
}

func (t *tarInput) Read(b []byte) (int, error) {
	n, err := t.r.Read(b)
	for p := b[:n]; t.next >= 0 && !t.end && t.got < 512; {
		skip := t.next + int64(t.got) - t.n
		if skip >= int64(len(p)) {
			break
		}
		m := copy(t.hdr[t.got:], p[skip:])
		t.got += m
		if t.got < 512 {
			break
		}
		t.header()
	}
	t.n += int64(n)
	if err != nil && err != io.EOF {
		t.err = err
	}
	return n, err
}

// header looks at the header at next, now that it is there.
func (t *tarInput) header() {
	if t.hdr == [512]byte{} {
		t.end = true
		return
	}
	switch t.hdr[156] {
	case tar.TypeXHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
		t.extraMust = true
	case tar.TypeXGlobalHeader:
	default:
		return
	}
	size := int64(0)
	for _, c := range strings.Trim(string(t.hdr[124:136]), " \x00") {
		if c < '0' || c > '7' {
			// The tar reader has another opinion, or none.
			t.next = -1
			return
		}
		size = size<<3 | int64(c-'0')
	}
	t.extra = t.hdr[156]
	t.extraAt = t.next + 512
	t.extraEnd = t.extraAt + size
	t.next += 512 + blocks(size)
	t.got = 0
}

// blocks is size with the padding up to a full block.
func blocks(size int64) int64 { return (size + 511) &^ 511 }

// member is told the header of the member that the tar reader is at.
func (t *tarInput) member(hdr *tar.Header) {
	t.data, t.next, t.got = t.n, t.n, 0
	t.extra, t.extraMust = 0, false
	switch hdr.Typeflag {
	case tar.TypeLink, tar.TypeSymlink, tar.TypeChar, tar.TypeBlock, tar.TypeDir, tar.TypeFifo:
		// No data, whatever the size says.
	case tar.TypeGNUSparse:
		t.next = -1
	default:
		for k := range hdr.PAXRecords {
			if strings.HasPrefix(k, "GNU.sparse.") {
				// Size is not how much there is in the archive. So one
				// that ends behind this member and an extended header is
				// not found to be damaged. No package has sparse files.
				t.next = -1
				return
			}
		}
		t.next += blocks(hdr.Size)
	}
}

// endOfData is what a read at the end of the data of the member gives:
// io.EOF, or an error when the padding behind it cannot be read.
func (t *tarInput) endOfData() error {
	pad := t.next - t.n
	if t.extra != 0 || pad <= 0 || pad >= 512 {
		return io.EOF
	}
	if b, err := t.r.Peek(int(pad)); err == io.EOF {
		return truncated(pad, int64(len(b)))
	} else if err != nil {
		return truncated(pad, 0)
	}
	return io.EOF
}

// truncated is the error for an archive that ends where needed bytes had
// to be passed over.
func truncated(needed, there int64) error {
	return &archiveError{syscall.EINVAL,
		fmt.Sprintf("Truncated input file (needed %d bytes, only %d available)", needed, there)}
}

// endOfArchive is what libarchive makes of err, with which archive/tar
// did not find another member.
//
// An archive that ends in the padding behind the data of a member, or
// behind an extended header, is a truncated one: archive/tar takes that
// for the end of the archive. A block of zeros is the end, whatever
// comes after it: archive/tar wants two of them, or nothing after the
// one.
func (t *tarInput) endOfArchive(err error) error {
	if t.end {
		return io.EOF
	}
	if t.err == nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err // of what is in the archive
	}
	pax := t.extra == tar.TypeXHeader || t.extra == tar.TypeXGlobalHeader
	switch {
	case t.next < 0:
		if t.err != nil || err == io.ErrUnexpectedEOF || t.n%512 != 0 {
			return errTruncatedHeader
		}
		return io.EOF
	case t.extra == 0 && t.n < t.next:
		// The numbers are those of libarchive for a member that nothing
		// was read of, or that it has in one piece.
		if t.err != nil {
			return truncated(t.next-t.data, 0)
		}
		return truncated(t.next-t.data, t.n-t.data)
	case t.n < t.extraEnd && pax:
		// libarchive has another text for an attribute of more than 512
		// bytes that is not all there.
		return errTruncatedPax
	case t.n < t.extraEnd:
		// A long name of GNU tar: the last thing it says is about the
		// padding.
		if pad := t.next - t.extraEnd; pad != 0 {
			return truncated(pad, min(pad, t.n-t.extraAt))
		}
		return errTruncatedExtra
	case t.n < t.next:
		// The padding, which is passed over a second time when it was
		// not there the first.
		if pax {
			return truncated(t.next-t.extraEnd, 0)
		}
		return truncated(t.next-t.extraAt, 0)
	case t.err != nil || t.n > t.next:
		return errTruncatedHeader
	case t.extraMust:
		return errDamagedTar
	}
	// Behind a member, or behind a global header, which may be the last.
	return io.EOF
}

// The texts are libarchive's, and so are the numbers: most errors have
// ARCHIVE_ERRNO_MISC, which xbps_archive_errno() turns into EINVAL, and
// ARCHIVE_ERRNO_FILE_FORMAT is EILSEQ.
var (
	errTruncatedHeader = &archiveError{syscall.EILSEQ, "Truncated tar archive detected while reading next header"}
	errTruncatedExtra  = &archiveError{syscall.EINVAL, "Truncated archive detected while reading metadata"}
	errTruncatedPax    = &archiveError{syscall.EINVAL, "Truncated tar archive detected while reading pax attribute name"}
	errDamagedTar      = &archiveError{syscall.EINVAL, "Damaged tar archive (end-of-archive within a sequence of headers)"}
)

// archiveError is an error of the archive as libarchive tells it.
type archiveError struct {
	no   syscall.Errno
	text string
}

func (e *archiveError) Error() string { return e.text }

// ArchiveErrorText is what libarchive says of err, an error of an
// archive, or "" when that is not known here.
func ArchiveErrorText(err error) string {
	var e *archiveError
	if errors.As(err, &e) {
		return e.text
	}
	return ""
}

func (e *archiveError) Unwrap() error { return e.no }
