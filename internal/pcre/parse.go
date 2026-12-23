// Package pcre is a backtracking regular-expression engine for the pattern
// syntax of PCRE2, written from the public PCRE2 pattern documentation
// (pcre2pattern). It exists because the standard library's regexp package has
// no lookaround, backreferences or possessive quantifiers.
//
// Patterns are untrusted. Parsing and compiling bound the length, nesting and
// size of a pattern, and matching uses explicit stacks instead of recursion
// and counts its steps, so no pattern can hang a caller or overflow a stack.
//
// Not supported: backtracking control verbs other than (*FAIL), option verbs
// such as (*UCP), \X, \C, duplicate group names, and lookbehinds that
// hold a backreference, a call or a condition, or have no upper bound on
// their length. \d, \s, \w, \b and the POSIX
// classes follow Unicode properties, as in PCRE2 with UCP.
package pcre

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
)

// The errors of Compile and Match.
var (
	ErrSyntax = errors.New("pcre: invalid or unsupported pattern")
	ErrLimit  = errors.New("pcre: limit exceeded")
)

const (
	maxPattern = 32767 // runes
	maxNesting = 250   // PCRE2's default parenthesis nesting limit
	maxGroups  = 1000
	maxRepeat  = 65535
)

type nodeKind uint8

const (
	nLiteral nodeKind = iota
	nClass
	nNewline // \R
	nAssert
	nConcat
	nAlternate
	nCapture // group n
	nAtomic
	nLook
	nRepeat
	nBackref
	nCall // subroutine or recursion into group n
	nCond
	nKeep // \K
	nFail
)

type assertKind uint8

const (
	atStart      assertKind = iota // ^ or \A
	atLineStart                    // ^ in multiline mode
	atEnd                          // $: the end, or before a final newline
	atLineEnd                      // $ in multiline mode
	atVeryEnd                      // \z
	atWord                         // \b
	atNotWord                      // \B
	atMatchStart                   // \G
)

type condKind uint8

const (
	condGroup     condKind = iota // group n has matched
	condRecursion                 // inside recursion (into group n when n >= 0)
	condDefine
	condAssert
)

type repeatMode uint8

const (
	greedy repeatMode = iota
	lazy
	possessive
)

type node struct {
	kind   nodeKind
	sub    []*node
	r      rune
	set    *class
	fold   bool
	assert assertKind
	n      int    // group number
	name   string // group name still to be resolved
	min    int
	max    int // -1 for no limit
	mode   repeatMode
	behind bool
	negate bool
	cond   condKind
}

type flags struct {
	caseless, multiline, dotall, extended, ungreedy, noCapture bool
}

type parser struct {
	in      []rune
	pos     int
	flags   flags
	depth   int
	groups  int
	names   map[string]int
	refs    []*node // references resolved after parsing
	quoting bool    // inside \Q...\E
}

func (p *parser) fail(what string) {
	panic(fmt.Errorf("%w: %s at position %d", ErrSyntax, what, p.pos))
}

func (p *parser) peek() rune {
	if p.pos < len(p.in) {
		return p.in[p.pos]
	}
	return -1
}

func (p *parser) next() rune {
	r := p.peek()
	if r < 0 {
		p.fail("unexpected end of pattern")
	}
	p.pos++
	return r
}

func (p *parser) eat(s string) bool {
	i := p.pos
	for _, r := range s {
		if i >= len(p.in) || p.in[i] != r {
			return false
		}
		i++
	}
	p.pos = i
	return true
}

// at reports whether s comes next.
func (p *parser) at(s string) bool {
	start := p.pos
	found := p.eat(s)
	p.pos = start
	return found
}

func (p *parser) until(end rune) string {
	start := p.pos
	for p.next() != end {
	}
	return string(p.in[start : p.pos-1])
}

// alternation parses up to a closing parenthesis or the end.
func (p *parser) alternation(branchReset bool) *node {
	first := p.groups
	highest := first
	alt := &node{kind: nAlternate}
	for {
		if branchReset {
			p.groups = first
		}
		alt.sub = append(alt.sub, p.sequence())
		highest = max(highest, p.groups)
		if !p.eat("|") {
			break
		}
	}
	p.groups = highest
	if len(alt.sub) == 1 {
		return alt.sub[0]
	}
	return alt
}

