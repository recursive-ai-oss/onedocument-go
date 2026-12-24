package spreadsheet

import (
	"encoding/binary"

	"recursiveai.org/go/onedocument/calc"
)

// appendTemplateKey appends to dst a key of the formula written in the cell at,
// in which every cell reference stands as its distance from the cell (or, for
// an absolute one, as its address). Two formulas with the same key read the
// same in R1C1 form, so they share a template and only the first is parsed.
//
// It reports false for text it does not judge by itself: whole rows and
// columns, trim operators, unquoted names beyond ASCII and the like. A wrong
// true would let a formula be calculated as another one, so anything in doubt
// is left to the parser.
func appendTemplateKey(dst []byte, text string, at Ref) ([]byte, bool) {
	kept := 0 // text[:kept] is in dst
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '"' || c == '\'':
			// A doubled quote reads as two strings side by side, which keeps
			// the same text.
			j := i + 1
			for j < len(text) && text[j] != c {
				j++
			}
			if j == len(text) {
				return dst, false
			}
			i = j + 1
		case c == '[':
			// A workbook or a structured reference: nothing in it moves. An
			// apostrophe escapes the character after it.
			depth := 0
			for ; i < len(text); i++ {
				if text[i] == '\'' {
					i++
					continue
				}
				if text[i] == '[' {
					depth++
				} else if text[i] == ']' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			if depth != 0 {
				return dst, false
			}
			i++
		case c == '#':
			// An error value, whose letters are not names, or the spill
			// operator.
			i++
			for _, name := range [...]string{"NULL!", "DIV/0!", "VALUE!", "REF!", "NAME?", "NUM!", "N/A", "GETTING_DATA", "SPILL!", "CALC!"} {
				if len(text)-i >= len(name) && equalUpper(text[i:i+len(name)], name) {
					i += len(name)
					break
				}
			}
		case c >= 0x80 || c < 0x20 && c != '\t' && c != '\r' && c != '\n':
			return dst, false
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case keyWordByte(c):
			j := i + 1
			for j < len(text) && keyWordByte(text[j]) {
				j++
			}
			k := j
			for k < len(text) && (text[k] == ' ' || text[k] == '\t' || text[k] == '\r' || text[k] == '\n') {
				k++
			}
			var next, direct byte
			if k < len(text) {
				next = text[k]
			}
			if j < len(text) {
				direct = text[j]
			}
			word := text[i:j]
			i = j
			start, before := j-len(word), byte(0)
			for b := start - 1; b >= 0; b-- {
				if s := text[b]; s != ' ' && s != '\t' && s != '\r' && s != '\n' {
					before = s
					break
				}
			}
			switch {
			case direct >= 0x80:
				return dst, false
			case direct == '!' || direct == '(' || direct == '[':
				// The name of a sheet, a function or a table.
				continue
			case next == '(':
				return dst, false
			}
			ref, ok := keyCell(word)
			if !ok {
				if before == ':' || next == ':' {
					// Perhaps whole rows or columns, or the first of two
					// sheets.
					return dst, false
				}
				for w := 0; w < len(word); w++ {
					if word[w] == '$' {
						return dst, false
					}
				}
				continue
			}
			if next == ':' {
				// "A1:B2!C3" names sheets, not cells.
				e := k + 1
				for e < len(text) && keyWordByte(text[e]) {
					e++
				}
				if e < len(text) && (text[e] == '!' || text[e] >= 0x80) {
					return dst, false
				}
			}
			dst = append(dst, text[kept:start]...)
			kept = j
			flags := byte(1)
			row, col := ref.Row-at.Row, ref.Column-at.Column
			if ref.AbsRow {
				flags, row = flags|2, ref.Row
			}
			if ref.AbsColumn {
				flags, col = flags|4, ref.Column
			}
			// No formula text holds a zero byte here, so it marks a
			// reference.
			dst = append(dst, 0, flags)
			dst = binary.AppendVarint(dst, int64(row))
			dst = binary.AppendVarint(dst, int64(col))
		default:
			i++
		}
	}
	return append(dst, text[kept:]...), true
}

func keyWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' || c == '.' || c == '\\' || c == '?' || c == '$'
}

// equalUpper reports whether s is the upper-case ASCII text upper, in any case.
func equalUpper(s, upper string) bool {
	for i := range len(upper) {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != upper[i] {
			return false
		}
	}
	return true
}

// keyCell reads a word that is a whole A1 cell reference.
func keyCell(word string) (calc.CellRef, bool) {
	var r calc.CellRef
	i := 0
	if i < len(word) && word[i] == '$' {
		r.AbsColumn, i = true, i+1
	}
	letters := 0
	for ; i < len(word) && word[i]|0x20 >= 'a' && word[i]|0x20 <= 'z'; i++ {
		if letters++; letters > 3 {
			return r, false
		}
		r.Column = r.Column*26 + int(word[i]|0x20-'a') + 1
	}
	if i < len(word) && word[i] == '$' {
		r.AbsRow, i = true, i+1
	}
	// As many digits as the parser takes: a row may be written with leading
	// zeros, and "A00000100" is as relative as "A100".
	digits := 0
	for ; i < len(word) && word[i] >= '0' && word[i] <= '9'; i++ {
		if digits++; digits > 8 {
			return r, false
		}
		r.Row = r.Row*10 + int(word[i]-'0')
	}
	return r, i == len(word) && letters > 0 && digits > 0 && r.Column <= calc.MaxColumns && r.Row >= 1 && r.Row <= calc.MaxRows
}
