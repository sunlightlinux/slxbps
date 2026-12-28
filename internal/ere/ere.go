// Package ere is regcomp(3) and regexec(3) as the tools call them:
// with REG_EXTENDED, REG_NOSUB and REG_ICASE, in the C locale.
//
// The parser follows glibc's (posix/regcomp.c) function by function,
// for what it takes that POSIX leaves open and for the error a pattern
// gets: "a**" and "a|" are regular expressions, "^*" and "a{" are not,
// "\d" is a "d" and "\<" the start of a word. A byte is a character.
//
// Back-references ("(a)\1") are not implemented: ErrBackref.
package ere

import (
	"errors"
)

// The errors are the texts of regerror(3).
var (
	errBadPat  = errors.New("Invalid regular expression")
	errCollate = errors.New("Invalid collation character")
	errCtype   = errors.New("Invalid character class name")
	errEscape  = errors.New("Trailing backslash")
	errSubreg  = errors.New("Invalid back reference")
	errBrack   = errors.New("Unmatched [, [^, [:, [., or [=")
	errParen   = errors.New("Unmatched ( or \\(")
	errBrace   = errors.New("Unmatched \\{")
	errBadBr   = errors.New("Invalid content of \\{\\}")
	errRange   = errors.New("Invalid range end")
	errSpace   = errors.New("Memory exhausted")
	errSize    = errors.New("Regular expression too big")
	errBadRpt  = errors.New("Invalid preceding regular expression")
	ErrBackref = errors.New("Back references are not supported")
)

const (
	dupMax  = 0x7fff  // RE_DUP_MAX
	maxInst = 1 << 20 // of a compiled pattern
)

// toupper is what REG_ICASE does to the pattern and to the text.
func toupper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 0x20
	}
	return c
}

