package xbps

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// bzip2Samples are streams whose end leaves 0 to 7 bits of the last byte
// unused.
var bzip2Samples = []struct {
	fill int
	text string
	hex  string
}{
	{0, "payload 0", "425a6839314159265359ebaae8110000039980400040002404c0202000220627a84302164e802f177245385090ebaae811"},
	{1, "payload 10", "425a6839314159265359f3d6101f0000041980400060002404c020200031064c4103469ea62b7cc05e2ee48a70a121e7ac203e"},
	{2, "payload 1010", "425a68393141592653595340da920000051980400060002404c02020002207a8d3420c988c22c5c9bd3c5dc914e142414d036a48"},
	{3, "payload 11", "425a6839314159265359f7170da80000041980400020002404c0202000310c082066a68b34e24178bb9229c28487b8b86d40"},
	{4, "payload 101", "425a683931415926535933eff4bc0000049980400060002404c020200031064c41034c270d09a918f17724538509033eff4bc0"},
	{5, "payload 110", "425a6839314159265359e53728d70000049980400060002404c020200031064c4103469ea628b7cc05e2ee48a70a121ca6e51ae0"},
	{6, "payload 121", "425a6839314159265359931d6ab30000049980400030002404c02020002207a8d3420c988ca05c9bd3c5dc914e142424c75aacc0"},
	{7, "payload 111", "425a6839314159265359e1f635600000049980400020002404c0202000310c082066a68b368e24178bb9229c284870fb1ab000"},
}

// What follows a bzip2 stream and is not the start of another one is
// left alone, whatever it looks like; a stream that is damaged or cut
// short is an error, as is one that follows another.
func TestBzip2Streams(t *testing.T) {
	read := func(in []byte) (string, error) {
		b, err := io.ReadAll(newBzip2Streams(bufio.NewReader(iotest.OneByteReader(bytes.NewReader(in)))))
		return string(b), err
	}
	empty, _ := hex.DecodeString("425a6839177245385090" + "00000000")
	if got, err := read(append(bytes.Repeat(empty, 200), "BZh9 and junk"...)); got != "" || err != nil {
		t.Errorf("empty streams: %q, %v", got, err)
	}
	for _, s := range bzip2Samples {
		b, err := hex.DecodeString(s.hex)
		if err != nil {
			t.Fatal(err)
		}
		for _, junk := range []string{"", "x", "B", "BZ", "BZh", "BZh9", "BZhx", "junk after the end of it", "BZh9junkjunkjunk",
			"BZh01AY&SYjunkjunk", "BZh91AY&SY", "BZh91AY&SYxxx", "BZx91AY&SYjunkjunk", strings.Repeat("\x00", 100)} {
			if got, err := read(append(bytes.Clone(b), junk...)); got != s.text || err != nil {
				t.Errorf("fill %d, then %q: %q, %v", s.fill, junk, got, err)
			}
			if got, err := read(slices.Concat(b, bytes.Repeat(empty, 3), b, empty, []byte(junk))); got != s.text+s.text || err != nil {
				t.Errorf("fill %d and empty ones, then %q: %q, %v", s.fill, junk, got, err)
			}
			two := append(append(bytes.Clone(b), b...), junk...)
			if got, err := read(two); got != s.text+s.text || err != nil {
				t.Errorf("fill %d twice, then %q: %q, %v", s.fill, junk, got, err)
			}
		}
		for n := 1; n < len(b); n++ {
			if _, err := read(b[:n]); err == nil {
				t.Errorf("fill %d: %d of %d bytes are read without an error", s.fill, n, len(b))
			}
			// The second one is a stream once it has 14 bytes.
			if _, err := read(append(bytes.Clone(b), b[:n]...)); (err != nil) != (n >= 14) {
				t.Errorf("fill %d: a second one of %d bytes: %v", s.fill, n, err)
			}
		}
		for i := 4; i < len(b)-1; i++ {
			bad := bytes.Clone(b)
			bad[i] ^= 0xff
			for _, tail := range []string{"", "x", "BZh9junkjunkjunk"} {
				if got, err := read(append(bytes.Clone(bad), tail...)); err == nil && got != s.text {
					t.Errorf("fill %d: byte %d changed, then %q: %q and no error", s.fill, i, tail, got)
				}
			}
		}
	}
}

