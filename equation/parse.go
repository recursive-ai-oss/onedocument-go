package equation

import (
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// maxSource bounds a linear form that is read.
const maxSource = 1 << 15

// maxBuilt bounds the markup one object may come to, and maxElementDepth how
// deep its elements nest: two for each object and a few for a run.
const (
	maxBuilt        = 1 << 23
	maxElementDepth = 2*MaxDepth + 8
)

type partKind uint8

const (
	partText partKind = iota
	partObject
	partGroup
)

// part is a piece of a parsed linear form: characters of a run, an object, or
// a bracketed group whose meaning depends on where it stands.
type part struct {
	kind   partKind
	text   string
	plain  bool // an upright run, as a function name is
	normal bool // text that is not mathematics

	name, body string // of an object

	open, close string // of a group; "" draws nothing
	invisible   bool
	args        [][]part
}

type parser struct {
	src   []rune
	at    int
	depth int
	p     prefixes
	deep  bool
}

// build reads a linear form and returns the elements it describes.
func build(s string, p prefixes) ([]string, error) {
	if len(s) > maxSource {
		return nil, &diag.LimitError{Limit: "math linear form bytes", Max: maxSource}
	}
	ps := &parser{src: []rune(clean(s)), p: p}
	var parts []part
	for ps.at < len(ps.src) {
		parts = append(parts, ps.sequence("")...)
		if ps.at < len(ps.src) {
			// A closer or separator without an opener is an ordinary character.
			parts = append(parts, part{text: string(ps.src[ps.at])})
			ps.at++
		}
	}
	if ps.deep {
		return nil, &diag.LimitError{Limit: "math nesting depth", Max: MaxDepth}
	}
	out := ps.elements(parts, p.decl)
	// Chains such as a/b/c nest without brackets, so the result is measured too.
	for _, x := range out {
		if ps.deep || elementDepth(x) > maxElementDepth {
			return nil, &diag.LimitError{Limit: "math nesting depth", Max: MaxDepth}
		}
	}
	return out, nil
}

// elementDepth is how deep the elements of markup written here nest.
func elementDepth(s string) int {
	depth, deepest := 0, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '<' && i+1 < len(s) && s[i+1] == '/':
			depth--
		case s[i] == '<':
			depth++
			deepest = max(deepest, depth)
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '>':
			// Text and values have their ">" escaped.
			depth--
		}
	}
	return deepest
}

func (ps *parser) el(name, body string) string {
	if len(body) > maxBuilt {
		ps.deep, ps.at = true, len(ps.src)
		return ""
	}
	return "<" + ps.p.m + ":" + name + ">" + body + "</" + ps.p.m + ":" + name + ">"
}

func (ps *parser) prop(name, value string) string {
	return "<" + ps.p.m + ":" + name + " " + ps.p.m + `:val="` + markup.Escape(value) + `"/>`
}

func (ps *parser) run(t part, decl string) string {
	m, w := ps.p.m, ps.p.w
	math := ""
	if t.normal {
		math = "<" + m + ":nor/>"
	} else if t.plain {
		math = ps.prop("sty", "p")
	}
	if math != "" {
		math = ps.el("rPr", math)
	}
	font := "<" + w + ":rPr><" + w + ":rFonts " + w + `:ascii="Cambria Math" ` + w + `:hAnsi="Cambria Math"/></` + w + ":rPr>"
	return "<" + m + ":r" + decl + ">" + math + font + textElement(ps.p, "", t.text) + "</" + m + ":r>"
}

// elements writes parts, joining the characters that go in one run.
func (ps *parser) elements(parts []part, decl string) []string {
	var out []string
	var text strings.Builder
	var pending part
	flush := func() {
		if text.Len() > 0 {
			pending.text = text.String()
			out = append(out, ps.run(pending, decl))
			text.Reset()
		}
	}
	for _, t := range parts {
		switch t.kind {
		case partText:
			if t.plain != pending.plain || t.normal != pending.normal {
				flush()
			}
			pending = t
			text.WriteString(t.text)
		case partObject:
			flush()
			out = append(out, "<"+ps.p.m+":"+t.name+decl+">"+t.body+"</"+ps.p.m+":"+t.name+">")
		case partGroup:
			flush()
			if t.invisible {
				for _, a := range t.args {
					out = append(out, ps.elements(a, decl)...)
				}
				continue
			}
			obj := ps.delimiter(t)
			out = append(out, "<"+ps.p.m+":"+obj.name+decl+">"+obj.body+"</"+ps.p.m+":"+obj.name+">")
		}
	}
	flush()
	return out
}

func (ps *parser) arg(name string, parts []part) string {
	return ps.el(name, strings.Join(ps.elements(parts, ""), ""))
}

