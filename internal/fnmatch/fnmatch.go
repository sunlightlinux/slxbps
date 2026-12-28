// Package fnmatch implements POSIX fnmatch(3) as glibc and musl behave
// in the C locale, for the two flag sets xbps uses: 0 and FNM_PERIOD.
//
// path.Match is not a substitute: it treats '/' specially (xbps never
// passes FNM_PATHNAME, so '*' must cross slashes), spells negation only
// as '^', has no [:class:] and reports malformed patterns as errors
// where fnmatch simply fails to match.
//
// Glob is glob(3) on top of it, for the files of xbps.d and the preserved
// ones.
package fnmatch

// Flags for Match.
const (
	// Period: a leading '.' in the string must be matched by a literal
	// '.' in the pattern, never by a wildcard or bracket expression.
	Period = 1 << iota
)

// Match reports whether name matches the shell pattern.
func Match(pattern, name string, flags int) bool {
	if flags&Period != 0 && len(name) > 0 && name[0] == '.' {
		if len(pattern) == 0 || pattern[0] != '.' {
			// An escaped dot also counts as a literal dot.
			if !(len(pattern) > 1 && pattern[0] == '\\' && pattern[1] == '.') {
				return false
			}
		}
	}
	return match(pattern, name)
}

func match(p, s string) bool {
	// Iterative matching with a single backtrack point for the most
	// recent '*', which is enough because a later '*' subsumes any
	// earlier one.
	pi, si := 0, 0
	starP, starS := -1, 0
	// What the long expressions gave, by position and character: after
	// a '*' they are asked again and again.
	type span struct {
		res result
		n   int
	}
	var memo map[int]span
	for {
		if pi < len(p) {
			switch p[pi] {
			case '*':
				for pi < len(p) && p[pi] == '*' {
					pi++
				}
				if pi == len(p) {
					return true
				}
				starP, starS = pi, si
				continue
			case '?':
				if si < len(s) {
					pi++
					si++
					continue
				}
			case '[':
				if si < len(s) {
					key := pi<<8 | int(s[si])
					sp, seen := memo[key]
					if !seen {
						sp.res, sp.n = bracket(p[pi:], s[si])
						if len(p)-pi > 64 {
							if memo == nil {
								memo = map[int]span{}
							}
							memo[key] = sp
						}
					}
					res, n := sp.res, sp.n
					switch {
					case res == literal && s[si] == '[':
						pi++
						si++
						continue
					case res == matches:
						pi += n
						si++
						continue
					}
				}
			case '\\':
				// One that ends the pattern matches nothing.
				if pi+1 < len(p) && si < len(s) && s[si] == p[pi+1] {
					pi += 2
					si++
					continue
				}
			default:
				if si < len(s) && s[si] == p[pi] {
					pi++
					si++
					continue
				}
			}
		} else if si == len(s) {
			return true
		}
		// Mismatch: retry from the last '*', consuming one more byte.
		if starP < 0 || starS >= len(s) {
			return false
		}
		starS++
		pi, si = starP, starS
	}
}

var classes = map[string]func(byte) bool{
	"alnum":  func(c byte) bool { return isAlpha(c) || isDigit(c) },
	"alpha":  isAlpha,
	"blank":  func(c byte) bool { return c == ' ' || c == '\t' },
	"cntrl":  func(c byte) bool { return c < 0x20 || c == 0x7f },
	"digit":  isDigit,
	"graph":  func(c byte) bool { return c > 0x20 && c < 0x7f },
	"lower":  func(c byte) bool { return c >= 'a' && c <= 'z' },
	"print":  func(c byte) bool { return c >= 0x20 && c < 0x7f },
	"punct":  func(c byte) bool { return c > 0x20 && c < 0x7f && !isAlpha(c) && !isDigit(c) },
	"space":  func(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') },
	"upper":  func(c byte) bool { return c >= 'A' && c <= 'Z' },
	"xdigit": func(c byte) bool { return isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'f') },
}

func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

type result int

const (
	fails   result = iota
	matches        // the expression matches the character
	literal        // no expression: the '[' stands for itself
)

// maxClass is glibc's CHAR_CLASS_MAX_LENGTH.
const maxClass = 256

