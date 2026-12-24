package calc

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// FormatOption changes how a formula is written.
type FormatOption interface{ applyFormat(*formatConfig) }

type formatConfig struct {
	r1c1   bool
	origin Cell
	stored bool
	asRead bool
	of     bool
	sep    Separators
}

type formatOption func(*formatConfig)

func (o formatOption) applyFormat(c *formatConfig) { o(c) }

// Stored writes the form files hold rather than the form a user reads:
// newer functions get their prefix (_xlfn.), the names bound by LET and
// LAMBDA are written _xlpm.name, @ and # are written as SINGLE and
// ANCHORARRAY, and @ in a structured reference as [#This Row].
func Stored() FormatOption { return formatOption(func(c *formatConfig) { c.stored = true }) }

// AsRead keeps the text's own spelling: a formula as [Parse] returned it,
// asked for in the notation it was read in, prints what was read, without the
// '=' and the space around it. A tree built or changed since, as by
// [Formula.Shift] or [Formula.Adjust], and another notation are written as
// without this option. A formula read in the template dialect has no spelling
// kept.
func AsRead() FormatOption { return formatOption(func(c *formatConfig) { c.asRead = true }) }

// Format writes the formula without a leading '='. The default is the form a
// user reads, in A1 notation; see [Stored] and [R1C1]. Spaces and the
// spelling of numbers and names are normalised unless [AsRead] is given,
// parentheses are kept, and the result parses back to an equivalent formula.
func (f *Formula) Format(opts ...FormatOption) string {
	p := printer{cfg: formatConfig{sep: enSeparators}}
	for _, o := range opts {
		o.applyFormat(&p.cfg)
	}
	text, ok := f.asRead(p.cfg)
	if !ok {
		p.print(f.Root, 0)
		text = p.b.String()
	}
	if f.Array {
		return "{=" + text + "}"
	}
	return text
}

// asRead returns the text f was parsed from when it also is f in the form cfg
// asks for.
func (f *Formula) asRead(cfg formatConfig) (string, bool) {
	s := f.read
	if !cfg.asRead || s == nil || s.root != f.Root || s.r1c1 != cfg.r1c1 || s.r1c1 && s.origin != cfg.origin || s.sep != cfg.sep {
		return "", false
	}
	if cfg.stored == s.stored {
		return s.text, true
	}
	if !cfg.stored {
		return "", false
	}
	// Text without prefixes serves as the stored form when none are needed.
	stored, shown := printer{cfg: cfg}, printer{cfg: cfg}
	shown.cfg.stored = false
	stored.print(f.Root, 0)
	shown.print(f.Root, 0)
	return s.text, stored.b.String() == shown.b.String()
}

// String is Format without options.
func (f *Formula) String() string { return f.Format() }

type printer struct {
	b     strings.Builder
	cfg   formatConfig
	bound []string // names in scope of the enclosing LET and LAMBDA
	eta   bool     // the node printed stands where a function is taken
}

// Binding strengths, loosest first.
const (
	precUnion = iota
	precCompare
	precConcat
	precAdd
	precMul
	precPow
	precPercent
	precPrefix
	precIntersect
	precRange
	precPrimary
)

func binaryPrec(op Op) int {
	switch op {
	case OpUnion:
		return precUnion
	case OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
		return precCompare
	case OpConcat:
		return precConcat
	case OpAdd, OpSub:
		return precAdd
	case OpMul, OpDiv:
		return precMul
	case OpPow:
		return precPow
	case OpIntersect:
		return precIntersect
	}
	return precRange
}

