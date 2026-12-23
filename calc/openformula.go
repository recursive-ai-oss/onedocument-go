package calc

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// OpenFormula writes a formula in the syntax of OpenDocument 1.3 Part 4, as
// the table:formula attribute holds it after its "of:=" prefix, which is not
// written: references in brackets ([.A1]), ';' between arguments, '~' for a
// union, '!' for an intersection, arrays with ';' between columns and '|'
// between rows, and functions under their OpenFormula names. It overrides
// [R1C1] and [Separators].
//
// [Formula.Portable] tells whether OpenFormula can say all of a formula.
func OpenFormula() FormatOption {
	return formatOption(func(c *formatConfig) {
		c.of, c.r1c1, c.asRead, c.stored = true, false, false, false
		c.sep = Separators{'.', ';', ';', '|'}
	})
}

// Portable reports whether OpenFormula can express the formula. It cannot say
// structured references, spill references, implicit intersection, a name
// scoped to a sheet or a call of a value.
func (f *Formula) Portable() bool {
	portable := true
	Walk(f.Root, func(n Node) bool {
		switch n := n.(type) {
		case *TableNode, *PathNode, *InvokeNode:
			portable = false
		case *UnaryNode:
			portable = portable && n.Op != OpSpill && n.Op != OpImplicit
		case *NameNode:
			portable = portable && n.Sheet.IsZero()
		case *RefNode:
			portable = portable && n.Trim == TrimNone
		}
		return portable
	})
	return portable
}

// ParseOpenFormula reads a formula in the syntax of OpenDocument 1.3 Part 4
// and returns the same tree [Parse] would return for the Excel formula. The
// namespace prefix "of:" and the '=' signs are optional. A reference to
// another document is refused, as is any syntax of another language. Offsets
// in a [SyntaxError] count in the formula as translated to Excel's syntax.
func ParseOpenFormula(text string, opts ...ParseOption) (*Formula, error) {
	cfg := parseConfig{maxLength: DefaultMaxLength}
	for _, o := range opts {
		o.applyParse(&cfg)
	}
	if len(text) > cfg.maxLength {
		return nil, &LimitError{"formula length", cfg.maxLength}
	}
	text = strings.TrimPrefix(text, "of:")
	text = strings.TrimPrefix(text, "=")
	// A second '=' asks for recalculation on load (Part 4, 5.2).
	text = strings.TrimPrefix(text, "=")
	a1, err := fromOpenFormula(text)
	if err != nil {
		return nil, err
	}
	// The translation is at most a little longer than what it was made from.
	f, err := Parse(a1, append(opts[:len(opts):len(opts)], Separators{}, WithMaxLength(2*cfg.maxLength))...)
	if err != nil {
		return nil, err
	}
	f.read = nil
	Walk(f.Root, func(n Node) bool {
		if c, ok := n.(*CallNode); ok {
			// The last argument of these may be left out in OpenFormula and
			// then is TRUE (Part 4, 6.18.22 and 6.18.11).
			switch upper := strings.ToUpper(c.Name); {
			case upper == "F.DIST" && len(c.Args) == 3, upper == "CHISQ.DIST" && len(c.Args) == 2:
				c.Args = append(c.Args, &BoolLit{Value: true})
			}
		}
		return true
	})
	return f, nil
}

func ofError(at int, msg string) error {
	return &SyntaxError{Offset: at, Length: 1, Msg: msg, Problem: UnexpectedCharacter}
}

