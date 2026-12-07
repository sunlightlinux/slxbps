package xbps

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dsnet/compress/bzip2"
	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/ulikunitz/xz"
)

// Archive writing. Upstream writes binary packages and repository data
// with libarchive: the "restricted pax" tar format behind a zstd, gzip,
// bzip2, lz4 or xz filter, or none. This is that writer: the headers are
// libarchive's byte for byte (archive_write_set_format_pax.c and
// archive_write_set_format_ustar.c of libarchive 3.8), so that an
// archive written without compression is the same file as the C tool's.
// The compressed bytes are not: the compressors are other
// implementations of the same formats.

// Results of libarchive calls (ARCHIVE_OK, ARCHIVE_WARN, ...).
const (
	ArchiveOK     = 0
	ArchiveWarn   = -20
	ArchiveFailed = -25
	ArchiveFatal  = -30
)

// File types of an entry (AE_IFREG, ...), the S_IFMT bits.
const (
	AEIFMT   = 0170000
	AEIFREG  = 0100000
	AEIFLNK  = 0120000
	AEIFSOCK = 0140000
	AEIFCHR  = 0020000
	AEIFBLK  = 0060000
	AEIFDIR  = 0040000
	AEIFIFO  = 0010000
)

// ArchiveEntry is the part of struct archive_entry the writer looks at.
// An empty Uname, Gname, Symlink or Hardlink is one that was not set.
type ArchiveEntry struct {
	Pathname   string
	Filetype   uint32 // AEIF*
	Perm       uint32 // 07777 bits
	UID, GID   int64
	Uname      string
	Gname      string
	Size       int64
	Mtime      int64
	MtimeNsec  int64
	Symlink    string
	Hardlink   string
	Dev, Ino   uint64
	Nlink      uint64
	RdevMajor  int64
	RdevMinor  int64
	SourcePath string // archive_entry_sourcepath()
}

// ArchiveWriter is a struct archive opened for writing.
type ArchiveWriter struct {
	// LocaleUTF8 says that the character set of the locale is UTF-8, so
	// that names which are valid UTF-8 can be put in a pax header. When
	// false the locale is taken to be C, where only ASCII converts.
	LocaleUTF8 bool

	w      io.Writer // the filter
	filter io.Closer
	out    *bufio.Writer

	remaining int64 // bytes of the current entry not yet written
	padding   int64
	fatal     bool
	errstr    string
	hasErr    bool
	errno     int // archive_errno(); -1 is ARCHIVE_ERRNO_MISC
}

// ustarMaxMtime is get_ustar_max_mtime() where time_t has 64 bits.
const ustarMaxMtime = 0x1ffffffff

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

// NewArchiveWriter is archive_write_new() followed by what both tools
// do next: the filter for the compression format named as upstream's
// options name it ("" is zstd), level 9, the restricted pax format, and
// archive_write_open_fd(). An unknown format is EINVAL.
func NewArchiveWriter(f *os.File, compression string) (*ArchiveWriter, error) {
	a := &ArchiveWriter{out: bufio.NewWriterSize(f, 64<<10)}
	switch compression {
	case "", "zstd":
		zw, err := zstd.NewWriter(a.out,
			zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(9)),
			zstd.WithEncoderCRC(true),
			zstd.WithEncoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		a.w, a.filter = zw, zw
	case "gzip":
		zw, err := gzip.NewWriterLevel(a.out, gzip.BestCompression)
		if err != nil {
			return nil, err
		}
		// libarchive's header: the time of creation, and Unix.
		zw.ModTime = time.Now()
		zw.OS = 3
		a.w, a.filter = zw, zw
	case "bzip2":
		zw, err := bzip2.NewWriter(a.out, &bzip2.WriterConfig{Level: bzip2.BestCompression})
		if err != nil {
			return nil, err
		}
		a.w, a.filter = zw, zw
	case "lz4":
		zw := lz4.NewWriter(a.out)
		if err := zw.Apply(lz4.CompressionLevelOption(lz4.Level9),
			lz4.BlockSizeOption(lz4.Block4Mb), lz4.ChecksumOption(true)); err != nil {
			return nil, err
		}
		a.w, a.filter = zw, zw
	case "xz":
		zw, err := xz.WriterConfig{CheckSum: xz.CRC64}.NewWriter(a.out)
		if err != nil {
			return nil, err
		}
		a.w, a.filter = zw, zw
	case "none":
		a.w, a.filter = a.out, nopCloser{}
	default:
		return nil, syscall.EINVAL
	}
	return a, nil
}