func (ps *parser) delimiter(g part) part {
	pr := ""
	if g.open != "(" {
		pr += ps.prop("begChr", g.open)
	}
	if g.close != ")" {
		pr += ps.prop("endChr", g.close)
	}
	if pr != "" {
		pr = ps.el("dPr", pr)
	}
	for _, a := range g.args {
		pr += ps.arg("e", a)
	}
	return part{kind: partObject, name: "d", body: pr}
}

// strip takes off the parentheses that only group an operand.
func strip(parts []part) []part {
	if len(parts) == 1 && parts[0].kind == partGroup && len(parts[0].args) == 1 {
		if g := parts[0]; g.invisible || g.open == "(" && g.close == ")" {
			return g.args[0]
		}
	}
	return parts
}

func (ps *parser) peek() rune {
	if ps.at < len(ps.src) {
		return ps.src[ps.at]
	}
	return 0
}

func (ps *parser) accept(r rune) bool {
	if ps.peek() == r {
		ps.at++
		return true
	}
	return false
}

func (ps *parser) spaces() {
	for ps.peek() == ' ' {
		ps.at++
	}
}

// enter counts one level of nesting; past the limit the rest of the source is
// dropped.
func (ps *parser) enter() bool {
	if ps.depth >= MaxDepth {
		ps.deep = true
		ps.at = len(ps.src)
		return false
	}
	ps.depth++
	return true
}

// sequence reads terms up to one of the closers or the end.
func (ps *parser) sequence(closers string) []part {
	var out []part
	for {
		ps.spaces()
		r := ps.peek()
		if r == 0 || strings.ContainsRune(closers, r) {
			return out
		}
		out = append(out, ps.fraction()...)
	}
}

var fractionTypes = map[rune]string{'/': "", '∕': "lin", '⁄': "skw", '¦': "noBar"}

func (ps *parser) fraction() []part {
	left := ps.scripted()
	for n := 0; ; n++ {
		kind, ok := fractionTypes[ps.peek()]
		if !ok {
			return left
		}
		if n >= MaxDepth {
			ps.deep, ps.at = true, len(ps.src)
			return left
		}
		ps.at++
		ps.spaces()
		right := ps.scripted()
		pr := ""
		if kind != "" {
			pr = ps.el("fPr", ps.prop("type", kind))
		}
		left = []part{{kind: partObject, name: "f", body: pr + ps.arg("num", strip(left)) + ps.arg("den", strip(right))}}
	}
}

// operand reads what follows a script mark: one thing, with a sign, and with
// further scripts of the same mark, which group to the right.
func (ps *parser) operand(mark rune) []part {
	if !ps.enter() {
		return nil
	}
	defer func() { ps.depth-- }()
	ps.spaces()
	var sign []part
	if r := ps.peek(); r == '-' || r == '−' || r == '+' {
		ps.at++
		sign = []part{{text: string(r)}}
	}
	base := ps.primary()
	if mark != 0 && ps.accept(mark) {
		base = ps.script(mark, base, ps.operand(mark))
	}
	return append(sign, strip(base)...)
}

func (ps *parser) script(mark rune, base, s []part) []part {
	name, arg := "sSup", "sup"
	if mark == '_' {
		name, arg = "sSub", "sub"
	}
	return []part{{kind: partObject, name: name, body: ps.arg("e", base) + ps.arg(arg, s)}}
}

func (ps *parser) scripted() []part {
	base := ps.primary()
	for n := 0; n < MaxDepth; n++ {
		switch r := ps.peek(); {
		case r == '_' || r == '^':
			ps.at++
			first := ps.operand(r)
			other := '^'
			if r == '^' {
				other = '_'
			}
			if !ps.accept(other) {
				base = ps.script(r, base, first)
				continue
			}
			sub, sup := first, ps.operand(other)
			if r == '^' {
				sub, sup = sup, sub
			}
			base = []part{{kind: partObject, name: "sSubSup", body: ps.arg("e", invisible(base)) + ps.arg("sub", sub) + ps.arg("sup", sup)}}
		case r == '┬' || r == '┴':
			ps.at++
			name := "limLow"
			if r == '┴' {
				name = "limUpp"
			}
			base = []part{{kind: partObject, name: name, body: ps.arg("e", invisible(base)) + ps.arg("lim", ps.operand(0))}}
		case r >= 0x0300 && r <= 0x036F || r >= 0x20D0 && r <= 0x20FF:
			ps.at++
			pr := ""
			if r != 0x0302 {
				pr = ps.el("accPr", ps.prop("chr", string(r)))
			}
			base = []part{{kind: partObject, name: "acc", body: pr + ps.arg("e", strip(base))}}
		case r == '\u2061':
			ps.at++
			if !ps.enter() {
				return base
			}
			ps.spaces()
			arg := strip(ps.scripted())
			ps.depth--
			for i := range base {
				base[i].plain = true
			}
			base = []part{{kind: partObject, name: "func", body: ps.arg("fName", base) + ps.arg("e", arg)}}
		default:
			return base
		}
	}
	return base
}