func (p *parser) sequence() *node {
	seq := &node{kind: nConcat}
	for p.pos < len(p.in) {
		r := p.in[p.pos]
		if p.quoting {
			if p.eat(`\E`) {
				p.quoting = false
				continue
			}
			p.pos++
			seq.sub = append(seq.sub, p.quantified(p.literal(r)))
			continue
		}
		if r == '|' || r == ')' {
			break
		}
		if p.skipIgnored() {
			continue
		}
		if item := p.item(); item != nil {
			seq.sub = append(seq.sub, p.quantified(item))
		}
	}
	return seq
}

// skipIgnored passes over comments and, in extended mode, white space.
func (p *parser) skipIgnored() bool {
	if p.eat("(?#") {
		p.until(')')
		return true
	}
	if !p.flags.extended || p.pos >= len(p.in) {
		return false
	}
	switch r := p.in[p.pos]; {
	case r == ' ' || r >= '\t' && r <= '\r':
		p.pos++
		return true
	case r == '#':
		for p.pos < len(p.in) && p.next() != '\n' {
		}
		return true
	}
	return false
}

func (p *parser) literal(r rune) *node {
	return &node{kind: nLiteral, r: r, fold: p.flags.caseless}
}

func (p *parser) classNode(c *class) *node {
	return &node{kind: nClass, set: c, fold: p.flags.caseless}
}

func assertion(k assertKind) *node { return &node{kind: nAssert, assert: k} }

// item parses one thing that a quantifier may follow. It returns nil for
// settings that match nothing.
func (p *parser) item() *node {
	r := p.next()
	switch r {
	case '.':
		c := &class{negate: true}
		if !p.flags.dotall {
			c.add('\n', '\n')
		}
		return p.classNode(c)
	case '^':
		if p.flags.multiline {
			return assertion(atLineStart)
		}
		return assertion(atStart)
	case '$':
		if p.flags.multiline {
			return assertion(atLineEnd)
		}
		return assertion(atEnd)
	case '[':
		return p.classNode(p.bracket())
	case '(':
		return p.group()
	case '\\':
		return p.escape()
	case '*', '+', '?':
		p.fail("nothing to repeat")
	case '{':
		p.pos--
		if _, _, ok := p.braces(); ok {
			p.fail("nothing to repeat")
		}
		p.pos++
	}
	return p.literal(r)
}

func (p *parser) number() (int, bool) {
	n, start := 0, p.pos
	for r := p.peek(); r >= '0' && r <= '9'; r = p.peek() {
		n = min(n*10+int(r-'0'), maxRepeat+1)
		p.pos++
	}
	return n, p.pos > start
}

// braces reads {n}, {n,}, {n,m} or {,m}. Anything else is literal text and
// nothing is consumed.
func (p *parser) braces() (lo, hi int, ok bool) {
	start := p.pos
	if !p.eat("{") {
		return 0, 0, false
	}
	lo, hasLo := p.number()
	hi = lo
	hasHi := false
	if p.eat(",") {
		if hi, hasHi = p.number(); !hasHi {
			hi = -1
		}
	}
	if !p.eat("}") || !hasLo && !hasHi {
		p.pos = start
		return 0, 0, false
	}
	if lo > maxRepeat || hi > maxRepeat || hi >= 0 && lo > hi {
		p.fail("bad repeat count")
	}
	return lo, hi, true
}

func (p *parser) quantified(item *node) *node {
	if !p.quoting {
		for p.skipIgnored() {
		}
	} else {
		if !p.eat(`\E`) {
			return item
		}
		p.quoting = false
	}
	var lo, hi int
	switch p.peek() {
	case '*':
		p.pos++
		lo, hi = 0, -1
	case '+':
		p.pos++
		lo, hi = 1, -1
	case '?':
		p.pos++
		lo, hi = 0, 1
	case '{':
		var ok bool
		if lo, hi, ok = p.braces(); !ok {
			return item
		}
	default:
		return item
	}
	switch item.kind {
	case nAssert, nKeep, nFail:
		p.fail("nothing to repeat")
	case nLook:
		// An assertion can't usefully be tried more than once.
		lo, hi = min(lo, 1), min(max(hi, -hi), 1)
	}
	q := &node{kind: nRepeat, sub: []*node{item}, min: lo, max: hi}
	switch {
	case p.eat("+"):
		q.mode = possessive
	case p.eat("?") != p.flags.ungreedy:
		q.mode = lazy
	}
	return q
}

