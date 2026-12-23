package mailmerge

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/binddata"
	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

// DatabaseQuery is what a DATABASE field asks for. All of it comes from the
// document, and SQL holds the results of the fields nested in the field as they
// are, so data of the records stands in it unescaped. Treat it as untrusted: do
// not run it as it is against anything that matters.
type DatabaseQuery struct {
	Connection string // \c, the connection string
	Source     string // \d, the path of the database
	SQL        string // \s
}

// DatabaseResult is the rows that answer a [DatabaseQuery].
type DatabaseResult struct {
	// Columns are the names of the columns, which \h makes the headings.
	Columns []string
	// Rows hold the values of each row in the order of the columns. A value is
	// written as a merge field writes it; nil is empty.
	Rows [][]any
}

// WithDatabase answers DATABASE fields, which otherwise stay as written. query
// is called for each field of each pass over the document, once per merge for a
// field with \o. A nil table leaves the field as written; an error ends the
// merge.
func WithDatabase(query func(context.Context, DatabaseQuery) (*DatabaseResult, error)) Option {
	return option(func(c *config) { c.database = query })
}

// tabColumns is the number of columns from which the standard wants paragraphs
// with tabs, not a table.
const tabColumns = 62

// inParagraph reports that a field stands directly in paragraphs, where a table
// can take its place.
func inParagraph(f *field) bool {
	if !f.simple.IsZero() {
		return isW(f.simple.Parent(), "p")
	}
	if f.end.IsZero() {
		return false
	}
	p1, p2 := f.begin.Parent().Parent(), f.end.Parent().Parent()
	return isW(p1, "p") && isW(p2, "p") && p1.Parent() == p2.Parent()
}

// database answers a DATABASE field (ECMA-376 Part 1, 17.16.5.12) with the
// paragraphs and tables that take its place. It reports false when the query was
// not answered.
func (s *story) database(f *field, c code, rPr string) ([]string, bool, error) {
	m := s.m
	q := DatabaseQuery{Connection: c.last('c'), Source: c.last('d'), SQL: c.last('s')}
	_, once := c.switches['o']
	var table *DatabaseResult
	if once {
		table = m.queried[q]
	}
	if table == nil {
		var err error
		if table, err = m.cfg.database(m.cfg.ctx, q); err != nil {
			return nil, false, fmt.Errorf("mailmerge: DATABASE field: %w", err)
		}
		if table == nil {
			return nil, false, nil
		}
		if once {
			if m.queried == nil {
				m.queried = map[DatabaseQuery]*DatabaseResult{}
			}
			m.queried[q] = table
		}
	}
	first, last := 1, len(table.Rows)
	if n, err := strconv.Atoi(c.last('f')); err == nil && n > 1 {
		first = n
	}
	if n, err := strconv.Atoi(c.last('t')); err == nil && n >= 0 && n < last {
		last = n
	}
	var rows [][]any
	if first <= last {
		rows = table.Rows[first-1 : last]
	}
	_, headed := c.switches['h']
	headed = headed && len(table.Columns) > 0
	columns := len(table.Columns)
	if columns == 0 {
		for _, r := range rows {
			columns = max(columns, len(r))
		}
	}
	if columns == 0 || len(rows) == 0 && !headed {
		return nil, true, nil
	}

	// The paragraphs take the properties of the one the field began in.
	at := f.simple
	if at.IsZero() {
		at = f.begin
	}
	pPr, err := s.paragraphProperties(paragraphOf(at))
	if err != nil {
		return nil, false, err
	}
	cell := func(row []any, i int) (string, error) {
		if row == nil {
			return table.Columns[i], nil
		}
		if i >= len(row) || row[i] == nil {
			return "", nil
		}
		v, err := binddata.Of(row[i], m.cfg.maxRecords)
		if err != nil {
			return "", err
		}
		return lines(wordfield.Format(fieldValue(v), wordfield.Switches{})), nil
	}
	if headed {
		rows = append([][]any{nil}, rows...)
	}
	p := s.p
	if columns >= tabColumns {
		var out []string
		for _, row := range rows {
			var values []string
			for i := range columns {
				v, err := cell(row, i)
				if err != nil {
					return nil, false, err
				}
				values = append(values, v)
			}
			x := "<" + p + "p>" + pPr + s.segments(chars(strings.Join(values, "\t"), rPr))[0].xml + "</" + p + "p>"
			if err := m.spend(len(x)); err != nil {
				return nil, false, err
			}
			out = append(out, x)
		}
		return out, true, nil
	}

	// The attributes need a prefix even where the elements have none.
	a, declare := p, ""
	if a == "" {
		a, declare = "w:", ` xmlns:w="`+nsW+`"`
	}
	attributes := 16 // \b
	if n, err := strconv.Atoi(c.last('b')); err == nil {
		attributes = n
	}
	formatted := c.last('l') != "" && c.last('l') != "0"
	if formatted && len(c.switches['b']) == 0 {
		attributes = 0
	}
	// A text width of 6.5 inches, in twentieths of a point, shared evenly.
	width := strconv.Itoa(9360 / columns)
	var x strings.Builder
	x.WriteString("<" + p + "tbl" + declare + "><" + p + "tblPr><" + p + "tblW " + a + `w="0" ` + a + `type="auto"/>`)
	if !formatted || attributes&1 != 0 {
		x.WriteString("<" + p + "tblBorders>")
		for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
			x.WriteString("<" + p + side + " " + a + `val="single" ` + a + `sz="4" ` + a + `space="0" ` + a + `color="auto"/>`)
		}
		x.WriteString("</" + p + "tblBorders>")
	}
	if attributes&16 == 0 {
		x.WriteString("<" + p + "tblLayout " + a + `type="fixed"/>`)
	}
	x.WriteString("</" + p + "tblPr><" + p + "tblGrid>")
	for range columns {
		x.WriteString("<" + p + "gridCol " + a + `w="` + width + `"/>`)
	}
	x.WriteString("</" + p + "tblGrid>")
	spent := 0
	for n, row := range rows {
		if err := m.cfg.ctx.Err(); err != nil {
			return nil, false, err
		}
		x.WriteString("<" + p + "tr>")
		if n == 0 && headed && formatted && attributes&32 != 0 {
			x.WriteString("<" + p + "trPr><" + p + "tblHeader/></" + p + "trPr>")
		}
		for i := range columns {
			v, err := cell(row, i)
			if err != nil {
				return nil, false, err
			}
			x.WriteString("<" + p + "tc><" + p + "tcPr><" + p + "tcW " + a + `w="` + width + `" ` + a + `type="dxa"/></` + p + "tcPr><" +
				p + "p>" + pPr + s.segments(chars(v, rPr))[0].xml + "</" + p + "p></" + p + "tc>")
		}
		x.WriteString("</" + p + "tr>")
		if err := m.spend(x.Len() - spent); err != nil {
			return nil, false, err
		}
		spent = x.Len()
	}
	x.WriteString("</" + p + "tbl>")
	return []string{x.String()}, true, nil
}