// ErrorString is archive_error_string(); ok is false where that returns
// NULL.
func (a *ArchiveWriter) ErrorString() (s string, ok bool) { return a.errstr, a.hasErr }

// Errno is archive_errno().
func (a *ArchiveWriter) Errno() int { return a.errno }

func (a *ArchiveWriter) setError(e int, msg string) {
	a.errno, a.errstr, a.hasErr = e, msg, true
}

// archiveErrnoFileFormat is ARCHIVE_ERRNO_FILE_FORMAT on Linux.
const archiveErrnoFileFormat = int(syscall.EILSEQ)

func (a *ArchiveWriter) output(p []byte) int {
	if a.fatal {
		return ArchiveFatal
	}
	if _, err := a.w.Write(p); err != nil {
		a.setError(int(errno(err)), "Write error")
		a.fatal = true
		return ArchiveFatal
	}
	return ArchiveOK
}

var zeroBlock [512]byte

func (a *ArchiveWriter) nulls(n int64) int {
	for n > 0 {
		c := n
		if c > int64(len(zeroBlock)) {
			c = int64(len(zeroBlock))
		}
		if r := a.output(zeroBlock[:c]); r != ArchiveOK {
			return r
		}
		n -= c
	}
	return ArchiveOK
}

// WriteHeader is archive_write_header().
func (a *ArchiveWriter) WriteHeader(e *ArchiveEntry) int {
	a.errstr, a.hasErr, a.errno = "", false, 0
	ret := a.FinishEntry()
	if ret == ArchiveFatal {
		return ret
	}
	r2 := a.paxHeader(e)
	if r2 == ArchiveFailed {
		return r2
	}
	if r2 == ArchiveFatal {
		a.fatal = true
		return r2
	}
	if r2 < ret {
		ret = r2
	}
	return ret
}

// Write is archive_write_data(): what does not fit the size announced in
// the header is dropped, and the count says so.
func (a *ArchiveWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > a.remaining {
		p = p[:a.remaining]
	}
	if len(p) == 0 {
		return 0, nil
	}
	if a.output(p) != ArchiveOK {
		return 0, syscall.Errno(a.errno)
	}
	a.remaining -= int64(len(p))
	return len(p), nil
}

// FinishEntry is archive_write_finish_entry(): an entry that got less
// data than announced is filled with zeros.
func (a *ArchiveWriter) FinishEntry() int {
	r := a.nulls(a.remaining + a.padding)
	a.remaining, a.padding = 0, 0
	return r
}

// Close is archive_write_close() and archive_write_free(): the two
// empty blocks that end a tar archive, then the end of the compressed
// stream. The file itself stays open, as with archive_write_open_fd().
func (a *ArchiveWriter) Close() int {
	r := a.FinishEntry()
	if r == ArchiveOK {
		r = a.nulls(1024)
	}
	if err := a.filter.Close(); err != nil && r == ArchiveOK {
		a.setError(int(errno(err)), "Write error")
		r = ArchiveFatal
	}
	if err := a.out.Flush(); err != nil && r == ArchiveOK {
		a.setError(int(errno(err)), "Write error")
		r = ArchiveFatal
	}
	return r
}

