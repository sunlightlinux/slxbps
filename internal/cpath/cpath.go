// Package cpath has the path functions of the alternatives code as the
// C xbps wrote them, and realpath(3) and dirname(3) as glibc has them.
// Their results end up in symlinks, in packages and in messages, and
// they are not what path.Clean, path.Dir, filepath.Rel or filepath.Abs
// return.
package cpath

import "strings"

// Dirname is dirname(3) of glibc: trailing slashes are not part of the
// last component, a path without a slash is in ".".
func Dirname(p string) string {
	if p == "" {
		return "."
	}
	t := strings.TrimRight(p, "/")
	if t == "" {
		return "/"
	}
	i := strings.LastIndexByte(t, '/')
	if i < 0 {
		return "."
	}
	t = strings.TrimRight(t[:i], "/")
	if t == "" {
		return "/"
	}
	return t
}

// cstr is the C string in b: up to the first NUL.
func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// hasPrefixOrIs is upstream's pair of tests
// strncmp(p, pfx+"/", n) == 0 || strncmp(p, pfx, n) == 0: the string
// starts with pfx followed by a slash, or is pfx.
func hasPrefixOrIs(p []byte, pfx string) bool {
	s := cstr(p)
	return strings.HasPrefix(s, pfx+"/") || s == pfx
}

// normpath is normpath(), kept as upstream wrote it and not replaced by
// path.Clean: its result is printed in messages, and it differs from a
// clean path (three slashes become two, for one). The buffer keeps its
// length, with a NUL where the string ends, because upstream's loop
// steps over the terminator it has just written.
func normpath(b []byte) {
restart:
	seg := -1
	for p := 0; p < len(b) && b[p] != 0; p++ {
		switch {
		case hasPrefixOrIs(b[p:], "/.."):
			dst := p
			if seg >= 0 {
				dst = seg
			}
			n := copy(b[dst:], b[p+3:])
			for i := dst + n; i < len(b); i++ {
				b[i] = 0
			}
			goto restart
		case hasPrefixOrIs(b[p:], "/."):
			copy(b[p:], append([]byte(cstr(b[p+2:])), 0))
		case strings.HasPrefix(cstr(b[p:]), "//") || cstr(b[p:]) == "/":
			copy(b[p:], append([]byte(cstr(b[p+1:])), 0))
		}
		if b[p] == '/' {
			seg = p
		}
	}
}

// Norm returns s after normpath().
func Norm(s string) string {
	b := append([]byte(s), 0)
	normpath(b)
	return cstr(b)
}

// Rel is relpath(): to, relative to the directory of from. Both are
// absolute and already normalized.
func Rel(from, to string) string {
	i, p := 0, 0
	for i < len(from) && i < len(to) && from[i] == to[i] {
		if to[i] == '/' {
			p = i
		}
		i++
	}
	up := -1
	for pos := i - 1; pos >= 0 && pos < len(from); up++ {
		n := strings.IndexByte(from[pos+1:], '/')
		if n < 0 {
			up++
			break
		}
		pos += 1 + n
	}
	if up < 0 {
		up = 0
	}
	rel := strings.Repeat("../", up)
	if p < len(to) {
		rel += to[p+1:]
	}
	return rel
}