// print writes n, in parentheses when it binds more loosely than min.
func (p *printer) print(n Node, min int) {
	prec := precPrimary
	switch n := n.(type) {
	case *BinaryNode:
		prec = binaryPrec(n.Op)
	case *UnaryNode:
		switch {
		case n.Op == OpPercent:
			prec = precPercent
		case n.Op == OpSpill || (n.Op == OpImplicit && p.cfg.stored):
			prec = precPrimary
		default:
			prec = precPrefix
		}
	}
	if prec < min {
		p.b.WriteByte('(')
		defer p.b.WriteByte(')')
	}
	switch n := n.(type) {
	case *NumberLit:
		p.number(n.Value)
	case *TextLit:
		p.b.WriteByte('"')
		p.b.WriteString(strings.ReplaceAll(n.Value, `"`, `""`))
		p.b.WriteByte('"')
	case *BoolLit:
		if n.Value {
			p.b.WriteString("TRUE")
		} else {
			p.b.WriteString("FALSE")
		}
		if p.cfg.of {
			p.b.WriteString("()")
		}
	case *ErrorLit:
		p.sheet(n.Sheet)
		p.b.WriteString(n.Code.String())
		if n.Cells != nil {
			p.print(n.Cells, precPrimary)
		}
	case *ArrayLit:
		p.b.WriteByte('{')
		for i, e := range n.Elems {
			if i > 0 {
				if i%max(n.Columns, 1) == 0 {
					p.b.WriteByte(p.cfg.sep.Row)
				} else {
					p.b.WriteByte(p.cfg.sep.Column)
				}
			}
			p.print(e, 0)
		}
		p.b.WriteByte('}')
	case *MissingNode:
	case *RefNode:
		p.ref(n)
	case *NameNode:
		p.name(n)
	case *TableNode:
		p.table(n)
	case *PathNode:
		p.b.WriteString(strings.Join(n.Parts, "."))
	case *ParenNode:
		p.b.WriteByte('(')
		p.print(n.X, precUnion)
		p.b.WriteByte(')')
	case *UnaryNode:
		p.unary(n)
	case *BinaryNode:
		p.print(n.X, prec)
		switch {
		case p.cfg.of && n.Op == OpUnion:
			p.b.WriteByte('~')
		case p.cfg.of && n.Op == OpIntersect:
			p.b.WriteByte('!')
		case n.Op == OpUnion:
			p.b.WriteByte(p.cfg.sep.List)
		default:
			p.b.WriteString(n.Op.String())
		}
		split := p.b.Len()
		p.print(n.Y, prec+1)
		if n.Op == OpRange && !p.cfg.of && p.readsAsOne(n.X, split-1) {
			text := p.b.String()
			p.b.Reset()
			p.b.WriteString(text[:split-1] + " " + text[split-1:])
		}
	case *CallNode:
		p.call(n)
	case *InvokeNode:
		switch n.Fn.(type) {
		case *CallNode, *InvokeNode, *ParenNode:
			p.print(n.Fn, precPrimary)
		default:
			p.b.WriteByte('(')
			p.print(n.Fn, precUnion)
			p.b.WriteByte(')')
		}
		p.args("", n.Args)
	}
}

// readsAsOne reports whether the range operator written at colon, after the
// operand x, would be read with the text around it as one token: the names A
// and a joined by "A:a" are column A, and "A1:x!B2" is a reference to two
// sheets. A space before the operator keeps the two operands apart
// ([MS-XLSX] 2.2.2: white space may stand around the range operator, but not
// inside a reference).
func (p *printer) readsAsOne(x Node, colon int) bool {
	for {
		if b, ok := x.(*BinaryNode); ok {
			x = b.Y
		} else if u, ok := x.(*UnaryNode); ok && (u.Op == OpNegate || u.Op == OpPlus || u.Op == OpImplicit) {
			x = u.X
		} else {
			break
		}
	}
	// Only these end in text that a ':' can continue.
	sheetless := true
	switch x := x.(type) {
	case *NameNode:
		sheetless = x.Sheet.IsZero()
	case *RefNode:
		if x.Shape != RefCell {
			return false
		}
		sheetless = x.Sheet.IsZero()
	case *NumberLit, *BoolLit, *PathNode:
	default:
		return false
	}
	text := p.b.String()
	start := colon
	for start > 0 && (isNameByte(text[start-1]) || text[start-1] == '$') {
		start--
	}
	q := parser{s: text[start:], cfg: parseConfig{r1c1: p.cfg.r1c1, origin: p.cfg.origin, sep: p.cfg.sep}}
	if sheetless {
		if _, _, ok := q.sheetNames(0); ok {
			return true
		}
	}
	_, ok := q.reference(SheetSpec{}, 0)
	return ok && q.i > colon-start
}

