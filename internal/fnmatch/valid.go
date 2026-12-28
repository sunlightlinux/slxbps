package fnmatch

import "strings"

// Valid reports whether every part of the pattern says something to
// Match: each bracket expression is closed, names only classes there
// are and has no range that ends before it begins, and no backslash
// ends the pattern. Match takes any other pattern too, and
// it then matches nothing, or its '[' itself; who asks a user for a
// pattern can say so instead.
func Valid(pattern string) bool {
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '\\':
			if i+1 == len(pattern) {
				return false
			}
			i += 2
		case '[':
			n := closed(pattern[i:])
			if n < 0 {
				return false
			}
			i += n
		default:
			i++
		}
	}
	return true
}

// closed returns the length of the bracket expression that p begins
// with, or -1 when it does not end, has a class that is none or a
// range the wrong way round.
func closed(p string) int {
	i := 1
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		i++
	}
	// A ']' that comes first is a member.
	for first := true; i < len(p); first = false {
		switch {
		case p[i] == ']' && !first:
			return i + 1
		case strings.HasPrefix(p[i:], "[:"):
			name, _, ok := strings.Cut(p[i+2:], ":]")
			if _, known := classes[name]; !ok || !known {
				return -1
			}
			i += len("[:") + len(name) + len(":]")
		case p[i] == '\\':
			i += 2
		case i+2 < len(p) && p[i+1] == '-' && !strings.ContainsRune(`][\`, rune(p[i+2])):
			if p[i+2] < p[i] {
				return -1
			}
			i += 3
		default:
			i++
		}
	}
	return -1
}
