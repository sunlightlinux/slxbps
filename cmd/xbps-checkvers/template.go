package main

import (
	"bytes"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// The template reader of xbps-checkvers. It is not a shell: it looks at
// the lines of a template for the first three assignments to pkgname,
// version and revision, expanding $var, ${var}, ${var<modifier>} and
// $(command) on the way with rules of its own. What a template yields
// is what the C code yields, and the functions below follow it pointer
// by pointer, with indices into the file's text for the pointers: where
// the C code looks at the byte after a value, or lets a length wrap, so
// does this.

// failure is how reading a template ends the program: with a message on
// stderr and exit status 1, or, when sig is set, killed by that signal
// (after glibc's message, for a failed assert()).
type failure struct {
	msg    string
	sig    syscall.Signal
	assert string // the expression of the failed assert()
	line   int    // and its line in bin/xbps-checkvers/main.c
}

// pdkMaxKey is PDK_MAXKEY of proplib: a longer dictionary key cannot be
// stored.
const pdkMaxKey = 128

// dictSet is xbps_dictionary_set() where the key is not known to be
// short. proplib stores an empty key; nothing here can look one up, so
// it is accepted and dropped.
func dictSet(d *plist.Dict, key string, o plist.Object) bool {
	if len(key) > pdkMaxKey {
		return false
	}
	if key == "" {
		return true
	}
	return d.Set(key, o)
}

// cstr is a C string: text ends at its first NUL byte.
func cstr(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// at is buf[i] of a NUL-terminated buffer.
func at(buf []byte, i int) byte {
	if i < 0 || i >= len(buf) {
		return 0
	}
	return buf[i]
}

func index(buf []byte, from int, c byte) int {
	if from > len(buf) {
		return -1
	}
	i := bytes.IndexByte(buf[from:], c)
	if i < 0 {
		return -1
	}
	return from + i
}

// isalnum and isspace are those of the C locale.
func isalnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

func isspace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// strncmpEq is strncmp(lit, key, len(key)) == 0 for a key taken from
// the middle of a text: true when key is a prefix of lit, the empty
// one included. "pkg=" and "p=" count as pkgname.
func strncmpEq(lit string, key []byte) bool {
	return len(key) <= len(lit) && lit[:len(key)] == string(key)
}

// template is what rcv_get_pkgver() and rcv_sh_substitute() share.
type template struct {
	fname string
	buf   []byte
	env   *plist.Dict
	// sh runs a $(command) and returns the first line of its output,
	// and whether it started and exited with status 0.
	sh func(cmd string) ([]byte, bool)
	// dbg is told every assignment.
	dbg func(key, val string)
}

// shSubstitute is rcv_sh_substitute(): the value at buf[str:str+n] with
// its references expanded.
func (t *template) shSubstitute(str, n int) ([]byte, *failure) {
	buf := t.buf
	end := str + n
	var out []byte
	err1 := &failure{msg: "ERROR: syntax error: in file '" + t.fname + "'\n"}

	for p := str; at(buf, p) != 0 && p < end; p++ {
		if buf[p] == '$' && p+1 < end {
			var ref, reflen int
			p++
			switch at(buf, p) {
			case '(':
				p++
				for ref = p; at(buf, p) != 0 && p < end && buf[p] != ')'; p++ {
				}
				if at(buf, p) != ')' {
					return nil, err1
				}
				cmd := string(buf[ref:p])
				line, ok := t.sh(cmd)
				out = append(out, line...)
				if !ok {
					// Upstream ends this message with the text of
					// whatever errno was left behind by something
					// else; on a Void system that is ENOENT.
					return nil, &failure{msg: "ERROR: Shell cmd failed: '" + cmd +
						"' for template '" + t.fname + "': No such file or directory\n"}
				}
				continue
			case '{':
				p++
				for ref = p; at(buf, p) != 0 && p < end && (isalnum(buf[p]) || buf[p] == '_'); p++ {
				}
				reflen = p - ref
				switch at(buf, p) {
				case '/', '%', '#', ':':
					// A modifier: skipped, the variable is used
					// as it is.
					for ; at(buf, p) != 0 && p < end && buf[p] != '}'; p++ {
					}
					if at(buf, p) != '}' {
						return nil, err1
					}
				case '}':
				default:
					return nil, err1
				}
			default:
				for ref = p; at(buf, p) != 0 && p < end && (isalnum(buf[p]) || buf[p] == '_'); p++ {
				}
				reflen = p - ref
				p--
			}
			if reflen != 0 {
				if reflen >= 1024 {
					return nil, &failure{msg: "ERROR: out of memory\n"}
				}
				if val, ok := t.env.GetString(string(buf[ref : ref+reflen])); ok {
					out = append(out, val...)
				} else {
					out = append(out, "NULL"...)
				}
				continue
			}
			// No name: the byte the scan stopped at is copied, the
			// '$' itself or the '}' of "${}".
		}
		out = append(out, buf[p])
	}
	return cstr(out), nil
}

// getPkgver is rcv_get_pkgver(): walk the lines, store every assignment
// in env, stop after the third one to pkgname, version or revision.
func (t *template) getPkgver() *failure {
	buf := t.buf
	vars := 0

	for ptr := 0; ptr < len(buf); {
		c := buf[ptr]
		skip := c == '#' || c == '.' || c == 'u' && bytes.HasPrefix(buf[ptr:], []byte("unset"))
		if c == '\n' {
			ptr++
			continue
		}
		// The '=' is looked for in the rest of the file, not of the
		// line: a line without one borrows the next one's.
		e := -1
		if !skip {
			e = index(buf, ptr, '=')
		}
		if e >= 0 {
			p := index(buf, ptr, '\n')
			if p < 0 {
				return &failure{sig: syscall.SIGABRT, assert: "p", line: 333}
			}
			k, v := ptr, e+1
			klen := e - k
			// Negative when the '=' is on a later line; the C length
			// is unsigned and wraps, v+vlen is p all the same.
			vlen := p - v

			if at(buf, v) == '"' && vlen == 1 {
				// A value that opens a quote and ends the line: go
				// past the first quote, then to the next line.
				for buf[ptr] != '"' {
					ptr++
				}
				ptr++
				goto nextline
			}
			if at(buf, v) == '"' {
				v++
				vlen--
			}
			if at(buf, v+vlen-1) == '"' {
				vlen--
			}
			if comment := index(buf, v, '#'); comment >= 0 && comment < p && comment > v && buf[comment-1] == ' ' {
				for at(buf, v+vlen-1) != '#' {
					vlen--
				}
				vlen--
				for isspace(at(buf, v+vlen-1)) {
					vlen--
				}
			}
			if vlen == 0 {
				goto nextline
			}
			key := buf[k : k+klen]
			var val []byte
			if d := index(buf, v, '$'); d >= 0 && d < v+vlen {
				var f *failure
				if val, f = t.shSubstitute(v, vlen); f != nil {
					return f
				}
			} else if vlen < 0 {
				// strndup() with the wrapped length: all the rest.
				val = buf[v:]
			} else {
				val = buf[v : v+vlen]
			}
			if !dictSet(t.env, string(key), plist.String(val)) {
				return &failure{msg: "ERROR: xbps_dictionary_set failed"}
			}
			t.dbg(string(key), string(val))

			if strncmpEq("pkgname", key) || strncmpEq("version", key) || strncmpEq("revision", key) {
				vars++
			}
			if vars > 2 {
				return nil
			}
		}
	nextline:
		nl := index(buf, ptr, '\n')
		if nl < 0 {
			// strchr() returns NULL and the C code reads at NULL+1.
			return &failure{sig: syscall.SIGSEGV}
		}
		ptr = nl + 1
	}
	return nil
}

// checkReverts is check_reverts(): whether a word of reverts is a
// prefix of repover. An empty word, as two spaces in a row or a leading
// one make, is a prefix of anything.
func checkReverts(repover, reverts string) bool {
	n := len(reverts)
	if n == 0 {
		return false
	}
	for s := 0; s < n; {
		e := n
		if i := index([]byte(reverts), s, ' '); i >= 0 {
			e = i
		}
		w := reverts[s:e]
		if len(repover) >= len(w) && repover[:len(w)] == w {
			return true
		}
		s = e + 1
	}
	return false
}
