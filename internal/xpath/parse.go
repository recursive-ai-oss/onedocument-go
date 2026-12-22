package xpath

import (
	"strconv"
	"strings"
)

// Limits on an expression. The longest a cell holds is 32,767 characters; the
// count of terms and the nesting bound the recursion of evaluation.
const (
	maxExpression = 32767
	maxTerms      = 2048
	maxNesting    = 64
)

type op uint8

const (
	opOr op = iota
	opAnd
	opEqual
	opNotEqual
	opLess
	opLessEqual
	opGreater
	opGreaterEqual
	opAdd
	opSubtract
	opMultiply
	opDivide
	opModulo
	opNegate
	opUnion
	opLiteral
	opNumber
	opCall
	opPath   // steps from the context node, or from the value of args[0]
	opRoot   // the root node, from which an absolute path starts
	opFilter // args[0] with predicates
)

type expr struct {
	op     op
	args   []*expr
	text   string // literal or function name
	number float64
	steps  []step
	preds  []*expr
}

type axis uint8

const (
	axisChild axis = iota
	axisDescendant
	axisDescendantOrSelf
	axisParent
	axisAncestor
	axisAncestorOrSelf
	axisFollowingSibling
	axisPrecedingSibling
	axisFollowing
	axisPreceding
	axisAttribute
	axisSelf
)

var axes = map[string]axis{
	"child": axisChild, "descendant": axisDescendant, "descendant-or-self": axisDescendantOrSelf,
	"parent": axisParent, "ancestor": axisAncestor, "ancestor-or-self": axisAncestorOrSelf,
	"following-sibling": axisFollowingSibling, "preceding-sibling": axisPrecedingSibling,
	"following": axisFollowing, "preceding": axisPreceding, "attribute": axisAttribute, "self": axisSelf,
}

type test uint8

const (
	testName      test = iota // prefix:local
	testAny                   // *
	testSpace                 // prefix:*
	testNode                  // node()
	testText                  // text()
	testComment               // comment()
	testProcessed             // processing-instruction()
)

type step struct {
	axis          axis
	test          test
	prefix, local string // local is the target of processing-instruction
	preds         []*expr
}

// token kinds: punctuation and operators are their own text.
type token struct {
	kind byte // 'n' number, 's' literal, 'w' name, 'o' operator or punctuation
	text string
}

// scan splits an expression into tokens (section 3.7).
func scan(s string) ([]token, error) {
	var out []token
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
			continue
		case c == '"' || c == '\'':
			j := strings.IndexByte(s[i+1:], c)
			if j < 0 {
				return nil, errSyntax
			}
			out = append(out, token{'s', s[i+1 : i+1+j]})
			i += j + 2
		case isDigit(c) || c == '.' && i+1 < len(s) && isDigit(s[i+1]):
			j := i
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			if j < len(s) && s[j] == '.' {
				j++
				for j < len(s) && isDigit(s[j]) {
					j++
				}
			}
			out = append(out, token{'n', s[i:j]})
			i = j
		case isNameStart(c):
			j := i + 1
			for j < len(s) && isNameByte(s[j]) {
				j++
			}
			// A single colon joins a prefix to a name or to *.
			if j+1 < len(s) && s[j] == ':' && s[j+1] != ':' {
				if s[j+1] == '*' {
					j += 2
				} else if isNameStart(s[j+1]) {
					for j += 2; j < len(s) && isNameByte(s[j]); j++ {
					}
				}
			}
			out = append(out, token{'w', s[i:j]})
			i = j
		default:
			n := 1
			if i+1 < len(s) {
				switch s[i : i+2] {
				case "//", "..", "::", "!=", "<=", ">=":
					n = 2
				}
			}
			if n == 1 && !strings.ContainsRune("/.()[]@,|+-=<>*", rune(c)) {
				return nil, errSyntax
			}
			out = append(out, token{'o', s[i : i+n]})
			i += n
		}
		if len(out) > 4*maxTerms {
			return nil, errTooLong
		}
	}
	return out, nil
}

func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
func isNameStart(c byte) bool { return c == '_' || c >= 0x80 || c|0x20 >= 'a' && c|0x20 <= 'z' }
func isNameByte(c byte) bool  { return isNameStart(c) || isDigit(c) || c == '-' || c == '.' }

type parser struct {
	tokens         []token
	at             int
	terms, nesting int
	err            error
}

func compile(s string) (*expr, error) {
	if len(s) > maxExpression {
		return nil, errTooLong
	}
	tokens, err := scan(s)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	e := p.expression()
	if p.err == nil && p.at != len(p.tokens) {
		p.err = errSyntax
	}
	return e, p.err
}

func (p *parser) peek(ahead int) token {
	if p.err != nil || p.at+ahead >= len(p.tokens) {
		return token{}
	}
	return p.tokens[p.at+ahead]
}

// is reports whether the token ahead is the operator or punctuation s.
func (p *parser) is(ahead int, s string) bool {
	t := p.peek(ahead)
	return t.kind == 'o' && t.text == s
}

func (p *parser) accept(s string) bool {
	if p.is(0, s) {
		p.at++
		return true
	}
	return false
}

func (p *parser) expect(s string) {
	if !p.accept(s) {
		p.fail(errSyntax)
	}
}

func (p *parser) fail(err error) {
	if p.err == nil {
		p.err = err
	}
}

func (p *parser) node(e expr) *expr {
	if p.terms++; p.terms > maxTerms {
		p.fail(errTooLong)
	}
	return &e
}

// levels are the binary operators from the loosest binding up.
var levels = []map[string]op{
	{"or": opOr},
	{"and": opAnd},
	{"=": opEqual, "!=": opNotEqual},
	{"<": opLess, "<=": opLessEqual, ">": opGreater, ">=": opGreaterEqual},
	{"+": opAdd, "-": opSubtract},
	{"*": opMultiply, "div": opDivide, "mod": opModulo},
}

