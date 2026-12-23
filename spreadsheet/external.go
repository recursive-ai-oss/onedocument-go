package spreadsheet

import (
	"cmp"
	"context"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// External links (ECMA-376 Part 1, 18.14): the workbooks formulas refer to,
// and the values the file keeps of their cells.

// ExternalLink is another workbook that formulas refer to.
type ExternalLink struct {
	// Index is the number formulas write for it, as in [1]Data!A1.
	Index int
	// Target is its address as the file records it.
	Target string
	// Sheets are the names of its sheets.
	Sheets []string
	// CachedCells is the number of its cells the file keeps a value of.
	CachedCells int
}

type link struct {
	ExternalLink
	part  *xpart
	cache map[string]map[Ref]calc.Value // by sheet name in lower case
	live  *Workbook
	read  map[string]map[Ref]bool // cells read from live
}

type linkSet struct{ links []*link }

// ExternalLinks returns the other workbooks the file refers to.
func (w *Workbook) ExternalLinks() []ExternalLink {
	var out []ExternalLink
	for _, l := range w.readLinks() {
		out = append(out, l.ExternalLink)
	}
	return out
}

func (w *Workbook) readLinks() []*link {
	var out []*link
	rels := w.main()
	index := 0
	// The links are read again each time they are asked for, and reported once.
	first := w.linksRead.CompareAndSwap(false, true)
	defect := func(part, msg string) {
		if first {
			w.defect("xlsx.external-link", diag.Dropped, part, msg)
		}
	}
	for n := range w.book.root().Child(nsMain, "externalReferences").Elements() {
		if !n.Is(nsMain, "externalReference") {
			continue
		}
		index++
		l := &link{ExternalLink: ExternalLink{Index: index}, cache: map[string]map[Ref]calc.Value{}}
		out = append(out, l)
		id, _ := n.Attr(nsRel, "id")
		rel, ok := rels.ByID(id)
		var p *opc.Part
		if ok {
			p = rels.Part(rel)
		}
		if p == nil {
			defect(w.book.part.Name(), "an external link has no part")
			continue
		}
		x, err := w.xml(p)
		if err != nil {
			defect(p.Name(), "an external link cannot be read")
			continue
		}
		l.part = x
		w.readLink(l, p)
	}
	return out
}

func (w *Workbook) readLink(l *link, p *opc.Part) {
	book := l.part.root().Child(nsMain, "externalBook")
	if rels, err := p.Relationships(); err == nil {
		id, _ := book.Attr(nsRel, "id")
		if rel, ok := rels.ByID(id); ok {
			l.Target = rel.Target
		}
	}
	for n := range book.Child(nsMain, "sheetNames").Elements() {
		l.Sheets = append(l.Sheets, attr(n, "val"))
	}
	for data := range book.Child(nsMain, "sheetDataSet").Elements() {
		i := attrInt(data, "sheetId", -1)
		if i < 0 || i >= len(l.Sheets) {
			continue
		}
		cells := map[Ref]calc.Value{}
		for row := range data.Elements() {
			for c := range row.Elements() {
				at, err := ParseRef(attr(c, "r"))
				if err != nil {
					continue
				}
				v := c.Child(nsMain, "v")
				if v.IsZero() {
					continue
				}
				text := textOf(v)
				var value Value
				switch attr(c, "t") {
				case "b":
					value = Value{Type: Bool, Bool: isTrue(text)}
				case "e":
					value = Value{Type: Error, Text: text}
				case "str", "s":
					value = Value{Type: String, Text: decodeText(text)}
				default:
					f, ok := parseNumber([]byte(text))
					if !ok {
						continue
					}
					value = Value{Type: Number, Number: f}
				}
				cells[at] = calcValue(value)
			}
		}
		l.CachedCells += len(cells)
		l.cache[strings.ToLower(l.Sheets[i])] = cells
	}
}

// openLinks reads the links and asks the caller for their workbooks.
func (w *Workbook) openLinks(ctx context.Context, cfg calcConfig) *linkSet {
	set := &linkSet{w.readLinks()}
	if cfg.external == nil {
		return set
	}
	for _, l := range set.links {
		if l.Target == "" {
			continue
		}
		book, err := cfg.external(ctx, l.Target)
		if err != nil {
			w.log.Add(diag.Defect{Code: "calc.external-unavailable", Severity: diag.Repaired,
				Message: "the workbook " + strconv.Quote(l.Target) + " could not be opened, so the stored values are used: " + err.Error()})
			continue
		}
		if book != nil {
			// Its sheets are read now, before formulas do so at once.
			book.loadAll()
			l.live, l.read = book, map[string]map[Ref]bool{}
		}
	}
	return set
}

// resolver returns the cells of the workbook a reference names, by number or
// by file name.
func (s *linkSet) resolver(book string) (calc.Resolver, bool) {
	l := s.find(book)
	switch {
	case l == nil:
		return nil, false
	case l.live != nil:
		return liveBook{l.live.Resolver()}, true
	}
	return cachedBook{l}, true
}

func (s *linkSet) find(book string) *link {
	for _, l := range s.links {
		if strconv.Itoa(l.Index) == book || l.Target != "" && strings.EqualFold(path.Base(l.Target), book) {
			return l
		}
	}
	return nil
}

// note records which cells of supplied workbooks were read.
func (s *linkSet) note(areas []calc.Area) {
	for _, a := range areas {
		l := s.find(a.Book)
		if l == nil || l.live == nil {
			continue
		}
		name := strings.ToLower(a.Sheet)
		cells := l.read[name]
		if cells == nil {
			cells = map[Ref]bool{}
			l.read[name] = cells
		}
		if a.Row1 == a.Row2 && a.Column1 == a.Column2 {
			cells[Ref{a.Row1, a.Column1}] = true
			continue
		}
		liveBook{l.live.Resolver()}.Cells(a, func(row, col int, _ calc.Value) bool {
			cells[Ref{row, col}] = true
			return true
		})
	}
}

// liveBook is a supplied workbook as formulas of another read it.
type liveBook struct{ *Resolver }

// Cells implements calc.Resolver; the area names the workbook by its link.
func (b liveBook) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	a.Book = ""
	b.Resolver.Cells(a, visit)
}

