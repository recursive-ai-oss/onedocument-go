package calc

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

var (
	// ErrSyntax is matched by errors.Is for text that is not a formula. The
	// error itself is a *[SyntaxError]. It also matches [diag.ErrInvalid].
	ErrSyntax error = &category{"calc: syntax error", diag.ErrInvalid}
	// ErrLimit is matched by errors.Is when a limit is exceeded. The error
	// itself is a *[LimitError]. It also matches [diag.ErrLimit].
	ErrLimit error = &category{"calc: limit exceeded", diag.ErrLimit}
)

// category is an error of this package that is also one of the module's.
type category struct {
	text   string
	module error
}

func (c *category) Error() string { return c.text }

func (c *category) Unwrap() error { return c.module }

// Problem names what is wrong with a formula's text.
type Problem string

// The problems [Parse] reports.
const (
	UnexpectedEnd         Problem = "unexpected-end"         // the text stops in the middle
	UnexpectedCharacter   Problem = "unexpected-character"   // a character that cannot stand there
	UnbalancedParenthesis Problem = "unbalanced-parenthesis" // a '(' without its ')'
	UnbalancedBrace       Problem = "unbalanced-brace"       // a '{' without its '}'
	UnbalancedBracket     Problem = "unbalanced-bracket"     // a '[' without its ']'
	UnterminatedString    Problem = "unterminated-string"    // text or a sheet name without its closing quote
	BadErrorLiteral       Problem = "bad-error-literal"      // '#' that starts no error value
	BadNumber             Problem = "bad-number"             // a number cut short or out of range
	BadReference          Problem = "bad-reference"          // a reference or structured reference that is not one
	ArrayRagged           Problem = "array-ragged"           // array rows of different lengths
	BadArrayElement       Problem = "bad-array-element"      // something other than a constant in an array
	NestedArray           Problem = "nested-array"           // an array inside an array
)

// SyntaxError locates a mistake in formula text.
type SyntaxError struct {
	// Offset and Length give the offending bytes of the text.
	Offset, Length int
	Msg            string
	Problem        Problem
}

// Error implements error.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("calc: %s at offset %d", e.Msg, e.Offset)
}

// Unwrap returns [ErrSyntax].
func (e *SyntaxError) Unwrap() error { return ErrSyntax }

// LimitError names the limit that was exceeded.
type LimitError struct {
	Limit string
	Max   int
}

// Error implements error.
func (e *LimitError) Error() string {
	return fmt.Sprintf("calc: %s exceeds the limit of %d", e.Limit, e.Max)
}

// Unwrap returns [ErrLimit].
func (e *LimitError) Unwrap() error { return ErrLimit }

// Default limits of the parser.
const (
	// DefaultMaxLength is the longest formula text accepted, in bytes. Excel
	// allows 8192 characters to be typed.
	DefaultMaxLength = 65536
	// DefaultMaxDepth is the deepest nesting of parentheses, function calls
	// and prefix operators accepted. Excel allows 64 nested functions.
	DefaultMaxDepth = 192
)

// ParseOption changes how [Parse] reads text.
type ParseOption interface{ applyParse(*parseConfig) }

type parseConfig struct {
	sep       Separators
	r1c1      bool
	origin    Cell
	template  bool
	maxLength int
	maxDepth  int
}

type parseOption func(*parseConfig)

func (o parseOption) applyParse(c *parseConfig) { o(c) }

// WithTemplates selects the template dialect, which adds two things to Excel's
// syntax: dotted member paths such as item.price (a *[PathNode]) and curly
// double quotes around text. Cell formulas are never read in this dialect.
func WithTemplates() ParseOption { return parseOption(func(c *parseConfig) { c.template = true }) }

// WithMaxLength changes the longest text accepted, in bytes.
func WithMaxLength(n int) ParseOption { return parseOption(func(c *parseConfig) { c.maxLength = n }) }

// WithMaxDepth changes the deepest nesting accepted.
func WithMaxDepth(n int) ParseOption { return parseOption(func(c *parseConfig) { c.maxDepth = n }) }

// Notation is an option of both [Parse] and [Formula.Format].
type Notation interface {
	ParseOption
	FormatOption
}

// Separators are the punctuation of formula text under another language's
// settings, such as ';' between arguments where ',' marks the decimals. A zero
// field keeps the en-US character: '.' for decimals, ',' between arguments
// (and for the union operator and in structured references), ',' between the
// columns of an array and ';' between its rows. Function names are not
// translated. It is an option of both [Parse] and [Formula.Format].
type Separators struct{ Decimal, List, Column, Row byte }

var enSeparators = Separators{'.', ',', ',', ';'}

func (s Separators) orDefault() Separators {
	if s.Decimal == 0 {
		s.Decimal = enSeparators.Decimal
	}
	if s.List == 0 {
		s.List = enSeparators.List
	}
	if s.Column == 0 {
		s.Column = enSeparators.Column
	}
	if s.Row == 0 {
		s.Row = enSeparators.Row
	}
	return s
}