// invisible drops the invisible brackets around a base; other brackets stay.
func invisible(parts []part) []part {
	if len(parts) == 1 && parts[0].invisible && len(parts[0].args) == 1 {
		return parts[0].args[0]
	}
	return parts
}

// group reads the content of brackets whose opening character was read.
func (ps *parser) group(open string, bar bool) []part {
	if !ps.enter() {
		return nil
	}
	defer func() { ps.depth-- }()
	closers := ")]}⟩⌋⌉┤∣〗@"
	if bar {
		closers += string(open)
	}
	g := part{kind: partGroup, open: open}
	for {
		g.args = append(g.args, ps.sequence(closers))
		if !ps.accept('∣') {
			break
		}
	}
	switch r := ps.peek(); {
	case r == '┤':
		ps.at++
		g.close = ps.delimiterChar()
	case r != 0 && r != '@' && r != '〗':
		ps.at++
		g.close = string(r)
	default:
		// Never closed: the bracket is a character.
		out := []part{{text: open}}
		for i, a := range g.args {
			if i > 0 {
				out = append(out, part{text: "∣"})
			}
			out = append(out, a...)
		}
		return []part{{kind: partGroup, invisible: true, args: [][]part{out}}}
	}
	return []part{g}
}

// delimiterChar reads the character after an explicit opening or closing mark,
// where an invisible bracket means none.
func (ps *parser) delimiterChar() string {
	r := ps.peek()
	if r == 0 {
		return ""
	}
	ps.at++
	if r == '〖' {
		return ""
	}
	return string(r)
}

// table reads the rows of ■( or █( up to the closing parenthesis, each split at
// the cell mark.
func (ps *parser) table(cell rune) [][][]part {
	if !ps.accept('(') || !ps.enter() {
		return nil
	}
	defer func() { ps.depth-- }()
	closers := ")@"
	if cell != 0 {
		closers += string(cell)
	}
	rows := [][][]part{nil}
	for {
		seq := ps.sequence(closers)
		rows[len(rows)-1] = append(rows[len(rows)-1], seq)
		switch {
		case ps.accept('@'):
			rows = append(rows, nil)
		case cell != 0 && ps.accept(cell):
		default:
			ps.accept(')')
			return rows
		}
	}
}

func object(name, body string) []part { return []part{{kind: partObject, name: name, body: body}} }