// cachedBook is a linked workbook as far as the file holds it.
type cachedBook struct{ l *link }

func (b cachedBook) Cell(c calc.Cell) calc.Value {
	return b.l.cache[strings.ToLower(c.Sheet)][Ref{c.Row, c.Column}]
}

func (b cachedBook) Cells(a calc.Area, visit func(row, col int, v calc.Value) bool) {
	cells := b.l.cache[strings.ToLower(a.Sheet)]
	refs := slices.DeleteFunc(sortedRefs(cells), func(r Ref) bool {
		return r.Row < a.Row1 || r.Row > a.Row2 || r.Column < a.Column1 || r.Column > a.Column2
	})
	for _, at := range refs {
		if !visit(at.Row, at.Column, cells[at]) {
			return
		}
	}
}

func (b cachedBook) Sheets() []string { return b.l.Sheets }

func sortedRefs[V any](m map[Ref]V) []Ref {
	return slices.SortedFunc(maps.Keys(m), func(a, b Ref) int {
		return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Column, b.Column))
	})
}

// writeLinkCaches keeps in the file the values that were read from supplied
// workbooks, so that they are there when those are not.
func (r *run) writeLinkCaches() {
	for _, l := range r.links.links {
		if l.live == nil || l.part == nil {
			continue
		}
		book := l.part.root().Child(nsMain, "externalBook")
		changed := false
		for i, name := range l.Sheets {
			read := l.read[strings.ToLower(name)]
			if len(read) == 0 {
				continue
			}
			cells := maps.Clone(l.cache[strings.ToLower(name)])
			if cells == nil {
				cells = map[Ref]calc.Value{}
			}
			differs := false
			for at := range read {
				v := l.live.Resolver().Cell(calc.Cell{Sheet: name, Row: at.Row, Column: at.Column})
				if sameValue(v, cells[at]) {
					continue
				}
				differs = true
				if v.IsBlank() {
					delete(cells, at)
				} else {
					cells[at] = v
				}
			}
			if differs && writeSheetData(book, i, cells) == nil {
				changed = true
			}
		}
		if changed {
			l.part.touch()
		}
	}
}

func sameValue(a, b calc.Value) bool {
	return a.Kind() == b.Kind() && a.Num() == b.Num() && a.Str() == b.Str() && a.Err() == b.Err()
}

var externalBookOrder = []string{"sheetNames", "definedNames", "sheetDataSet"}

// writeSheetData replaces the cached cells of the sheet numbered id.
func writeSheetData(book markup.Node, id int, cells map[Ref]calc.Value) error {
	data := el("sheetData", "sheetId", strconv.Itoa(id))
	var row *elem
	last := 0
	for _, at := range sortedRefs(cells) {
		if at.Row != last {
			row, last = el("row", "r", strconv.Itoa(at.Row)), at.Row
			data.add(row)
		}
		cell := el("cell", "r", at.String())
		v := cells[at]
		var text string
		switch v.Kind() {
		case calc.KindNumber:
			text = string(appendNumber(nil, v.Num()))
		case calc.KindBool:
			cell.set("t", "b")
			text = "0"
			if v.Bool() {
				text = "1"
			}
		case calc.KindError:
			cell.set("t", "e")
			text = v.Err().String()
		default:
			cell.set("t", "str")
			text = encodeText(v.Str())
		}
		row.add(cell.add(textElem("v", text)))
	}
	set, err := ensure(book, externalBookOrder, "sheetDataSet")
	if err != nil {
		return err
	}
	for old := range set.Elements() {
		if old.Is(nsMain, "sheetData") && attrInt(old, "sheetId", -1) == id {
			_, err := old.ReplaceXML(data.xml(set.Prefix()))
			return err
		}
	}
	_, err = appendElem(set, data)
	return err
}
