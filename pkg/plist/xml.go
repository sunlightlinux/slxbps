package plist

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrSyntax is returned for anything proplib would refuse to
// internalize. proplib reports no position and no reason either (it
// returns NULL, and xbps turns that into EINVAL), so neither do we.
var ErrSyntax = errors.New("plist: invalid property list")

// errnoError is the ErrSyntax of the two refusals that leave an errno
// behind, which the tools print and end with: ERANGE, of strtoll() and
// strtoul(), for an <integer> or the size of <data> that does not fit in
// 64 bits, and ENOMEM, of malloc(), for a size there can be no memory for.
type errnoError syscall.Errno

func (e errnoError) Error() string        { return "plist: " + syscall.Errno(e).Error() }
func (e errnoError) Is(target error) bool { return target == ErrSyntax }
func (e errnoError) Unwrap() error        { return syscall.Errno(e) }

// MaxKey is PDK_MAXKEY: proplib refuses dictionary keys longer than this.
const MaxKey = 128

// maxDepth bounds nesting. proplib parses iteratively and has no limit;
// this parser recurses, so a hostile file must not be able to exhaust
// the stack. Real xbps data nests five or six levels deep.
const maxDepth = 512

// maxAlloc is more than a process can have: the address space of the
// largest machines XBPS is built for has 48 bits.
const maxAlloc = 1 << 48

const xmlHeader = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
	"<!DOCTYPE plist PUBLIC \"-//Apple Computer//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
	"<plist version=\"1.0\">\n"

// Externalize returns the XML representation of o exactly as
// prop_dictionary_externalize()/prop_array_externalize() produce it.
func Externalize(o Object) []byte {
	var b bytes.Buffer
	b.WriteString(xmlHeader)
	externalize(&b, o, 0)
	b.WriteString("</plist>\n")
	return b.Bytes()
}

func indent(b *bytes.Buffer, depth int) {
	for i := 0; i < depth; i++ {
		b.WriteByte('\t')
	}
}

func writeEncoded(b *bytes.Buffer, s string) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '&':
			b.WriteString("&amp;")
		default:
			b.WriteByte(c)
		}
	}
}

func externalize(b *bytes.Buffer, o Object, depth int) {
	switch v := o.(type) {
	case String:
		indent(b, depth)
		if len(v) == 0 {
			b.WriteString("<string/>\n")
			return
		}
		b.WriteString("<string>")
		writeEncoded(b, string(v))
		b.WriteString("</string>\n")
	case Bool:
		indent(b, depth)
		if v {
			b.WriteString("<true/>\n")
		} else {
			b.WriteString("<false/>\n")
		}
	case Number:
		indent(b, depth)
		b.WriteString("<integer>")
		if v.Unsigned {
			b.WriteString(strconv.FormatUint(v.U, 10))
		} else {
			b.WriteString(strconv.FormatInt(v.S, 10))
		}
		b.WriteString("</integer>\n")
	case Data:
		indent(b, depth)
		if len(v) == 0 {
			b.WriteString("<data/>\n")
			return
		}
		b.WriteString("<data>")
		b.WriteString(base64.StdEncoding.EncodeToString(v))
		b.WriteString("</data>\n")
	case *Array:
		indent(b, depth)
		if v.Len() == 0 {
			b.WriteString("<array/>\n")
			return
		}
		b.WriteString("<array>\n")
		for _, it := range v.items {
			externalize(b, it, depth+1)
		}
		indent(b, depth)
		b.WriteString("</array>\n")
	case *Dict:
		indent(b, depth)
		if v.Len() == 0 {
			b.WriteString("<dict/>\n")
			return
		}
		b.WriteString("<dict>\n")
		for _, e := range v.ents {
			indent(b, depth+1)
			b.WriteString("<key>")
			writeEncoded(b, e.key)
			b.WriteString("</key>\n")
			externalize(b, e.val, depth+1)
		}
		indent(b, depth)
		b.WriteString("</dict>\n")
	}
}

// parser mirrors struct _prop_object_internalize_context. The input is
// treated as a C string: a NUL byte ends it.
//
// The strings of what is parsed are pieces of s with whole, and copies
// without: a piece keeps all of s in memory.
type parser struct {
	s     string
	pos   int
	whole bool
	// Without whole, copies of the last keys, by their first and last
	// byte and length: most dictionaries of a list have the same ones.
	keys [64]string

	tagName  string
	tagEnd   bool // tag found was an end tag
	tagEmpty bool // <tag/>
	tagAttr  string
	attrVal  string
	hasAttr  bool

	errno syscall.Errno // what a refusal left behind, see errnoError

	// The entries of the dictionaries and the elements of the arrays
	// being read, those of the innermost last: each gets a slice of its
	// own, of the size it needs, when its end is reached.
	ents  []entry
	items []Object
}