// toUTF8 says whether libarchive can translate s from the character set
// of the locale to UTF-8.
func (a *ArchiveWriter) toUTF8(s string) bool {
	if !hasNonASCII(s) {
		return true
	}
	return a.LocaleUTF8 && utf8.ValidString(s)
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return true
		}
	}
	return false
}

func addPaxAttr(b *bytes.Buffer, key, value string) {
	n := 1 + len(key) + 1 + len(value) + 1
	nextTen, digits := 1, 0
	for i := n; i > 0; i /= 10 {
		digits++
		nextTen *= 10
	}
	if n+digits >= nextTen {
		digits++
	}
	b.WriteString(strconv.Itoa(n + digits))
	b.WriteByte(' ')
	b.WriteString(key)
	b.WriteByte('=')
	b.WriteString(value)
	b.WriteByte('\n')
}

// paxTime is the value add_pax_attr_time() writes: seconds, and the
// fraction without its trailing zeros.
func paxTime(sec int64, nanos uint64) string {
	var frac []byte
	digit, i := uint64(0), 10
	for ; i > 0 && digit == 0; i-- {
		digit = nanos % 10
		nanos /= 10
	}
	if i > 0 {
		for i > 0 {
			frac = append(frac, byte('0'+digit))
			digit = nanos % 10
			nanos /= 10
			i--
		}
		frac = append(frac, '.')
	}
	for l, r := 0, len(frac)-1; l < r; l, r = l+1, r-1 {
		frac[l], frac[r] = frac[r], frac[l]
	}
	return strconv.FormatInt(sec, 10) + string(frac)
}

// buildUstarEntryName is build_ustar_entry_name(): a name of at most 99
// bytes that keeps as much of the directory and of the file name as
// fits, with insert as an added directory before the file name.
func buildUstarEntryName(src string, insert string, hasInsert bool) string {
	needSlash := false
	suffixLength := 98
	insertLength := 0
	if hasInsert {
		insertLength = len(insert) + 2
	}
	if len(src) < 100 && !hasInsert {
		return src
	}
	filenameEnd := len(src)
	for {
		if filenameEnd > 0 && src[filenameEnd-1] == '/' {
			filenameEnd--
			needSlash = true
			continue
		}
		if filenameEnd > 1 && src[filenameEnd-1] == '.' && src[filenameEnd-2] == '/' {
			filenameEnd -= 2
			needSlash = true
			continue
		}
		break
	}
	if filenameEnd == 0 {
		return insert + "/"
	}
	if needSlash {
		suffixLength--
	}
	filename := filenameEnd - 1
	for filename > 0 && src[filename] != '/' {
		filename--
	}
	if src[filename] == '/' && filename < filenameEnd-1 {
		filename++
	}
	suffixLength -= insertLength
	if filenameEnd > filename+suffixLength {
		filenameEnd = filename + suffixLength
	}
	suffixLength -= filenameEnd - filename

	prefix := 0
	prefixEnd := prefix + 154
	if prefixEnd > filename {
		prefixEnd = filename
	}
	for prefixEnd > prefix && src[prefixEnd] != '/' {
		prefixEnd--
	}
	if prefixEnd < filename && src[prefixEnd] == '/' {
		prefixEnd++
	}

	suffix := prefixEnd
	suffixEnd := suffix + suffixLength
	if suffixEnd > filename {
		suffixEnd = filename
	}
	if suffixEnd < suffix {
		suffixEnd = suffix
	}
	for suffixEnd > suffix && src[suffixEnd] != '/' {
		suffixEnd--
	}
	if suffixEnd < filename && src[suffixEnd] == '/' {
		suffixEnd++
	}

	var b strings.Builder
	b.WriteString(src[prefix:prefixEnd])
	b.WriteString(src[suffix:suffixEnd])
	if hasInsert {
		b.WriteString(insert)
		b.WriteByte('/')
	}
	if filenameEnd > filename {
		b.WriteString(src[filename:filenameEnd])
	}
	if needSlash {
		b.WriteByte('/')
	}
	return b.String()
}

