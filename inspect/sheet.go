package inspect

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func (s *scanner) sheet() {
	sheets := s.d.Sheets()
	for _, sh := range sheets {
		if sh.State == "hidden" || sh.State == "veryHidden" {
			s.hiddenSheet(sheets, sh)
		}
	}
	for _, q := range s.d.Parts() {
		root := s.d.Root(q)
		for _, e := range scrub.Elements(root) {
			switch e.LocalName() {
			case "headerFooter":
				if e.NamespaceURI() == scrub.NSS && strings.TrimSpace(e.Text()) != "" {
					s.add(HeadersFooters, q, "page header or footer", 1, "", func() []string {
						var texts []string
						for c := range e.Elements() {
							texts = append(texts, c.Text())
						}
						if hf := e.Parent().Child(scrub.NSS, "legacyDrawingHF"); !hf.IsZero() {
							id, _ := hf.Attr(scrub.NSR, "id")
							s.d.DropRel(q, id)
						}
						scrub.Cut(e)
						return texts
					})
				}
			case "definedName", "table":
				if v, ok := e.Attr("", "comment"); ok && v != "" {
					s.add(Properties, q, "comment on a name", 1, "", func() []string { e.RemoveAttr("", "comment"); return nil })
				}
			case "scenario":
				for _, a := range []string{"user", "comment"} {
					if v, ok := e.Attr("", a); ok && v != "" {
						s.add(Properties, q, "scenario "+a, 1, "", func() []string { e.RemoveAttr("", a); return nil })
					}
				}
			case "fileSharing":
				if _, ok := e.Attr("", "userName"); ok {
					s.add(PersonalInformation, q, "user name", 1, "", func() []string {
						e.RemoveAttr("", "userName")
						return nil
					})
				}
			case "absPath":
				s.cut(PersonalInformation, q, "path of the last save", e)
			}
		}
	}
	for _, sh := range sheets {
		if sh.Part != nil {
			s.hiddenRows(sh.Part)
		}
	}
	s.hiddenNames()
	s.unusedStrings()
}

// formula is a place that names cells: a formula, a source or a location.
type formula struct {
	part *opc.Part
	node markup.Node
	text string
}

// uses is what the formulas of a workbook refer to, read once.
type uses struct {
	formulas []formula
	names    map[string]bool // identifiers in use, lower-cased
}

var identifier = regexp.MustCompile(`[\p{L}_\\][\p{L}\p{N}_.\\]*`)

func (s *scanner) uses() *uses {
	if s.used != nil {
		return s.used
	}
	u := &uses{names: map[string]bool{}}
	for _, q := range s.d.Parts() {
		for _, e := range scrub.Elements(s.d.Root(q)) {
			text := ""
			switch e.LocalName() {
			case "f", "formula", "formula1", "formula2", "definedName":
				text = e.Text()
			case "worksheetSource":
				if v := scrub.Val(e, "sheet"); v != "" {
					text = "'" + strings.ReplaceAll(v, "'", "''") + "'!A1"
				}
				u.names[strings.ToLower(scrub.Val(e, "name"))] = true
			case "hyperlink":
				text = scrub.Val(e, "location")
			}
			if text == "" {
				continue
			}
			u.formulas = append(u.formulas, formula{q, e, text})
			for _, name := range identifier.FindAllString(text, -1) {
				u.names[strings.ToLower(name)] = true
			}
		}
	}
	s.used = u
	return u
}

var sheetPrefix = regexp.MustCompile(`('(?:[^']|'')*'|[\p{L}\p{N}_.\[\]]+(?::[\p{L}\p{N}_.]+)?)!`)

// refersTo reports whether a formula names the sheet at index, directly or
// within a span of sheets.
func refersTo(formula string, sheets []scrub.Tab, index int) bool {
	find := func(name string) int {
		return slices.IndexFunc(sheets, func(s scrub.Tab) bool { return strings.EqualFold(s.Name, name) })
	}
	for _, m := range sheetPrefix.FindAllStringSubmatch(formula, -1) {
		name := m[1]
		if strings.HasPrefix(name, "'") {
			name = strings.ReplaceAll(name[1:len(name)-1], "''", "'")
		}
		first, last, span := strings.Cut(name, ":")
		a := find(first)
		b := a
		if span {
			b = find(last)
		}
		if a >= 0 && b >= 0 && index >= min(a, b) && index <= max(a, b) {
			return true
		}
	}
	return false
}

