package sheetml

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
)

// sheetNames gives every sheet a name Excel accepts, different from the others
// ignoring case, and remembers which names changed.
func (b *book) sheetNames() {
	used := map[string]bool{}
	for i, s := range b.sheets {
		name := attr(s.node, "Name")
		legal := strings.Map(func(r rune) rune {
			if strings.ContainsRune(`[]:*?/\`, r) || r < 0x20 {
				return '_'
			}
			return r
		}, name)
		legal = strings.Trim(clip(strings.Trim(legal, "'"), 31), "'")
		if legal == "" {
			legal = "Sheet" + strconv.Itoa(i+1)
		}
		unique := legal
		for n := 2; used[fold(unique)]; n++ {
			suffix := " (" + strconv.Itoa(n) + ")"
			unique = clip(legal, 31-len(suffix)) + suffix
		}
		used[fold(unique)] = true
		s.name = unique
		if unique != name {
			b.c.Repaired(s.node, "sheet-name", "a sheet name Excel does not accept is changed")
			if _, ok := b.renamed[fold(name)]; !ok && name != "" {
				b.renamed[fold(name)] = unique
			}
		}
	}
}

func fold(s string) string { return strings.Map(unicode.ToUpper, s) }

// clip cuts a string to n UTF-16 units.
func clip(s string, n int) string {
	used := 0
	for i, r := range s {
		used += utf16.RuneLen(r)
		if used > n {
			return s[:i]
		}
	}
	return s
}

// formula converts the text of a formula written in R1C1 notation at a cell to
// the form a file holds it in. ok is false, with the reason recorded, when the
// formula cannot be kept.
func (b *book) formula(at markup.Node, text string, origin calc.Cell) (string, bool) {
	body, found := strings.CutPrefix(text, "=")
	if !found || body == "" {
		b.c.Repaired(at, "bad-formula", "a formula that does not start with = is left out")
		return "", false
	}
	if len(body) > b.c.Lim.MaxFormulaLength {
		b.c.Repaired(at, "bad-formula", "a formula longer than the limit is left out")
		return "", false
	}
	f, err := calc.Parse(body, calc.R1C1(origin))
	if err != nil {
		b.c.Repaired(at, "bad-formula", "a formula that cannot be read is left out")
		return "", false
	}
	external, table := false, false
	sheet := func(s *calc.SheetSpec) {
		if s.Book != "" || s.Path != "" {
			external = true
			return
		}
		if to, ok := b.renamed[fold(s.First)]; ok && s.First != "" {
			s.First = to
		}
		if to, ok := b.renamed[fold(s.Last)]; ok && s.Last != "" {
			s.Last = to
		}
	}
	calc.Walk(f.Root, func(n calc.Node) bool {
		switch n := n.(type) {
		case *calc.RefNode:
			sheet(&n.Sheet)
		case *calc.NameNode:
			sheet(&n.Sheet)
		case *calc.CallNode:
			table = table || strings.EqualFold(n.Name, "TABLE")
		}
		return true
	})
	switch {
	case external:
		b.c.Omit(at, "externalLinks", "formulas that refer to other workbooks are left out; their results are kept")
		return "", false
	case table:
		b.c.Omit(at, "dataTables", "data tables are left out; their results are kept")
		return "", false
	}
	return f.Format(calc.Stored()), true
}

// reference reads one R1C1 reference, as ss:ArrayRange and x:Range write them,
// relative to origin.
func reference(text string, origin calc.Cell, maxRows, maxCols int) (r1, c1, r2, c2 int, sheet string, ok bool) {
	f, err := calc.Parse(strings.TrimPrefix(text, "="), calc.R1C1(origin))
	if err != nil {
		return 0, 0, 0, 0, "", false
	}
	n, isRef := f.Root.(*calc.RefNode)
	if !isRef || n.Sheet.Book != "" || n.Sheet.Last != "" {
		return 0, 0, 0, 0, "", false
	}
	r1, c1, r2, c2 = n.From.Row, n.From.Column, n.To.Row, n.To.Column
	switch n.Shape {
	case calc.RefCell:
		r2, c2 = r1, c1
	case calc.RefRows:
		c1, c2 = 1, maxCols
	case calc.RefColumns:
		r1, r2 = 1, maxRows
	}
	if r2 < r1 {
		r1, r2 = r2, r1
	}
	if c2 < c1 {
		c1, c2 = c2, c1
	}
	ok = r1 >= 1 && c1 >= 1 && r2 <= maxRows && c2 <= maxCols
	return r1, c1, r2, c2, n.Sheet.First, ok
}

// splitList splits at the commas that are outside quotes.
func splitList(s string) []string {
	var out []string
	start := 0
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '{':
			depth++
		case c == ')' || c == '}':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}