// fromOpenFormula rewrites OpenFormula text in Excel's syntax, one token at a
// time and without recursion.
func fromOpenFormula(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	braces := 0
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			end := closingQuote(s, i)
			if end < 0 {
				return "", ofError(i, "a text is not closed")
			}
			b.WriteString(s[i:end])
			i = end
			continue
		case c == '[':
			end := i + 1
			for end < len(s) && s[end] != ']' {
				if s[end] == '\'' {
					if end = closingQuote(s, end); end < 0 {
						return "", ofError(i, "a name in a reference is not closed")
					}
					continue
				}
				end++
			}
			if end >= len(s) {
				return "", ofError(i, "a reference is not closed")
			}
			ref, ok := fromReference(s[i+1 : end])
			if !ok {
				return "", ofError(i, "not a reference of this document")
			}
			b.WriteString(ref)
			i = end + 1
			continue
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
		case c == ';':
			b.WriteByte(',')
		case c == '|' && braces > 0:
			b.WriteByte(';')
		case c == '~':
			b.WriteByte(',')
		case c == '!':
			b.WriteByte(' ')
		case c == '{':
			braces++
			b.WriteByte(c)
		case c == '}':
			braces--
			b.WriteByte(c)
		case strings.IndexByte("+-*/^&=<>%:()", c) >= 0:
			b.WriteByte(c)
		case c == '#':
			n := errorLength(s[i:])
			if n == 0 {
				return "", ofError(i, "not an error value")
			}
			b.WriteString(s[i : i+n])
			i += n
			continue
		case c >= '0' && c <= '9' || c == '.':
			end := i
			for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.') {
				end++
			}
			if end < len(s) && (s[end] == 'e' || s[end] == 'E') {
				end++
				if end < len(s) && (s[end] == '+' || s[end] == '-') {
					end++
				}
				for end < len(s) && s[end] >= '0' && s[end] <= '9' {
					end++
				}
			}
			b.WriteString(s[i:end])
			i = end
			continue
		default:
			end := i
			if strings.HasPrefix(s[i:], "$$") {
				end += 2
			}
			start := end
			for end < len(s) {
				r, n := utf8.DecodeRuneInString(s[end:])
				if !(r == '_' || r == '.' || r == '\\' || r == '?' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)) {
					break
				}
				end += n
			}
			if end == start {
				return "", ofError(i, "unexpected character")
			}
			word := s[start:end]
			next := end
			for next < len(s) && (s[next] == ' ' || s[next] == '\t' || s[next] == '\r' || s[next] == '\n') {
				next++
			}
			if braces > 0 && (strings.EqualFold(word, "TRUE") || strings.EqualFold(word, "FALSE")) {
				// An array of Excel holds constants, not calls.
				b.WriteString(strings.ToUpper(word))
				if rest := strings.TrimLeft(s[next:], "("); len(rest) < len(s[next:]) {
					if after, ok := strings.CutPrefix(strings.TrimLeft(rest, " "), ")"); ok {
						i = len(s) - len(after)
						continue
					}
				}
			} else if next < len(s) && s[next] == '(' {
				b.WriteString(excelFunction(word))
			} else {
				// Outside brackets nothing is a reference (Part 4, 5.8).
				q := parser{s: word, cfg: parseConfig{}}
				if _, shape, n, ok := q.scanA1(0); ok && n == len(word) && shape == RefCell {
					return "", ofError(i, "a reference needs brackets")
				}
				b.WriteString(word)
			}
			i = end
			continue
		}
		i++
	}
	return b.String(), nil
}

// closingQuote returns the index after the quoted text that starts at i, in
// which the quote is written twice, or -1.
func closingQuote(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		if s[j] != q {
			continue
		}
		if j+1 < len(s) && s[j+1] == q {
			j++
			continue
		}
		return j + 1
	}
	return -1
}

var errorTexts = []string{"#NULL!", "#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#N/A", "#GETTING_DATA", "#SPILL!", "#CALC!"}

func errorLength(s string) int {
	for _, e := range errorTexts {
		if len(s) >= len(e) && strings.EqualFold(s[:len(e)], e) {
			return len(e)
		}
	}
	return 0
}

// fromReference rewrites what stands between the brackets of a reference.
func fromReference(s string) (string, bool) {
	var sheets, cells [2]string
	n := 0
	for {
		if n == 2 {
			return "", false
		}
		s = strings.TrimPrefix(s, "$")
		if strings.HasPrefix(s, "'") {
			end := closingQuote(s, 0)
			if end < 0 {
				return "", false
			}
			sheets[n] = strings.ReplaceAll(s[1:end-1], "''", "'")
			s = s[end:]
		} else {
			dot := strings.IndexByte(s, '.')
			if dot < 0 {
				return "", false
			}
			sheets[n], s = s[:dot], s[dot:]
		}
		rest, ok := strings.CutPrefix(s, ".")
		if !ok {
			return "", false
		}
		cell, after, more := strings.Cut(rest, ":")
		cells[n] = cell
		n++
		if !more {
			break
		}
		s = after
	}
	if strings.Contains(sheets[0]+sheets[1]+cells[0]+cells[1], "#REF!") {
		return "#REF!", true
	}
	for _, c := range cells[:n] {
		if c == "" || strings.Trim(c, "$ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789") != "" {
			return "", false
		}
	}
	first, last := sheets[0], sheets[1]
	if last == first {
		last = ""
	}
	out := cells[0]
	if n == 2 && !(last != "" && cells[1] == cells[0]) {
		out += ":" + cells[1]
	}
	if first == "" {
		return out, last == ""
	}
	name := first
	if last != "" {
		name += ":" + last
	}
	if needsQuotes(first) || last != "" && needsQuotes(last) {
		name = "'" + strings.ReplaceAll(name, "'", "''") + "'"
	}
	return name + "!" + out, true
}

