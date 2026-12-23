package spreadsheet

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/markup"
)

// GETPIVOTDATA reads what a pivot table shows: its stored rowItems and
// colItems say which path each row and column stands for, and the answer is
// the cell where the two meet.

type pvShownLine struct {
	items []int // per level of the axis: item positions, or the data field
	kind  string
	data  int // or -1
}

type pvShown struct {
	sheet              *Sheet
	body               Range
	model              *pvModel
	rows, cols         []pvShownLine
	firstRow, firstCol int
}

// storedLines reads rowItems or colItems.
func storedLines(list markup.Node, axis []int) []pvShownLine {
	var out []pvShownLine
	var last []int
	for n := range list.Elements() {
		l := pvShownLine{kind: attr(n, "t"), data: -1}
		if l.kind == "" {
			l.kind = "data"
		}
		repeated := max(0, min(attrInt(n, "r", 0), len(last)))
		l.items = slices.Clone(last[:repeated])
		for x := range n.Elements() {
			if x.Is(nsMain, "x") && len(l.items) < len(axis) {
				l.items = append(l.items, attrInt(x, "v", 0))
			}
		}
		last = l.items
		if k := slices.Index(axis, pivotDataPseudo); k >= 0 {
			if k < len(l.items) {
				l.data = l.items[k]
			}
			if n.Child(nsMain, "x").IsZero() || l.kind == "grand" || k >= len(l.items) {
				l.data = attrInt(n, "i", 0)
			}
		}
		if l.kind == "grand" {
			l.items = nil
		}
		out = append(out, l)
	}
	return out
}

func computedLines(lines []pvLine) []pvShownLine {
	out := make([]pvShownLine, len(lines))
	for i, l := range lines {
		out[i] = pvShownLine{l.items, l.kind, l.data}
		if l.kind == "grand" {
			out[i].items = nil
		}
	}
	return out
}

func (p *PivotTable) shown() (*pvShown, error) {
	t, c, err := p.load()
	if err != nil {
		return nil, err
	}
	root := p.root()
	location := root.Child(nsMain, "location")
	out := &pvShown{sheet: p.s, body: t.body, model: &pvModel{c: c, t: t},
		firstRow: attrInt(location, "firstDataRow", 1), firstCol: attrInt(location, "firstDataCol", 1)}
	rows, cols := root.Child(nsMain, "rowItems"), root.Child(nsMain, "colItems")
	if !rows.IsZero() && (!cols.IsZero() || len(t.cols) == 0) {
		out.rows, out.cols = storedLines(rows, t.rows), storedLines(cols, t.cols)
		if len(out.cols) == 0 {
			out.cols = []pvShownLine{{kind: "data", data: -1}}
		}
		return out, nil
	}
	// A file need not store the lines: lay the stored records out again.
	m, err := newPivotModel(c, t)
	if err != nil {
		return nil, err
	}
	v, err := m.layout()
	if err != nil {
		return nil, err
	}
	out.model, out.rows, out.cols = m, computedLines(v.rows), computedLines(v.cols)
	return out, nil
}

// pivotTables indexes the pivot tables of a sheet.
func (r *Resolver) pivotsOf(s *Sheet) []*pvShown {
	r.pivotMu.Lock()
	defer r.pivotMu.Unlock()
	list, ok := r.pivots[s]
	if !ok {
		for _, p := range s.PivotTables() {
			if shown, err := p.shown(); err == nil {
				list = append(list, shown)
			}
		}
		if r.pivots == nil {
			r.pivots = map[*Sheet][]*pvShown{}
		}
		r.pivots[s] = list
	}
	return list
}

// PivotData implements [calc.PivotResolver]. It answers from what the table
// lying in area shows, so it follows the source only after a refresh.
func (r *Resolver) PivotData(_ calc.Cell, area calc.Area, field string, items []calc.PivotItem) (calc.Value, bool) {
	v, _, ok := r.pivotData(area, field, items)
	return v, ok
}