func (p *parser) group() *node {
	p.depth++
	if p.depth > maxNesting {
		p.fail("parentheses nested too deeply")
	}
	saved := p.flags
	n, keepFlags := p.groupBody()
	if !keepFlags {
		p.flags = saved
	}
	p.depth--
	return n
}

func (p *parser) close(n *node) *node {
	if !p.eat(")") {
		p.fail("missing )")
	}
	return n
}

func (p *parser) capture(name string) *node {
	p.groups++
	if p.groups > maxGroups {
		p.fail("too many groups")
	}
	g := &node{kind: nCapture, n: p.groups}
	if name != "" {
		if !validName(name) {
			p.fail("bad group name")
		}
		if old, dup := p.names[name]; dup && old != g.n {
			p.fail("duplicate group name")
		}
		p.names[name] = g.n
	}
	g.sub = []*node{p.alternation(false)}
	return p.close(g)
}

func validName(s string) bool {
	for i, r := range s {
		if r != '_' && !unicode.IsLetter(r) && (i == 0 || !unicode.IsDigit(r)) {
			return false
		}
	}
	return s != "" && len(s) <= 128
}

func (p *parser) wrap(kind nodeKind) *node {
	return p.close(&node{kind: kind, sub: []*node{p.alternation(false)}})
}

func (p *parser) look(behind, negate bool) *node {
	n := p.wrap(nLook)
	n.behind, n.negate = behind, negate
	return n
}

func (p *parser) call(group int, name string) *node {
	n := &node{kind: nCall, n: group, name: name}
	p.refs = append(p.refs, n)
	return n
}

func (p *parser) backref(group int, name string) *node {
	n := &node{kind: nBackref, n: group, name: name, fold: p.flags.caseless}
	p.refs = append(p.refs, n)
	return n
}

// relative reads a group number that may be written relative to the groups
// opened so far.
func (p *parser) relative() (int, bool) {
	start := p.pos
	sign := p.peek()
	if sign == '+' || sign == '-' {
		p.pos++
	}
	n, ok := p.number()
	if !ok {
		p.pos = start
		return 0, false
	}
	switch sign {
	case '+':
		n += p.groups
	case '-':
		n = p.groups + 1 - n
	}
	if (sign == '+' || sign == '-') && n <= 0 {
		p.fail("reference to a missing group")
	}
	return n, true
}

// groupBody parses what follows "(". The flag result is true for a setting
// such as (?i), which stays in force after it.
func (p *parser) groupBody() (*node, bool) {
	if p.eat("*") {
		switch p.until(')') {
		case "FAIL", "F", "FAIL:":
			return &node{kind: nFail}, false
		}
		p.fail("unsupported verb")
	}
	if !p.eat("?") {
		if p.flags.noCapture {
			return p.wrap(nConcat), false
		}
		return p.capture(""), false
	}
	switch {
	case p.eat(":"):
		return p.wrap(nConcat), false
	case p.eat(">"):
		return p.wrap(nAtomic), false
	case p.eat("="):
		return p.look(false, false), false
	case p.eat("!"):
		return p.look(false, true), false
	case p.eat("<="):
		return p.look(true, false), false
	case p.eat("<!"):
		return p.look(true, true), false
	case p.eat("<"):
		return p.capture(p.until('>')), false
	case p.eat("'"):
		return p.capture(p.until('\'')), false
	case p.eat("P<"):
		return p.capture(p.until('>')), false
	case p.eat("P="):
		return p.backref(0, p.until(')')), false
	case p.eat("P>"), p.eat("&"):
		return p.call(0, p.until(')')), false
	case p.eat("|"):
		return p.close(&node{kind: nConcat, sub: []*node{p.alternation(true)}}), false
	case p.eat("R)"):
		return p.call(0, ""), false
	case p.eat("("):
		return p.conditional(), false
	}
	if n, ok := p.relative(); ok {
		return p.close(p.call(n, "")), false
	}
	on := true
	for {
		switch p.next() {
		case 'i':
			p.flags.caseless = on
		case 'm':
			p.flags.multiline = on
		case 's':
			p.flags.dotall = on
		case 'x':
			p.flags.extended = on
		case 'n':
			p.flags.noCapture = on
		case 'U':
			p.flags.ungreedy = on
		case '^':
			p.flags = flags{ungreedy: p.flags.ungreedy}
		case '-':
			on = false
		case ')':
			return nil, true
		case ':':
			return p.wrap(nConcat), false
		default:
			p.fail("unknown group syntax")
		}
	}
}