// paragraphProperties are those of p without what only p may carry.
func (s *story) paragraphProperties(p markup.Node) (string, error) {
	x := pPrOf(p)
	if x == "" {
		return "", nil
	}
	pPr := p.Child(nsW, "pPr")
	if pPr.Child(nsW, "sectPr").IsZero() && pPr.Child(nsW, "pPrChange").IsZero() {
		return x, nil
	}
	var b strings.Builder
	for n := range pPr.Elements() {
		if !isW(n, "sectPr") && !isW(n, "pPrChange") {
			b.Write(n.XML())
		}
	}
	return "<" + s.p + "pPr>" + b.String() + "</" + s.p + "pPr>", nil
}

// replaceWithBlocks puts paragraphs and tables where a field stood, splitting
// the paragraph around it.
func (s *story) replaceWithBlocks(f *field, blocks []string) error {
	var b, e markup.Node
	if !f.simple.IsZero() {
		b, e = f.simple, f.simple
	} else {
		b, e = f.begin.Parent(), f.end.Parent()
		if err := cut(b, e); err != nil {
			return err
		}
	}
	before, after := b.Parent(), e.Parent()
	if before == after {
		var err error
		if after, err = before.InsertXMLAfter("<" + s.p + "p>" + pPrOf(before) + "</" + s.p + "p>"); err != nil {
			return err
		}
		for n := e.NextElement(); !n.IsZero(); {
			next := n.NextElement()
			if err := after.AppendChild(n); err != nil {
				return err
			}
			n = next
		}
		if x := before.Child(nsW, "pPr").Child(nsW, "sectPr"); !x.IsZero() {
			if err := x.Remove(); err != nil {
				return err
			}
		}
	}
	if e != b {
		if err := e.Remove(); err != nil {
			return err
		}
	}
	if err := b.Remove(); err != nil {
		return err
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if _, err := before.InsertXMLAfter(blocks[i]); err != nil {
			return err
		}
	}
	// What is left of the paragraph goes if it shows nothing. A table still has
	// a paragraph after it, and two tables one between them.
	drop := func(p markup.Node) error {
		for n := p.FirstElement(); !n.IsZero(); {
			next := n.NextElement()
			if isMarker(n) {
				if err := p.InsertBefore(n); err != nil {
					return err
				}
			}
			n = next
		}
		return p.Remove()
	}
	empty := func(p markup.Node) bool { return !visible(p) && p.Child(nsW, "pPr").Child(nsW, "sectPr").IsZero() }
	if empty(before) && !isW(before.PrevElement(), "tbl") {
		if err := drop(before); err != nil {
			return err
		}
	}
	if empty(after) && isW(after.NextElement(), "p") {
		return drop(after)
	}
	return nil
}