const (
	wantStart = iota
	wantEnd
	wantEither
)

func (p *parser) at(i int) byte {
	if i < len(p.s) {
		return p.s[i]
	}
	return 0
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func (p *parser) skipComment() bool {
	for i := p.pos; p.at(i) != 0; i++ {
		if p.s[i] == '-' && p.at(i+1) == '-' && p.at(i+2) == '>' {
			p.pos = i + 3
			return true
		}
	}
	return false
}

// endTag is findTag(name, wantEnd) for the end tag that most often
// follows at once, "</name>".
func (p *parser) endTag(name string) bool {
	rest := p.s[p.pos:]
	if n := len(name); len(rest) > n+2 && rest[0] == '<' && rest[1] == '/' && rest[2:n+2] == name && rest[n+2] == '>' {
		p.pos += n + 3
		return true
	}
	return p.findTag(name, wantEnd)
}

// findTag is _prop_object_internalize_find_tag: locate the next tag,
// optionally requiring a name, and leave pos just past it.
func (p *parser) findTag(name string, want int) bool {
	for {
		s, cp := p.s, p.pos
		for cp < len(s) && isSpace(s[cp]) {
			cp++
		}
		if p.at(cp) != '<' {
			return false
		}
		cp++
		if p.at(cp) == 0 {
			return false
		}
		if p.at(cp) == '!' {
			if p.at(cp+1) != '-' || p.at(cp+2) != '-' {
				return false
			}
			if want == wantEnd {
				return false
			}
			p.pos = cp + 3
			if !p.skipComment() {
				return false
			}
			continue
		}
		if p.at(cp) == '/' {
			if want != wantEnd && want != wantEither {
				return false
			}
			cp++
			if p.at(cp) == 0 {
				return false
			}
			p.tagEnd = true
		} else {
			if want != wantStart && want != wantEither {
				return false
			}
			p.tagEnd = false
		}
		start := cp
		for cp < len(s) && !isSpace(s[cp]) && s[cp] != '/' && s[cp] != '>' {
			cp++
		}
		if cp == len(s) {
			return false
		}
		p.tagName = p.s[start:cp]
		if name != "" && p.tagName != name {
			return false
		}
		if p.at(cp) == '/' {
			if p.tagEnd {
				return false
			}
			p.tagEmpty = true
			cp++
			if p.at(cp) != '>' {
				return false
			}
		} else {
			p.tagEmpty = false
		}
		if p.at(cp) == '>' {
			p.tagAttr, p.hasAttr = "", false
			p.pos = cp + 1
			return true
		}
		// One attribute: name="value".
		cp++
		for isSpace(p.at(cp)) {
			cp++
		}
		if p.at(cp) == 0 {
			return false
		}
		astart := cp
		for c := p.at(cp); !isSpace(c) && c != '='; c = p.at(cp) {
			if c == 0 {
				return false
			}
			cp++
		}
		p.tagAttr, p.hasAttr = p.s[astart:cp], true
		cp++
		if p.at(cp) != '"' {
			return false
		}
		cp++
		if p.at(cp) == 0 {
			return false
		}
		vstart := cp
		for p.at(cp) != '"' {
			if p.at(cp) == 0 {
				return false
			}
			cp++
		}
		p.attrVal = p.s[vstart:cp]
		cp++
		if p.at(cp) != '>' {
			return false
		}
		p.pos = cp + 1
		return true
	}
}

// decodeString is _prop_object_internalize_decode_string: read
// character data up to the next '<', decoding the five XML entities.
func (p *parser) decodeString(limit int) (string, bool) {
	end := strings.IndexByte(p.s[p.pos:], '<')
	if end < 0 {
		return "", false
	}
	raw := p.s[p.pos : p.pos+end]
	if strings.IndexByte(raw, '&') >= 0 {
		var ok bool
		if raw, ok = decodeEntities(raw); !ok {
			return "", false
		}
	}
	if limit >= 0 && len(raw) > limit {
		return "", false
	}
	p.pos += end
	return raw, true
}

// ownKey is a copy of key, which may be used already for another one.
func (p *parser) ownKey(key string) string {
	if key == "" {
		return ""
	}
	own := &p.keys[(int(key[0])*7+int(key[len(key)-1])*3+len(key))%len(p.keys)]
	if *own != key {
		*own = strings.Clone(key)
	}
	return *own
}

func decodeEntities(raw string) (string, bool) {
	var out strings.Builder
	out.Grow(len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '&' {
			out.WriteByte(c)
			i++
			continue
		}
		rest := raw[i:]
		switch {
		case strings.HasPrefix(rest, "&amp;"):
			c, i = '&', i+5
		case strings.HasPrefix(rest, "&lt;"):
			c, i = '<', i+4
		case strings.HasPrefix(rest, "&gt;"):
			c, i = '>', i+4
		case strings.HasPrefix(rest, "&apos;"):
			c, i = '\'', i+6
		case strings.HasPrefix(rest, "&quot;"):
			c, i = '"', i+6
		default:
			return "", false
		}
		out.WriteByte(c)
	}
	return out.String(), true
}

// parseObject internalizes the object whose start tag findTag just
// consumed.
func (p *parser) parseObject(depth int) (Object, bool) {
	if depth > maxDepth {
		return nil, false
	}
	switch p.tagName {
	case "array":
		if p.hasAttr {
			return nil, false
		}
		a := NewArray()
		if p.tagEmpty {
			return a, true
		}
		base := len(p.items)
		for {
			if !p.findTag("", wantEither) {
				return nil, false
			}
			if p.tagEnd {
				if p.tagName != "array" {
					return nil, false
				}
				a.items = append(a.items, p.items[base:]...)
				p.items = p.items[:base]
				return a, true
			}
			o, ok := p.parseObject(depth + 1)
			if !ok {
				return nil, false
			}
			p.items = append(p.items, o)
		}
	case "dict":
		if p.hasAttr {
			return nil, false
		}
		d := NewDict()
		if p.tagEmpty {
			return d, true
		}
		base := len(p.ents)
		for {
			if !p.findTag("", wantEither) {
				return nil, false
			}
			if p.tagEnd {
				if p.tagName != "dict" {
					return nil, false
				}
				d.ents = append(d.ents, p.ents[base:]...)
				p.ents = p.ents[:base]
				return d, true
			}
			if p.tagName != "key" || p.tagEmpty {
				return nil, false
			}
			key, ok := p.decodeString(MaxKey)
			if !ok {
				return nil, false
			}
			if !p.whole {
				key = p.ownKey(key)
			}
			if !p.endTag("key") || !p.findTag("", wantStart) {
				return nil, false
			}
			o, ok := p.parseObject(depth + 1)
			if !ok {
				return nil, false
			}
			if n := len(p.ents); n == base || p.ents[n-1].key < key {
				// What a file holds comes in this order.
				p.ents = append(p.ents, entry{key, o})
				continue
			}
			// Another order, or a key that is there already.
			of := Dict{ents: p.ents[base:]}
			of.Set(key, o)
			p.ents = append(p.ents[:base], of.ents...)
		}
	case "true", "false":
		if p.hasAttr || !p.tagEmpty {
			return nil, false
		}
		return Bool(p.tagName == "true"), true
	case "string":
		if p.tagEmpty {
			return String(""), true
		}
		if p.hasAttr {
			return nil, false
		}
		s, ok := p.decodeString(-1)
		if !ok || !p.endTag("string") {
			return nil, false
		}
		if !p.whole {
			s = strings.Clone(s)
		}
		return String(s), true
	case "integer":
		if p.hasAttr || p.tagEmpty {
			return nil, false
		}
		n, ok := p.parseNumber()
		if !ok || !p.endTag("integer") {
			return nil, false
		}
		return n, true
	case "data":
		if p.tagEmpty {
			return Data(nil), !p.hasAttr
		}
		// The one attribute proplib takes says how long the data
		// is, which then has to be so.
		var size uint64
		sized := p.hasAttr
		if sized {
			if p.tagAttr != "size" {
				return nil, false
			}
			var ok bool
			if size, ok = p.dataSize(p.attrVal); !ok {
				return nil, false
			}
		}
		d, ok := p.parseData()
		if !ok || (sized && uint64(len(d)) != size) || !p.endTag("data") {
			return nil, false
		}
		return d, true
	}
	return nil, false
}

// parseNumber follows _prop_number_internalize: a leading '-' means
// signed, a leading "0x" means unsigned, anything else is tried as
// signed and falls back to unsigned on overflow. Digits are read the
// way strtoll(s, &end, 0) reads them, so a leading 0 selects octal.
func (p *parser) parseNumber() (Number, bool) {
	i := p.pos
	// What proplib looks at before strtoll(), space included.
	minus := p.at(i) == '-'
	forceUnsigned := p.at(i) == '0' && p.at(i+1) == 'x'
	for c := p.at(i); c == ' ' || (c >= '\t' && c <= '\r'); c = p.at(i) {
		i++
	}
	neg := false
	if c := p.at(i); c == '-' || c == '+' {
		neg = c == '-'
		i++
	}
	base := uint64(10)
	isHex := func(c byte) bool {
		return (c >= '0' && c <= '9') || (c|0x20 >= 'a' && c|0x20 <= 'f')
	}
	if p.at(i) == '0' {
		switch {
		case (p.at(i+1)|0x20) == 'x' && isHex(p.at(i+2)):
			base = 16
			i += 2
		case (p.at(i+1)|0x20) == 'b' && (p.at(i+2) == '0' || p.at(i+2) == '1'):
			// As the strtoll() of C23, with which xbps is built.
			base = 2
			i += 2
		default:
			base = 8
		}
	}
	var v uint64
	overflow := false
	first := i
	for {
		c := p.at(i)
		var dgt uint64
		switch {
		case c >= '0' && c <= '9':
			dgt = uint64(c - '0')
		case c|0x20 >= 'a' && c|0x20 <= 'f':
			dgt = uint64(c|0x20-'a') + 10
		default:
			dgt = 255
		}
		if dgt >= base {
			break
		}
		if v > (^uint64(0)-dgt)/base {
			overflow = true
		} else {
			v = v*base + dgt
		}
		i++
	}
	// With no digits strtoll consumes nothing, neither space nor
	// sign, and yields 0; proplib then stores 0 and lets the end-tag
	// search decide.
	if i > first {
		p.pos = i
	}
	if overflow {
		p.errno = syscall.ERANGE
		return Number{}, false
	}
	if forceUnsigned {
		if neg {
			v = -v
		}
		return Uint(v), true
	}
	if neg {
		if v > 1<<63 {
			// proplib only tries signed when '-' is the first
			// character; behind a space it goes on to
			// strtoull(), which negates.
			if minus {
				p.errno = syscall.ERANGE
				return Number{}, false
			}
			return Uint(-v), true
		}
		return Int(-int64(v)), true
	}
	if v > 1<<63-1 {
		return Uint(v), true
	}
	return Int(int64(v)), true
}

// dataSize reads the size attribute of <data> as proplib does, which is
// with the strtoul(s, &end, 0) of C23, which knows "0b", taking all
// of s.
func (p *parser) dataSize(s string) (uint64, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg, s = s[0] == '-', s[1:]
	}
	base := 10
	switch {
	case len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X'):
		base, s = 16, s[2:]
	case len(s) > 2 && s[0] == '0' && (s[1] == 'b' || s[1] == 'B'):
		base, s = 2, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	// strtoul() stops at what is no digit, and says that the number
	// before it is too large.
	digits := 0
	for digits < len(s) {
		if _, err := strconv.ParseUint(s[digits:digits+1], base, 8); err != nil {
			break
		}
		digits++
	}
	v, err := strconv.ParseUint(s[:digits], base, 64)
	if errors.Is(err, strconv.ErrRange) {
		p.errno = syscall.ERANGE
	}
	if err != nil || digits < len(s) {
		return 0, false
	}
	if neg {
		v = -v
	}
	// SIZE_MAX, which "-1" gives, stands for 1.
	if v == math.MaxUint64 {
		v = 1
	}
	// proplib allocates that much before it looks at the data. How much
	// less than the address space is too much depends on the system.
	if v >= maxAlloc {
		p.errno = syscall.ENOMEM
		return 0, false
	}
	return v, true
}

// parseData reads base64 up to the end tag, ignoring whitespace as
// proplib does.
func (p *parser) parseData() (Data, bool) {
	var enc []byte
	i := p.pos
	for {
		c := p.at(i)
		if c == 0 {
			return nil, false
		}
		if c == '<' {
			break
		}
		i++
		if isSpace(c) {
			continue
		}
		enc = append(enc, c)
	}
	p.pos = i
	// As proplib: the last group of four is complete, made so with
	// "=". The decoder below wants them away.
	n := len(enc)
	enc = bytes.TrimRight(enc, "=")
	if pad := n - len(enc); pad > 2 || n%4 != 0 {
		return nil, false
	}
	out, err := base64.RawStdEncoding.DecodeString(string(enc))
	if err != nil {
		return nil, false
	}
	return Data(out), true
}

// Internalize parses an XML property list whose root element is either
// a dictionary or an array.
func Internalize[T []byte | string](xml T) (Object, error) {
	return internalize(string(xml), false)
}

// InternalizeWhole is InternalizeDict for a property list that is kept
// as a whole, as a repository index is, with some 300000 strings: they
// are not copied, but pieces of xml, all of which stays in memory as
// long as one of them does. Not for a list of which little is kept.
func InternalizeWhole(xml string) (*Dict, error) {
	return asDict(internalize(xml, true))
}

func internalize(xml string, whole bool) (Object, error) {
	if i := strings.IndexByte(xml, 0); i >= 0 {
		xml = xml[:i]
	}
	p := &parser{s: xml, whole: whole}
	// Skip the XML preamble: <?xml ...>, <!DOCTYPE plist ...>, comments.
	for {
		for isSpace(p.at(p.pos)) {
			p.pos++
		}
		if p.at(p.pos) != '<' {
			return nil, ErrSyntax
		}
		rest := p.s[p.pos+1:]
		if strings.HasPrefix(rest, "?xml ") || strings.HasPrefix(rest, "!DOCTYPE plist") {
			for p.at(p.pos) != '>' {
				if p.at(p.pos) == 0 {
					return nil, ErrSyntax
				}
				p.pos++
			}
			p.pos++
			continue
		}
		if strings.HasPrefix(rest, "!--") {
			p.pos += 4
			if !p.skipComment() {
				return nil, ErrSyntax
			}
			continue
		}
		break
	}
	if !p.findTag("plist", wantStart) || p.tagEmpty {
		return nil, ErrSyntax
	}
	if p.hasAttr && p.tagAttr != "version" {
		return nil, ErrSyntax
	}
	if !p.findTag("", wantStart) {
		return nil, ErrSyntax
	}
	if n := p.tagName; n != "dict" && n != "array" {
		return nil, ErrSyntax
	}
	o, ok := p.parseObject(0)
	if !ok {
		if p.errno != 0 {
			return nil, errnoError(p.errno)
		}
		return nil, ErrSyntax
	}
	if !p.findTag("plist", wantEnd) {
		return nil, ErrSyntax
	}
	return o, nil
}

// InternalizeDict parses a property list whose root is a dictionary.
func InternalizeDict[T []byte | string](xml T) (*Dict, error) {
	return asDict(Internalize(xml))
}

func asDict(o Object, err error) (*Dict, error) {
	if err != nil {
		return nil, err
	}
	d, ok := o.(*Dict)
	if !ok {
		return nil, ErrSyntax
	}
	return d, nil
}

// InternalizeArray parses a property list whose root is an array.
func InternalizeArray[T []byte | string](xml T) (*Array, error) {
	o, err := Internalize(xml)
	if err != nil {
		return nil, err
	}
	a, ok := o.(*Array)
	if !ok {
		return nil, ErrSyntax
	}
	return a, nil
}

// readMaybeGzip reads a file that is either plain or gzip-compressed,
// which is what proplib's *_internalize_from_zfile accept (gzopen reads
// both transparently).
func readMaybeGzip(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, ErrSyntax
		}
		defer zr.Close()
		out, err := io.ReadAll(zr)
		if err != nil {
			return nil, ErrSyntax
		}
		return out, nil
	}
	return b, nil
}

// DictFromFile loads a dictionary from a plain or gzip-compressed file.
// A missing file is reported with the underlying *PathError so callers
// can test errors.Is(err, fs.ErrNotExist).
func DictFromFile(path string) (*Dict, error) {
	b, err := readMaybeGzip(path)
	if err != nil {
		return nil, err
	}
	return InternalizeDict(b)
}

// ArrayFromFile loads an array from a plain or gzip-compressed file.
func ArrayFromFile(path string) (*Array, error) {
	b, err := readMaybeGzip(path)
	if err != nil {
		return nil, err
	}
	return InternalizeArray(b)
}

// WriteFile externalizes o to path the way proplib does: into a
// temporary file in the same directory, fsync'd, then renamed over the
// destination, so a crash leaves either the old file or the new one.
// The mode is 0666 filtered by the process umask, as in proplib.
func WriteFile(path string, o Object) error {
	// Before there is a temporary file, which a signal would leave.
	data := Externalize(o)
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".plist.")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	um := umask()
	if err := tmp.Chmod(os.FileMode(0o666 &^ um)); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	// rename(2) itself: os.Rename reports a directory in the way as
	// EEXIST, proplib reports what the system call says, EISDIR.
	if err := syscall.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
