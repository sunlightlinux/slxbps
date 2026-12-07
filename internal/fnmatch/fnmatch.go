// Package fnmatch implements POSIX fnmatch(3) as glibc and musl behave
// in the C locale, for the two flag sets xbps uses: 0 and FNM_PERIOD.
//
// path.Match is not a substitute: it treats '/' specially (xbps never
// passes FNM_PATHNAME, so '*' must cross slashes), spells negation only
// as '^', has no [:class:] and reports malformed patterns as errors
// where fnmatch simply fails to match.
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
					ok, n, valid := bracket(p[pi:], s[si])
					if !valid {
						// Unterminated bracket: '[' is literal.
						if s[si] == '[' {
							pi++
							si++
							continue
						}
					} else if ok {
						pi += n
						si++
						continue
					}
				}
			case '\\':
				c := byte('\\')
				n := 1
				if pi+1 < len(p) {
					c = p[pi+1]
					n = 2
				}
				if si < len(s) && s[si] == c {
					pi += n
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

// bracket matches c against the bracket expression at the start of p.
// It returns whether c matched, how many pattern bytes the expression
// spans, and whether the expression was well formed (terminated).
func bracket(p string, c byte) (matched bool, n int, valid bool) {
	i := 1
	neg := false
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		neg = true
		i++
	}
	first := true
	for {
		if i >= len(p) {
			return false, 0, false
		}
		if p[i] == ']' && !first {
			i++
			break
		}
		first = false
		if p[i] == '[' && i+1 < len(p) && p[i+1] == ':' {
			end := -1
			for j := i + 2; j+1 < len(p); j++ {
				if p[j] == ':' && p[j+1] == ']' {
					end = j
					break
				}
			}
			if end >= 0 {
				if f, ok := classes[p[i+2:end]]; ok {
					if f(c) {
						matched = true
					}
					i = end + 2
					continue
				}
				// Unknown class: the expression matches nothing
				// useful; treat the '[' as an ordinary member.
			}
		}
		lo := p[i]
		if lo == '\\' && i+1 < len(p) {
			i++
			lo = p[i]
		}
		i++
		hi := lo
		if i+1 < len(p) && p[i] == '-' && p[i+1] != ']' {
			hi = p[i+1]
			i += 2
			if hi == '\\' && i < len(p) {
				hi = p[i]
				i++
			}
		}
		if lo <= c && c <= hi {
			matched = true
		}
	}
	return matched != neg, i, true
}