func (s *scanner) definedNames() []markup.Node {
	return scrub.Find(s.d.Root(s.d.Pkg.MainPart()).Child(scrub.NSS, "definedNames"), scrub.NSS, "definedName")
}

func (s *scanner) hiddenSheet(sheets []scrub.Tab, sh scrub.Tab) {
	index := slices.IndexFunc(sheets, func(o scrub.Tab) bool { return o.Node == sh.Node })
	u := s.uses()
	used := false
	for _, f := range u.formulas {
		if f.part == sh.Part || !refersTo(f.text, sheets, index) {
			continue
		}
		// A defined name pointing into the sheet counts only if it is itself
		// used.
		if f.node.LocalName() != "definedName" || u.names[strings.ToLower(scrub.Val(f.node, "name"))] {
			used = true
			break
		}
	}
	if used {
		s.add(HiddenSheets, sh.Part, "hidden sheet", 1, Referenced, nil)
		return
	}
	s.add(HiddenSheets, sh.Part, "hidden sheet", 1, "", func() []string { return s.removeSheet(sh) })
}

func (s *scanner) removeSheet(sh scrub.Tab) (texts []string) {
	if !scrub.Attached(sh.Node) {
		return nil
	}
	sheets := s.d.Sheets()
	index := slices.IndexFunc(sheets, func(o scrub.Tab) bool { return o.Node == sh.Node })
	if index < 0 || len(sheets) < 2 {
		return nil
	}
	table := s.d.Strings()
	for _, c := range s.d.Cells(sh.Part) {
		if i, ok := scrub.StringIndex(c.Node); ok && i < len(table) {
			texts = append(texts, scrub.ShownText(table[i]))
		} else {
			texts = append(texts, textsOf(c.Node)...)
		}
	}
	before := s.d.StringUse()
	for _, n := range s.definedNames() {
		if local, ok := n.Attr("", "localSheetId"); ok {
			if i, err := strconv.Atoi(local); err == nil && i == index {
				scrub.Cut(n)
			} else if err == nil && i > index {
				_ = n.SetAttr("", "localSheetId", strconv.Itoa(i-1))
			}
		} else if refersTo(n.Text(), sheets, index) {
			scrub.Cut(n)
		}
	}
	visible := slices.IndexFunc(sheets, func(o scrub.Tab) bool { return o.State == "" || o.State == "visible" })
	if visible > index {
		visible--
	}
	for _, v := range scrub.Find(s.d.Root(s.d.Pkg.MainPart()), scrub.NSS, "workbookView") {
		for _, a := range []string{"activeTab", "firstSheet"} {
			if old, ok := v.Attr("", a); ok {
				i, _ := strconv.Atoi(old)
				switch {
				case i == index:
					i = max(visible, 0)
				case i > index:
					i--
				}
				_ = v.SetAttr("", a, strconv.Itoa(i))
			}
		}
	}
	s.d.DropRel(s.d.Pkg.MainPart(), sh.ID)
	s.d.DropCalcChain()
	s.d.DropTitles()
	s.blankStrings(before)
	return texts
}

// blankStrings empties the shared strings that lost their last cell.
func (s *scanner) blankStrings(before map[int]int) {
	table, now := s.d.Strings(), s.d.StringUse()
	for i := range before {
		if now[i] == 0 && i < len(table) {
			scrub.EmptyString(table[i])
		}
	}
}

func (s *scanner) unusedStrings() {
	use := s.d.StringUse()
	for i, si := range s.d.Strings() {
		if use[i] == 0 && scrub.ShownText(si) != "" {
			q := s.d.Related(s.d.Pkg.MainPart(), "sharedStrings")[0]
			s.add(HiddenText, q, "string no cell shows", 1, "", func() []string {
				text := scrub.ShownText(si)
				scrub.EmptyString(si)
				return []string{text}
			})
		}
	}
}

