package xbps

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"io"
	"syscall"
)

// firstBlock reads the first n bytes src gives, as a filter of
// libarchive does before anything is looked at: it hands over a block
// when it is full or the stream has ended, and not what it had before
// an error. So a small package that is damaged or cut short, wherever
// it is, cannot be opened at all, though the member that is looked for
// may be readable. The error of a filter is ARCHIVE_ERRNO_MISC, which
// xbps_archive_errno() makes EINVAL.
func firstBlock(src io.Reader, n int) (io.Reader, error) {
	b := make([]byte, n)
	got := 0
	for got < n {
		m, err := src.Read(b[got:])
		got += m
		if err == io.EOF {
			return bytes.NewReader(b[:got]), nil
		}
		if err != nil && got < n {
			return nil, errno(err)
		}
	}
	return io.MultiReader(bytes.NewReader(b), src), nil
}

// gzipMembers reads the members of a gzip stream one after another up
// to what is no gzip header, which libarchive leaves alone, and Go's
// reader takes for an error.
type gzipMembers struct {
	zr *gzip.Reader
	br *bufio.Reader
}

func (g *gzipMembers) Read(p []byte) (int, error) {
	n, err := g.zr.Read(p)
	if err != io.EOF {
		return n, err
	}
	if magic, _ := g.br.Peek(3); !bytes.Equal(magic, []byte{0x1f, 0x8b, 8}) {
		return n, io.EOF
	}
	if err := g.zr.Reset(g.br); err != nil {
		return n, err
	}
	g.zr.Multistream(false)
	return n, nil
}

// bzip2Streams does for bzip2 what gzipMembers does for gzip.
type bzip2Streams struct{ r io.Reader }

func (b bzip2Streams) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	var bad bzip2.StructuralError
	if errors.As(err, &bad) && bad == "bad magic value in continuation file" {
		err = io.EOF
	}
	return n, err
}

// archiveBid is what archive_read_open() does before it returns:
// read the start of the stream, through the filter, and see that it
// is a tar archive. What is not one is refused there, with libarchive's
// ARCHIVE_ERRNO_FILE_FORMAT, which is EILSEQ; a stream that cannot be
// read fails with the error of the read, or EINVAL when the filter
// gave up on it.
func archiveBid(src io.Reader) (*bufio.Reader, error) {
	br := bufio.NewReaderSize(src, 4096)
	hdr, err := br.Peek(512)
	if len(hdr) < 512 {
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, errno(err)
		}
		if err == io.ErrUnexpectedEOF {
			return nil, syscall.EINVAL
		}
		return nil, syscall.EILSEQ
	}
	if !tarHeaderOK(hdr) {
		return nil, syscall.EILSEQ
	}
	return br, nil
}

// tarHeaderOK is the test of libarchive's tar bidder that matters: a
// block of zeros, which ends an archive, or a header whose checksum is
// right, with the bytes taken as unsigned or as signed.
func tarHeaderOK(hdr []byte) bool {
	var unsigned, signed int64
	zero := true
	for i, c := range hdr {
		if c != 0 {
			zero = false
		}
		if i >= 148 && i < 156 {
			c = ' '
		}
		unsigned += int64(c)
		signed += int64(int8(c))
	}
	if zero {
		return true
	}
	var sum int64
	i := 148
	for i < 156 && hdr[i] == ' ' {
		i++
	}
	digits := 0
	for ; i < 156 && hdr[i] >= '0' && hdr[i] <= '7'; i++ {
		sum = sum<<3 | int64(hdr[i]-'0')
		digits++
	}
	return digits > 0 && (sum == unsigned || sum == signed)
}