// buildPaxAttributeName is build_pax_attribute_name(): the name of the
// entry that carries the extended header of src.
func buildPaxAttributeName(src string) string {
	if src == "" {
		return "PaxHeader/blank"
	}
	p := len(src)
	for {
		if p > 0 && src[p-1] == '/' {
			p--
			continue
		}
		if p > 1 && src[p-1] == '.' && src[p-2] == '/' {
			p--
			continue
		}
		break
	}
	if p == 0 {
		return "/PaxHeader/rootdir"
	}
	if src[0] == '.' && p == 1 {
		return "PaxHeader/currentdir"
	}
	return buildUstarEntryName(src[:p], "PaxHeader", true)
}

func formatOctal(v int64, p []byte) bool {
	if v < 0 {
		for i := range p {
			p[i] = '0'
		}
		return false
	}
	for i := len(p) - 1; i >= 0; i-- {
		p[i] = byte('0' + v&7)
		v >>= 3
	}
	if v == 0 {
		return true
	}
	for i := range p {
		p[i] = '7'
	}
	return false
}

// formatNumber is format_number(): octal, growing over the field's
// terminators when not strict, then base 256.
func formatNumber(v int64, p []byte, s, maxsize int, strict bool) bool {
	if strict {
		return formatOctal(v, p[:s])
	}
	if v >= 0 {
		limit := int64(1) << (uint(s) * 3)
		for ; s <= maxsize; s++ {
			if v < limit {
				return formatOctal(v, p[:s])
			}
			limit <<= 3
		}
	}
	for i := maxsize - 1; i >= 0; i-- {
		p[i] = byte(v)
		v >>= 8
	}
	p[0] |= 0x80
	return true
}

// formatHeaderUstar is __archive_write_format_header_ustar() for names
// taken as they are. tartype is the type flag to force, or -1.
func (a *ArchiveWriter) formatHeaderUstar(e *ArchiveEntry, tartype int, strict bool) (h [512]byte, ret int) {
	copy(h[100:], "000000 \x00000000 \x00000000 \x0000000000000 00000000000         0")
	copy(h[257:], "ustar\x0000")
	copy(h[329:], "000000 \x00000000 \x00")

	pp := e.Pathname
	if len(pp) <= 100 {
		copy(h[0:], pp)
	} else {
		p := strings.IndexByte(pp[len(pp)-100-1:], '/')
		if p >= 0 {
			p += len(pp) - 100 - 1
		}
		if p == 0 {
			if q := strings.IndexByte(pp[1:], '/'); q >= 0 {
				p = q + 1
			} else {
				p = -1
			}
		}
		switch {
		case p < 0, p+1 == len(pp), p > 155:
			a.setError(int(syscall.ENAMETOOLONG), "Pathname too long")
			ret = ArchiveFailed
		default:
			copy(h[345:], pp[:p])
			copy(h[0:], pp[p+1:])
		}
	}

	mytartype := -1
	link := e.Hardlink
	if link != "" {
		mytartype = '1'
	} else {
		link = e.Symlink
	}
	if len(link) > 100 {
		a.setError(int(syscall.ENAMETOOLONG), "Link contents too long")
		ret = ArchiveFailed
		link = link[:100]
	}
	copy(h[157:], link)

	name := e.Uname
	if len(name) > 32 {
		if tartype != 'x' {
			a.setError(-1, "Username too long")
			ret = ArchiveFailed
		}
		name = name[:32]
	}
	copy(h[265:], name)
	name = e.Gname
	if len(name) > 32 {
		if tartype != 'x' {
			a.setError(-1, "Group name too long")
			ret = ArchiveFailed
		}
		name = name[:32]
	}
	copy(h[297:], name)

	if !formatNumber(int64(e.Perm&07777), h[100:], 6, 8, strict) {
		a.setError(int(syscall.ERANGE), "Numeric mode too large")
		ret = ArchiveFailed
	}
	if !formatNumber(e.UID, h[108:], 6, 8, strict) {
		a.setError(int(syscall.ERANGE), "Numeric user ID too large")
		ret = ArchiveFailed
	}
	if !formatNumber(e.GID, h[116:], 6, 8, strict) {
		a.setError(int(syscall.ERANGE), "Numeric group ID too large")
		ret = ArchiveFailed
	}
	if !formatNumber(e.Size, h[124:], 11, 12, strict) {
		a.setError(int(syscall.ERANGE), "File size out of range")
		ret = ArchiveFailed
	}
	if !formatNumber(e.Mtime, h[136:], 11, 11, strict) {
		a.setError(int(syscall.ERANGE), "File modification time too large")
		ret = ArchiveFailed
	}
	if e.Filetype == AEIFBLK || e.Filetype == AEIFCHR {
		if !formatNumber(e.RdevMajor, h[329:], 6, 8, strict) {
			a.setError(int(syscall.ERANGE), "Major device number too large")
			ret = ArchiveFailed
		}
		if !formatNumber(e.RdevMinor, h[337:], 6, 8, strict) {
			a.setError(int(syscall.ERANGE), "Minor device number too large")
			ret = ArchiveFailed
		}
	}

	switch {
	case tartype >= 0:
		h[156] = byte(tartype)
	case mytartype >= 0:
		h[156] = byte(mytartype)
	default:
		switch e.Filetype {
		case AEIFREG:
			h[156] = '0'
		case AEIFLNK:
			h[156] = '2'
		case AEIFCHR:
			h[156] = '3'
		case AEIFBLK:
			h[156] = '4'
		case AEIFDIR:
			h[156] = '5'
		case AEIFIFO:
			h[156] = '6'
		default:
			a.filetypeUnsupported(e, "ustar")
			ret = ArchiveFailed
		}
	}

	checksum := int64(0)
	for _, c := range h {
		checksum += int64(c)
	}
	h[154] = 0
	formatOctal(checksum, h[148:154])
	return h, ret
}