// hiddenRows finds the hidden rows and columns of a sheet. Removing clears
// their cells and shows them, so that no reference moves.
func (s *scanner) hiddenRows(q *opc.Part) {
	root := s.d.Root(q)
	var rows []markup.Node
	var cols []markup.Node
	hiddenRow := map[int]bool{}
	var stored []int // the rows that have an element
	row := 0
	for r := range root.Child(scrub.NSS, "sheetData").Elements() {
		if _, n, ok := scrub.Ref(scrub.Val(r, "r")); ok {
			row = n
		} else {
			row++
		}
		stored = append(stored, row)
		if v := scrub.Val(r, "hidden"); v == "1" || v == "true" || none(scrub.Val(r, "ht")) {
			rows = append(rows, r)
			hiddenRow[row] = true
		}
	}
	var spans []scrub.Range
	for _, c := range scrub.Find(root, scrub.NSS, "col") {
		if v := scrub.Val(c, "hidden"); v == "1" || v == "true" || none(scrub.Val(c, "width")) {
			cols = append(cols, c)
			lo, _ := strconv.Atoi(scrub.Val(c, "min"))
			hi, _ := strconv.Atoi(scrub.Val(c, "max"))
			spans = append(spans, scrub.Range{Col1: lo, Row1: 1, Col2: hi, Row2: scrub.MaxRow})
		}
	}
	// With rows hidden by default, one without an element is hidden (ECMA-376
	// Part 1, 18.3.1.81). It has no cells, but links can point from it.
	var links []markup.Node
	if v := scrub.Val(root.Child(scrub.NSS, "sheetFormatPr"), "zeroHeight"); v == "1" || v == "true" {
		slices.Sort(stored)
		for _, h := range scrub.Find(root, scrub.NSS, "hyperlink") {
			if rg, ok := scrub.ParseRange(scrub.Val(h, "ref")); ok {
				if i, _ := slices.BinarySearch(stored, rg.Row1); i == len(stored) || stored[i] > rg.Row2 {
					links = append(links, h)
				}
			}
		}
	}
	if len(rows)+len(cols)+len(links) == 0 {
		return
	}
	gone := func(col, row int) bool {
		return hiddenRow[row] || slices.ContainsFunc(spans, func(r scrub.Range) bool { return r.Has(col, row) })
	}
	// Cells of tables and PivotTables are shown with their contents: clearing
	// them would damage the table.
	var tables []scrub.Range
	for _, kind := range []string{"table", "pivotTable"} {
		for _, t := range s.d.Related(q, kind) {
			r := s.d.Root(t)
			ref := scrub.Val(r, "ref")
			if kind == "pivotTable" {
				ref = scrub.Val(r.Child(scrub.NSS, "location"), "ref")
			}
			if rg, ok := scrub.ParseRange(ref); ok {
				tables = append(tables, rg)
			}
		}
	}
	inTable := func(col, row int) bool {
		return slices.ContainsFunc(tables, func(r scrub.Range) bool { return r.Has(col, row) })
	}
	cells := s.d.Cells(q)
	shown := map[string]bool{} // shared formulas that a shown cell reads
	for _, c := range cells {
		if f := c.Node.Child(scrub.NSS, "f"); scrub.Val(f, "t") == "shared" && !gone(c.Col, c.Row) {
			shown[scrub.Val(f, "si")] = true
		}
	}
	for _, c := range cells {
		f := c.Node.Child(scrub.NSS, "f")
		if gone(c.Col, c.Row) && scrub.Val(f, "t") == "shared" && scrub.Val(f, "ref") != "" && shown[scrub.Val(f, "si")] {
			s.add(HiddenRowsColumns, q, "shared formula continuing into shown cells", 1, Unsupported, nil)
			return
		}
	}
	if slices.ContainsFunc(cells, func(c scrub.Cell) bool { return gone(c.Col, c.Row) && inTable(c.Col, c.Row) }) {
		s.add(HiddenRowsColumns, q, "hidden cells of a table", 1, Referenced, nil)
	}
	s.add(HiddenRowsColumns, q, "hidden rows or columns", len(rows)+len(cols)+len(links), "", func() (texts []string) {
		before := s.d.StringUse()
		table := s.d.Strings()
		formulas := false
		for _, c := range s.d.Cells(q) {
			if !gone(c.Col, c.Row) || inTable(c.Col, c.Row) {
				continue
			}
			if i, ok := scrub.StringIndex(c.Node); ok && i < len(table) {
				texts = append(texts, scrub.ShownText(table[i]))
			} else {
				texts = append(texts, textsOf(c.Node)...)
			}
			formulas = formulas || !c.Node.Child(scrub.NSS, "f").IsZero()
			scrub.ClearCell(c.Node)
		}
		for _, n := range append(rows, cols...) {
			n.RemoveAttr("", "hidden")
			for _, size := range [][2]string{{"ht", "customHeight"}, {"width", "customWidth"}} {
				if none(scrub.Val(n, size[0])) {
					n.RemoveAttr("", size[0])
					n.RemoveAttr("", size[1])
				}
			}
		}
		for _, h := range links {
			texts = append(texts, scrub.Val(h, "tooltip"), scrub.Val(h, "display"))
			scrub.Cut(h)
		}
		for _, h := range scrub.Find(root, scrub.NSS, "hyperlink") {
			rg, ok := scrub.ParseRange(scrub.Val(h, "ref"))
			if ok && (slices.ContainsFunc(spans, rg.Overlaps) || hiddenRow[rg.Row1]) {
				scrub.Cut(h)
			}
		}
		if formulas {
			s.d.DropCalcChain()
		}
		s.blankStrings(before)
		return texts
	})
}