// bracket matches c against the bracket expression at the start of p,
// and returns how many pattern bytes the expression spans when it
// matches. What is malformed ends as it does in glibc's fnmatch_loop.c:
// an expression that is not closed is no expression, but one that ends
// in a backslash or inside a "[=x=]" or "[.x.]" fails.
func bracket(p string, c byte) (result, int) {
	// The NUL that ends a C string.
	at := func(i int) byte {
		if i < len(p) {
			return p[i]
		}
		return 0
	}
	i := 1
	neg := at(i) == '!' || at(i) == '^'
	if neg {
		i++
	}
	ch := at(i)
	i++
	for {
		var lo byte
		ranged := false
		switch {
		case ch == '[' && at(i) == ':':
			name, end := className(p, i)
			if end < 0 {
				return fails, 0
			}
			if end > 0 {
				f, ok := classes[name]
				if !ok {
					return fails, 0
				}
				if f(c) {
					return bracketEnd(p, end, neg)
				}
				ch, i = at(end), end+1
				goto next
			}
			lo = ch
		case ch == '[' && at(i) == '=' && at(i+1) != 0 && at(i+2) == '=' && at(i+3) == ']':
			if at(i+1) == c {
				return bracketEnd(p, i+4, neg)
			}
			ch, i = at(i+4), i+5
			goto next
		case ch == 0:
			return literal, 0
		case ch == '[' && at(i) == '.':
			end := symbolEnd(p, i)
			if end != i+4 {
				// Not closed, or a name of more than one character:
				// the C locale has none.
				return fails, 0
			}
			lo = at(i + 1)
			i = end
			ranged = at(i) == '-' && at(i+1) != 0
			if !ranged && lo == c {
				return bracketEnd(p, i, neg)
			}
			ch = at(i)
			i++
			goto rangeEnd
		case ch == '\\':
			if at(i) == 0 {
				return fails, 0
			}
			lo = at(i)
			i++
		default:
			lo = ch
		}
		ranged = at(i) == '-' && at(i+1) != 0 && at(i+1) != ']'
		if !ranged && lo == c {
			return bracketEnd(p, i, neg)
		}
		ch = at(i)
		i++
	rangeEnd:
		if ch == '-' && at(i) != ']' {
			hi := at(i)
			i++
			switch {
			case hi == '[' && at(i) == '.':
				end := symbolEnd(p, i)
				if end != i+4 {
					return fails, 0
				}
				hi = at(i + 1)
				i = end
			case hi == '\\':
				hi = at(i)
				i++
			}
			if hi == 0 {
				return fails, 0
			}
			if lo <= c && c <= hi {
				return bracketEnd(p, i, neg)
			}
			ch = at(i)
			i++
		}
	next:
		if ch == ']' {
			break
		}
	}
	if neg {
		return matches, i
	}
	return fails, 0
}

// className reads the "[:name:]" whose first ':' is p[i]: the name, and
// where the text goes on. That is 0 when it is no class, and -1 when it
// is one that nothing matches.
func className(p string, i int) (string, int) {
	for j := i + 1; ; j++ {
		if j-i-1 == maxClass {
			return "", -1
		}
		if j+1 < len(p) && p[j] == ':' && p[j+1] == ']' {
			return p[i+1 : j], j + 2
		}
		// As glibc has it: 'z' is not a letter of a name.
		if j >= len(p) || p[j] < 'a' || p[j] >= 'z' {
			return "", 0
		}
	}
}

// symbolEnd is where the text goes on after the "[.name.]" whose first
// '.' is p[i], or -1.
func symbolEnd(p string, i int) int {
	for j := i + 1; j+1 < len(p); j++ {
		if p[j] == '.' && p[j+1] == ']' {
			return j + 2
		}
	}
	return -1
}

// bracketEnd skips the rest, from p[i], of an expression whose
// character is already found.
func bracketEnd(p string, i int, neg bool) (result, int) {
	for {
		if i >= len(p) {
			return literal, 0
		}
		ch := p[i]
		i++
		if ch == '\\' {
			if i >= len(p) {
				return fails, 0
			}
			i++
			continue
		}
		if ch == '[' && i < len(p) {
			switch p[i] {
			case ':':
				if _, end := className(p, i); end < 0 {
					return fails, 0
				} else if end > 0 {
					i = end
				}
				continue
			case '=':
				if i+3 >= len(p) || p[i+2] != '=' || p[i+3] != ']' {
					return fails, 0
				}
				i += 4
				continue
			case '.':
				end := symbolEnd(p, i)
				if end < 0 {
					return fails, 0
				}
				i = end
				continue
			}
		}
		if ch == ']' {
			break
		}
	}
	if neg {
		return fails, 0
	}
	return matches, i
}