// A bzip2 block of no bytes is an error. If it were not, the reader would
// go on to the next block, or stream, and bzip2Input would not look at
// what is between them.
func TestBzip2EmptyBlock(t *testing.T) {
	var bits strings.Builder
	put := func(n int, v uint64) { fmt.Fprintf(&bits, "%0*b", n, v) }
	put(48, bzip2Block)
	put(32, 0)     // checksum
	put(1, 0)      // not randomized
	put(24, 0)     // origPtr
	put(16, 1<<15) // of the 256 bytes the first 16 are used
	put(16, 1<<15) // and of those the first
	put(3, 2)      // tables
	put(15, 1)     // selectors
	put(1, 0)      // the first table
	for range 2 {  // the lengths of the codes 0, 10 and 11
		put(5, 1)
		put(1, 0)
		put(3, 0b100) // one longer
		put(1, 0)
	}
	put(2, 0b11) // the end of the block
	put(48, bzip2End)
	put(32, 0)
	for bits.Len()%8 != 0 {
		put(1, 0)
	}
	in := []byte("BZh9")
	for s := bits.String(); s != ""; s = s[8:] {
		b, err := strconv.ParseUint(s[:8], 2, 8)
		if err != nil {
			t.Fatal(err)
		}
		in = append(in, byte(b))
	}
	for _, tail := range []string{"", "x"} {
		got, err := io.ReadAll(newBzip2Streams(bufio.NewReader(strings.NewReader(string(in) + tail))))
		if len(got) != 0 || err == nil || !strings.Contains(err.Error(), "origPtr out of bounds") {
			t.Errorf("then %q: %q, %v", tail, got, err)
		}
	}
}

// bzip2Tar is a tar archive with "text" in "./props.plist".
const bzip2Tar = "425a68393141592653594087a0aa00005b7b80c98000014001ed0008006224de40080820005432881a34d3d046" +
	"6a604924da834d000d0dfd2441082162108cbc6b46bee740860630a4e6e27611b3484d22c6f492dca0aaca145a" +
	"ec17fa5d98be10920645dc914e14241021e82a80"

// An archive opens with something behind its gzip or bzip2 stream, as it
// does for xbps 0.60.7.
func TestOpenArchiveTail(t *testing.T) {
	bz, err := hex.DecodeString(bzip2Tar)
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	if _, err := io.Copy(w, bzip2.NewReader(bytes.NewReader(bz))); err != nil {
		t.Fatal(err)
	}
	w.Close()
	for name, in := range map[string][]byte{"gzip": gz.Bytes(), "bzip2": bz} {
		for _, tail := range []string{"", "x", "BZ", "BZh9junkjunkjunk", "\x1f\x8b\x08", "\x1f\x8b\x08\xe0junkjunkjunk",
			"\x1f\x8b\x08\x08junkjunkjunk"} {
			a, err := NewArchive(strings.NewReader(string(in) + tail))
			if err != nil {
				t.Errorf("%s, then %q: %v", name, tail, err)
				continue
			}
			hdr, err := a.Next()
			if err != nil {
				t.Errorf("%s, then %q: %v", name, tail, err)
				continue
			}
			if s, err := readEntry(a, hdr); s != "text" || err != nil {
				t.Errorf("%s, then %q: %q, %v", name, tail, s, err)
			}
			a.Close()
		}
	}
}

// The members of a gzip stream.
func TestGzipMembers(t *testing.T) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	io.WriteString(w, "text")
	w.Close()
	one := buf.Bytes()
	for _, c := range []struct {
		name, tail, want string
		err              bool
	}{
		{"nothing", "", "text", false},
		{"another", string(one), "texttext", false},
		{"one byte", "\x1f", "text", false},
		{"a magic number", "\x1f\x8b\x08", "text", false},
		{"nine bytes of a header", "\x1f\x8b\x08\x00junkj", "text", false},
		{"a reserved flag", "\x1f\x8b\x08\xe0junkjunkjunk", "text", false},
		{"a name without an end", "\x1f\x8b\x08\x08junkjunkjunk", "text", false},
		{"an extra field that is not there", "\x1f\x8b\x08\x04junkju\xff\xffx", "text", true},
		{"an extra field and a name that are not there", "\x1f\x8b\x08\x0cjunkju\xff\xffx", "text", false},
		{"an extra field without a length", "\x1f\x8b\x08\x04junkju\xff", "text", false},
		{"another method", "\x1f\x8b\x07\x00junkjunkjunk", "text", false},
		{"a header and no data", "\x1f\x8b\x08\x00junkju", "text", true},
		{"a header and junk", "\x1f\x8b\x08\x00junkju\xff\xff\xff\xff", "text", true},
	} {
		br := bufio.NewReader(strings.NewReader(string(one) + c.tail))
		zr, err := gzip.NewReader(br)
		if err != nil {
			t.Fatal(err)
		}
		zr.Multistream(false)
		got, err := io.ReadAll(&gzipMembers{zr, br})
		if string(got) != c.want || (err != nil) != c.err {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
}
