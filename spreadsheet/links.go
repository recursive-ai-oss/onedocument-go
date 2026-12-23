package spreadsheet

import (
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// listed returns the items of one list element of the sheet, such as the
// mergeCell elements of mergeCells.
func (s *Sheet) listed(list, item string) []markup.Node {
	var out []markup.Node
	for l := range s.root().Elements() {
		if l.Is(nsMain, list) {
			for n := range l.Elements() {
				if n.Is(nsMain, item) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// addListed appends an item to a list of the sheet, making the list if need
// be and keeping its count where it has one.
func (s *Sheet) addListed(list string, counted bool, item *elem) error {
	l, err := ensure(s.frame.Root(), worksheetOrder, list)
	if err != nil {
		return err
	}
	if _, err := appendElem(l, item); err != nil {
		return err
	}
	if counted {
		recount(l)
	}
	s.changed()
	return nil
}

// recount sets the count of a list, or removes a list that has become empty.
func recount(list markup.Node) {
	n := 0
	for range list.Elements() {
		n++
	}
	if n == 0 {
		list.Remove()
		return
	}
	if _, ok := list.Attr("", "count"); ok || list.LocalName() == "mergeCells" || list.LocalName() == "dataValidations" {
		list.SetAttr("", "count", strconv.Itoa(n))
	}
}

// removeListed removes an item and, with its last one, the list.
func (s *Sheet) removeListed(item markup.Node) {
	list := item.Parent()
	item.Remove()
	recount(list)
	s.changed()
}

// MergedCells returns the merged ranges.
func (s *Sheet) MergedCells() []Range {
	var out []Range
	for _, n := range s.listed("mergeCells", "mergeCell") {
		if g, err := ParseRange(attr(n, "ref")); err == nil {
			out = append(out, g)
		}
	}
	return out
}

// Merge makes a range of more than one cell show as one. As in Excel, the top
// left cell keeps its content and the others are emptied; they keep their
// formats. Ranges that overlap a merged range, a table or an array formula of
// several cells are refused.
func (s *Sheet) Merge(g Range) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !g.Valid() || g.From == g.To {
		return invalid("xlsx.invalid-range", "a merge needs a range of two cells or more")
	}
	for _, o := range s.MergedCells() {
		if o.Overlaps(g) {
			return invalid("xlsx.overlap", "the range overlaps the merged range "+o.String())
		}
	}
	for _, t := range s.Tables() {
		if t.Range().Overlaps(g) {
			return invalid("xlsx.overlap", "cells of a table cannot be merged")
		}
	}
	for _, a := range s.data.arrays {
		if a.From != a.To && a.Overlaps(g) {
			return invalid("xlsx.overlap", "cells of an array formula cannot be merged")
		}
	}
	for _, c := range s.stored(g) {
		if c.ref != g.From {
			if err := c.Clear(); err != nil {
				return err
			}
		}
	}
	if err := s.addListed("mergeCells", true, el("mergeCell", "ref", g.stored())); err != nil {
		return err
	}
	s.wb.stale()
	return nil
}

// Unmerge removes the merged ranges that overlap g and reports how many.
func (s *Sheet) Unmerge(g Range) int {
	removed := 0
	for _, n := range s.listed("mergeCells", "mergeCell") {
		if o, err := ParseRange(attr(n, "ref")); err == nil && o.Overlaps(g) {
			s.removeListed(n)
			s.wb.stale()
			removed++
		}
	}
	return removed
}

// Hyperlink is a link on a range of cells: to an address outside the
// workbook, to a place in it, or both.
type Hyperlink struct {
	Range Range
	// URL is the address outside the workbook.
	URL string
	// Location is a place in the target, such as "'Sheet 2'!A1" or a name.
	Location string
	Display  string
	Tooltip  string
}

// Hyperlinks returns the links of the sheet.
func (s *Sheet) Hyperlinks() []Hyperlink {
	var out []Hyperlink
	for _, n := range s.listed("hyperlinks", "hyperlink") {
		g, err := ParseRange(attr(n, "ref"))
		if err != nil {
			continue
		}
		h := Hyperlink{Range: g, Location: attr(n, "location"), Display: attr(n, "display"), Tooltip: attr(n, "tooltip")}
		if id, ok := n.Attr(nsRel, "id"); ok {
			if rels, err := s.part.Relationships(); err == nil {
				if rel, ok := rels.ByID(id); ok {
					h.URL = rel.Target
				}
			}
		}
		out = append(out, h)
	}
	return out
}

// SetHyperlink links a range, replacing the links that overlap it. The cells
// keep their content and format.
func (s *Sheet) SetHyperlink(h Hyperlink) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !h.Range.Valid() || h.URL == "" && h.Location == "" {
		return invalid("xlsx.hyperlink", "a hyperlink needs a range and somewhere to go")
	}
	s.RemoveHyperlinks(h.Range)
	e := el("hyperlink", "ref", h.Range.stored())
	if h.URL != "" {
		rels, err := s.part.Relationships()
		if err != nil {
			return err
		}
		rel := rels.AddExternal(relType(s.wb.pkg, relHyperlink), h.URL)
		e.set(relPrefix(s.frame.Root(), s.wb.pkg.Strict())+":id", rel.ID)
	}
	e.opt("location", h.Location).opt("display", h.Display).opt("tooltip", h.Tooltip)
	return s.addListed("hyperlinks", false, e)
}

// RemoveHyperlinks removes the links that overlap g and reports how many.
func (s *Sheet) RemoveHyperlinks(g Range) int {
	removed := 0
	for _, n := range s.listed("hyperlinks", "hyperlink") {
		if o, err := ParseRange(attr(n, "ref")); err == nil && o.Overlaps(g) {
			s.removeHyperlink(n)
			removed++
		}
	}
	return removed
}

func (s *Sheet) removeHyperlink(n markup.Node) {
	id, ok := n.Attr(nsRel, "id")
	s.removeListed(n)
	if !ok {
		return
	}
	for _, o := range s.listed("hyperlinks", "hyperlink") {
		if other, _ := o.Attr(nsRel, "id"); other == id {
			return
		}
	}
	if rels, err := s.part.Relationships(); err == nil {
		rels.Remove(id)
	}
}

// AutoFilter returns the range that has filter buttons.
func (s *Sheet) AutoFilter() (Range, bool) {
	g, err := ParseRange(attr(s.root().Child(nsMain, "autoFilter"), "ref"))
	return g, err == nil
}

const filterName = "_xlnm._FilterDatabase"

// SetAutoFilter gives the first row of the range filter buttons. A filter
// already there is replaced, with its criteria. A range that overlaps a table,
// which has filter buttons of its own, is refused.
func (s *Sheet) SetAutoFilter(g Range) error {
	if err := s.Load(); err != nil {
		return err
	}
	if !g.Valid() {
		return invalid("xlsx.invalid-range", "not a range")
	}
	for _, t := range s.Tables() {
		if t.Range().Overlaps(g) {
			return invalid("xlsx.overlap", "the range overlaps the table "+t.Name())
		}
	}
	if _, err := replaceChild(s.frame.Root(), worksheetOrder, el("autoFilter", "ref", g.stored())); err != nil {
		return err
	}
	s.changed()
	return s.wb.DefineName(DefinedName{Name: filterName, Sheet: s.name, Hidden: true,
		Formula: quoteSheet(s.name) + "!" + absolute(g)})
}

// RemoveAutoFilter removes the filter buttons. Rows that the filter hid stay
// hidden.
func (s *Sheet) RemoveAutoFilter() {
	if s.ok() && removeChild(s.frame.Root(), "autoFilter") {
		s.changed()
		s.wb.RemoveName(filterName, s.name)
	}
}
