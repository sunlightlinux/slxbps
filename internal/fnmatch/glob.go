package fnmatch

import (
	"os"
	"sort"
	"strings"
)

// Glob is glob(3) without flags in the C locale: the paths that exist
// and match pattern, in byte order.
//
// filepath.Glob is not a substitute: its "*" and "?" match the period
// at the start of a name, it takes a pattern with a "[" that is not
// closed for an error, and it cleans the paths it returns.
func Glob(pattern string) []string {
	l := glob(pattern)
	sort.Strings(l)
	return l
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// unescape takes the backslashes out of what has nothing else.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func glob(pattern string) []string {
	dir, file := "", pattern
	if i := strings.LastIndexByte(pattern, '/'); i >= 0 {
		dir, file = pattern[:i+1], pattern[i+1:]
	}
	d := strings.TrimRight(dir, "/")
	if file == "" && d == "" && len(dir) > 1 {
		return []string{dir[1:]}
	}
	if file == "" && d != "" {
		// The slashes at the end are one, behind what is a directory;
		// a wildcard in front of them finds nothing else.
		wild := hasMeta(d[strings.LastIndexByte(d, '/')+1:])
		var l []string
		for _, p := range glob(d) {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				p += "/"
			} else if wild {
				continue
			}
			l = append(l, p)
		}
		return l
	}
	dirs := []string{unescape(dir)}
	if hasMeta(d) {
		dirs = glob(d)
		for i := range dirs {
			dirs[i] += dir[len(d):]
		}
	}
	var l []string
	for _, d := range dirs {
		if !hasMeta(file) {
			if _, err := os.Lstat(d + unescape(file)); err == nil {
				l = append(l, d+unescape(file))
			}
			continue
		}
		f, err := os.Open(d + ".")
		if err != nil {
			continue
		}
		names, _ := f.Readdirnames(-1)
		f.Close()
		for _, n := range append(names, ".", "..") {
			if Match(file, n, Period) {
				l = append(l, d+n)
			}
		}
	}
	return l
}
