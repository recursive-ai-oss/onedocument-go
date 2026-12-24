// Package sheetflow reads a workbook as the block tree of package flow: a
// heading and a table for each sheet.
package sheetflow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// maxArea is the most cells the table of one sheet has. A sheet whose used
// range is larger is written without its empty rows and columns.
const maxArea = 1_000_000

// Convert reads the visible worksheets of w, hidden ones too if hidden is set.
// Losses are named format+".name".
func Convert(w *spreadsheet.Workbook, format string, hidden bool, loss *diag.LossReport, check *stop.Check) (*flow.Document, error) {
	var names []string
	for s := range w.Sheets() {
		if s.Kind() == spreadsheet.Worksheet && (hidden || s.Visibility() == spreadsheet.Visible) {
			names = append(names, s.Name())
		}
	}
	shown, blank, err := bridge.Shown(check.Context(), w, names, time.Time{})
	if err != nil {
		return nil, err
	}
	w = shown.(*spreadsheet.Workbook)
	if err := bridge.TextFits(w); err != nil {
		return nil, err
	}
	out := &flow.Document{}
	lose := func(name string, kind diag.LossKind, message string) {
		loss.Add(format+"."+name, kind, diag.Location{}, message)
	}
	if blank > 0 {
		lose("formulas-not-calculated", diag.Omitted, "formulas that could not be calculated are left blank")
	}
	p, err := w.Properties()
	if err != nil {
		return nil, err
	}
	out.Title, _ = p.Get(docprops.Title)
	out.Author, _ = p.Get(docprops.Creator)
	out.Subject, _ = p.Get(docprops.Subject)
	out.Keywords, _ = p.Get(docprops.Keywords)
	out.Description, _ = p.Get(docprops.Description)
	defaultFont := w.Styles().Style(0).Font
	if len(w.PivotTables()) > 0 {
		lose("embedded-objects", diag.Omitted, "drawings, charts and pivot tables are not written")
	}
	for s := range w.Sheets() {
		if s.Visibility() != spreadsheet.Visible && !hidden {
			lose("hidden-sheets", diag.Omitted, "hidden sheets are not written")
			continue
		}
		if s.Kind() != spreadsheet.Worksheet {
			lose("sheet-kinds", diag.Omitted, "only worksheets are written")
			continue
		}
		if err := s.Load(); err != nil {
			return nil, err
		}
		if len(s.Comments()) > 0 {
			lose("comments", diag.Omitted, "comments are not written")
		}
		if p := s.PageSetup(); p.Header+p.Footer+p.FirstHeader+p.FirstFooter+p.EvenHeader+p.EvenFooter != "" {
			lose("headers-footers", diag.Omitted, "page headers and footers are not written")
		}
		if part := s.Part(); part != nil {
			rels, err := part.Relationships()
			if err != nil {
				return nil, err
			}
			for r := range rels.All() {
				if strings.HasSuffix(r.Type, "/drawing") {
					lose("embedded-objects", diag.Omitted, "drawings, charts and pivot tables are not written")
				}
			}
		}
		heading := &flow.Block{Kind: flow.Paragraph, Heading: 2}
		heading.AddText(s.Name(), flow.Format{}, nil)
		section := &flow.Block{Kind: flow.Section, Blocks: []*flow.Block{heading}, Hidden: s.Visibility() != spreadsheet.Visible}
		out.Blocks = append(out.Blocks, section)
		t, err := table(w, s, hidden, defaultFont, lose, check)
		if err != nil {
			return nil, fmt.Errorf("sheet %q: %w", s.Name(), err)
		}
		if t != nil {
			section.Blocks = append(section.Blocks, &flow.Block{Kind: flow.Table, Table: t})
		}
		if err := s.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// used is a cell that shows something.
type used struct {
	ref  spreadsheet.Ref
	text string
}

// find looks a cell up in a list in row order, the order a sheet gives them.
func find(cells []used, ref spreadsheet.Ref) (int, bool) {
	return slices.BinarySearchFunc(cells, ref, func(c used, r spreadsheet.Ref) int {
		return cmp.Or(cmp.Compare(c.ref.Row, r.Row), cmp.Compare(c.ref.Column, r.Column))
	})
}

func table(w *spreadsheet.Workbook, s *spreadsheet.Sheet, hidden bool, defaultFont spreadsheet.Font,
	lose func(string, diag.LossKind, string), check *stop.Check) (*flow.Grid, error) {
	colHidden := map[int]bool{}
	lastRow, lastHidden := 0, false // cells come row by row
	skipped := false
	isHidden := func(r spreadsheet.Ref) bool {
		if hidden {
			return false
		}
		if r.Row != lastRow {
			lastRow, lastHidden = r.Row, s.Row(r.Row).Hidden()
		}
		ch, ok := colHidden[r.Column]
		if !ok {
			ch = s.Column(r.Column).Hidden()
			colHidden[r.Column] = ch
		}
		return lastHidden || ch
	}
	var cells []used
	for c := range s.Cells() {
		if check.Stopped() {
			break
		}
		text := c.DisplayText()
		_, formula := c.Formula()
		if text == "" && !formula {
			continue
		}
		ref := c.Ref()
		if isHidden(ref) {
			skipped = true
			continue
		}
		if formula {
			lose("formulas", diag.Approximated, "a formula is written as its result")
		}
		cells = append(cells, used{ref, text})
	}
	if skipped {
		lose("hidden", diag.Omitted, "hidden rows and columns are not written")
	}
	if len(cells) == 0 {
		return nil, nil
	}
	from, to := cells[0].ref, cells[0].ref
	grow := func(r spreadsheet.Ref) {
		from.Row, from.Column = min(from.Row, r.Row), min(from.Column, r.Column)
		to.Row, to.Column = max(to.Row, r.Row), max(to.Column, r.Column)
	}
	for _, c := range cells {
		grow(c.ref)
	}
	merges := s.MergedCells()
	for _, m := range merges {
		if _, ok := find(cells, m.From); ok && m.Valid() {
			e := spreadsheet.Ref{Row: max(to.Row, m.To.Row), Column: max(to.Column, m.To.Column)}
			if (e.Row-from.Row+1)*(e.Column-from.Column+1) <= maxArea {
				to = e
			}
		}
	}
	var rows, cols []int
	add := func(list *[]int, lo, hi int, hide func(int) bool) {
		for i := lo; i <= hi; i++ {
			if hidden || !hide(i) {
				*list = append(*list, i)
			}
		}
	}
	if (to.Row-from.Row+1)*(to.Column-from.Column+1) <= maxArea {
		add(&rows, from.Row, to.Row, func(i int) bool { return s.Row(i).Hidden() })
		add(&cols, from.Column, to.Column, func(i int) bool { return s.Column(i).Hidden() })
	} else {
		lose("empty-cells", diag.Approximated, "empty rows and columns of a very sparse sheet are left out")
		for _, c := range cells {
			rows, cols = append(rows, c.ref.Row), append(cols, c.ref.Column)
		}
		slices.Sort(rows)
		slices.Sort(cols)
		rows, cols = slices.Compact(rows), slices.Compact(cols)
		if len(cols) > 0 && len(rows) > maxArea/len(cols) {
			rows = rows[:max(1, maxArea/len(cols))]
			lose("table-size", diag.Omitted, "the further rows of a very large sheet are left out")
		}
	}
	// spans are by the top left cell; covered cells are not written.
	spans := map[spreadsheet.Ref][2]int{}
	covered := map[spreadsheet.Ref]bool{}
	budget := maxArea
	for _, m := range merges {
		rs, _ := slices.BinarySearch(rows, m.From.Row)
		re, _ := slices.BinarySearch(rows, m.To.Row+1)
		cs, _ := slices.BinarySearch(cols, m.From.Column)
		ce, _ := slices.BinarySearch(cols, m.To.Column+1)
		n := (re - rs) * (ce - cs)
		if n <= 1 || n > budget || rows[rs] != m.From.Row || cols[cs] != m.From.Column {
			continue
		}
		budget -= n
		top := spreadsheet.Ref{Row: rows[rs], Column: cols[cs]}
		if covered[top] {
			continue
		}
		spans[top] = [2]int{re - rs, ce - cs}
		for _, r := range rows[rs:re] {
			for _, c := range cols[cs:ce] {
				if ref := (spreadsheet.Ref{Row: r, Column: c}); ref != top {
					covered[ref] = true
				}
			}
		}
	}
	links := map[spreadsheet.Ref]*flow.Link{}
	budget = maxArea
	for _, h := range s.Hyperlinks() {
		if h.URL == "" {
			lose("links", diag.Omitted, "a link to a place in the workbook is written as its text")
			continue
		}
		l := &flow.Link{URL: h.URL, Anchor: h.Location, Title: h.Tooltip}
		for r := max(h.Range.From.Row, from.Row); r <= min(h.Range.To.Row, to.Row) && budget > 0; r++ {
			for c := max(h.Range.From.Column, from.Column); c <= min(h.Range.To.Column, to.Column) && budget > 0; c++ {
				links[spreadsheet.Ref{Row: r, Column: c}] = l
				budget--
			}
		}
	}
	// A cell of the tree takes many times the memory of a cell of the sheet,
	// so the rows are made as they are written.
	g := &flow.Grid{Widths: make([]int, len(cols))}
	g.Make = func(yield func(*flow.Row) bool) {
		for _, r := range rows {
			if check.Stopped() {
				return
			}
			row := &flow.Row{}
			for j, c := range cols {
				ref := spreadsheet.Ref{Row: r, Column: c}
				if covered[ref] {
					continue
				}
				cell := &flow.Cell{Column: j, ColSpan: 1, RowSpan: 1}
				if sp, ok := spans[ref]; ok {
					cell.RowSpan, cell.ColSpan = sp[0], sp[1]
				}
				if n, ok := find(cells, ref); ok {
					fill(w, s.CellAt(r, c), cell, cells[n].text, links[ref], defaultFont)
				}
				row.Cells = append(row.Cells, cell)
			}
			if !yield(row) {
				return
			}
		}
	}
	return g, nil
}

func rgb(w *spreadsheet.Workbook, c spreadsheet.Color) string {
	if c == (spreadsheet.Color{}) {
		return ""
	}
	v, ok := w.Styles().ResolveColor(c)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%06X", v&0xFFFFFF)
}

func format(w *spreadsheet.Workbook, f, base spreadsheet.Font) flow.Format {
	out := flow.Format{Bold: f.Bold, Italic: f.Italic, Strike: f.Strike, Underline: f.Underline != ""}
	switch f.VertAlign {
	case "superscript":
		out.Vert = 1
	case "subscript":
		out.Vert = -1
	}
	if f.Name != base.Name {
		out.Font = f.Name
	}
	if f.SizePoints != base.SizePoints && f.SizePoints > 0 && f.SizePoints < 1000 {
		out.Size = int(f.SizePoints*2 + 0.5)
	}
	if f.Color != base.Color {
		out.Color = rgb(w, f.Color)
	}
	return out
}

func fill(w *spreadsheet.Workbook, c spreadsheet.Cell, cell *flow.Cell, text string, link *flow.Link, base spreadsheet.Font) {
	st := c.Style()
	_, cell.Numeric = c.Number()
	if st.Fill.Pattern == "solid" {
		cell.Fill = rgb(w, st.Fill.Foreground)
	}
	switch st.Alignment.Vertical {
	case "top", "center":
		cell.VAlign = st.Alignment.Vertical
	}
	p := &flow.Block{Kind: flow.Paragraph}
	add := func(text string, f flow.Format) {
		for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if i > 0 {
				p.Inlines = append(p.Inlines, &flow.Inline{Kind: flow.Break, Format: f, Link: link})
			}
			p.AddText(line, f, link)
		}
	}
	font := st.Font
	if font == (spreadsheet.Font{}) {
		font = base
	}
	if runs := c.RichText(); len(runs) > 0 && rich(runs) == text {
		for _, r := range runs {
			f := font
			if r.Font != nil {
				f = *r.Font
			}
			add(r.Text, format(w, f, base))
		}
	} else {
		add(text, format(w, font, base))
	}
	cell.Blocks = []*flow.Block{p}
}

func rich(runs []spreadsheet.TextRun) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}