func isalnum(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

func isword(c byte) bool { return isalnum(c) || c == '_' }

// set is a set of bytes.
type set [4]uint64

func (s *set) add(c byte)      { s[c>>6] |= 1 << (c & 63) }
func (s *set) has(c byte) bool { return s[c>>6]&(1<<(c&63)) != 0 }
func (s *set) addIf(f func(byte) bool) {
	for c := 0; c < 256; c++ {
		if f(byte(c)) {
			s.add(byte(c))
		}
	}
}
func (s *set) invert() {
	for i := range s {
		s[i] = ^s[i]
	}
}

// classes are the character classes of the C locale. The text is in
// upper case, so REG_ICASE makes "upper" and "lower" "alpha".
var classes = map[string]func(byte) bool{
	"alnum":  isalnum,
	"cntrl":  func(c byte) bool { return c < 0x20 || c == 0x7f },
	"lower":  isalpha,
	"space":  isspace,
	"alpha":  isalpha,
	"digit":  func(c byte) bool { return c >= '0' && c <= '9' },
	"print":  func(c byte) bool { return c >= 0x20 && c < 0x7f },
	"upper":  isalpha,
	"blank":  func(c byte) bool { return c == ' ' || c == '\t' },
	"graph":  func(c byte) bool { return c > 0x20 && c < 0x7f },
	"punct":  func(c byte) bool { return c > 0x20 && c < 0x7f && !isalnum(c) },
	"xdigit": func(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f' },
}

func isalpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isspace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// ---- the parser ----

type tokenType int

const (
	tEnd       tokenType = iota
	tChar                // CHARACTER
	tBackslash           // BACK_SLASH: the last character of the pattern
	tAlt
	tStar
	tPlus
	tQuestion
	tOpenDup
	tCloseDup
	tOpenSub
	tCloseSub
	tOpenBracket
	tAny
	tAnchor
	tBackref
	tSet
)

type token struct {
	typ    tokenType
	c      byte
	assert assertion
	set    set
	alt    assertion // the other one of "\b" and "\B"
}

// assertion says what has to be before and after a place in the text.
type assertion int

const (
	noAssert assertion = iota
	atStart
	atEnd
	wordFirst
	wordLast
	insideWord
	insideNotword
)

type nodeType int

const (
	nEmpty nodeType = iota
	nSet
	nAssert
	nCat
	nAlt
	nRepeat
)

type node struct {
	typ      nodeType
	set      set
	assert   assertion
	a, b     *node
	min, max int // of nRepeat; no limit if max is -1
}

type parser struct {
	pat    string
	pos    int
	tok    token
	groups int // of the first nine, how many are closed
	closed [9]bool
}

func (p *parser) peek(n int) byte {
	if p.pos+n < len(p.pat) {
		return toupper(p.pat[p.pos+n])
	}
	return 0
}

// next is fetch_token().
func (p *parser) next() {
	p.tok = token{}
	if p.pos >= len(p.pat) {
		return
	}
	t := &p.tok
	t.typ, t.c = tChar, p.peek(0)
	if t.c == '\\' {
		p.pos++
		if p.pos >= len(p.pat) {
			t.typ = tBackslash
			return
		}
		// Not in upper case: that is what the text is compared with,
		// so "\z" matches nothing.
		t.c = p.pat[p.pos]
		p.pos++
		switch t.c {
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			t.typ = tBackref
		case '<':
			t.typ, t.assert = tAnchor, wordFirst
		case '>':
			t.typ, t.assert = tAnchor, wordLast
		case 'b':
			t.typ, t.assert, t.alt = tAnchor, wordFirst, wordLast
		case 'B':
			t.typ, t.assert, t.alt = tAnchor, insideWord, insideNotword
		case '`':
			t.typ, t.assert = tAnchor, atStart
		case '\'':
			t.typ, t.assert = tAnchor, atEnd
		case 'w', 'W':
			t.typ = tSet
			t.set.addIf(isword)
		case 's', 'S':
			t.typ = tSet
			t.set.addIf(isspace)
		}
		if t.c == 'W' || t.c == 'S' {
			t.set.invert()
		}
		return
	}
	p.pos++
	switch t.c {
	case '|':
		t.typ = tAlt
	case '*':
		t.typ = tStar
	case '+':
		t.typ = tPlus
	case '?':
		t.typ = tQuestion
	case '{':
		t.typ = tOpenDup
	case '}':
		t.typ = tCloseDup
	case '(':
		t.typ = tOpenSub
	case ')':
		t.typ = tCloseSub
	case '[':
		t.typ = tOpenBracket
	case '.':
		t.typ = tAny
	case '^':
		t.typ, t.assert = tAnchor, atStart
	case '$':
		t.typ, t.assert = tAnchor, atEnd
	}
}

// regExp is parse_reg_exp(). An alternative may be empty.
func (p *parser) regExp(nest int) (*node, error) {
	tree, err := p.branch(nest)
	if err != nil {
		return nil, err
	}
	for p.tok.typ == tAlt {
		p.next()
		b, err := p.branch(nest)
		if err != nil {
			return nil, err
		}
		tree = &node{typ: nAlt, a: tree, b: b}
	}
	return tree, nil
}

// branch is parse_branch().
func (p *parser) branch(nest int) (*node, error) {
	tree := &node{}
	for p.tok.typ != tAlt && p.tok.typ != tEnd && (nest == 0 || p.tok.typ != tCloseSub) {
		e, err := p.expression(nest)
		if err != nil {
			return nil, err
		}
		if tree.typ == nEmpty {
			tree = e
		} else {
			tree = &node{typ: nCat, a: tree, b: e}
		}
	}
	return tree, nil
}

func char(c byte) *node {
	n := &node{typ: nSet}
	n.set.add(c)
	return n
}

// expression is parse_expression().
func (p *parser) expression(nest int) (*node, error) {
	var tree *node
	t := p.tok
	switch t.typ {
	case tOpenSub:
		p.next()
		g := p.groups
		p.groups++
		tree = &node{}
		if p.tok.typ != tCloseSub {
			var err error
			if tree, err = p.regExp(nest + 1); err != nil {
				return nil, err
			}
			if p.tok.typ != tCloseSub {
				return nil, errParen
			}
		}
		if g < len(p.closed) {
			p.closed[g] = true
		}
	case tOpenBracket:
		s, err := p.bracket()
		if err != nil {
			return nil, err
		}
		tree = &node{typ: nSet, set: s}
	case tBackref:
		if !p.closed[t.c-'1'] {
			return nil, errSubreg
		}
		return nil, ErrBackref
	case tOpenDup, tStar, tPlus, tQuestion:
		return nil, errBadRpt
	case tAnchor:
		// Nothing that repeats can follow: "^*" is not valid.
		tree = &node{typ: nAssert, assert: t.assert}
		if t.alt != noAssert {
			tree = &node{typ: nAlt, a: tree, b: &node{typ: nAssert, assert: t.alt}}
		}
		p.next()
		return tree, nil
	case tAny:
		tree = &node{typ: nSet}
		tree.set.invert()
	case tSet:
		tree = &node{typ: nSet, set: t.set}
	case tBackslash:
		return nil, errEscape
	default: // tChar, and a ")" or "}" that closes nothing
		tree = char(t.c)
	}
	p.next()
	for {
		switch p.tok.typ {
		case tStar, tPlus, tQuestion, tOpenDup:
			var err error
			if tree, err = p.dup(tree); err != nil {
				return nil, err
			}
			continue
		}
		return tree, nil
	}
}

// number is fetch_number(): -1 for none, -2 for an invalid one.
func (p *parser) number() int {
	num := -1
	for {
		p.next()
		switch {
		case p.tok.typ == tEnd:
			return -2
		case p.tok.typ == tCloseDup || p.tok.typ == tChar && p.tok.c == ',':
			return num
		case p.tok.typ != tChar || p.tok.c < '0' || p.tok.c > '9' || num == -2:
			num = -2
		case num == -1:
			num = int(p.tok.c - '0')
		default:
			num = min(dupMax+1, num*10+int(p.tok.c-'0'))
		}
	}
}

// dup is parse_dup_op().
func (p *parser) dup(e *node) (*node, error) {
	lo, hi := 0, -1
	switch p.tok.typ {
	case tPlus:
		lo = 1
	case tQuestion:
		hi = 1
	case tOpenDup:
		lo = p.number()
		if lo == -1 {
			if p.tok.typ != tChar { // "{,N}" is "{0,N}"
				return nil, errBadBr
			}
			lo = 0
		}
		hi = -2
		if lo != -2 {
			if p.tok.typ == tCloseDup {
				hi = lo
			} else {
				hi = p.number()
			}
		}
		switch {
		case (lo == -2 || hi == -2) && p.tok.typ == tEnd:
			return nil, errBrace
		case lo == -2 || hi == -2 || hi != -1 && lo > hi || p.tok.typ != tCloseDup:
			return nil, errBadBr
		case max(lo, hi) > dupMax:
			return nil, errSize
		}
	}
	p.next()
	if e.typ == nEmpty || lo == 0 && hi == 0 {
		return &node{}, nil
	}
	return &node{typ: nRepeat, a: e, min: lo, max: hi}, nil
}

type elemType int

const (
	eEnd elemType = iota
	eChar
	eColl  // [.
	eEquiv // [=
	eClass // [:
	eRange
	eClose
	eNot
)

// peekBracket is peek_token_bracket(): the type of the next token, its
// character, and how long it is.
func (p *parser) peekBracket() (elemType, byte, int) {
	if p.pos >= len(p.pat) {
		return eEnd, 0, 0
	}
	c := p.peek(0)
	switch c {
	case '[':
		switch c2 := p.peek(1); c2 {
		case '.':
			return eColl, c2, 2
		case '=':
			return eEquiv, c2, 2
		case ':':
			return eClass, c2, 2
		}
	case '-':
		return eRange, c, 1
	case ']':
		return eClose, c, 1
	case '^':
		return eNot, c, 1
	}
	return eChar, c, 1
}

type element struct {
	typ  elemType
	c    byte
	name string
}

// element is parse_bracket_element().
func (p *parser) element(typ elemType, c byte, n int, hyphen bool) (element, error) {
	p.pos += n
	switch typ {
	case eColl, eEquiv, eClass:
		// parse_bracket_symbol()
		var name []byte
		for {
			if p.pos >= len(p.pat) || len(name) >= 32 {
				return element{}, errBrack
			}
			b := p.peek(0)
			if typ == eClass {
				b = p.pat[p.pos]
			}
			p.pos++
			if p.pos >= len(p.pat) {
				return element{}, errBrack
			}
			if b == c && p.peek(0) == ']' {
				break
			}
			name = append(name, b)
		}
		p.pos++
		return element{typ: typ, name: string(name)}, nil
	case eRange:
		// Only the first and the last can be a "-" of its own.
		if !hyphen {
			if t, _, _ := p.peekBracket(); t != eClose {
				return element{}, errRange
			}
		}
	}
	return element{typ: eChar, c: c}, nil
}

// bracket is parse_bracket_exp(), from after the "[" to after the "]".
func (p *parser) bracket() (s set, err error) {
	typ, c, n := p.peekBracket()
	if typ == eEnd {
		return s, errBadPat
	}
	not := typ == eNot
	if not {
		p.pos += n
		if typ, c, n = p.peekBracket(); typ == eEnd {
			return s, errBadPat
		}
	}
	if typ == eClose {
		typ = eChar
	}
	for first := true; ; first = false {
		start, err := p.element(typ, c, n, first)
		if err != nil {
			return s, err
		}
		typ, c, n = p.peekBracket()
		isRange := false
		var end element
		if start.typ != eClass && start.typ != eEquiv {
			if typ == eEnd {
				return s, errBrack
			}
			if typ == eRange {
				p.pos += n
				typ2, c2, n2 := p.peekBracket()
				if typ2 == eEnd {
					return s, errBrack
				}
				if typ2 == eClose {
					p.pos -= n
					typ = eChar
				} else {
					isRange = true
					if end, err = p.element(typ2, c2, n2, true); err != nil {
						return s, err
					}
					typ, c, n = p.peekBracket()
				}
			}
		}
		if isRange {
			if err := s.addRange(start, end); err != nil {
				return s, err
			}
		} else if err := s.addElement(start); err != nil {
			return s, err
		}
		if typ == eEnd {
			return s, errBrack
		}
		if typ == eClose {
			p.pos += n
			break
		}
	}
	if not {
		s.invert()
	}
	return s, nil
}

// addRange is build_range_exp().
func (s *set) addRange(start, end element) error {
	if start.typ == eEquiv || start.typ == eClass || end.typ == eEquiv || end.typ == eClass {
		return errRange
	}
	for _, e := range []*element{&start, &end} {
		if e.typ == eColl {
			if len(e.name) != 1 {
				return errCollate
			}
			e.c = e.name[0]
		}
	}
	if start.c > end.c {
		return errRange
	}
	for c := int(start.c); c <= int(end.c); c++ {
		s.add(byte(c))
	}
	return nil
}

func (s *set) addElement(e element) error {
	switch e.typ {
	case eChar:
		s.add(e.c)
	case eColl, eEquiv:
		if len(e.name) != 1 {
			return errCollate
		}
		s.add(e.name[0])
	case eClass:
		f := classes[e.name]
		if f == nil {
			return errCtype
		}
		s.addIf(f)
	}
	return nil
}

// ---- the matcher ----

type opcode uint8

const (
	opMatch  opcode = iota
	opSet           // a byte of set, then x
	opAssert        // assert holds, then x
	opSplit         // x or y
)

type inst struct {
	op     opcode
	assert assertion
	x, y   int
	set    set
}

// Regexp is a compiled pattern. It may be used by one goroutine at a
// time.
type Regexp struct {
	prog  []inst
	start int
	// The states of the text's place at hand and of the next one.
	cur, nxt list
}

type list struct {
	dense []int
	mark  []uint32
	gen   uint32
}

// Compile is regcomp().
func Compile(pattern string) (*Regexp, error) {
	p := &parser{pat: pattern}
	p.next()
	tree, err := p.regExp(0)
	if err != nil {
		return nil, err
	}
	re := &Regexp{prog: []inst{{op: opMatch}}}
	if re.start = re.compile(tree, 0); re.start < 0 {
		return nil, errSpace
	}
	re.cur.mark = make([]uint32, len(re.prog))
	re.nxt.mark = make([]uint32, len(re.prog))
	return re, nil
}

func (re *Regexp) emit(i inst) int {
	if len(re.prog) >= maxInst {
		return -1
	}
	re.prog = append(re.prog, i)
	return len(re.prog) - 1
}

// compile adds the instructions of n, which go on to next, and returns
// the first; -1 if there are too many.
func (re *Regexp) compile(n *node, next int) int {
	if next < 0 {
		return -1
	}
	switch n.typ {
	case nSet:
		return re.emit(inst{op: opSet, set: n.set, x: next})
	case nAssert:
		return re.emit(inst{op: opAssert, assert: n.assert, x: next})
	case nCat:
		return re.compile(n.a, re.compile(n.b, next))
	case nAlt:
		x := re.compile(n.a, next)
		y := re.compile(n.b, next)
		if x < 0 || y < 0 {
			return -1
		}
		return re.emit(inst{op: opSplit, x: x, y: y})
	case nRepeat:
		if n.max < 0 {
			loop := re.emit(inst{op: opSplit, y: next})
			if loop < 0 {
				return -1
			}
			x := re.compile(n.a, loop)
			if x < 0 {
				return -1
			}
			re.prog[loop].x = x
			next = loop
		}
		end := next
		for i := n.min; i < n.max; i++ {
			x := re.compile(n.a, next)
			if x < 0 {
				return -1
			}
			next = re.emit(inst{op: opSplit, x: x, y: end})
			if next < 0 {
				return -1
			}
		}
		for i := 0; i < n.min; i++ {
			next = re.compile(n.a, next)
			if next < 0 {
				return -1
			}
		}
	}
	return next
}

// MatchString is regexec(): whether there is a match anywhere in s.
func (re *Regexp) MatchString(s string) bool {
	cur, nxt := &re.cur, &re.nxt
	cur.clear()
	for i := 0; ; i++ {
		if re.add(cur, re.start, s, i) {
			return true
		}
		if i == len(s) {
			return false
		}
		c := toupper(s[i])
		nxt.clear()
		for _, pc := range cur.dense {
			if in := &re.prog[pc]; in.set.has(c) && re.add(nxt, in.x, s, i+1) {
				return true
			}
		}
		cur, nxt = nxt, cur
	}
}

func (l *list) clear() {
	l.dense = l.dense[:0]
	if l.gen++; l.gen == 0 {
		clear(l.mark)
		l.gen = 1
	}
}

// add adds to l the states that wait for a byte and are reached from pc
// at s[i], and says whether the end of the pattern is.
func (re *Regexp) add(l *list, pc int, s string, i int) bool {
	for l.mark[pc] != l.gen {
		l.mark[pc] = l.gen
		in := &re.prog[pc]
		switch in.op {
		case opMatch:
			return true
		case opSet:
			l.dense = append(l.dense, pc)
			return false
		case opAssert:
			if !in.assert.holds(s, i) {
				return false
			}
		case opSplit:
			if re.add(l, in.y, s, i) {
				return true
			}
		}
		pc = in.x
	}
	return false
}

func (a assertion) holds(s string, i int) bool {
	prev, next := i > 0 && isword(s[i-1]), i < len(s) && isword(s[i])
	switch a {
	case atStart:
		return i == 0
	case atEnd:
		return i == len(s)
	case wordFirst:
		return !prev && next
	case wordLast:
		return prev && !next
	case insideWord:
		return prev && next
	}
	return !prev && !next
}
