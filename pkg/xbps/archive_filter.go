package xbps

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"io"
	"sync"
)

// blockReader gives what src has in blocks, as a filter of libarchive
// does: a block is handed over when it is full or the stream has ended,
// and nothing of it when there was an error before that. So a small
// package that is damaged or cut short, wherever it is, cannot be opened
// at all, and what is behind the end marker of the tar archive counts
// when it is in the block of the marker. The error of a filter is
// ARCHIVE_ERRNO_MISC, which xbps_archive_errno() makes EINVAL.
type blockReader struct {
	src io.Reader
	buf []byte // the block
	own *[128 << 10]byte
	r   int   // what was read of it
	w   int   // what is in it
	err error // what comes after it
}

func newBlockReader(src io.Reader, size int) *blockReader {
	buf := blockBuffers.Get().(*[128 << 10]byte)
	return &blockReader{src: src, buf: buf[:size], own: buf}
}

// blockBuffers are the blocks of the archives that were closed.
var blockBuffers = sync.Pool{New: func() any { return new([128 << 10]byte) }}

// release gives the block back; nothing can be read afterwards.
func (b *blockReader) release() {
	if b.own != nil {
		blockBuffers.Put(b.own)
	}
	b.own, b.buf, b.r, b.w, b.err = nil, nil, 0, 0, errArchiveClosed
}

func (b *blockReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.r == b.w {
		if b.err == nil {
			b.fill()
		}
		if b.r == b.w {
			return 0, b.err
		}
	}
	n := copy(p, b.buf[b.r:b.w])
	b.r += n
	return n, nil
}

func (b *blockReader) fill() {
	b.r, b.w = 0, 0
	for b.w < len(b.buf) && b.err == nil {
		var n int
		n, b.err = b.src.Read(b.buf[b.w:])
		b.w += n
	}
	if b.err != nil && b.err != io.EOF {
		b.err = errno(b.err)
		if b.w < len(b.buf) {
			b.w = 0
		}
	}
}

// gzipMembers reads the members of a gzip stream one after another up
// to what is no header of one, which libarchive leaves alone and Go's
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
	// The start that every header has, with no reserved flag set.
	hdr, _ := g.br.Peek(10)
	if len(hdr) < 10 || !bytes.HasPrefix(hdr, []byte{0x1f, 0x8b, 8}) || hdr[3]&0xe0 != 0 {
		return n, io.EOF
	}
	// libarchive does not see that the extra field is not there when
	// nothing that it looks for comes behind it: the data is missing then.
	flags := hdr[3]
	hdr, _ = g.br.Peek(12)
	noData := flags&(4|8|16|2) == 4 && len(hdr) == 12
	if err := g.zr.Reset(g.br); err != nil {
		if (err == io.EOF || err == io.ErrUnexpectedEOF) && !noData {
			// The fields that the flags announce are not there.
			err = io.EOF
		}
		return n, err
	}
	g.zr.Multistream(false)
	return n, nil
}

// bzip2Streams does for bzip2 what gzipMembers does for gzip. Go's
// reader goes from one stream to the next by itself, and fails when
// something else is there. So its input ends where the last stream does.
type bzip2Streams struct {
	zr io.Reader // reads from in
	in *bzip2Input
}

func newBzip2Streams(br *bufio.Reader) *bzip2Streams {
	in := &bzip2Input{br: br, left: -1, moved: true}
	return &bzip2Streams{bzip2.NewReader(in), in}
}

func (b *bzip2Streams) Read(p []byte) (int, error) {
	// A block is decoded whole before any of it is given, so that the
	// input is right behind a block, or at the start. A Read passes one
	// block end and no more: every block gives a byte or an error, as a
	// block of nothing has no place for its origPtr.
	if b.in.moved {
		b.in.look()
	}
	return b.zr.Read(p)
}

// bzip2Input gives the bytes of br up to the end of the last stream.
type bzip2Input struct {
	br      *bufio.Reader
	last    byte // what was read last
	left    int  // how much there is up to the end, -1 when not known
	started bool
	moved   bool // read from since the last look
}

func (b *bzip2Input) ReadByte() (byte, error) {
	if b.left == 0 {
		return 0, io.EOF
	}
	c, err := b.br.ReadByte()
	if err != nil {
		return 0, err
	}
	if b.left > 0 {
		b.left--
	}
	b.last, b.moved = c, true
	return c, nil
}

// Read makes it an io.Reader; bzip2.NewReader reads bytes.
func (b *bzip2Input) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c, err := b.ReadByte()
	if err != nil {
		return 0, err
	}
	p[0] = c
	return 1, nil
}

const (
	bzip2Block  = 0x314159265359 // starts a block
	bzip2End    = 0x177245385090 // ends a stream
	bzip2Header = 14             // the shortest stream, which libarchive wants to see
)

// look finds the end of the last stream when it is behind the block that
// was read last. Streams with nothing in them may come before it.
func (b *bzip2Input) look() {
	b.moved = false
	end := 0
	if b.started {
		// The mark starts in the last byte or behind it, a checksum of
		// 32 bits follows, and what is left of the byte then.
		p, _ := b.br.Peek(6)
		if len(p) < 6 {
			return
		}
		v := uint64(b.last)<<48 | bits48(p)
		k := 0
		for ; k < 8 && v>>k&(1<<48-1) != bzip2End; k++ {
		}
		if k == 8 {
			return
		}
		end = 10
	}
	first := !b.started
	b.started = true
	for ; end+bzip2Header <= b.br.Size(); end += bzip2Header {
		p, _ := b.br.Peek(end + bzip2Header)
		if len(p) < end {
			return
		}
		// This is bzip2_reader_bid().
		p = p[end:]
		mark := uint64(0)
		if len(p) == bzip2Header && bytes.HasPrefix(p, []byte("BZh")) && p[3] >= '1' && p[3] <= '9' {
			mark = bits48(p[4:])
		}
		if mark == bzip2End {
			first = false
			continue
		}
		if mark != bzip2Block && !first {
			b.left = end
		}
		return
	}
}

func bits48(p []byte) uint64 {
	return uint64(p[0])<<40 | uint64(p[1])<<32 | uint64(p[2])<<24 | uint64(p[3])<<16 | uint64(p[4])<<8 | uint64(p[5])
}
