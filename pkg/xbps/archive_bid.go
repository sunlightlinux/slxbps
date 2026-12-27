package xbps

import (
	"bufio"
	"io"
	"syscall"
)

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