func (p *printer) unary(n *UnaryNode) {
	switch n.Op {
	case OpPercent:
		p.print(n.X, precPercent)
		p.b.WriteByte('%')
	case OpSpill:
		if p.cfg.of {
			p.b.WriteString("COM.MICROSOFT.ANCHORARRAY(")
		} else if !p.cfg.stored {
			if spillable(n.X) {
				p.print(n.X, precPrimary)
				p.b.WriteByte('#')
				return
			}
			p.b.WriteString("ANCHORARRAY(")
		} else {
			p.b.WriteString("_xlfn.ANCHORARRAY(")
		}
		p.print(n.X, precCompare)
		p.b.WriteByte(')')
	case OpImplicit:
		if p.cfg.stored || p.cfg.of {
			if p.cfg.of {
				p.b.WriteString("COM.MICROSOFT.SINGLE(")
			} else {
				p.b.WriteString("_xlfn.SINGLE(")
			}
			p.print(n.X, precCompare)
			p.b.WriteByte(')')
			return
		}
		p.b.WriteByte('@')
		p.print(n.X, precPrefix)
	default:
		p.b.WriteString(n.Op.String())
		p.print(n.X, precPrefix)
	}
}

func (p *printer) args(function string, args []Node) {
	outer := p.eta
	defer func() { p.eta = outer }()
	p.b.WriteByte('(')
	for i, a := range args {
		if i > 0 {
			p.b.WriteByte(p.cfg.sep.List)
		}
		p.eta = takesFunction(function, i, len(args), outer)
		switch a.(type) {
		case *NameNode, *CallNode:
		default:
			p.eta = false
		}
		p.print(a, precCompare)
	}
	p.b.WriteByte(')')
}

func (p *printer) call(n *CallNode) {
	upper := strings.ToUpper(n.Name)
	name := n.Name
	known := isExcelName(upper) || builtins[upper] != nil
	if known {
		name = upper
	}
	if p.cfg.of {
		if known {
			name = openFormulaName(upper)
		} else {
			p.b.WriteString(n.Prefix)
		}
	} else if p.cfg.stored {
		switch prefix := StoragePrefix(upper); {
		case p.isBound(n.Name):
			p.b.WriteString("_xlpm.")
		case prefix != "":
			p.b.WriteString(prefix)
		case !known:
			p.b.WriteString(n.Prefix)
		}
	} else if !known {
		// Keep the prefix of a function this package has never heard of, so
		// that it is not taken for a user's own.
		p.b.WriteString(n.Prefix)
	}
	p.b.WriteString(name)

	mark := len(p.bound)
	scoped := upper == "LET" || upper == "LAMBDA"
	if !scoped {
		p.args(upper, n.Args)
		return
	}
	p.eta = false
	p.b.WriteByte('(')
	for i, a := range n.Args {
		if i > 0 {
			p.b.WriteByte(p.cfg.sep.List)
		}
		// LET: name, value, ..., result. LAMBDA: parameters, then the body.
		declares := i < len(n.Args)-1 && (upper == "LAMBDA" || i%2 == 0)
		if name, ok := a.(*NameNode); ok && declares {
			if upper == "LAMBDA" {
				p.bound = append(p.bound, name.Name)
				p.name(name)
				continue
			}
			if p.cfg.stored {
				p.b.WriteString("_xlpm.")
			}
			p.b.WriteString(name.Name)
			continue
		}
		if upper == "LET" && i%2 == 1 && i < len(n.Args)-1 {
			// A function is meant where the name it is bound to is called.
			if name, ok := n.Args[i-1].(*NameNode); ok {
				p.eta = called(n.Args[i+1:], name.Name)
			}
		}
		p.print(a, precCompare)
		p.eta = false
		// A LET name is visible after its value.
		if upper == "LET" && i%2 == 1 && i > 0 {
			if name, ok := n.Args[i-1].(*NameNode); ok {
				p.bound = append(p.bound, name.Name)
			}
		}
	}
	p.b.WriteByte(')')
	p.bound = p.bound[:mark]
}

func (p *printer) isBound(name string) bool {
	return slices.ContainsFunc(p.bound, func(s string) bool { return strings.EqualFold(s, name) })
}