func (s Separators) applyParse(c *parseConfig)   { c.sep = s.orDefault() }
func (s Separators) applyFormat(c *formatConfig) { c.sep = s.orDefault() }

type r1c1Notation Cell

func (n r1c1Notation) applyParse(c *parseConfig)   { c.r1c1, c.origin = true, Cell(n) }
func (n r1c1Notation) applyFormat(c *formatConfig) { c.r1c1, c.origin = true, Cell(n) }

// R1C1 selects R1C1 notation for a formula in the cell at origin, which
// relative offsets such as R[-1]C count from. An offset that leaves the sheet
// wraps around to the other side, as in Excel. A zero row or column of origin
// is read as 1.
func R1C1(origin Cell) Notation {
	origin.Row = max(origin.Row, 1)
	origin.Column = max(origin.Column, 1)
	return r1c1Notation(origin)
}

// Parse reads a formula in en-US form. A leading '=' is optional, and {=...}
// gives a legacy array formula. References are read in A1 notation unless
// [R1C1] is given.
//
// Parse checks the grammar, not the functions: an unknown function or a wrong
// number of arguments shows when the formula is evaluated. The error is a
// *[SyntaxError] or a *[LimitError].
func Parse(text string, opts ...ParseOption) (f *Formula, err error) {
	p := parser{s: text, cfg: parseConfig{sep: enSeparators, maxLength: DefaultMaxLength, maxDepth: DefaultMaxDepth}}
	for _, o := range opts {
		o.applyParse(&p.cfg)
	}
	if len(text) > p.cfg.maxLength {
		return nil, &LimitError{"formula length", p.cfg.maxLength}
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(parseFailure)
			if !ok {
				panic(r)
			}
			f, err = nil, e.err
		}
	}()
	f = &Formula{}
	p.space()
	switch {
	case strings.HasPrefix(p.s[p.i:], "{="):
		end := len(strings.TrimRight(p.s, " \t\r\n"))
		if p.s[end-1] != '}' {
			p.fail(UnbalancedBrace, "missing '}' of the array formula")
		}
		p.s = p.s[:end-1]
		p.i += 2
		f.Array = true
	case p.peek() == '=':
		p.i++
	}
	start := p.i
	f.Root = p.expr()
	p.space()
	if p.i < len(p.s) {
		p.fail("", "unexpected text")
	}
	if !p.cfg.template {
		lower := strings.ToLower(p.s[start:])
		f.read = &spelling{
			root: f.Root, text: strings.Trim(p.s[start:], " \t\r\n"),
			r1c1: p.cfg.r1c1, origin: p.cfg.origin, sep: p.cfg.sep,
			stored: strings.Contains(lower, "_xlfn.") || strings.Contains(lower, "_xlpm.") || strings.Contains(lower, "_xlws.") || strings.Contains(lower, "_xleta."),
		}
	}
	return f, nil
}

type parseFailure struct{ err error }

type parser struct {
	s     string
	i     int
	depth int
	cfg   parseConfig
	// bound holds LET and LAMBDA names that R1C1 would read as a row or a
	// column.
	bound []string
}

func (p *parser) failAt(at, n int, what Problem, msg string) {
	panic(parseFailure{&SyntaxError{Offset: at, Length: n, Msg: msg, Problem: what}})
}

// fail reports a problem here. An empty one is an unexpected end or character.
func (p *parser) fail(what Problem, msg string) {
	n := 0
	if p.i < len(p.s) {
		_, n = utf8.DecodeRuneInString(p.s[p.i:])
	}
	if what == "" {
		what = UnexpectedCharacter
		if n == 0 {
			what = UnexpectedEnd
		}
	}
	p.failAt(p.i, n, what, msg)
}

