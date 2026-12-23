package mailmerge

import (
	"context"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binddata"
	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

// Limits on what one field can build, so that variables that hold one another
// cannot grow without end.
const (
	maxInstruction = 1 << 16
	maxVariable    = 1 << 16
)

type atomKind uint8

const (
	charAtom   atomKind = iota
	objectAtom          // run content kept as XML, such as a tab or a drawing
	groupAtom           // the result of a field nested in a code
	breakAtom           // the end of a paragraph
	liveAtom            // a nested field that stays a field
)

// atom is one piece of a field code, and of a field result.
type atom struct {
	kind  atomKind
	r     rune
	rPr   string
	xml   string // of an object or a live field
	text  string // of a live field
	group []atom
	pPr   string // of the paragraph a break ends
	image []byte // of a picture put in by a merge field
}

func chars(s, rPr string) []atom {
	out := make([]atom, 0, len(s))
	for _, r := range s {
		// Characters that XML cannot carry are left out of the data.
		if r == '\r' || r < 0x20 && r != '\t' && r != '\n' || r == 0xfffe || r == 0xffff {
			continue
		}
		out = append(out, atom{r: r, rPr: rPr})
	}
	return out
}

func plain(atoms []atom) string {
	var b strings.Builder
	var write func([]atom)
	write = func(atoms []atom) {
		for _, a := range atoms {
			switch a.kind {
			case charAtom:
				b.WriteRune(a.r)
			case groupAtom:
				write(a.group)
			case breakAtom:
				b.WriteByte('\n')
			case liveAtom:
				b.WriteString(a.text)
			case objectAtom:
				if a.text != "" {
					b.WriteString(a.text)
				}
			}
		}
	}
	write(atoms)
	return b.String()
}

// find returns the first atom, at any depth, that passes.
func find(atoms []atom, pass func(atom) bool) (atom, bool) {
	for _, a := range atoms {
		if pass(a) {
			return a, true
		}
		if x, ok := find(a.group, pass); ok {
			return x, true
		}
	}
	return atom{}, false
}

func isLive(a atom) bool  { return a.kind == liveAtom }
func isGroup(a atom) bool { return a.kind == groupAtom }
func isImage(a atom) bool { return a.image != nil }

// word is an argument of a field code.
type word struct {
	atoms []atom
	name  rune // of a switch such as \b, else 0
}

func isSpace(a atom) bool {
	switch a.kind {
	case breakAtom:
		return true
	case objectAtom:
		return a.text == "\t"
	case charAtom:
		return a.r == ' ' || a.r == '\t' || a.r == '\n' || a.r == 0xa0
	}
	return false
}

func isQuote(a atom) bool { return a.kind == charAtom && (a.r == '"' || a.r == '“' || a.r == '”') }

func isOperator(a atom) bool { return a.kind == charAtom && (a.r == '=' || a.r == '<' || a.r == '>') }

// words splits a field code into its arguments. In a comparison, the operator
// ends a word even with no space around it.
func words(code []atom) []word {
	var out []word
	var current []atom
	comparison := false
	end := func() {
		if current != nil {
			out = append(out, word{atoms: current})
			current = nil
		}
		if len(out) == 1 {
			switch strings.ToUpper(plain(out[0].atoms)) {
			case "IF", "NEXTIF", "SKIPIF", "COMPARE":
				comparison = true
			}
		}
	}
	for i := 0; i < len(code); i++ {
		a := code[i]
		switch {
		case isSpace(a):
			end()
		case isQuote(a) && current == nil:
			quoted := []atom{}
			for i++; i < len(code) && !isQuote(code[i]); i++ {
				if code[i].kind == charAtom && code[i].r == '\\' && i+1 < len(code) && code[i+1].kind == charAtom &&
					(code[i+1].r == '"' || code[i+1].r == '\\') {
					i++
				}
				quoted = append(quoted, code[i])
			}
			current = quoted
			end()
		case a.kind == charAtom && a.r == '\\' && current == nil && i+1 < len(code) && code[i+1].kind == charAtom:
			i++
			out = append(out, word{name: code[i].r, atoms: []atom{}})
		default:
			if comparison && current != nil && len(out) <= 2 && isOperator(a) != isOperator(current[len(current)-1]) {
				end()
			}
			current = append(current, a)
		}
	}
	end()
	return out
}

// code is a field instruction taken apart.
type code struct {
	name     string // in upper case
	args     [][]atom
	switches map[rune][]string
	broken   bool // a switch lacks its argument
}

func parseCode(atoms []atom) code {
	c := code{switches: map[rune][]string{}}
	list := words(atoms)
	if len(list) == 0 {
		return c
	}
	c.name = strings.ToUpper(plain(list[0].atoms))
	if strings.HasPrefix(c.name, "=") {
		c.name = "="
	}
	for i := 1; i < len(list); i++ {
		w := list[i]
		switch {
		case w.name == 0:
			c.args = append(c.args, w.atoms)
		case strings.ContainsRune(argumentSwitches(c.name), w.name):
			if i+1 < len(list) && list[i+1].name == 0 {
				i++
				c.switches[w.name] = append(c.switches[w.name], plain(list[i].atoms))
			} else {
				c.broken = true
			}
		default:
			c.switches[w.name] = append(c.switches[w.name], "")
		}
	}
	return c
}

// argumentSwitches are the switches of a field that take an argument.
func argumentSwitches(field string) string {
	switch field {
	case "ADDRESSBLOCK", "GREETINGLINE":
		return "cefl#@*"
	case "DATABASE":
		return "bcdflst#@*"
	}
	return "bf#@*d"
}

func (c code) last(name rune) string {
	if v := c.switches[name]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

func (c code) format() wordfield.Switches {
	return wordfield.Switches{Numeric: c.last('#'), Date: c.last('@'), General: c.switches['*']}
}

func (c code) general(name string) bool {
	return slices.ContainsFunc(c.switches['*'], func(s string) bool { return strings.EqualFold(s, name) })
}

func (c code) arg(i int) string {
	if i < len(c.args) {
		return plain(c.args[i])
	}
	return ""
}

// outcome is what a field comes to.
type outcome struct {
	keep   bool // the field stays as it is
	result []atom
	merge  bool // a merge field, for the removal of blank lines
	// blocks are paragraphs and tables that take the place of the field.
	blocks []string
}

// lookup finds the value a merge field names in the record the pass stands on.
func (m *merger) lookup(record binddata.Value, name string) (binddata.Value, bool, error) {
	for _, n := range []string{name, strings.ReplaceAll(name, " ", "_"), strings.ReplaceAll(name, "_", " ")} {
		v, ok, err := record.Field(n)
		if ok || err != nil {
			return v, ok, err
		}
	}
	v := record
	for _, part := range strings.Split(name, ".") {
		next, ok, err := v.Field(part)
		if !ok || err != nil {
			return binddata.Value{}, false, err
		}
		v = next
	}
	return v, true, nil
}

func fieldValue(v binddata.Value) wordfield.Value {
	switch v.Kind {
	case binddata.Number:
		return wordfield.Value{Text: v.Str, Number: v.Num, IsNumber: true}
	case binddata.Time:
		return wordfield.Time(v.Time)
	}
	return wordfield.Text(v.String())
}

// evaluate works out a field. It rewrites, inside a field that stays, the
// merge fields its code holds.
func (s *story) evaluate(f *field) (outcome, error) {
	m := s.m
	var atoms []atom
	type inner struct {
		f      *field
		result []atom
		at     int // the atom that stands for it
	}
	var replaced []inner
	base := f.resultRPr
	if !f.simple.IsZero() {
		atoms = chars(lines(wAttr(f.simple, "instr")), f.resultRPr)
	}
	for _, c := range f.code {
		switch {
		case c.brk:
			atoms = append(atoms, atom{kind: breakAtom, pPr: c.pPr})
		case c.field != nil:
			s.inCode++
			o, err := s.evaluate(c.field)
			s.inCode--
			if err != nil || s.pass.skipped {
				return outcome{keep: true}, err
			}
			if o.keep {
				atoms = append(atoms, liveField(c.field))
				continue
			}
			replaced = append(replaced, inner{c.field, o.result, len(atoms)})
			atoms = append(atoms, atom{kind: groupAtom, group: o.result})
		case isW(c.node, "instrText"):
			atoms = append(atoms, chars(lines(c.node.Text()), c.rPr)...)
		case isW(c.node, "tab"):
			atoms = append(atoms, atom{kind: objectAtom, rPr: c.rPr, xml: string(c.node.XML()), text: "\t"})
		default:
			atoms = append(atoms, atom{kind: objectAtom, rPr: c.rPr, xml: string(c.node.XML())})
		}
		if len(atoms) > maxInstruction {
			m.report("mailmerge.field-malformed", diag.Repaired, s.name, f.begin, "the field code is too long")
			return outcome{keep: true}, nil
		}
	}
	if !f.hasResult && !f.begin.IsZero() {
		base = rPrOf(f.begin.Parent())
	}
	c := parseCode(atoms)
	keep := func() (outcome, error) {
		for _, in := range replaced {
			if err := s.intoCode(in.f, plain(in.result), quotedAt(atoms, in.at)); err != nil {
				return outcome{}, err
			}
		}
		return outcome{keep: true}, nil
	}
	at := f.begin
	if at.IsZero() {
		at = f.simple
	}
	malformed := func(why string) {
		m.report("mailmerge.field-malformed", diag.Repaired, s.name, at, why)
	}
	// text is the result of a field that computes a value.
	text := func(v wordfield.Value) outcome {
		rPr := base
		if c.general("charformat") && len(atoms) > 0 {
			rPr = atoms[0].rPr
			if first := slices.IndexFunc(atoms, func(a atom) bool { return !isSpace(a) }); first >= 0 {
				rPr = atoms[first].rPr
			}
		}
		return outcome{result: chars(wordfield.Format(v, c.format()), rPr)}
	}
	// branch is the result of a field that gives back part of its code, with
	// the formatting it has there.
	branch := func(part []atom) outcome {
		if len(c.switches['#'])+len(c.switches['@']) > 0 || slices.ContainsFunc(c.switches['*'], func(s string) bool {
			return !strings.EqualFold(s, "mergeformat") && !strings.EqualFold(s, "charformat")
		}) {
			return text(wordfield.Text(plain(part)))
		}
		if c.general("mergeformat") && f.hasResult {
			part = reformat(part, f.resultRPr)
		}
		return outcome{result: part}
	}
	switch c.name {
	case "MERGEFIELD":
		out := outcome{merge: true}
		name := c.arg(0)
		if _, mapped := c.switches['m']; mapped {
			if column, ok := m.column(name); ok {
				if column == "" {
					return out, nil
				}
				name = column
			}
		}
		if len(c.args) == 0 || name == "" || c.broken {
			malformed("a MERGEFIELD lacks a name or the argument of a switch")
			return out, nil
		}
		record, has, err := s.pass.record()
		if err != nil || !has {
			return out, err
		}
		v, ok, err := m.lookup(record, name)
		if err != nil {
			return out, err
		}
		if !ok || v.Kind == binddata.Object || v.Kind == binddata.List {
			m.report("mailmerge.field-missing", diag.Repaired, s.name, at, "the record has no field named "+name)
			return out, nil
		}
		if v.Kind == binddata.Bytes {
			if len(v.Bytes) == 0 {
				return out, nil
			}
			a, err := s.picture(v.Bytes, 0, 0)
			if err != nil {
				return out, err
			}
			if a.image == nil {
				malformed("the field " + name + " holds bytes that are not an image")
				return out, nil
			}
			out.result = []atom{a}
		} else {
			out.result = text(fieldValue(v)).result
		}
		if len(out.result) > 0 {
			rPr := base
			if c.general("charformat") {
				rPr = out.result[0].rPr
			}
			before := chars(c.last('b'), rPr)
			out.result = append(append(before, out.result...), chars(c.last('f'), rPr)...)
		}
		return out, nil
	case "IF", "NEXTIF", "SKIPIF":
		if len(c.args) < 3 {
			malformed(c.name + " needs a comparison")
			return keep()
		}
		for _, operand := range c.args[:3] {
			if _, live := find(operand, isLive); live {
				return keep()
			}
		}
		met, ok := wordfield.Compare(c.arg(0), c.arg(1), c.arg(2))
		if !ok {
			malformed(c.name + " has no operator " + c.arg(1))
			return keep()
		}
		switch {
		case c.name == "NEXTIF" && met:
			s.pass.cursor++
		case c.name == "SKIPIF" && met:
			s.pass.skipped = true
		case c.name == "IF":
			i := 4
			if met {
				i = 3
			}
			if i < len(c.args) {
				return branch(c.args[i]), nil
			}
		}
		return outcome{}, nil
	case "NEXT":
		s.pass.cursor++
		return outcome{}, nil
	case "MERGEREC":
		if _, has, _ := s.pass.record(); !has {
			return outcome{}, nil
		}
		return text(wordfield.Number(float64(m.selected[s.pass.cursor] + 1))), nil
	case "MERGESEQ":
		// Blank where NEXT has gone past the last record, as MERGEREC is.
		if _, has, _ := s.pass.record(); !has {
			return outcome{}, nil
		}
		return text(wordfield.Number(float64(s.pass.sequence))), nil
	case "SET", "ASK":
		if len(c.args) == 0 || c.name == "SET" && len(c.args) < 2 {
			malformed(c.name + " lacks a bookmark name or a value")
			return outcome{}, nil
		}
		value := c.arg(1)
		if c.name == "ASK" {
			var ok bool
			if value, ok = m.cfg.answers[c.arg(0)]; !ok {
				value = c.last('d')
			}
		}
		if len(value) > maxVariable {
			return outcome{}, &diag.LimitError{Limit: "MaxFieldText", Max: maxVariable, Location: diag.Location{Part: s.name}}
		}
		m.variables[strings.ToLower(c.arg(0))] = value
		return outcome{}, nil
	case "REF":
		if v, ok := m.variables[strings.ToLower(c.arg(0))]; ok {
			return text(wordfield.Text(v)), nil
		}
		return keep()
	case "FILLIN":
		value, ok := m.cfg.answers[c.arg(0)]
		if !ok {
			value = c.last('d')
		}
		return text(wordfield.Text(value)), nil
	case "QUOTE":
		if len(c.args) == 0 {
			return outcome{}, nil
		}
		return branch(c.args[0]), nil
	case "INCLUDEPICTURE":
		if len(c.args) > 0 {
			if a, ok := find(c.args[0], isImage); ok {
				// The picture that stood in the result gives the size.
				cx, cy := s.extent(f)
				if cx > 0 {
					p, err := s.picture(a.image, cx, cy)
					return outcome{result: []atom{p}}, err
				}
				return outcome{result: []atom{a}}, nil
			}
		}
		return keep()
	case "=":
		if _, ok := find(atoms, isGroup); ok {
			if _, live := find(atoms, isLive); !live {
				if v, ok := formula(expression(atoms)); ok {
					return text(wordfield.Number(v)), nil
				}
			}
		}
		return keep()
	case "COMPARE":
		// ECMA-376 Part 1, 17.16.5.10: the result is 1 or 0.
		if len(c.args) < 3 {
			malformed("COMPARE needs a comparison")
			return keep()
		}
		for _, operand := range c.args[:3] {
			if _, live := find(operand, isLive); live {
				return keep()
			}
		}
		met, ok := wordfield.Compare(c.arg(0), c.arg(1), c.arg(2))
		if !ok {
			malformed("COMPARE has no operator " + c.arg(1))
			return keep()
		}
		result := 0.0
		if met {
			result = 1
		}
		return text(wordfield.Number(result)), nil
	case "ADDRESSBLOCK", "GREETINGLINE":
		if _, live := find(atoms, isLive); live || c.broken {
			if c.broken {
				malformed(c.name + " lacks the argument of a switch")
			}
			return keep()
		}
		record, has, err := s.pass.record()
		if err != nil || !has {
			return outcome{merge: true}, err
		}
		parts := &parts{m: m, record: record}
		var result string
		if c.name == "ADDRESSBLOCK" {
			result = parts.addressBlock(c)
		} else {
			result = parts.greetingLine(c)
		}
		if parts.err != nil {
			return outcome{}, parts.err
		}
		if parts.asked && !parts.found {
			m.report("mailmerge.field-missing", diag.Repaired, s.name, at, "the record has none of the parts "+c.name+" asks for")
		}
		if len(result) > maxVariable {
			return outcome{}, &diag.LimitError{Limit: "MaxFieldText", Max: maxVariable, Location: diag.Location{Part: s.name}}
		}
		out := text(wordfield.Text(result))
		out.merge = true
		return out, nil
	case "DATABASE":
		_, live := find(atoms, isLive)
		switch {
		case m.cfg.database == nil:
			m.report("mailmerge.field-unsupported", diag.Dropped, s.name, at, "DATABASE fields are left as written without WithDatabase")
			return keep()
		case c.broken:
			malformed("DATABASE lacks the argument of a switch")
			return keep()
		case live || s.inCode > 0 || !inParagraph(f):
			// A table cannot stand in a field code, a link or a content control.
			m.report("mailmerge.field-unsupported", diag.Dropped, s.name, at, "a DATABASE field that cannot become a table is left as written")
			return keep()
		}
		blocks, ok, err := s.database(f, c, base)
		if err != nil {
			return outcome{}, err
		}
		if !ok {
			m.report("mailmerge.field-unsupported", diag.Dropped, s.name, at, "the query of a DATABASE field was not answered")
			return keep()
		}
		return outcome{merge: true, blocks: blocks}, nil
	case "MERGEBARCODE", "DISPLAYBARCODE":
		m.report("mailmerge.field-unsupported", diag.Dropped, s.name, at, "no barcode is drawn for a "+c.name+" field, which stays a field")
		return keep()
	}
	return keep()
}

// formulaFunctions are the functions of a formula field that mean what the
// worksheet functions of their names do.
var formulaFunctions = []string{"ABS", "AND", "AVERAGE", "COUNT", "FALSE", "IF", "INT", "MAX", "MIN", "MOD", "NOT", "OR",
	"PRODUCT", "ROUND", "SIGN", "SUM", "TRUE"}

// formula computes the expression of a formula field that names no cell and no
// bookmark.
func formula(instruction string) (float64, bool) {
	expr := strings.TrimPrefix(strings.TrimSpace(instruction), "=")
	expr, _, _ = strings.Cut(expr, `\`)
	if len(expr) > 1024 {
		return 0, false
	}
	for _, name := range strings.FieldsFunc(expr, func(r rune) bool { return !('a' <= r|0x20 && r|0x20 <= 'z') }) {
		if !slices.Contains(formulaFunctions, strings.ToUpper(name)) {
			return 0, false
		}
	}
	parsed, err := calc.Parse(expr, calc.WithMaxDepth(32))
	if err != nil {
		return 0, false
	}
	v, err := calc.NewEvaluator(nil, calc.WithMaxSteps(10_000), calc.WithMaxArrayCells(1000)).Eval(context.Background(), parsed, calc.Cell{})
	if err != nil {
		return 0, false
	}
	f, code := calc.ToNumber(v, calc.NumberContext{})
	return f, code == 0
}

// lines turns the carriage returns that separate the lines of a switch argument
// into line feeds.
func lines(instruction string) string {
	return strings.ReplaceAll(strings.ReplaceAll(instruction, "\r\n", "\n"), "\r", "\n")
}

// expression is the code of a formula field as text, with the thousands
// separators taken out of its numbers. The commas between the arguments of a
// function stay.
func expression(atoms []atom) string {
	var b strings.Builder
	depth := 0
	for _, a := range atoms {
		if a.kind == groupAtom {
			v := plain(a.group)
			if _, ok := wordfield.ParseNumber(v); ok {
				v = strings.ReplaceAll(v, ",", "")
			}
			b.WriteString(v)
			continue
		}
		v := plain([]atom{a})
		switch v {
		case "(":
			depth++
		case ")":
			depth--
		case ",":
			if depth <= 0 {
				continue
			}
		}
		b.WriteString(v)
	}
	return b.String()
}

// quotedAt reports whether position i of a code stands inside quotes.
func quotedAt(atoms []atom, i int) bool {
	quoted := false
	for _, a := range atoms[:i] {
		if isQuote(a) {
			quoted = !quoted
		}
	}
	return quoted
}

func reformat(atoms []atom, rPr string) []atom {
	out := slices.Clone(atoms)
	for i := range out {
		out[i].rPr = rPr
		if out[i].kind == groupAtom {
			out[i].group = reformat(out[i].group, rPr)
		}
	}
	return out
}

// liveField keeps a field nested in a code as the runs it is made of.
func liveField(f *field) atom {
	a := atom{kind: liveAtom}
	if !f.simple.IsZero() {
		a.xml, a.text = string(f.simple.XML()), f.simple.Text()
		return a
	}
	var xml, text strings.Builder
	last := f.end.Parent()
	for r := f.begin.Parent(); !r.IsZero(); r = r.NextElement() {
		xml.Write(r.XML())
		for c := range r.Elements() {
			if isW(c, "t") {
				text.WriteString(c.Text())
			}
		}
		if r == last {
			break
		}
	}
	a.xml, a.text = xml.String(), text.String()
	return a
}

// extent returns the size of the picture in the result of a field, 0 if it has
// none.
func (s *story) extent(f *field) (cx, cy int64) {
	if f.begin.IsZero() {
		return 0, 0
	}
	inside := false
	var found markup.Node
	descendants(paragraphOf(f.begin), func(n markup.Node) bool {
		switch {
		case n == f.sep:
			inside = true
		case n == f.end:
			inside = false
		case inside && found.IsZero() && n.Is(nsWP, "extent"):
			found = n
		}
		return true
	})
	if found.IsZero() {
		return 0, 0
	}
	return int64Attr(found, "cx"), int64Attr(found, "cy")
}