func (s *scanner) hiddenNames() {
	for _, n := range s.definedNames() {
		v, name := scrub.Val(n, "hidden"), scrub.Val(n, "name")
		if v != "1" && v != "true" || strings.HasPrefix(name, "_xlnm.") {
			continue
		}
		q := s.d.Pkg.MainPart()
		if s.uses().names[strings.ToLower(name)] {
			s.add(HiddenNames, q, "hidden name", 1, Referenced, nil)
			continue
		}
		s.cut(HiddenNames, q, "hidden name", n)
	}
}

var externalRef = regexp.MustCompile(`\[\d+\]`)

// externalFormulas turns the formulas that read other workbooks into their
// last values, and removes the names that point there.
func (s *scanner) externalFormulas() {
	dropped := false
	for _, sh := range s.d.Sheets() {
		shared := map[string]bool{}
		for _, c := range s.d.Cells(sh.Part) {
			f := c.Node.Child(scrub.NSS, "f")
			if f.IsZero() {
				continue
			}
			si := scrub.Val(f, "si")
			if externalRef.MatchString(f.Text()) || scrub.Val(f, "t") == "shared" && shared[si] {
				if si != "" {
					shared[si] = true
				}
				_ = f.Remove()
				dropped = true
			}
		}
	}
	if dropped {
		s.d.DropCalcChain()
	}
	for _, n := range s.definedNames() {
		if externalRef.MatchString(n.Text()) {
			scrub.Cut(n)
		}
	}
}

// unbindTables makes plain tables of the ones a query fills.
func (s *scanner) unbindTables() {
	for _, q := range s.d.Parts() {
		root := s.d.Root(q)
		if !root.Is(scrub.NSS, "table") || scrub.Val(root, "tableType") != "queryTable" {
			continue
		}
		for _, e := range scrub.Elements(root) {
			for _, a := range []string{"tableType", "connectionId", "queryTableFieldId", "uniqueName"} {
				e.RemoveAttr("", a)
			}
		}
	}
}

func (s *scanner) noteShapes(sheet *opc.Part) {
	s.d.DropNoteShapes(sheet, func(int, int) bool { return true })
}

// none reports a row height or column width of nothing, which hides as surely
// as the attribute that says so.
func none(size string) bool {
	v, err := strconv.ParseFloat(size, 64)
	return err == nil && v == 0
}