// filetypeUnsupported is __archive_write_entry_filetype_unsupported().
func (a *ArchiveWriter) filetypeUnsupported(e *ArchiveEntry, format string) {
	name := ""
	switch e.Filetype {
	case AEIFDIR:
		name = "directories"
	case AEIFLNK:
		name = "symbolic links"
	case AEIFCHR:
		name = "character devices"
	case AEIFBLK:
		name = "block devices"
	case AEIFIFO:
		name = "named pipes"
	case AEIFSOCK:
		name = "sockets"
	}
	if name != "" {
		a.setError(archiveErrnoFileFormat, e.Pathname+": "+format+" format cannot archive "+name)
	} else {
		a.setError(archiveErrnoFileFormat, e.Pathname+": "+format+
			" format cannot archive files with mode 0"+strconv.FormatUint(uint64(e.Filetype|e.Perm), 8))
	}
}

// paxHeader is archive_write_pax_header() for the restricted pax
// format, without what the tools never give an entry: sparse maps,
// ACLs, extended attributes, file flags.
func (a *ArchiveWriter) paxHeader(orig *ArchiveEntry) int {
	ret := ArchiveOK
	needExtension := false
	// binary is "sconv == NULL": once a name does not translate to
	// UTF-8, every name of the entry is stored as it is.
	binary := false
	translate := func(what, s string) {
		if binary || a.toUTF8(s) {
			return
		}
		a.setError(archiveErrnoFileFormat, "Can't translate "+what+" '"+s+"' to UTF-8")
		ret = ArchiveWarn
		binary = true
	}

	hardlink := orig.Hardlink
	translate("linkname", hardlink)

	if hardlink == "" {
		switch orig.Filetype {
		case AEIFBLK, AEIFCHR, AEIFIFO, AEIFLNK, AEIFREG:
		case AEIFDIR:
			// The caller sees the '/' that is added.
			if p := orig.Pathname; p != "" && p[len(p)-1] != '/' {
				orig.Pathname = p + "/"
			}
		default:
			a.filetypeUnsupported(orig, "pax")
			return ArchiveFailed
		}
	}

	m := *orig
	var pax bytes.Buffer

	path := m.Pathname
	translate("pathname", path)
	uname, gname := m.Uname, m.Gname
	translate("uname", uname)
	translate("gname", gname)
	linkpath := hardlink
	if linkpath == "" {
		linkpath = m.Symlink
		translate("linkname", linkpath)
	}

	if binary {
		addPaxAttr(&pax, "hdrcharset", "BINARY")
	}

	if hasNonASCII(path) {
		addPaxAttr(&pax, "path", path)
		m.Pathname = buildUstarEntryName(path, "", false)
		needExtension = true
	} else if len(path) > 100 {
		suffix := strings.IndexByte(path[len(path)-100-1:], '/')
		if suffix >= 0 {
			suffix += len(path) - 100 - 1
		}
		if suffix == 0 {
			if q := strings.IndexByte(path[1:], '/'); q >= 0 {
				suffix = q + 1
			} else {
				suffix = -1
			}
		}
		if suffix < 0 || suffix+1 == len(path) || suffix > 155 {
			addPaxAttr(&pax, "path", path)
			m.Pathname = buildUstarEntryName(path, "", false)
			needExtension = true
		}
	}

	if linkpath != "" {
		if len(linkpath) > 100 || hasNonASCII(linkpath) {
			addPaxAttr(&pax, "linkpath", linkpath)
			if len(linkpath) > 100 {
				if hardlink != "" {
					m.Hardlink = "././@LongHardLink"
				} else {
					m.Symlink = "././@LongSymLink"
				}
			}
			needExtension = true
		}
	}

	entryName := m.Pathname

	if m.Size >= 1<<33 {
		needExtension = true
	}
	if m.GID >= 1<<18 {
		addPaxAttr(&pax, "gid", strconv.FormatInt(m.GID, 10))
		needExtension = true
	}
	if gname != "" && (len(gname) > 31 || hasNonASCII(gname)) {
		addPaxAttr(&pax, "gname", gname)
		needExtension = true
	}
	if m.UID >= 1<<18 {
		addPaxAttr(&pax, "uid", strconv.FormatInt(m.UID, 10))
		needExtension = true
	}
	if uname != "" && (len(uname) > 31 || hasNonASCII(uname)) {
		addPaxAttr(&pax, "uname", uname)
		needExtension = true
	}
	if m.Filetype == AEIFBLK || m.Filetype == AEIFCHR {
		if m.RdevMajor >= 1<<18 {
			addPaxAttr(&pax, "SCHILY.devmajor", strconv.FormatInt(m.RdevMajor, 10))
			needExtension = true
		}
		if m.RdevMinor >= 1<<18 {
			addPaxAttr(&pax, "SCHILY.devminor", strconv.FormatInt(m.RdevMinor, 10))
			needExtension = true
		}
	}

	if !needExtension && (m.Mtime < 0 || m.Mtime >= ustarMaxMtime) {
		needExtension = true
	}
	// Restricted pax: the time goes into an extended header only when
	// there is one anyway.
	if needExtension {
		if m.Mtime < 0 || m.Mtime >= ustarMaxMtime || m.MtimeNsec != 0 {
			addPaxAttr(&pax, "mtime", paxTime(m.Mtime, uint64(m.MtimeNsec)))
		}
	}

	if m.Filetype != AEIFREG {
		m.Size = 0
	}
	if hardlink != "" {
		m.Size = 0
	}
	realSize := m.Size
	if m.Size >= 1<<33 {
		addPaxAttr(&pax, "size", strconv.FormatInt(m.Size, 10))
	}

	ustar, r := a.formatHeaderUstar(&m, -1, false)
	if r == ArchiveFatal {
		return r
	}

	if pax.Len() > 0 {
		x := ArchiveEntry{
			Pathname: buildPaxAttributeName(entryName),
			Size:     int64(pax.Len()),
			UID:      m.UID,
			GID:      m.GID,
			Perm:     m.Perm &^ (syscall.S_ISUID | syscall.S_ISGID | syscall.S_ISVTX),
			Uname:    m.Uname,
			Gname:    m.Gname,
			Mtime:    m.Mtime,
		}
		if x.UID >= 1<<18 {
			x.UID = 1<<18 - 1
		}
		if x.GID >= 1<<18 {
			x.GID = 1<<18 - 1
		}
		if x.Mtime < 0 {
			x.Mtime = 0
		}
		if x.Mtime > ustarMaxMtime {
			x.Mtime = ustarMaxMtime
		}
		paxbuff, r := a.formatHeaderUstar(&x, 'x', true)
		if r < ArchiveWarn {
			a.setError(-1, "archive_write_pax_header: 'x' header failed?!  This can't happen")
			return ArchiveFatal
		} else if r < ret {
			ret = r
		}
		if a.output(paxbuff[:]) != ArchiveOK {
			return ArchiveFatal
		}
		if a.output(pax.Bytes()) != ArchiveOK {
			return ArchiveFatal
		}
		if a.nulls(0x1ff&-int64(pax.Len())) != ArchiveOK {
			return ArchiveFatal
		}
	}

	if r := a.output(ustar[:]); r != ArchiveOK {
		return r
	}
	orig.Size = realSize
	a.remaining = realSize
	a.padding = 0x1ff & -realSize
	return ret
}

