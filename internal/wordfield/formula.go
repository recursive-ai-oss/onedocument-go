package wordfield

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// References gives a formula the numbers it names.
type References interface {
	// Bookmark returns the number that a bookmark holds.
	Bookmark(name string) (float64, bool)
	// Cells returns the numbers of table cells: one cell such as "B2", a range
	// such as "A1" to "B3", or "ABOVE", "BELOW", "LEFT" or "RIGHT" with an empty
	// second name.
	Cells(from, to string) ([]float64, bool)
}

// Bounds on a formula, which comes from the file.
const (
	maxFormula      = 4096 // bytes
	maxFormulaDepth = 64   // parentheses and functions
	maxFormulaTerms = 10_000
)

var errFormula = errors.New("wordfield: the formula cannot be computed")

// Formula computes the expression of an = field (ECMA-376 Part 1, 17.16.3):
// numbers, the operators + - * / ^ % and the comparisons, which give 1 or 0,
// the functions of 17.16.3.4, bookmarks and table cells.
func Formula(expr string, refs References) (float64, error) {
	if len(expr) > maxFormula {
		return 0, errFormula
	}
	p := &formula{s: expr, refs: refs}
	v := p.compare()
	if p.space(); p.bad || p.i < len(p.s) || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errFormula
	}
	return v, nil
}

type formula struct {
	s            string
	i            int
	refs         References
	bad          bool
	depth, terms int
}

func (p *formula) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}

// take consumes the operator if it comes next.
func (p *formula) take(op string) bool {
	p.space()
	if strings.HasPrefix(p.s[p.i:], op) {
		p.i += len(op)
		return true
	}
	return false
}

func (p *formula) fail() float64 {
	p.bad, p.i = true, len(p.s)
	return 0
}

