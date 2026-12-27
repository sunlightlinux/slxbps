package xbps

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// zstdFrame puts data into a frame of raw blocks, and of repeated bytes
// where a block is all one, behind the header given.
func zstdFrame(header, data []byte) []byte {
	out := append([]byte{0x28, 0xb5, 0x2f, 0xfd}, header...)
	for first := true; first || len(data) > 0; first = false {
		c := data[:min(len(data), 128<<10)]
		data = data[len(c):]
		typ, body := uint32(0), c
		if len(c) > 0 && bytes.Count(c, c[:1]) == len(c) {
			typ, body = 1, c[:1]
		}
		h := typ<<1 | uint32(len(c))<<3
		if len(data) == 0 {
			h |= 1
		}
		out = append(out, byte(h), byte(h>>8), byte(h>>16))
		out = append(out, body...)
	}
	return out
}

// libzstd takes windows up to 128 MiB, whether the header gives the
// window or, in a frame of one segment, the content does.
func TestZstdWindowAsLibzstd(t *testing.T) {
	var plain bytes.Buffer
	tw := tar.NewWriter(&plain)
	tw.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0o644, Size: 2})
	tw.Write([]byte("hi"))
	tw.Close()
	window := func(descriptor byte) []byte {
		return zstdFrame([]byte{0, descriptor}, plain.Bytes())
	}
	// The size of the content is in the header as well. libzstd takes
	// this one, see doc/divergences.md.
	sized := func(descriptor byte) []byte {
		return zstdFrame(binary.LittleEndian.AppendUint64([]byte{0xc0, descriptor}, uint64(plain.Len())), plain.Bytes())
	}
	single := func(size int) []byte {
		data := make([]byte, size)
		copy(data, plain.Bytes())
		return zstdFrame(binary.LittleEndian.AppendUint64([]byte{0xe0}, uint64(size)), data)
	}
	// An archive whose start is in one frame and the rest, padded to a
	// size, in a frame of one segment behind it and a skippable frame.
	later := func(size int) []byte {
		var out bytes.Buffer
		zw, err := zstd.NewWriter(&out, zstd.WithEncoderCRC(true))
		if err != nil {
			t.Fatal(err)
		}
		zw.Write(plain.Bytes()[:600])
		zw.Close()
		rest := make([]byte, size)
		copy(rest, plain.Bytes()[600:])
		out.Write([]byte{0x50, 0x2a, 0x4d, 0x18, 3, 0, 0, 0, 'x', 'y', 'z'})
		return append(out.Bytes(), zstdFrame(binary.LittleEndian.AppendUint64([]byte{0xe0}, uint64(size)), rest)...)
	}
	for name, c := range map[string]struct {
		in []byte
		ok bool
	}{
		"window of 128 MiB":          {window(17 << 3), true},
		"window of 144 MiB":          {window(17<<3 | 1), false},
		"window of 512 MiB":          {window(19 << 3), false},
		"128 MiB, size given":        {sized(17 << 3), true},
		"144 MiB, size given":        {sized(17<<3 | 1), false},
		"segment of 1 MiB":           {single(1 << 20), true},
		"segment of 129 MiB":         {single(129 << 20), false},
		"segment of 128 MiB+":        {single(1<<27 + 2), false},
		"a later segment of 1 MiB":   {later(1 << 20), true},
		"a later segment of 129 MiB": {later(129 << 20), false},
	} {
		ar, err := NewArchive(bytes.NewReader(c.in))
		if err == nil {
			for err == nil {
				_, err = ar.Next()
			}
			if err == io.EOF {
				err = nil
			}
			ar.Close()
		}
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want accepted %v", name, err, c.ok)
		}
	}
}