func (p *parser) expression() *expr {
	if p.nesting++; p.nesting > maxNesting {
		p.fail(errTooLong)
	}
	var e *expr
	if p.err == nil {
		e = p.binary(0)
	}
	p.nesting--
	return e
}

func (p *parser) binary(level int) *expr {
	if level == len(levels) {
		return p.unary()
	}
	e := p.binary(level + 1)
	for {
		// After an operand a name or * is an operator (section 3.7).
		t := p.peek(0)
		o, ok := levels[level][t.text]
		if !ok || t.kind == 's' {
			return e
		}
		p.at++
		e = p.node(expr{op: o, args: []*expr{e, p.binary(level + 1)}})
		if p.err != nil {
			return e
		}
	}
}

func (p *parser) unary() *expr {
	negations := 0
	for p.accept("-") {
		negations++
	}
	e := p.path()
	for p.err == nil && p.accept("|") {
		e = p.node(expr{op: opUnion, args: []*expr{e, p.path()}})
	}
	if negations > 0 {
		// An even number of signs still converts to a number.
		for range 2 - negations%2 {
			e = p.node(expr{op: opNegate, args: []*expr{e}})
		}
	}
	return e
}

var nodeTypes = map[string]test{"node": testNode, "text": testText, "comment": testComment, "processing-instruction": testProcessed}

// path reads a PathExpr (section 3.3): a location path, or a primary
// expression with predicates and steps after it.
func (p *parser) path() *expr {
	t := p.peek(0)
	_, isType := nodeTypes[t.text]
	primary := t.kind == 'n' || t.kind == 's' || p.is(0, "(") || t.kind == 'w' && p.is(1, "(") && !isType
	if !primary {
		e := p.node(expr{op: opPath})
		switch {
		case p.accept("//"):
			e.args = []*expr{p.node(expr{op: opRoot})}
			e.steps = append(e.steps, step{axis: axisDescendantOrSelf, test: testNode})
			p.relative(e)
		case p.accept("/"):
			e.args = []*expr{p.node(expr{op: opRoot})}
			if p.startsStep() {
				p.relative(e)
			}
		default:
			p.relative(e)
		}
		return e
	}
	var e *expr
	switch {
	case t.kind == 'n':
		p.at++
		n, _ := strconv.ParseFloat(t.text, 64)
		e = p.node(expr{op: opNumber, number: n})
	case t.kind == 's':
		p.at++
		e = p.node(expr{op: opLiteral, text: t.text})
	case p.accept("("):
		e = p.expression()
		p.expect(")")
	default:
		p.at += 2
		e = p.node(expr{op: opCall, text: t.text})
		for p.err == nil && !p.accept(")") {
			if len(e.args) > 0 {
				p.expect(",")
			}
			e.args = append(e.args, p.expression())
		}
		if f, ok := functions[t.text]; !ok || len(e.args) < f.min || f.max >= 0 && len(e.args) > f.max {
			p.fail(errSyntax)
		}
	}
	if preds := p.predicates(); len(preds) > 0 {
		e = p.node(expr{op: opFilter, args: []*expr{e}, preds: preds})
	}
	if p.is(0, "/") || p.is(0, "//") {
		path := p.node(expr{op: opPath, args: []*expr{e}})
		if p.accept("//") {
			path.steps = append(path.steps, step{axis: axisDescendantOrSelf, test: testNode})
		} else {
			p.at++
		}
		p.relative(path)
		return path
	}
	return e
}

func (p *parser) startsStep() bool {
	return p.peek(0).kind == 'w' || p.is(0, "*") || p.is(0, "@") || p.is(0, ".") || p.is(0, "..")
}

func (p *parser) relative(e *expr) {
	for p.err == nil {
		e.steps = append(e.steps, p.step())
		if len(e.steps) > maxTerms {
			p.fail(errTooLong)
		}
		switch {
		case p.accept("//"):
			e.steps = append(e.steps, step{axis: axisDescendantOrSelf, test: testNode})
		case !p.accept("/"):
			return
		}
	}
}

func (p *parser) step() step {
	switch {
	case p.accept("."):
		return step{axis: axisSelf, test: testNode}
	case p.accept(".."):
		return step{axis: axisParent, test: testNode}
	}
	s := step{axis: axisChild}
	if p.accept("@") {
		s.axis = axisAttribute
	} else if t := p.peek(0); t.kind == 'w' && p.is(1, "::") {
		a, ok := axes[t.text]
		if !ok {
			p.fail(errSyntax)
		}
		s.axis = a
		p.at += 2
	}
	t := p.peek(0)
	switch {
	case p.accept("*"):
		s.test = testAny
	case t.kind != 'w':
		p.fail(errSyntax)
	case p.is(1, "("):
		p.at += 2
		kind, ok := nodeTypes[t.text]
		if !ok {
			p.fail(errSyntax)
		}
		s.test = kind
		if l := p.peek(0); kind == testProcessed && l.kind == 's' {
			p.at++
			s.local = l.text
		}
		p.expect(")")
	default:
		p.at++
		s.test, s.local = testName, t.text
		if prefix, local, ok := strings.Cut(t.text, ":"); ok {
			s.prefix, s.local = prefix, local
			if local == "*" {
				s.test = testSpace
			}
		}
	}
	s.preds = p.predicates()
	return s
}

func (p *parser) predicates() []*expr {
	var out []*expr
	for p.err == nil && p.accept("[") {
		out = append(out, p.expression())
		p.expect("]")
		if len(out) > maxNesting {
			p.fail(errTooLong)
		}
	}
	return out
}