func (p *parser) conditional() *node {
	n := &node{kind: nCond}
	var test *node
	switch {
	case p.eat("DEFINE)"):
		n.cond = condDefine
	case p.eat("?="):
		n.cond, test = condAssert, p.look(false, false)
	case p.eat("?!"):
		n.cond, test = condAssert, p.look(false, true)
	case p.eat("?<="):
		n.cond, test = condAssert, p.look(true, false)
	case p.eat("?<!"):
		n.cond, test = condAssert, p.look(true, true)
	case p.eat("<"):
		n.name = p.until('>')
		p.close(n)
	case p.eat("'"):
		n.name = p.until('\'')
		p.close(n)
	case p.eat("R&"):
		n.cond, n.name = condRecursion, p.until(')')
	default:
		if g, ok := p.relative(); ok {
			n.n = g
		} else {
			name := p.until(')')
			p.pos--
			switch {
			case name == "R":
				n.cond, n.n = condRecursion, -1
			case strings.HasPrefix(name, "R") && strings.Trim(name[1:], "0123456789") == "":
				n.cond = condRecursion
				for _, d := range name[1:] {
					n.n = min(n.n*10+int(d-'0'), maxGroups+1)
				}
			default:
				n.name = name
			}
		}
		p.close(n)
	}
	if n.cond != condDefine && (n.cond != condRecursion || n.n >= 0) && n.cond != condAssert {
		p.refs = append(p.refs, n)
	}
	body := p.alternation(false)
	p.close(n)
	yes, no := body, &node{kind: nConcat}
	if body.kind == nAlternate {
		if len(body.sub) > 2 || n.cond == condDefine {
			p.fail("too many branches in a condition")
		}
		yes, no = body.sub[0], body.sub[1]
	}
	n.sub = []*node{yes, no}
	if test != nil {
		n.sub = append(n.sub, test)
	}
	return n
}

// character reads the escapes that stand for one character, after the
// backslash and its first letter r.
func (p *parser) character(r rune) (rune, bool) {
	switch r {
	case 'a':
		return 7, true
	case 'e':
		return 27, true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case 'c':
		c := p.next()
		if c < 32 || c > 126 {
			p.fail(`bad \c escape`)
		}
		return unicode.ToUpper(c) ^ 0x40, true
	case 'x':
		if p.eat("{") {
			return p.digits(16, -1, "}"), true
		}
		return p.digits(16, 2, ""), true
	case 'o':
		if !p.eat("{") {
			p.fail(`bad \o escape`)
		}
		return p.digits(8, -1, "}"), true
	case 'N':
		if p.eat("{U+") {
			return p.digits(16, -1, "}"), true
		}
		return 0, false
	case '0':
		return p.digits(8, 2, ""), true
	}
	if r < 0x80 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
		return 0, false
	}
	return r, true
}

// digits reads a character code of at most n digits (any number when n is
// negative) followed by end.
func (p *parser) digits(base, n int, end string) rune {
	v := 0
	for i := 0; i != n; i++ {
		r := p.peek()
		d := math.MaxInt
		switch {
		case r >= '0' && r <= '9':
			d = int(r - '0')
		case r >= 'a' && r <= 'f':
			d = int(r-'a') + 10
		case r >= 'A' && r <= 'F':
			d = int(r-'A') + 10
		}
		if d >= base {
			break
		}
		v = min(v*base+d, unicode.MaxRune+1)
		p.pos++
	}
	if v > unicode.MaxRune || end != "" && !p.eat(end) {
		p.fail("bad character code")
	}
	return rune(v)
}

