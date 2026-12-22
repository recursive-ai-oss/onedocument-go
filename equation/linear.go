package equation

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Linear returns the linear form of the list, UnicodeMath as Unicode Technical
// Note #28 writes it. Runs keep the characters they hold. What nests deeper
// than [MaxDepth] is left out.
func (a Arg) Linear() string {
	w := linearWriter{budget: maxLinear}
	return w.arg(a, 0, false)
}

// maxLinear bounds the items one linear form visits.
const maxLinear = 100_000

type linearWriter struct{ budget int }

// The characters that have a meaning of their own in the linear form, escaped
// where a run holds them.
const specials = `/∕⁄¦^_〖〗■█@&√∛∜▒┬┴□▭¯▁⏟⏞⟡⬄⇳⬍⬆⬇\"├┤∣` + "\u2061"

func escape(s string, array bool) string {
	var b strings.Builder
	for _, r := range s {
		if (strings.ContainsRune(specials, r) || isNary(r)) && !(array && r == '&') {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func (w *linearWriter) arg(a Arg, depth int, array bool) string {
	var b strings.Builder
	wasObject := false
	for it := range a.Items() {
		if w.budget--; w.budget < 0 || depth > MaxDepth {
			break
		}
		s := w.item(it, depth, array)
		if s == "" {
			continue
		}
		object := it.kind != Run
		// A space ends an operand, so that two objects do not run together.
		if object || wasObject {
			last, _ := utf8.DecodeLastRuneInString(b.String())
			first, _ := utf8.DecodeRuneInString(s)
			if isWord(last) && isWord(first) {
				b.WriteByte(' ')
			}
		}
		b.WriteString(s)
		wasObject = object
	}
	return b.String()
}

// word reports a string that reads as one operand: letters and digits.
func word(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !isWord(r) && !(r == '.' && i > 0) {
			return false
		}
	}
	return true
}

// only returns the single item of a list, the zero Item otherwise.
func only(a Arg) Item {
	var one Item
	for it := range a.Items() {
		if !one.IsZero() {
			return Item{}
		}
		one = it
	}
	return one
}

// operand writes a numerator, a script or a like argument, in parentheses
// unless it reads as one thing. The reader takes them off again.
func (w *linearWriter) operand(a Arg, depth int) string {
	s := w.arg(a, depth, false)
	if word(s) {
		return s
	}
	switch only(a).kind {
	case Superscript, Subscript, SubSuperscript, Radical, Function:
		return s
	}
	return "(" + s + ")"
}

// base writes what scripts and accents belong to. Parentheses there are kept by
// the reader, so what needs grouping takes the invisible brackets.
func (w *linearWriter) base(a Arg, depth int) string {
	s := w.arg(a, depth, false)
	if word(s) || utf8.RuneCountInString(s) == 1 {
		return s
	}
	switch only(a).kind {
	case Delimiter, Radical:
		return s
	}
	return "〖" + s + "〗"
}

func (w *linearWriter) rows(rows []string) string { return strings.Join(rows, "@") }

const opening, closing = "([{⟨⌊⌈", ")]}⟩⌋⌉"

func delimiter(c, standard string, mark string) string {
	switch {
	case c == "":
		return mark + "〖"
	case strings.Contains(standard+"|‖", c):
		return c
	}
	return mark + c
}

func (w *linearWriter) item(it Item, depth int, array bool) string {
	depth++
	p := it.Properties()
	e := func() Arg { return it.Arg("e") }
	switch it.kind {
	case Run:
		if rp := it.RunProperties(); rp.Normal {
			return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(it.Text()) + `"`
		}
		return escape(it.Text(), array)
	case Fraction:
		op := map[string]string{"bar": "/", "noBar": "¦", "lin": "∕", "skw": "⁄"}[p.FractionType]
		return w.operand(it.Arg("num"), depth) + op + w.operand(it.Arg("den"), depth)
	case Superscript:
		return w.base(e(), depth) + "^" + w.operand(it.Arg("sup"), depth)
	case Subscript:
		return w.base(e(), depth) + "_" + w.operand(it.Arg("sub"), depth)
	case SubSuperscript:
		return w.base(e(), depth) + "_" + w.operand(it.Arg("sub"), depth) + "^" + w.operand(it.Arg("sup"), depth)
	case PreScript:
		return "(_" + w.operand(it.Arg("sub"), depth) + "^" + w.operand(it.Arg("sup"), depth) + ")" + w.base(e(), depth)
	case Radical:
		if p.HideDegree || only(it.Arg("deg")).IsZero() && w.arg(it.Arg("deg"), depth, false) == "" {
			return "√" + w.operand(e(), depth)
		}
		switch d := w.arg(it.Arg("deg"), depth, false); d {
		case "3":
			return "∛" + w.operand(e(), depth)
		case "4":
			return "∜" + w.operand(e(), depth)
		default:
			return "√(" + d + "&" + w.arg(e(), depth, false) + ")"
		}
	case Nary:
		s := escapeless(p.Char.Or("∫"))
		if sub := it.Arg("sub"); !p.HideSubscript && w.arg(sub, depth, false) != "" {
			s += "_" + w.operand(sub, depth)
		}
		if sup := it.Arg("sup"); !p.HideSuperscript && w.arg(sup, depth, false) != "" {
			s += "^" + w.operand(sup, depth)
		}
		body := w.arg(e(), depth, false)
		if !word(body) {
			switch only(e()).kind {
			case Unknown, Run:
				body = "〖" + body + "〗"
			}
		}
		return s + "▒" + body
	case Delimiter:
		var parts []string
		for _, a := range it.Elements() {
			parts = append(parts, w.arg(a, depth, false))
		}
		sep := p.SeparatorChar.Or("|")
		if sep == "|" || sep == "│" {
			sep = "∣"
		}
		return delimiter(p.BeginChar.Or("("), opening, "├") + strings.Join(parts, sep) + delimiter(p.EndChar.Or(")"), closing, "┤")
	case Matrix:
		var rows []string
		for _, r := range it.Rows() {
			var cells []string
			for _, c := range r {
				cells = append(cells, w.arg(c, depth, false))
			}
			rows = append(rows, strings.Join(cells, "&"))
		}
		return "■(" + w.rows(rows) + ")"
	case EquationArray:
		var rows []string
		for _, a := range it.Elements() {
			rows = append(rows, w.arg(a, depth, true))
		}
		return "█(" + w.rows(rows) + ")"
	case Accent:
		base := w.arg(e(), depth, false)
		if !word(base) && utf8.RuneCountInString(base) != 1 {
			base = "(" + base + ")"
		}
		return base + escapeless(p.Char.Or("\u0302"))
	case Function:
		arg := w.arg(e(), depth, false)
		if !word(arg) {
			switch only(e()).kind {
			case Unknown, Run:
				arg = "〖" + arg + "〗"
			}
		}
		return w.arg(it.Arg("fName"), depth, false) + "\u2061" + arg
	case Bar:
		if p.Position.Or("bot") == "top" {
			return "¯" + w.operand(e(), depth)
		}
		return "▁" + w.operand(e(), depth)
	case Box:
		return "□" + w.operand(e(), depth)
	case BorderBox:
		return "▭" + w.operand(e(), depth)
	case GroupChar:
		return escapeless(p.Char.Or("⏟")) + w.operand(e(), depth)
	case LowerLimit:
		return w.base(e(), depth) + "┬" + w.operand(it.Arg("lim"), depth)
	case UpperLimit:
		return w.base(e(), depth) + "┴" + w.operand(it.Arg("lim"), depth)
	case Phantom:
		mark := "⟡"
		switch {
		case p.Show && p.ZeroAscent && p.ZeroDescent:
			mark = "⬍"
		case p.Show && p.ZeroAscent:
			mark = "⬆"
		case p.Show && p.ZeroDescent:
			mark = "⬇"
		case !p.Show && p.ZeroAscent && p.ZeroDescent:
			mark = "⬄"
		case !p.Show && p.ZeroWidth:
			mark = "⇳"
		}
		return mark + w.operand(e(), depth)
	}
	return ""
}

// escapeless keeps a character of a property to one rune.
func escapeless(s string) string {
	if r, n := utf8.DecodeRuneInString(s); n > 0 {
		return string(r)
	}
	return ""
}

func isNary(r rune) bool {
	return r >= 0x220F && r <= 0x2211 || r >= 0x222B && r <= 0x2233 || r >= 0x22C0 && r <= 0x22C3 ||
		r >= 0x2A00 && r <= 0x2A1C
}

// IsIntegral reports an operator whose limits follow the setting for integrals.
func IsIntegral(r rune) bool { return r >= 0x222B && r <= 0x2233 || r >= 0x2A0B && r <= 0x2A1C }