func (p *printer) name(n *NameNode) {
	p.sheet(n.Sheet)
	bound := n.Sheet.IsZero() && p.isBound(n.Name)
	switch {
	case n.Optional && p.cfg.stored:
		p.b.WriteString("_xlop.")
	case n.Optional:
		p.b.WriteString("[" + n.Name + "]")
		return
	case bound && p.cfg.stored:
		p.b.WriteString("_xlpm.")
	case p.eta && p.cfg.stored && !bound && n.Sheet.IsZero() && isExcelName(strings.ToUpper(n.Name)):
		// A function passed by name, as in BYROW(A1:B2,SUM).
		p.b.WriteString("_xleta." + strings.ToUpper(n.Name))
		return
	}
	p.b.WriteString(n.Name)
}

// number writes a number the way Excel writes one in a formula: out in full,
// except when that takes more than 19 decimals or reaches 1E+21. The digits
// are the fewest that give the same number back, which is at most 15 for
// anything Excel wrote and may be 17 for another program's file.
// number writes a number the way Excel writes one in a formula: out in full,
// except when that takes more than 19 decimals or reaches 1E+21. The digits
// are the fewest that give the same number back, which is at most 15 for
// anything Excel wrote and may be 17 for another program's file.
func (p *printer) number(v float64) {
	var buf [32]byte
	sci := string(strconv.AppendFloat(buf[:0], v, 'E', -1, 64))
	mantissa, exponent, _ := strings.Cut(sci, "E")
	exp, _ := strconv.Atoi(exponent)
	digits := len(strings.TrimPrefix(mantissa, "-"))
	if digits > 1 {
		digits-- // the decimal point
	}
	text := sci
	if v == 0 || exp < 21 && digits-1-exp <= 19 {
		text = strconv.FormatFloat(v, 'f', -1, 64)
	}
	if d := p.cfg.sep.Decimal; d != '.' {
		text = strings.Replace(text, ".", string(rune(d)), 1)
	}
	p.b.WriteString(text)
}

// needsQuotes reports whether a sheet or workbook name must be written in
// apostrophes.
func needsQuotes(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if !(r == '_' || r == '.' && i > 0 || unicode.IsLetter(r) || unicode.IsDigit(r) && i > 0) {
			return true
		}
	}
	if strings.EqualFold(name, "TRUE") || strings.EqualFold(name, "FALSE") {
		return true
	}
	// A name that reads as a reference, such as A1, R1C1 or R.
	for _, r1c1 := range [...]bool{false, true} {
		q := parser{s: name, cfg: parseConfig{r1c1: r1c1, origin: Cell{Row: 1, Column: 1}}}
		var end int
		var ok bool
		var shape RefShape
		if r1c1 {
			_, shape, end, ok = q.scanR1C1(0)
		} else {
			_, shape, end, ok = q.scanA1(0)
		}
		if ok && end == len(name) && (r1c1 || shape == RefCell) {
			return true
		}
	}
	return false
}

func (p *printer) sheet(s SheetSpec) {
	if s.IsZero() || p.cfg.of {
		return
	}
	quote := s.Path != "" || needsQuotes(s.First) || needsQuotes(s.Last) || strings.ContainsAny(s.Book, " '!()+-,;=&")
	var b strings.Builder
	b.WriteString(s.Path)
	if s.Book != "" {
		b.WriteString("[" + s.Book + "]")
	}
	b.WriteString(s.First)
	if s.Last != "" {
		b.WriteString(":" + s.Last)
	}
	if quote {
		p.b.WriteByte('\'')
		p.b.WriteString(strings.ReplaceAll(b.String(), "'", "''"))
		p.b.WriteByte('\'')
	} else {
		p.b.WriteString(b.String())
	}
	p.b.WriteByte('!')
}

var trimText = [...]string{":", ".:", ":.", ".:."}

func (p *printer) ref(n *RefNode) {
	if p.cfg.of {
		p.openFormulaRef(n)
		return
	}
	p.sheet(n.Sheet)
	p.corner(n.Shape, n.From)
	sep := trimText[n.Trim&3]
	switch {
	case n.Shape == RefCell:
	case n.Shape == RefArea, !p.cfg.r1c1, n.From != n.To, n.Trim != TrimNone:
		// A1 notation always writes both ends of rows and columns; R1C1
		// writes a single row or column once.
		p.b.WriteString(sep)
		p.corner(n.Shape, n.To)
	}
}