// pivotData also gives the cells the answer depends on.
func (r *Resolver) pivotData(area calc.Area, field string, items []calc.PivotItem) (calc.Value, calc.Area, bool) {
	s := r.sheet(area.Sheet)
	if s == nil || area.Book != "" {
		return calc.Value{}, calc.Area{}, false
	}
	at := Ref{area.Row1, area.Column1}
	for _, p := range r.pivotsOf(s) {
		if !p.body.Contains(at) {
			continue
		}
		covered := calc.Area{Sheet: s.name, Row1: p.body.From.Row, Column1: p.body.From.Column, Row2: p.body.To.Row, Column2: p.body.To.Column}
		v, ok := p.lookup(field, items)
		return v, covered, ok
	}
	return calc.Value{}, calc.Area{}, false
}

type pvWanted struct {
	field int
	item  Value
}

func (p *pvShown) lookup(field string, items []calc.PivotItem) (calc.Value, bool) {
	m := p.model
	t, c := m.t, m.c
	d := t.dataIndex(c, field)
	if d < 0 {
		return calc.Value{}, false
	}
	var rows, cols []pvWanted
	for _, item := range items {
		i := c.field(item.Field)
		if i < 0 {
			i = slices.IndexFunc(t.fields, func(f *pvTField) bool { return f.caption != "" && strings.EqualFold(f.caption, item.Field) })
		}
		if i < 0 {
			return calc.Value{}, false
		}
		var want Value
		switch item.Item.Kind() {
		case calc.KindNumber:
			want = Value{Type: Number, Number: item.Item.Num()}
		case calc.KindBool:
			want = Value{Type: Bool, Bool: item.Item.Bool()}
		case calc.KindText:
			want = Value{Type: String, Text: item.Item.Str()}
		default:
			return calc.Value{}, false
		}
		switch {
		case slices.Contains(t.rows, i):
			rows = append(rows, pvWanted{i, want})
		case slices.Contains(t.cols, i):
			cols = append(cols, pvWanted{i, want})
		default:
			// A page field answers only for the one item it shows.
			at := slices.IndexFunc(t.pages, func(page pvPage) bool { return page.field == i })
			if at < 0 {
				return calc.Value{}, false
			}
			var showing []int
			for pos, it := range t.fields[i].items {
				if t.pages[at].item != nil && it.key == *t.pages[at].item || t.pages[at].item == nil && !it.hidden {
					showing = append(showing, pos)
				}
			}
			if len(showing) != 1 || !m.matches(i, showing[0], want) {
				return calc.Value{}, false
			}
		}
	}
	// find gives the lines of an axis that stand for exactly the wanted
	// items of its outer fields, subtotals first.
	find := func(lines []pvShownLine, axis []int, wanted []pvWanted) []int {
		var real []int
		for _, i := range axis {
			if i >= 0 {
				real = append(real, i)
			}
		}
		if len(wanted) > len(real) {
			return nil
		}
		for _, i := range real[:len(wanted)] {
			if !slices.ContainsFunc(wanted, func(w pvWanted) bool { return w.field == i }) {
				return nil
			}
		}
		var out, rest []int
	lines:
		for n, l := range lines {
			if l.data >= 0 && l.data != d {
				continue
			}
			switch {
			case len(real) == 0:
				out = append(out, n)
				continue
			case len(wanted) == 0:
				if l.kind == "grand" {
					out = append(out, n)
				}
				continue
			case l.kind != "data" && l.kind != "default":
				continue
			}
			matched := 0
			for level, pos := range l.items {
				if level >= len(axis) || axis[level] < 0 {
					continue
				}
				i := axis[level]
				k := slices.IndexFunc(wanted, func(w pvWanted) bool { return w.field == i })
				if k < 0 || pos < 0 || pos >= len(t.fields[i].items) || !m.matches(i, pos, wanted[k].item) {
					continue lines
				}
				matched++
			}
			switch {
			case matched != len(wanted):
			case l.kind == "default":
				out = append(out, n)
			default:
				rest = append(rest, n)
			}
		}
		return append(out, rest...)
	}
	for _, row := range find(p.rows, t.rows, rows) {
		for _, col := range find(p.cols, t.cols, cols) {
			at := Ref{p.body.From.Row + p.firstRow + row, p.body.From.Column + p.firstCol + col}
			if !at.Valid() {
				continue
			}
			if v := (Cell{s: p.sheet, ref: at}).Value(); v.Type != Empty {
				return calcValue(v), true
			}
		}
	}
	return calc.Value{}, false
}