// ArchiveAppendBuf is xbps_archive_append_buf(): a regular file made of
// buf, owned by user and group 0 under the given names, with no time.
// The result is 0 or a negative errno.
func ArchiveAppendBuf(a *ArchiveWriter, buf []byte, fname string, mode uint32, uname, gname string) int {
	e := &ArchiveEntry{
		Pathname: fname,
		Filetype: AEIFREG,
		Perm:     mode,
		Uname:    uname,
		Gname:    gname,
		Size:     int64(len(buf)),
	}
	archiveErrno := func() int {
		if a.errno == -1 {
			return -int(syscall.EINVAL)
		}
		return -a.errno
	}
	if a.WriteHeader(e) != ArchiveOK {
		return archiveErrno()
	}
	// Upstream compares the number of bytes written with ARCHIVE_OK,
	// so for anything but an empty buffer it returns here, with the
	// errno of an archive that has no error: 0. The entry is finished
	// by whatever is written next.
	if n, _ := a.Write(buf); n != 0 {
		return archiveErrno()
	}
	if a.FinishEntry() != ArchiveOK {
		return archiveErrno()
	}
	return 0
}

// ArchiveLinkResolver is struct archive_entry_linkresolver with the
// strategy of the tar formats: the first entry of a file with several
// links is written whole, the others as hard links to it.
type ArchiveLinkResolver struct {
	seen map[[2]uint64]string
}

// NewArchiveLinkResolver is archive_entry_linkresolver_new().
func NewArchiveLinkResolver() *ArchiveLinkResolver {
	return &ArchiveLinkResolver{seen: map[[2]uint64]string{}}
}

// Linkify is archive_entry_linkify().
func (res *ArchiveLinkResolver) Linkify(e *ArchiveEntry) {
	if e.Nlink == 1 {
		return
	}
	if e.Filetype == AEIFDIR || e.Filetype == AEIFBLK || e.Filetype == AEIFCHR {
		return
	}
	key := [2]uint64{e.Dev, e.Ino}
	if canonical, ok := res.seen[key]; ok {
		e.Size = 0
		e.Hardlink = canonical
		e.Symlink = ""
		return
	}
	res.seen[key] = e.Pathname
}