func (p *printer) corner(shape RefShape, c CellRef) {
	hasRow, hasCol := shape != RefColumns, shape != RefRows
	if p.cfg.r1c1 {
		part := func(letter byte, v, origin int, abs bool) {
			p.b.WriteByte(letter)
			switch {
			case abs:
				p.b.WriteString(strconv.Itoa(v))
			case v != origin:
				p.b.WriteString("[" + strconv.Itoa(v-origin) + "]")
			}
		}
		if hasRow {
			part('R', c.Row, p.cfg.origin.Row, c.AbsRow)
		}
		if hasCol {
			part('C', c.Column, p.cfg.origin.Column, c.AbsColumn)
		}
		return
	}
	if hasCol {
		if c.AbsColumn {
			p.b.WriteByte('$')
		}
		p.b.WriteString(ColumnName(c.Column))
	}
	if hasRow {
		if c.AbsRow {
			p.b.WriteByte('$')
		}
		p.b.WriteString(strconv.Itoa(c.Row))
	}
}

// ColumnName returns the letters of a column: 1 is "A", 27 is "AA". It
// returns "" for numbers below 1.
func ColumnName(col int) string {
	var b [8]byte
	i := len(b)
	for col > 0 && i > 0 {
		col--
		i--
		b[i] = byte('A' + col%26)
		col /= 26
	}
	return string(b[i:])
}

func escapeColumn(s string) string {
	if !strings.ContainsAny(s, "[]#'") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("[]#'", r) {
			b.WriteByte('\'')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// plainColumn reports whether a column name can follow '@' or stand alone
// without its own brackets.
func plainColumn(s string) bool {
	for _, r := range s {
		if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func (p *printer) table(n *TableNode) {
	p.sheet(n.Sheet)
	p.b.WriteString(n.Table)
	items := n.Items
	column := func(s string) { p.b.WriteString("[" + escapeColumn(s) + "]") }
	columns := func() {
		column(n.First)
		if n.Last != "" {
			p.b.WriteByte(':')
			column(n.Last)
		}
	}
	p.b.WriteByte('[')
	defer p.b.WriteByte(']')
	if items == TableThisRow && !p.cfg.stored {
		p.b.WriteByte('@')
		switch {
		case n.First == "":
		case n.Last == "" && plainColumn(n.First):
			p.b.WriteString(n.First)
		default:
			columns()
		}
		return
	}
	var names []string
	for _, it := range tableItemNames {
		if items&it.item != 0 {
			names = append(names, it.text)
		}
	}
	switch {
	case len(names) == 0 && n.Last == "":
		p.b.WriteString(escapeColumn(n.First))
	case len(names) == 1 && n.First == "":
		p.b.WriteString(names[0])
	default:
		for i, name := range names {
			if i > 0 {
				p.b.WriteByte(p.cfg.sep.List)
			}
			p.b.WriteString("[" + name + "]")
		}
		if n.First != "" {
			if len(names) > 0 {
				p.b.WriteByte(p.cfg.sep.List)
			}
			columns()
		}
	}
}

// takesFunction reports whether argument i of a call is one that takes a
// function. HSTACK and VSTACK pass that on, as GROUPBY's list of functions.
func takesFunction(function string, i, args int, outer bool) bool {
	switch function {
	case "BYROW", "BYCOL":
		return i == 1
	case "MAP":
		return i == args-1
	case "REDUCE", "SCAN", "MAKEARRAY", "GROUPBY":
		return i == 2
	case "PIVOTBY":
		return i == 3
	case "HSTACK", "VSTACK":
		return outer
	}
	return false
}

// called reports whether one of the expressions calls name.
func called(nodes []Node, name string) bool {
	found := false
	for _, n := range nodes {
		Walk(n, func(n Node) bool {
			if c, ok := n.(*CallNode); ok && strings.EqualFold(c.Name, name) {
				found = true
			}
			return !found
		})
	}
	return found
}
