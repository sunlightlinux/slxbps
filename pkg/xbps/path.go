package xbps

import "strings"

// Path helpers ported from lib/util_path.c. They are purely lexical.
// path/filepath is deliberately not used: Clean differs from
// xbps_path_clean in no case the upstream tests cover, but Rel and Join
// do differ (Join cleans, xbps_path_join does not), and these results
// end up in the package database and in symlink targets.

// PathClean is xbps_path_clean(): collapse "//", drop "." elements and
// resolve ".." lexically. An empty path becomes ".".
func PathClean(p string) string {
	rooted := strings.HasPrefix(p, "/")
	d := make([]byte, 0, len(p)+1)
	i, dotdot := 0, 0
	if rooted {
		d = append(d, '/')
		i, dotdot = 1, 1
	}
	min := 0
	if rooted {
		min = 1
	}
	at := func(j int) byte {
		if j < len(p) {
			return p[j]
		}
		return 0
	}
	for i < len(p) {
		switch {
		case p[i] == '/':
			i++
		case p[i] == '.' && (at(i+1) == 0 || at(i+1) == '/'):
			i++
		case p[i] == '.' && at(i+1) == '.' && (at(i+2) == 0 || at(i+2) == '/'):
			i += 2
			if len(d) > dotdot {
				n := len(d) - 1
				for n > dotdot && d[n] != '/' {
					n--
				}
				d = d[:n]
			} else if !rooted {
				if len(d) > 0 {
					d = append(d, '/')
				}
				d = append(d, '.', '.')
				dotdot = len(d)
			}
		default:
			if len(d) > min {
				d = append(d, '/')
			}
			for ; i < len(p) && p[i] != '/'; i++ {
				d = append(d, p[i])
			}
		}
	}
	if len(d) == 0 {
		return "."
	}
	return string(d)
}

// PathRel is xbps_path_rel(): the relative path that leads from the
// directory containing "from" to "to". Both are cleaned first.
func PathRel(from, to string) string {
	f, t := PathClean(from), PathClean(to)
	i, suffix := 0, 0
	for i < len(f) && i < len(t) && f[i] == t[i] {
		if t[i] == '/' {
			suffix = i
		}
		i++
	}
	var b strings.Builder
	for n := strings.Count(f[i:], "/"); n > 0; n-- {
		b.WriteString("../")
	}
	if suffix < len(t) {
		b.WriteString(t[suffix+1:])
	}
	return b.String()
}

// PathJoin is xbps_path_join(): concatenate with exactly one '/'
// between elements, without cleaning.
func PathJoin(elems ...string) string {
	var b strings.Builder
	for n, e := range elems {
		if n > 0 {
			s := b.String()
			if len(s) > 0 && s[len(s)-1] != '/' {
				b.WriteByte('/')
			}
			if b.Len() > 0 && strings.HasPrefix(e, "/") {
				e = e[1:]
			}
		}
		b.WriteString(e)
	}
	return b.String()
}

// PathAppend is xbps_path_append().
func PathAppend(dst, suffix string) string {
	if suffix == "" {
		return dst
	}
	if dst == "" {
		return suffix
	}
	if dst[len(dst)-1] != '/' {
		dst += "/"
	}
	return dst + strings.TrimPrefix(suffix, "/")
}

// PathPrepend is xbps_path_prepend().
func PathPrepend(dst, prefix string) string {
	if prefix == "" {
		return dst
	}
	if dst == "" {
		return prefix
	}
	if prefix[len(prefix)-1] == '/' {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix + "/" + strings.TrimPrefix(dst, "/")
}

// SanitizePath is xbps_sanitize_path(): collapse runs of '/'.
func SanitizePath(p string) string {
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return p
}