func (p *parser) escape() *node {
	r := p.next()
	if c := p.shorthand(r); c != nil {
		return p.classNode(c)
	}
	switch r {
	case 'b':
		return assertion(atWord)
	case 'B':
		return assertion(atNotWord)
	case 'A':
		return assertion(atStart)
	case 'Z':
		return assertion(atEnd)
	case 'z':
		return assertion(atVeryEnd)
	case 'G':
		return assertion(atMatchStart)
	case 'K':
		return &node{kind: nKeep}
	case 'R':
		return &node{kind: nNewline}
	case 'Q':
		p.quoting = true
		return nil
	case 'E':
		return nil
	case 'g':
		return p.gReference()
	case 'k':
		var name string
		switch {
		case p.eat("<"):
			name = p.until('>')
		case p.eat("'"):
			name = p.until('\'')
		case p.eat("{"):
			name = p.until('}')
		}
		if name == "" {
			p.fail(`bad \k reference`)
		}
		return p.backref(0, name)
	}
	if r >= '1' && r <= '9' {
		p.pos--
		start := p.pos
		n, _ := p.number()
		// From 10 up, a number with fewer groups before it is an octal code.
		if n < 10 || n <= p.groups || r >= '8' {
			return p.backref(n, "")
		}
		p.pos = start
		return p.literal(p.digits(8, 3, ""))
	}
	if r == 'N' && !p.at("{U+") {
		c := &class{negate: true}
		c.add('\n', '\n')
		return p.classNode(c)
	}
	c, ok := p.character(r)
	if !ok {
		p.fail("unknown escape")
	}
	return p.literal(c)
}

// gReference reads \g, which is a backreference with a number or braces and a
// subroutine call with angle brackets or quotes.
func (p *parser) gReference() *node {
	var end rune
	call := false
	switch {
	case p.eat("{"):
		end = '}'
	case p.eat("<"):
		end, call = '>', true
	case p.eat("'"):
		end, call = '\'', true
	}
	n, ok := p.relative()
	name := ""
	if end != 0 {
		rest := p.until(end)
		switch {
		case !ok:
			name = rest
		case rest != "":
			p.fail(`bad \g reference`)
		}
	}
	if !ok && name == "" {
		p.fail(`bad \g reference`)
	}
	if call {
		return p.call(n, name)
	}
	if name == "" && n == 0 {
		p.fail("reference to a missing group")
	}
	return p.backref(n, name)
}

// shorthand returns the class of an escape such as \d or \p{L}, or nil.
func (p *parser) shorthand(r rune) *class {
	c := &class{}
	switch r {
	case 'd', 'D':
		c.sets = []*class{{is: unicode.IsDigit}}
	case 's', 'S':
		c.sets = []*class{{is: unicode.IsSpace}}
	case 'w', 'W':
		c.sets = []*class{{is: isWord}}
	case 'h', 'H':
		for _, x := range []rune{'\t', ' ', 0xA0, 0x1680, 0x180E, 0x202F, 0x205F, 0x3000} {
			c.add(x, x)
		}
		c.add(0x2000, 0x200A)
	case 'v', 'V':
		c.add('\n', '\r')
		c.add(0x85, 0x85)
		c.add(0x2028, 0x2029)
	case 'p', 'P':
		return p.property(r == 'P')
	default:
		return nil
	}
	c.merge()
	c.negate = r >= 'A' && r <= 'Z'
	return c
}

func (p *parser) property(negate bool) *class {
	var name string
	if p.eat("{") {
		name = p.until('}')
	} else {
		name = string(p.next())
	}
	if rest, ok := strings.CutPrefix(name, "^"); ok {
		name, negate = rest, !negate
	}
	var is func(rune) bool
	switch name {
	case "Any":
		is = func(rune) bool { return true }
	case "L&", "Lc":
		is = func(r rune) bool { return unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lt) }
	case "Xan":
		is = func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
	case "Xwd":
		is = func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }
	case "Xsp", "Xps":
		is = unicode.IsSpace
	default:
		table := unicode.Categories[name]
		if table == nil {
			table = unicode.Scripts[name]
		}
		if table == nil {
			p.fail("unknown property")
		}
		is = func(r rune) bool { return unicode.Is(table, r) }
	}
	return &class{negate: negate, sets: []*class{{is: is}}}
}