func (p *parser) enter() {
	p.depth++
	if p.depth > p.cfg.maxDepth {
		panic(parseFailure{&LimitError{"formula nesting", p.cfg.maxDepth}})
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// space skips white space and reports whether there was any.
func (p *parser) space() bool {
	start := p.i
	for p.i < len(p.s) && isSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > start
}

func (p *parser) peek() byte { return p.at(p.i) }

func (p *parser) at(i int) byte {
	if i < len(p.s) {
		return p.s[i]
	}
	return 0
}

func (p *parser) expect(c byte) {
	p.space()
	if p.peek() != c {
		what := Problem("")
		switch c {
		case ')':
			what = UnbalancedParenthesis
		case ']':
			what = UnbalancedBracket
		}
		if p.i < len(p.s) {
			what = ""
		}
		p.fail(what, "expected '"+string(rune(c))+"'")
	}
	p.i++
}

func (p *parser) span(start int) Pos { return Pos{start, p.i} }

func (p *parser) binary(op Op, x, y Node) Node {
	return &BinaryNode{Pos: Pos{x.Position().Start, y.Position().End}, Op: op, X: x, Y: y}
}

func (p *parser) expr() Node {
	x := p.concat()
	for {
		p.space()
		var op Op
		n := 1
		switch p.peek() {
		case '=':
			op = OpEq
		case '<':
			switch p.at(p.i + 1) {
			case '>':
				op, n = OpNe, 2
			case '=':
				op, n = OpLe, 2
			default:
				op = OpLt
			}
		case '>':
			if p.at(p.i+1) == '=' {
				op, n = OpGe, 2
			} else {
				op = OpGt
			}
		default:
			return x
		}
		p.i += n
		x = p.binary(op, x, p.concat())
	}
}

func (p *parser) concat() Node {
	x := p.additive()
	for {
		p.space()
		if p.peek() != '&' {
			return x
		}
		p.i++
		x = p.binary(OpConcat, x, p.additive())
	}
}

func (p *parser) additive() Node {
	x := p.multiplicative()
	for {
		p.space()
		var op Op
		switch p.peek() {
		case '+':
			op = OpAdd
		case '-':
			op = OpSub
		default:
			return x
		}
		p.i++
		x = p.binary(op, x, p.multiplicative())
	}
}

func (p *parser) multiplicative() Node {
	x := p.power()
	for {
		p.space()
		var op Op
		switch p.peek() {
		case '*':
			op = OpMul
		case '/':
			op = OpDiv
		default:
			return x
		}
		p.i++
		x = p.binary(op, x, p.power())
	}
}

func (p *parser) power() Node {
	x := p.percent()
	for {
		p.space()
		if p.peek() != '^' {
			return x
		}
		p.i++
		x = p.binary(OpPow, x, p.percent())
	}
}

func (p *parser) percent() Node {
	x := p.unary()
	for {
		p.space()
		if p.peek() != '%' {
			return x
		}
		p.i++
		x = &UnaryNode{Pos: Pos{x.Position().Start, p.i}, Op: OpPercent, X: x}
	}
}

func (p *parser) unary() Node {
	p.space()
	var op Op
	switch p.peek() {
	case '-':
		op = OpNegate
	case '+':
		op = OpPlus
	case '@':
		op = OpImplicit
	default:
		return p.intersection()
	}
	start := p.i
	p.i++
	p.enter()
	x := p.unary()
	p.depth--
	return &UnaryNode{Pos: p.span(start), Op: op, X: x}
}

func (p *parser) intersection() Node {
	x := p.rangeExpr()
	for {
		save := p.i
		if !p.space() || !p.startsReference() {
			p.i = save
			return x
		}
		x = p.binary(OpIntersect, x, p.rangeExpr())
	}
}

// startsReference reports whether the text here can be the right side of an
// intersection.
func (p *parser) startsReference() bool {
	c := p.peek()
	switch {
	case c == '$' || c == '\'' || c == '(' || c == '[' || c == '_' || c == '\\':
		return true
	case c == '#':
		return hasFoldPrefix(p.s[p.i:], "#REF!")
	case isDigit(c):
		j := p.i
		for isDigit(p.at(j)) {
			j++
		}
		return p.at(j) == ':'
	}
	r, _ := utf8.DecodeRuneInString(p.s[p.i:])
	return unicode.IsLetter(r)
}

func (p *parser) rangeExpr() Node {
	x := p.postfix()
	for {
		save := p.i
		p.space()
		if p.peek() != ':' {
			p.i = save
			return x
		}
		p.i++
		p.space()
		y := p.postfix()
		x = p.joinRange(x, y)
	}
}

// joinRange folds two plain references into one area.
func (p *parser) joinRange(x, y Node) Node {
	a, ok1 := x.(*RefNode)
	b, ok2 := y.(*RefNode)
	if ok1 && ok2 && b.Sheet.IsZero() && a.Trim == TrimNone && b.Trim == TrimNone {
		single := a.Shape == b.Shape && a.Shape != RefArea &&
			(a.Shape == RefCell || (a.From == a.To && b.From == b.To))
		if single {
			shape := a.Shape
			if shape == RefCell {
				shape = RefArea
			}
			return &RefNode{Pos: Pos{a.Start, p.i}, Sheet: a.Sheet, Shape: shape, From: a.From, To: b.From}
		}
	}
	return p.binary(OpRange, x, y)
}

func (p *parser) postfix() Node {
	x := p.primary()
	for {
		switch p.peek() {
		case '#':
			if !spillable(x) || isNameByte(p.at(p.i+1)) {
				return x
			}
			p.i++
			x = &UnaryNode{Pos: Pos{x.Position().Start, p.i}, Op: OpSpill, X: x}
		case '(':
			switch x.(type) {
			case *CallNode, *InvokeNode, *ParenNode, *NameNode:
			default:
				return x
			}
			p.enter()
			args := p.arguments("")
			p.depth--
			x = &InvokeNode{Pos: Pos{x.Position().Start, p.i}, Fn: x, Args: args}
		default:
			return x
		}
	}
}

func spillable(x Node) bool {
	switch x := x.(type) {
	case *RefNode:
		return x.Shape == RefCell
	case *NameNode, *CallNode:
		return true
	}
	return false
}

func (p *parser) primary() Node {
	p.space()
	start := p.i
	c := p.peek()
	switch {
	case c == '"' || (p.cfg.template && p.curlyQuote(p.i) > 0):
		return p.text()
	case isDigit(c) || c == p.cfg.sep.Decimal:
		if ref, ok := p.reference(SheetSpec{}, start); ok {
			return ref
		}
		return p.number()
	case c == '#':
		code := p.errorLiteral()
		var cells *RefNode
		if code == ErrorRef {
			// #REF!A3 is a reference whose sheet was deleted.
			if ref, ok := p.reference(SheetSpec{}, p.i); ok {
				cells = ref
			}
		}
		return &ErrorLit{Pos: p.span(start), Code: code, Cells: cells}
	case c == '{':
		return p.array()
	case c == '(':
		return p.paren()
	case c == '\'':
		return p.qualified(p.quotedSheet(), start)
	case c == '[':
		return p.bracket()
	case c == '$':
		if ref, ok := p.reference(SheetSpec{}, start); ok {
			return ref
		}
		p.fail(BadReference, "invalid reference")
	}
	if !p.nameStart(p.i) {
		if p.i >= len(p.s) {
			p.fail("", "unexpected end of formula")
		}
		p.fail("", "unexpected character")
	}
	return p.identifier(start)
}

func (p *parser) curlyQuote(i int) int {
	if strings.HasPrefix(p.s[i:], "\u201c") || strings.HasPrefix(p.s[i:], "\u201d") {
		return 3
	}
	return 0
}

func (p *parser) text() Node {
	start := p.i
	curly := p.peek() != '"'
	if curly {
		p.i += 3
	} else {
		p.i++
	}
	var b strings.Builder
	for p.i < len(p.s) {
		if curly {
			if n := p.curlyQuote(p.i); n > 0 {
				p.i += n
				return &TextLit{Pos: p.span(start), Value: b.String()}
			}
		} else if p.s[p.i] == '"' {
			p.i++
			if p.peek() != '"' {
				return &TextLit{Pos: p.span(start), Value: b.String()}
			}
		}
		b.WriteByte(p.s[p.i])
		p.i++
	}
	p.failAt(start, p.i-start, UnterminatedString, "unterminated text")
	return nil
}

func (p *parser) number() Node {
	start := p.i
	digits := 0
	for isDigit(p.peek()) {
		p.i++
		digits++
	}
	if p.peek() == p.cfg.sep.Decimal {
		p.i++
		for isDigit(p.peek()) {
			p.i++
			digits++
		}
	}
	if digits == 0 {
		p.failAt(start, 1, UnexpectedCharacter, "unexpected character")
	}
	if p.peek() == 'e' || p.peek() == 'E' {
		j := p.i + 1
		if p.at(j) == '+' || p.at(j) == '-' {
			j++
		}
		if isDigit(p.at(j)) {
			for isDigit(p.at(j)) {
				j++
			}
			p.i = j
		}
	}
	text := p.s[start:p.i]
	if d := p.cfg.sep.Decimal; d != '.' {
		text = strings.Replace(text, string(rune(d)), ".", 1)
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil && (math.IsInf(v, 0) || v != 0) {
		p.failAt(start, p.i-start, BadNumber, "number out of range")
	}
	if c := p.peek(); isNameByte(c) && c != p.cfg.sep.Column && c != p.cfg.sep.Decimal {
		what := UnexpectedCharacter
		if c == 'e' || c == 'E' {
			what = BadNumber
		}
		p.fail(what, "unexpected character after number")
	}
	return &NumberLit{Pos: p.span(start), Value: v}
}

func hasFoldPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func (p *parser) errorLiteral() ErrorCode {
	for code := ErrorNull; code <= ErrorExternal; code++ {
		if name := errorNames[code]; hasFoldPrefix(p.s[p.i:], name) {
			p.i += len(name)
			return code
		}
	}
	p.fail(BadErrorLiteral, "unknown error value")
	return 0
}

func (p *parser) array() Node {
	start := p.i
	p.i++
	a := &ArrayLit{}
	cols := 0
	for {
		a.Elems = append(a.Elems, p.constant())
		cols++
		p.space()
		switch p.peek() {
		case p.cfg.sep.Column:
			p.i++
			continue
		case p.cfg.sep.Row, '}':
			if a.Rows == 0 {
				a.Columns = cols
			} else if cols != a.Columns {
				p.fail(ArrayRagged, "array rows differ in length")
			}
			a.Rows++
			cols = 0
			p.i++
			if p.s[p.i-1] != '}' {
				continue
			}
			a.Pos = p.span(start)
			return a
		}
		what := Problem("")
		if p.i >= len(p.s) {
			what = UnbalancedBrace
		}
		p.fail(what, "expected a separator or '}'")
	}
}

func (p *parser) constant() Node {
	p.space()
	start := p.i
	c := p.peek()
	switch {
	case c == '"' || (p.cfg.template && p.curlyQuote(p.i) > 0):
		return p.text()
	case c == '#':
		code := p.errorLiteral()
		return &ErrorLit{Pos: p.span(start), Code: code}
	case c == '-' || c == '+':
		p.i++
		p.space()
		if !isDigit(p.peek()) && p.peek() != p.cfg.sep.Decimal {
			p.fail(BadArrayElement, "expected a number")
		}
		n := p.number().(*NumberLit)
		if c == '-' {
			n.Value = -n.Value
		}
		n.Start = start
		return n
	case isDigit(c) || c == p.cfg.sep.Decimal:
		return p.number()
	case c == '{':
		p.fail(NestedArray, "an array cannot hold an array")
	}
	for p.i < len(p.s) && isNameByte(p.s[p.i]) && p.s[p.i] != p.cfg.sep.Column {
		p.i++
	}
	switch word := p.s[start:p.i]; {
	case strings.EqualFold(word, "TRUE"):
		return &BoolLit{Pos: p.span(start), Value: true}
	case strings.EqualFold(word, "FALSE"):
		return &BoolLit{Pos: p.span(start)}
	}
	what := BadArrayElement
	if p.i >= len(p.s) && p.i == start {
		what = UnexpectedEnd
	}
	p.failAt(start, max(p.i-start, 1), what, "an array constant holds only constants")
	return nil
}

func (p *parser) paren() Node {
	start := p.i
	p.i++
	p.enter()
	x := p.expr()
	for {
		p.space()
		if p.peek() != p.cfg.sep.List {
			break
		}
		p.i++
		x = p.binary(OpUnion, x, p.expr())
	}
	p.expect(')')
	p.depth--
	return &ParenNode{Pos: p.span(start), X: x}
}

// arguments reads the parenthesised argument list of the named function;
// p.i is at '('.
func (p *parser) arguments(function string) []Node {
	p.i++
	p.space()
	if p.peek() == ')' {
		p.i++
		return nil
	}
	var args []Node
	for {
		p.space()
		if p.cfg.r1c1 {
			p.declare(function, len(args))
		}
		if c := p.peek(); c == p.cfg.sep.List || c == ')' {
			args = append(args, &MissingNode{Pos{p.i, p.i}})
		} else {
			args = append(args, p.expr())
		}
		p.space()
		switch p.peek() {
		case p.cfg.sep.List:
			p.i++
		case ')':
			p.i++
			return args
		default:
			what := Problem("")
			if p.i >= len(p.s) {
				what = UnbalancedParenthesis
			}
			p.fail(what, "expected a separator or ')'")
		}
	}
}

// declare notes that argument i of LET or LAMBDA introduces a name spelled
// like an R1C1 row or column, such as r, so that it isn't read as one.
func (p *parser) declare(function string, i int) {
	if !strings.EqualFold(function, "LAMBDA") && (i%2 != 0 || !strings.EqualFold(function, "LET")) {
		return
	}
	end := p.nameEnd(p.i)
	j := end
	for isSpace(p.at(j)) {
		j++
	}
	// The last argument is the result, not a declaration.
	if word := p.s[p.i:end]; p.at(j) == p.cfg.sep.List && bareR1C1(word) {
		p.bound = append(p.bound, word)
	}
}

func bareR1C1(word string) bool {
	return strings.EqualFold(word, "r") || strings.EqualFold(word, "c") || strings.EqualFold(word, "rc")
}

func isNameByte(c byte) bool {
	return c >= 0x80 || isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'z') || c == '_' || c == '.' || c == '\\' || c == '?'
}

// nameRune returns the length of the name character at i, or 0.
func (p *parser) nameRune(i int) int {
	c := p.at(i)
	if c < 0x80 {
		if i < len(p.s) && isNameByte(c) {
			return 1
		}
		return 0
	}
	r, n := utf8.DecodeRuneInString(p.s[i:])
	if r == utf8.RuneError && n == 1 || unicode.IsSpace(r) || (p.cfg.template && (r == '\u201c' || r == '\u201d')) {
		return 0
	}
	return n
}

func (p *parser) nameStart(i int) bool {
	c := p.at(i)
	return p.nameRune(i) > 0 && !isDigit(c) && c != '.' && c != '?'
}

func (p *parser) nameEnd(i int) int {
	for {
		n := p.nameRune(i)
		if n == 0 {
			return i
		}
		i += n
	}
}

func cutFoldPrefix(s, prefix string) (string, bool) {
	if hasFoldPrefix(s, prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// identifier reads whatever starts with a name: a sheet prefix, a reference,
// a function call, a structured reference, a logical value or a name.
func (p *parser) identifier(start int) Node {
	end := p.nameEnd(start)
	if spec, after, ok := p.sheetNames(start); ok {
		p.i = after
		return p.qualified(spec, start)
	}
	if ref, ok := p.reference(SheetSpec{}, start); ok {
		return ref
	}
	p.i = end
	word := p.s[start:end]
	j := end
	for j < len(p.s) && isSpace(p.s[j]) {
		j++
	}
	if p.at(j) == '(' {
		p.i = j
		return p.call(word, start)
	}
	if p.peek() == '[' {
		return p.table(word, start)
	}
	switch {
	case strings.EqualFold(word, "TRUE"):
		return &BoolLit{Pos: p.span(start), Value: true}
	case strings.EqualFold(word, "FALSE"):
		return &BoolLit{Pos: p.span(start)}
	}
	optional := false
	if rest, ok := cutFoldPrefix(word, "_xlpm."); ok && rest != "" {
		word = rest
	} else if rest, ok := cutFoldPrefix(word, "_xlop."); ok && rest != "" {
		word, optional = rest, true
	} else if rest, ok := cutFoldPrefix(word, "_xleta."); ok && isExcelName(strings.ToUpper(rest)) &&
		// Alone, these two read as cells.
		!strings.EqualFold(rest, "LOG10") && !strings.EqualFold(rest, "ATAN2") {
		word = rest
	}
	if p.cfg.template && strings.Contains(word, ".") {
		parts := strings.Split(word, ".")
		for _, part := range parts {
			if part == "" {
				p.failAt(start, len(word), BadReference, "empty step in a member path")
			}
		}
		return &PathNode{Pos: p.span(start), Parts: parts}
	}
	return &NameNode{Pos: p.span(start), Name: word, Optional: optional}
}

// call reads a function call; p.i is at '(' and word is the name.
func (p *parser) call(word string, start int) Node {
	name, prefix := word, ""
	for _, pre := range [...]string{"_xlfn.", "_xlws.", "_xlpm.", "_xll."} {
		if rest, ok := cutFoldPrefix(name, pre); ok && rest != "" {
			name = rest
			if pre != "_xlpm." {
				prefix += word[len(prefix) : len(prefix)+len(pre)]
			}
		}
	}
	p.enter()
	mark := len(p.bound)
	args := p.arguments(name)
	p.bound = p.bound[:mark]
	p.depth--
	if len(args) == 1 {
		if _, missing := args[0].(*MissingNode); !missing {
			switch {
			case strings.EqualFold(name, "SINGLE"):
				return &UnaryNode{Pos: p.span(start), Op: OpImplicit, X: args[0]}
			case strings.EqualFold(name, "ANCHORARRAY"):
				return &UnaryNode{Pos: p.span(start), Op: OpSpill, X: args[0]}
			}
		}
	}
	if strings.EqualFold(name, "LAMBDA") {
		// [y] reads as a column of the enclosing table anywhere else.
		for i := range len(args) - 1 {
			if t, ok := args[i].(*TableNode); ok && t.Table == "" && t.Sheet.IsZero() && t.Items == 0 && t.Last == "" && t.First != "" {
				args[i] = &NameNode{Pos: t.Pos, Name: t.First, Optional: true}
			}
		}
	}
	return &CallNode{Pos: p.span(start), Name: name, Prefix: prefix, Args: args}
}

// sheetNames recognises "Name!" or "First:Last!" at i and returns the offset
// after '!'.
func (p *parser) sheetNames(i int) (SheetSpec, int, bool) {
	end := p.nameEnd(i)
	if end == i {
		return SheetSpec{}, 0, false
	}
	if p.at(end) == '!' {
		return SheetSpec{First: p.s[i:end]}, end + 1, true
	}
	if p.at(end) == ':' {
		last := p.nameEnd(end + 1)
		if last > end+1 && p.at(last) == '!' {
			return SheetSpec{First: p.s[i:end], Last: p.s[end+1 : last]}, last + 1, true
		}
	}
	return SheetSpec{}, 0, false
}

// quotedSheet reads '...'! with an optional workbook inside the quotes.
func (p *parser) quotedSheet() SheetSpec {
	start := p.i
	p.i++
	var b strings.Builder
	for {
		if p.i >= len(p.s) {
			p.failAt(start, p.i-start, UnterminatedString, "unterminated sheet name")
		}
		if p.s[p.i] == '\'' {
			p.i++
			if p.peek() != '\'' {
				break
			}
		}
		b.WriteByte(p.s[p.i])
		p.i++
	}
	if p.peek() != '!' {
		p.fail(BadReference, "expected '!' after a quoted sheet name")
	}
	p.i++
	var spec SheetSpec
	name := b.String()
	if close := strings.LastIndexByte(name, ']'); close >= 0 {
		if open := strings.LastIndexByte(name[:close], '['); open >= 0 {
			spec.Path, spec.Book, name = name[:open], name[open+1:close], name[close+1:]
		}
	}
	spec.First, spec.Last, _ = strings.Cut(name, ":")
	if spec.First == "" && spec.Book == "" {
		p.failAt(start, p.i-start, BadReference, "empty sheet name")
	}
	return spec
}

// qualified reads what follows a sheet prefix.
func (p *parser) qualified(spec SheetSpec, start int) Node {
	at := p.i
	if p.peek() == '#' {
		if code := p.errorLiteral(); code != ErrorRef {
			p.failAt(at, p.i-at, BadReference, "only #REF! may follow a sheet name")
		}
		return &ErrorLit{Pos: p.span(start), Sheet: spec, Code: ErrorRef}
	}
	if ref, ok := p.reference(spec, at); ok {
		ref.Start = start
		return ref
	}
	if !p.nameStart(at) {
		p.fail(BadReference, "expected a reference or a name")
	}
	p.i = p.nameEnd(at)
	word := p.s[at:p.i]
	if p.peek() == '[' {
		t := p.table(word, start).(*TableNode)
		t.Sheet = spec
		return t
	}
	return &NameNode{Pos: p.span(start), Sheet: spec, Name: word}
}

// bracket reads "[book]Sheet!..." or a structured reference without a table
// name.
func (p *parser) bracket() Node {
	start := p.i
	if end := strings.IndexByte(p.s[start:], ']'); end > 1 {
		book := p.s[start+1 : start+end]
		if !strings.ContainsAny(book, "[#@'") {
			after := start + end + 1
			if p.at(after) == '!' {
				p.i = after + 1
				return p.qualified(SheetSpec{Book: book}, start)
			}
			if spec, next, ok := p.sheetNames(after); ok {
				spec.Book = book
				p.i = next
				return p.qualified(spec, start)
			}
		}
	}
	return p.table("", start)
}

// table reads the bracketed specifier of a structured reference; p.i is at
// '['.
func (p *parser) table(name string, start int) Node {
	t := &TableNode{Table: name}
	p.i++
	p.space()
	switch p.peek() {
	case ']':
		if name == "" {
			p.fail(BadReference, "empty structured reference")
		}
	case '[':
		p.tableList(t)
	case '@':
		p.i++
		t.Items = TableThisRow
		p.space()
		switch p.peek() {
		case ']':
		case '[':
			p.tableList(t)
		default:
			t.First = p.columnName()
		}
	case '#':
		t.Items = p.tableItem()
		p.space()
	default:
		t.First = p.columnName()
	}
	p.expect(']')
	t.Pos = p.span(start)
	return t
}

// tableList reads [item],[item],[column]:[column].
func (p *parser) tableList(t *TableNode) {
	for {
		p.space()
		p.expect('[')
		if p.peek() == '#' {
			item := p.tableItem()
			if t.First != "" {
				p.fail(BadReference, "item specifiers come before columns")
			}
			t.Items |= item
		} else {
			if t.First != "" {
				p.fail(BadReference, "too many columns")
			}
			t.First = p.columnName()
		}
		p.expect(']')
		p.space()
		if p.peek() == ':' && t.First != "" && t.Last == "" {
			p.i++
			p.expect('[')
			t.Last = p.columnName()
			p.expect(']')
			p.space()
		}
		if p.peek() != p.cfg.sep.List {
			return
		}
		p.i++
	}
}

var tableItemNames = [...]struct {
	text string
	item TableItems
}{{"#All", TableAll}, {"#Headers", TableHeaders}, {"#Data", TableData}, {"#Totals", TableTotals}, {"#This Row", TableThisRow}}

func (p *parser) tableItem() TableItems {
	for _, it := range tableItemNames {
		if hasFoldPrefix(p.s[p.i:], it.text) {
			p.i += len(it.text)
			return it.item
		}
	}
	p.fail(BadReference, "unknown item specifier")
	return 0
}

// columnName reads up to the closing bracket; an apostrophe escapes the next
// character.
func (p *parser) columnName() string {
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch c {
		case ']':
			if b.Len() == 0 {
				p.fail(BadReference, "empty column name")
			}
			return b.String()
		case '[':
			p.fail(BadReference, "'[' in a column name needs an apostrophe before it")
		case '\'':
			p.i++
			if p.i >= len(p.s) {
				p.fail(UnbalancedBracket, "unterminated structured reference")
			}
			c = p.s[p.i]
		}
		b.WriteByte(c)
		p.i++
	}
	p.fail(UnbalancedBracket, "unterminated structured reference")
	return ""
}

// reference reads a cell, a trimmed area, or whole rows or columns at
// offset at. It leaves p.i untouched when there is none.
func (p *parser) reference(spec SheetSpec, at int) (*RefNode, bool) {
	if p.cfg.r1c1 {
		return p.referenceR1C1(spec, at)
	}
	a, shape, i, ok := p.scanA1(at)
	if !ok {
		return nil, false
	}
	n := &RefNode{Sheet: spec, Shape: shape, From: a, To: a}
	// The second half: required for rows and columns, and for a cell only
	// part of this token when a trim operator is used.
	j, trim := i, TrimNone
	if p.at(j) == '.' {
		j++
		trim = TrimLeading
	}
	if p.at(j) == ':' {
		j++
		if p.at(j) == '.' {
			j++
			trim |= TrimTrailing
		}
		if b, s2, end, ok := p.scanA1(j); ok && s2 == shape && p.referenceEnds(end, s2) && (shape != RefCell || trim != TrimNone) {
			n.To, n.Trim, i = b, trim, end
			if shape == RefCell {
				n.Shape = RefArea
			}
			p.i = i
			n.Pos = p.span(at)
			return n, true
		}
	}
	if shape != RefCell || !p.referenceEnds(i, shape) {
		return nil, false
	}
	p.i = i
	n.Pos = p.span(at)
	return n, true
}

// referenceEnds reports whether a reference may stop at i, that is, the text
// is not the start of a longer name or a call.
func (p *parser) referenceEnds(i int, shape RefShape) bool {
	if p.at(i) == '.' && (p.at(i+1) == ':') {
		return true
	}
	if p.nameRune(i) > 0 {
		return false
	}
	c := p.at(i)
	return c != '(' && c != '!' && (c != '[' || shape != RefCell)
}

// scanA1 reads one of $A$1, $A or $1 and says which it was (RefCell,
// RefColumns or RefRows).
func (p *parser) scanA1(i int) (CellRef, RefShape, int, bool) {
	var r CellRef
	abs := p.at(i) == '$'
	if abs {
		i++
	}
	letters := 0
	for letters < 4 {
		c := p.at(i) | 0x20
		if c < 'a' || c > 'z' {
			break
		}
		r.Column = r.Column*26 + int(c-'a') + 1
		letters++
		i++
	}
	if letters > 3 || r.Column > MaxColumns {
		return r, 0, 0, false
	}
	rowAbs := false
	if letters > 0 {
		r.AbsColumn = abs
		if p.at(i) == '$' && isDigit(p.at(i+1)) {
			rowAbs = true
			i++
		}
	} else {
		rowAbs = abs
	}
	digits := 0
	for isDigit(p.at(i)) && digits < 8 {
		r.Row = r.Row*10 + int(p.at(i)-'0')
		digits++
		i++
	}
	if digits > 0 && (r.Row < 1 || r.Row > MaxRows || isDigit(p.at(i))) {
		return r, 0, 0, false
	}
	r.AbsRow = rowAbs
	switch {
	case letters > 0 && digits > 0:
		return r, RefCell, i, true
	case letters > 0:
		return r, RefColumns, i, true
	case digits > 0:
		return r, RefRows, i, true
	}
	return r, 0, 0, false
}

// scanR1C1 reads one R1C1 component: a cell, a row or a column.
func (p *parser) scanR1C1(i int) (CellRef, RefShape, int, bool) {
	var r CellRef
	part := func(letter byte, origin, limit int) (int, bool, bool) {
		if p.at(i)|0x20 != letter {
			return 0, false, false
		}
		i++
		if p.at(i) == '[' {
			j := i + 1
			neg := p.at(j) == '-'
			if neg || p.at(j) == '+' {
				j++
			}
			n, k := 0, j
			for isDigit(p.at(k)) && k-j < 8 {
				n = n*10 + int(p.at(k)-'0')
				k++
			}
			if k == j || p.at(k) != ']' || n >= limit {
				return 0, false, false
			}
			i = k + 1
			if neg {
				n = -n
			}
			return wrap(origin+n, limit), false, true
		}
		n, k := 0, i
		for isDigit(p.at(k)) && k-i < 8 {
			n = n*10 + int(p.at(k)-'0')
			k++
		}
		if k == i {
			return origin, false, true
		}
		if n < 1 || n > limit {
			return 0, false, false
		}
		i = k
		return n, true, true
	}
	shape := RefCell
	row, rowAbs, hasRow := part('r', p.cfg.origin.Row, MaxRows)
	col, colAbs, hasCol := part('c', p.cfg.origin.Column, MaxColumns)
	switch {
	case hasRow && hasCol:
	case hasRow:
		shape = RefRows
	case hasCol:
		shape = RefColumns
	default:
		return r, 0, 0, false
	}
	r = CellRef{Row: row, Column: col, AbsRow: rowAbs, AbsColumn: colAbs}
	return r, shape, i, true
}

func wrap(v, limit int) int {
	v = (v - 1) % limit
	if v < 0 {
		v += limit
	}
	return v + 1
}

func (p *parser) referenceR1C1(spec SheetSpec, at int) (*RefNode, bool) {
	a, shape, i, ok := p.scanR1C1(at)
	if !ok || spec.IsZero() && slices.ContainsFunc(p.bound, func(s string) bool { return strings.EqualFold(s, p.s[at:i]) }) {
		return nil, false
	}
	n := &RefNode{Sheet: spec, Shape: shape, From: a, To: a}
	j, trim := i, TrimNone
	if p.at(j) == '.' {
		j++
		trim = TrimLeading
	}
	if p.at(j) == ':' {
		j++
		if p.at(j) == '.' {
			j++
			trim |= TrimTrailing
		}
		if b, s2, end, ok := p.scanR1C1(j); ok && s2 == shape && p.referenceEnds(end, s2) && (shape != RefCell || trim != TrimNone) {
			n.To, n.Trim = b, trim
			if shape == RefCell {
				n.Shape = RefArea
			}
			p.i = end
			n.Pos = p.span(at)
			return n, true
		}
	}
	if !p.referenceEnds(i, shape) {
		return nil, false
	}
	p.i = i
	n.Pos = p.span(at)
	return n, true
}