func truth(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (p *formula) compare() float64 {
	v := p.sum()
	for _, op := range []string{"<>", "<=", ">=", "=", "<", ">"} {
		if !p.take(op) {
			continue
		}
		w := p.sum()
		switch op {
		case "<>":
			return truth(v != w)
		case "<=":
			return truth(v <= w)
		case ">=":
			return truth(v >= w)
		case "=":
			return truth(v == w)
		case "<":
			return truth(v < w)
		}
		return truth(v > w)
	}
	return v
}

func (p *formula) sum() float64 {
	v := p.product()
	for {
		switch {
		case p.take("+"):
			v += p.product()
		case p.take("-"):
			v -= p.product()
		default:
			return v
		}
	}
}

func (p *formula) product() float64 {
	v := p.power()
	for {
		switch {
		case p.take("*"):
			v *= p.power()
		case p.take("/"):
			w := p.power()
			if w == 0 {
				return p.fail()
			}
			v /= w
		default:
			return v
		}
	}
}

func (p *formula) power() float64 {
	v := p.unary()
	for p.take("^") {
		v = math.Pow(v, p.unary())
	}
	return v
}

func (p *formula) unary() float64 {
	sign := 1.0
	for {
		if p.take("-") {
			sign = -sign
		} else if !p.take("+") {
			break
		}
	}
	v := p.primary()
	for p.take("%") {
		v /= 100
	}
	return sign * v
}

// word reads letters, digits and underscores.
func (p *formula) word() string {
	p.space()
	from := p.i
	for p.i < len(p.s) {
		if c := p.s[p.i]; c == '_' || '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z' || c >= 0x80 {
			p.i++
			continue
		}
		break
	}
	return p.s[from:p.i]
}

func isCell(s string) bool {
	letters := 0
	for letters < len(s) && 'a' <= s[letters]|0x20 && s[letters]|0x20 <= 'z' {
		letters++
	}
	if letters == 0 || letters > 2 || letters == len(s) || len(s)-letters > 5 {
		return false
	}
	_, err := strconv.Atoi(s[letters:])
	return err == nil
}

func (p *formula) primary() float64 {
	if p.terms++; p.terms > maxFormulaTerms {
		return p.fail()
	}
	if p.take("(") {
		if p.depth++; p.depth > maxFormulaDepth {
			return p.fail()
		}
		v := p.compare()
		p.depth--
		if !p.take(")") {
			return p.fail()
		}
		return v
	}
	p.space()
	if p.i < len(p.s) && (p.s[p.i] == '.' || '0' <= p.s[p.i] && p.s[p.i] <= '9') {
		from := p.i
		for p.i < len(p.s) && (p.s[p.i] == '.' || '0' <= p.s[p.i] && p.s[p.i] <= '9') {
			p.i++
		}
		v, err := strconv.ParseFloat(p.s[from:p.i], 64)
		if err != nil {
			return p.fail()
		}
		return v
	}
	name := p.word()
	if name == "" {
		return p.fail()
	}
	if p.take("(") {
		return p.call(strings.ToUpper(name))
	}
	switch strings.ToUpper(name) {
	case "TRUE":
		return 1
	case "FALSE":
		return 0
	}
	if p.refs != nil {
		if isCell(name) {
			if v, ok := p.refs.Cells(name, ""); ok && len(v) == 1 {
				return v[0]
			}
		}
		if v, ok := p.refs.Bookmark(name); ok {
			return v
		}
	}
	return p.fail()
}

// list reads the arguments of a function up to its closing parenthesis; a range
// of cells gives all its numbers.
func (p *formula) list() []float64 {
	var out []float64
	if p.take(")") {
		return out
	}
	for {
		start := p.i
		name := p.word()
		upper := strings.ToUpper(name)
		direction := upper == "ABOVE" || upper == "BELOW" || upper == "LEFT" || upper == "RIGHT"
		isRange := false
		var to string
		if isCell(name) && p.take(":") {
			to, isRange = p.word(), true
		}
		switch {
		case direction || isRange:
			if p.refs == nil {
				p.fail()
				return nil
			}
			from := name
			if direction {
				from = upper
			}
			v, ok := p.refs.Cells(from, to)
			if !ok || len(out)+len(v) > maxFormulaTerms {
				p.fail()
				return nil
			}
			out = append(out, v...)
		default:
			p.i = start
			out = append(out, p.compare())
		}
		if p.take(")") {
			return out
		}
		if !p.take(",") && !p.take(";") || p.bad || len(out) >= maxFormulaTerms {
			p.fail()
			return nil
		}
	}
}

func (p *formula) call(name string) float64 {
	if p.depth++; p.depth > maxFormulaDepth {
		return p.fail()
	}
	defer func() { p.depth-- }()
	if name == "DEFINED" {
		// 1 if the argument can be computed.
		bad := p.bad
		from, open := p.i, 1
		for ; p.i < len(p.s) && open > 0; p.i++ {
			switch p.s[p.i] {
			case '(':
				open++
			case ')':
				open--
			}
		}
		if open > 0 {
			return p.fail()
		}
		inner := &formula{s: p.s[from : p.i-1], refs: p.refs, depth: p.depth, terms: p.terms}
		inner.compare()
		inner.space()
		p.bad, p.terms = bad, inner.terms
		return truth(!inner.bad && inner.i == len(inner.s))
	}
	args := p.list()
	if p.bad {
		return 0
	}
	want := map[string]int{"ABS": 1, "INT": 1, "SIGN": 1, "NOT": 1, "MOD": 2, "ROUND": 2, "AND": 2, "OR": 2, "IF": 3, "TRUE": 0, "FALSE": 0}
	if n, fixed := want[name]; fixed && len(args) != n {
		return p.fail()
	}
	switch name {
	case "TRUE":
		return 1
	case "FALSE":
		return 0
	case "ABS":
		return math.Abs(args[0])
	case "INT":
		return math.Trunc(args[0])
	case "SIGN":
		return truth(args[0] > 0) - truth(args[0] < 0)
	case "NOT":
		return truth(args[0] == 0)
	case "AND":
		return truth(args[0] != 0 && args[1] != 0)
	case "OR":
		return truth(args[0] != 0 || args[1] != 0)
	case "IF":
		if args[0] != 0 {
			return args[1]
		}
		return args[2]
	case "MOD":
		if args[1] == 0 {
			return p.fail()
		}
		return math.Mod(args[0], args[1])
	case "ROUND":
		scale := math.Pow(10, math.Trunc(max(-15, min(args[1], 15))))
		return math.Round(args[0]*scale) / scale
	case "COUNT":
		return float64(len(args))
	case "SUM", "AVERAGE", "PRODUCT", "MIN", "MAX":
		if len(args) == 0 {
			return 0
		}
		v := args[0]
		for _, a := range args[1:] {
			switch name {
			case "PRODUCT":
				v *= a
			case "MIN":
				v = min(v, a)
			case "MAX":
				v = max(v, a)
			default:
				v += a
			}
		}
		if name == "AVERAGE" {
			v /= float64(len(args))
		}
		return v
	}
	return p.fail()
}