// The POSIX classes under UCP, as pcre2pattern defines them.
var posix = map[string]func(rune) bool{
	"alnum": func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) },
	"alpha": unicode.IsLetter,
	"ascii": func(r rune) bool { return r < 128 },
	"blank": func(r rune) bool { return r == '\t' || unicode.Is(unicode.Zs, r) },
	"cntrl": unicode.IsControl,
	"digit": unicode.IsDigit,
	"graph": func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) },
	"lower": unicode.IsLower,
	"print": func(r rune) bool { return unicode.IsGraphic(r) },
	"punct": func(r rune) bool { return unicode.IsPunct(r) || r < 128 && unicode.IsSymbol(r) },
	"space": unicode.IsSpace,
	"upper": unicode.IsUpper,
	"word":  isWord,
	"xdigit": func(r rune) bool {
		return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
	},
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// isLetter reports an ASCII letter, as the syntax of a pattern uses.
func isLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// maxClassSets bounds the escapes and named classes of one class, which are
// tested one by one.
const maxClassSets = 64

// bracket parses a character class after its "[".
func (p *parser) bracket() *class {
	c := &class{negate: p.eat("^")}
	quoting := false
	first := true
	// low is a character that a following "-" could extend to a range.
	low := rune(-1)
	dash := false
	put := func(r rune) {
		switch {
		case dash:
			if r < low {
				p.fail("range out of order")
			}
			c.ranges[len(c.ranges)-1].hi = r
			dash, low = false, -1
		default:
			c.add(r, r)
			low = r
		}
	}
	for {
		if len(c.sets) > maxClassSets {
			p.fail("character class too large")
		}
		r := p.next()
		if quoting {
			if r == '\\' && p.eat("E") {
				quoting = false
			} else {
				put(r)
				first = false
			}
			continue
		}
		var set *class
		switch {
		case r == ']' && !first:
			if dash {
				c.add('-', '-')
			}
			c.merge()
			return c
		case r == '-' && low >= 0 && !dash:
			dash = true
			continue
		case r == '[' && p.peek() == ':':
			set = p.posixClass()
		case r == '\\':
			e := p.next()
			switch e {
			case 'Q':
				quoting = true
				continue
			case 'E':
				continue
			case 'b':
				r = '\b'
			default:
				if set = p.shorthand(e); set != nil {
					break
				}
				var ok bool
				if r, ok = p.character(e); !ok {
					p.fail("unknown escape in a class")
				}
			}
		}
		first = false
		switch {
		case set != nil:
			if dash {
				c.add('-', '-')
			}
			dash, low = false, -1
			c.sets = append(c.sets, set)
		default:
			put(r)
		}
	}
}

// posixClass reads [:name:] after its "[". Text that isn't of that form is a
// literal "[".
func (p *parser) posixClass() *class {
	start := p.pos
	p.pos++ // ':'
	negate := p.eat("^")
	name := p.pos
	for isLetter(p.peek()) {
		p.pos++
	}
	text := string(p.in[name:p.pos])
	if !p.eat(":]") {
		p.pos = start
		return nil
	}
	is := posix[text]
	if is == nil {
		p.fail("unknown class name")
	}
	return &class{negate: negate, sets: []*class{{is: is}}}
}

// class is a set of characters.
type class struct {
	negate bool
	ranges []span
	sets   []*class
	is     func(rune) bool
}

type span struct{ lo, hi rune }

func (c *class) add(lo, hi rune) { c.ranges = append(c.ranges, span{lo, hi}) }

// merge sorts the ranges and joins those that touch, so that they can be
// searched.
func (c *class) merge() {
	slices.SortFunc(c.ranges, func(a, b span) int { return int(a.lo - b.lo) })
	n := 0
	for _, s := range c.ranges {
		if n > 0 && s.lo <= c.ranges[n-1].hi+1 {
			c.ranges[n-1].hi = max(c.ranges[n-1].hi, s.hi)
			continue
		}
		c.ranges[n] = s
		n++
	}
	c.ranges = c.ranges[:n]
}

func (c *class) has(r rune, fold bool) bool {
	found := c.contains(r)
	if fold {
		for f := unicode.SimpleFold(r); !found && f != r; f = unicode.SimpleFold(f) {
			found = c.contains(f)
		}
	}
	return found != c.negate
}

func (c *class) contains(r rune) bool {
	if c.is != nil {
		return c.is(r)
	}
	// The ranges are in order: find the first that doesn't end before r.
	i, _ := slices.BinarySearchFunc(c.ranges, r, func(s span, r rune) int { return int(s.hi - r) })
	if i < len(c.ranges) && r >= c.ranges[i].lo {
		return true
	}
	for _, s := range c.sets {
		if s.contains(r) != s.negate {
			return true
		}
	}
	return false
}