// excelFunction gives the Excel name of a function of OpenFormula. Functions
// that other applications define carry their maker's prefix (Part 4, 5.7).
func excelFunction(name string) string {
	upper := strings.ToUpper(name)
	for _, prefix := range [...]string{"COM.MICROSOFT.", "LEGACY.", "ORG.OPENOFFICE.", "COM.SUN.STAR.SHEET.ADDIN.ANALYSIS.GET"} {
		if rest, ok := strings.CutPrefix(upper, prefix); ok {
			return rest
		}
	}
	switch upper {
	case "FDIST":
		return "F.DIST"
	case "CHISQDIST":
		return "CHISQ.DIST"
	case "CHISQINV":
		return "CHISQ.INV"
	case "SKEWP":
		return "SKEW.P"
	case "FORMULA":
		return "FORMULATEXT"
	}
	return name
}

// openFormulaOwn are the functions of Part 4 that files of other formats mark
// as newer than their first version.
var openFormulaOwn = map[string]bool{}

func init() {
	for _, name := range strings.Fields("ACOT ACOTH ARABIC BASE BINOM.DIST.RANGE BITAND BITLSHIFT BITOR " +
		"BITRSHIFT BITXOR COMBINA COT COTH CSC CSCH DAYS DECIMAL GAMMA GAUSS IFNA IMCOSH IMCOT IMCSC IMCSCH " +
		"IMSEC IMSECH IMSINH IMTAN ISFORMULA ISOWEEKNUM MUNIT NUMBERVALUE PDURATION PERMUTATIONA PHI RRI SEC " +
		"SECH SHEET SHEETS UNICHAR UNICODE XOR") {
		openFormulaOwn[name] = true
	}
}

// openFormulaName gives the OpenFormula name of an Excel function.
func openFormulaName(upper string) string {
	switch upper {
	case "F.DIST":
		return "FDIST"
	case "SKEW.P":
		return "SKEWP"
	case "FORMULATEXT":
		return "FORMULA"
	case "CHIDIST", "CHIINV", "CHITEST", "FDIST", "FINV", "NORMSDIST", "NORMSINV", "TDIST":
		return "LEGACY." + upper
	case "CEILING", "FLOOR", "ISO.CEILING":
		return "COM.MICROSOFT." + upper
	}
	if StoragePrefix(upper) != "" && !openFormulaOwn[upper] {
		return "COM.MICROSOFT." + upper
	}
	return upper
}

// openFormulaRef writes a reference in brackets (Part 4, 5.8).
func (p *printer) openFormulaRef(n *RefNode) {
	s := n.Sheet
	quoted := func(name string) string {
		if needsQuotes(name) {
			return "'" + strings.ReplaceAll(name, "'", "''") + "'"
		}
		return name
	}
	p.b.WriteByte('[')
	if s.Book != "" || s.Path != "" {
		p.b.WriteString("'" + strings.ReplaceAll(s.Path+s.Book, "'", "''") + "'#")
	}
	if s.First != "" {
		p.b.WriteString("$" + quoted(s.First))
	}
	p.b.WriteByte('.')
	p.corner(n.Shape, n.From)
	if n.Shape != RefCell || s.Last != "" {
		p.b.WriteByte(':')
		if s.Last != "" {
			p.b.WriteString("$" + quoted(s.Last))
		}
		p.b.WriteByte('.')
		if n.Shape == RefCell {
			p.corner(n.Shape, n.From)
		} else {
			p.corner(n.Shape, n.To)
		}
	}
	p.b.WriteByte(']')
}