func (ps *parser) primary() []part {
	ps.spaces()
	r := ps.peek()
	if r == 0 {
		return nil
	}
	if isWord(r) {
		from := ps.at
		for ps.at++; ps.at < len(ps.src); ps.at++ {
			c := ps.src[ps.at]
			if !isWord(c) && !((c == '.' || c == ',') && ps.at+1 < len(ps.src) && unicode.IsDigit(ps.src[ps.at-1]) && unicode.IsDigit(ps.src[ps.at+1])) {
				break
			}
		}
		// An accent belongs to the last letter alone.
		if next := ps.peek(); ps.at-from > 1 && (next >= 0x0300 && next <= 0x036F || next >= 0x20D0 && next <= 0x20FF) {
			ps.at--
		}
		return []part{{text: string(ps.src[from:ps.at])}}
	}
	ps.at++
	operandOf := func(name, pr string) []part {
		if !ps.enter() {
			return nil
		}
		defer func() { ps.depth-- }()
		return object(name, pr+ps.arg("e", strip(ps.scripted())))
	}
	switch r {
	case '\\':
		if c := ps.peek(); c != 0 {
			ps.at++
			return []part{{text: string(c)}}
		}
	case '"':
		var b strings.Builder
		for ps.at < len(ps.src) && !ps.accept('"') {
			if ps.accept('\\') && ps.at >= len(ps.src) {
				break
			}
			b.WriteRune(ps.src[ps.at])
			ps.at++
		}
		return []part{{text: b.String(), normal: true}}
	case '(', '[', '{', '⟨', '⌊', '⌈':
		if c := ps.peek(); r == '(' && (c == '_' || c == '^') {
			return ps.prescript()
		}
		return ps.group(string(r), false)
	case '|', '‖':
		// A bar opens brackets only when another closes them.
		if strings.ContainsRune(string(ps.src[ps.at:min(len(ps.src), ps.at+256)]), r) && ps.depth < MaxDepth/2 {
			return ps.group(string(r), true)
		}
	case '├':
		return ps.group(ps.delimiterChar(), false)
	case '〖':
		if !ps.enter() {
			return nil
		}
		defer func() { ps.depth-- }()
		seq := ps.sequence("〗")
		ps.accept('〗')
		return []part{{kind: partGroup, invisible: true, args: [][]part{seq}}}
	case '■':
		rows := ps.table('&')
		columns := 0
		for _, row := range rows {
			columns = max(columns, len(row))
		}
		body := ""
		for _, row := range rows {
			cells := ""
			for i := range min(columns, maxColumns) {
				if i < len(row) {
					cells += ps.arg("e", row[i])
				} else {
					cells += ps.arg("e", nil)
				}
			}
			body += ps.el("mr", cells)
		}
		return object("m", body)
	case '█':
		body := ""
		for _, row := range ps.table(0) {
			body += ps.arg("e", row[0])
		}
		return object("eqArr", body)
	case '√', '∛', '∜':
		if !ps.enter() {
			return nil
		}
		defer func() { ps.depth-- }()
		degree := map[rune]string{'∛': "3", '∜': "4"}[r]
		var radicand []part
		ps.spaces()
		if r == '√' && ps.accept('(') {
			first := ps.sequence(")&")
			if ps.accept('&') {
				radicand = ps.sequence(")")
				pr := ps.arg("deg", first) + ps.arg("e", radicand)
				ps.accept(')')
				return object("rad", pr)
			}
			ps.accept(')')
			radicand = first
		} else {
			radicand = strip(ps.scripted())
		}
		if degree == "" {
			return object("rad", ps.el("radPr", ps.prop("degHide", "1"))+ps.arg("deg", nil)+ps.arg("e", radicand))
		}
		return object("rad", ps.arg("deg", []part{{text: degree}})+ps.arg("e", radicand))
	case '¯', '▁':
		pos := "bot"
		if r == '¯' {
			pos = "top"
		}
		return operandOf("bar", ps.el("barPr", ps.prop("pos", pos)))
	case '□':
		return operandOf("box", "")
	case '▭':
		return operandOf("borderBox", "")
	case '⏟':
		return operandOf("groupChr", "")
	case '⏞':
		return operandOf("groupChr", ps.el("groupChrPr", ps.prop("chr", string(r))+ps.prop("pos", "top")+ps.prop("vertJc", "bot")))
	case '⟡', '⬄', '⇳', '⬍', '⬆', '⬇':
		pr := ""
		off := func(names ...string) {
			for _, n := range names {
				pr += ps.prop(n, "1")
			}
		}
		if r == '⟡' || r == '⬄' || r == '⇳' {
			pr = ps.prop("show", "0")
		}
		switch r {
		case '⬍', '⬄':
			off("zeroAsc", "zeroDesc")
		case '⬆':
			off("zeroAsc")
		case '⬇':
			off("zeroDesc")
		case '⇳':
			off("zeroWid")
		}
		if pr != "" {
			pr = ps.el("phantPr", pr)
		}
		return operandOf("phant", pr)
	}
	if isNary(r) {
		return ps.nary(r)
	}
	return []part{{text: string(r)}}
}

func (ps *parser) nary(r rune) []part {
	if !ps.enter() {
		return nil
	}
	defer func() { ps.depth-- }()
	var sub, sup []part
	var hasSub, hasSup bool
	for range 2 {
		switch {
		case !hasSub && ps.accept('_'):
			sub, hasSub = ps.operand(0), true
		case !hasSup && ps.accept('^'):
			sup, hasSup = ps.operand(0), true
		}
	}
	var body []part
	ps.spaces()
	if ps.accept('▒') {
		ps.spaces()
		body = strip(ps.fraction())
	}
	pr := ""
	if r != '∫' {
		pr = ps.prop("chr", string(r))
	}
	if !hasSub {
		pr += ps.prop("subHide", "1")
	}
	if !hasSup {
		pr += ps.prop("supHide", "1")
	}
	if pr != "" {
		pr = ps.el("naryPr", pr)
	}
	return object("nary", pr+ps.arg("sub", sub)+ps.arg("sup", sup)+ps.arg("e", body))
}

// prescript reads "(_b^a)x", the scripts before their base.
func (ps *parser) prescript() []part {
	if !ps.enter() {
		return nil
	}
	defer func() { ps.depth-- }()
	var sub, sup []part
	if ps.accept('_') {
		sub = ps.operand(0)
	}
	if ps.accept('^') {
		sup = ps.operand(0)
	}
	ps.spaces()
	ps.accept(')')
	return object("sPre", ps.arg("sub", sub)+ps.arg("sup", sup)+ps.arg("e", strip(ps.scripted())))
}
