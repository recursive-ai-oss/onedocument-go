package xlsb

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/internal/pyscript"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}

func attrInt(n markup.Node, name string, def int) int {
	if v, ok := n.Attr("", name); ok {
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i
		}
	}
	return def
}

func attrFloat(n markup.Node, name string, def float64) float64 {
	if v, ok := n.Attr("", name); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func attrBool(n markup.Node, name string, def bool) bool {
	if v, ok := n.Attr("", name); ok {
		return v == "1" || v == "true" || v == "on"
	}
	return def
}

func relID(n markup.Node) string {
	v, _ := n.Attr(nsRel, "id")
	return v
}

func child(n markup.Node, name string) markup.Node { return n.Child(nsMain, name) }

// children returns the elements of one name inside an element.
func children(n markup.Node, name string) []markup.Node {
	var out []markup.Node
	if n.IsZero() {
		return nil
	}
	for c := range n.Elements() {
		if c.Is(nsMain, name) {
			out = append(out, c)
		}
	}
	return out
}

// unescape decodes the _xHHHH_ form of characters (ECMA-376 Part 1,
// 22.9.2.19).
func unescape(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var units []byte
	var out []byte
	flush := func() {
		out = appendUTF8(out, units)
		units = units[:0]
	}
	for i := 0; i < len(s); {
		if s[i] == '_' && isCharCode(s[i:]) {
			v, _ := strconv.ParseUint(s[i+2:i+6], 16, 16)
			units = append(units, byte(v), byte(v>>8))
			i += 7
			continue
		}
		flush()
		out = append(out, s[i])
		i++
	}
	flush()
	return string(out)
}

// workbookModel reads what the other parts refer to: sheets, names, tables and
// the other workbooks.
func (e *exporter) workbookModel(main *opc.Part) error {
	root, err := e.parse(main)
	if err != nil {
		return err
	}
	e.book = root
	rels, err := main.Relationships()
	if err != nil {
		return err
	}
	for i, n := range children(child(root, "sheets"), "sheet") {
		s := &exportSheet{name: attr(n, "name"), rel: relID(n), id: attrInt(n, "sheetId", i+1),
			state: max(0, slices.Index(sheetStates, attr(n, "state")))}
		if rel, ok := rels.ByID(s.rel); ok {
			s.part = rels.Part(rel)
		}
		e.sheets = append(e.sheets, s)
	}
	if err := e.externalBooks(root, rels); err != nil {
		return err
	}
	e.sheetNumbers()
	if err := e.readTables(); err != nil {
		return err
	}
	e.definedNames()
	return nil
}

// externalBooks reads the sheet and name lists of the linked workbooks.
func (e *exporter) externalBooks(root markup.Node, rels *opc.Relationships) error {
	for _, n := range children(child(root, "externalReferences"), "externalReference") {
		id := relID(n)
		var book externBook
		if rel, ok := rels.ByID(id); ok {
			if p := rels.Part(rel); p != nil {
				x, err := e.parse(p)
				if err != nil {
					return err
				}
				link := child(x, "externalBook")
				for _, s := range children(child(link, "sheetNames"), "sheetName") {
					book.sheets = append(book.sheets, attr(s, "val"))
				}
				for _, s := range children(child(link, "definedNames"), "definedName") {
					book.names = append(book.names, attr(s, "name"))
				}
			}
		}
		e.books = append(e.books, id)
		e.externs = append(e.externs, book)
	}
	return nil
}

// sheetNumbers keeps the entries of the file's extern sheet table where they
// were, pointing at the same sheets wherever they now stand, so that tokens in
// unchanged parts keep their meaning.
func (e *exporter) sheetNumbers() {
	o := e.origin
	if o == nil {
		e.books = append([]string{""}, e.books...)
		return
	}
	linked := e.books
	e.books = slices.Clone(o.books)
	if !slices.Contains(e.books, "") {
		e.books = append(e.books, "")
	}
	for _, id := range linked {
		if !slices.Contains(e.books, id) {
			e.books = append(e.books, id)
		}
	}
	for _, x := range o.xtis {
		if x.book >= 0 && x.book < len(o.books) && o.books[x.book] == "" {
			move := func(i int) int {
				if i < 0 || i >= len(o.sheetRels) {
					return i
				}
				return slices.IndexFunc(e.sheets, func(s *exportSheet) bool { return s.rel == o.sheetRels[i] })
			}
			x.first, x.last = move(x.first), move(x.last)
			if x.first == -1 || x.last == -1 {
				x.first, x.last = -1, -1
			}
		}
		e.xtis = append(e.xtis, x)
	}
}

// definedNames lists the names in the order the file numbers them: those the
// file had, then new ones. A name that has gone would renumber the rest.
func (e *exporter) definedNames() {
	var list []exportName
	for _, n := range children(child(e.book, "definedNames"), "definedName") {
		x := exportName{name: attr(n, "name"), sheet: attrInt(n, "localSheetId", -1), text: unescape(n.Text()),
			comment: attr(n, "comment")}
		if rest, ok := strings.CutPrefix(x.name, "_xlnm."); ok {
			x.name, x.flags = rest, nameBuiltin
		}
		if attrBool(n, "hidden", false) {
			x.flags |= nameHidden
		}
		if attrBool(n, "function", false) {
			x.flags |= nameFunc | nameProc
		}
		if attrBool(n, "vbProcedure", false) {
			x.flags |= 0x04 | nameProc
		}
		if attrBool(n, "xlm", false) {
			x.flags |= nameProc
		}
		list = append(list, x)
	}
	o := e.origin
	if o == nil {
		e.names = list
		return
	}
	same := func(a exportName, k storedName) bool {
		scope := -1
		if k.sheet >= 0 && k.sheet < len(o.sheetRels) {
			scope = slices.IndexFunc(e.sheets, func(s *exportSheet) bool { return s.rel == o.sheetRels[k.sheet] })
			if scope < 0 {
				scope = -2
			}
		}
		return a.sheet == scope && strings.EqualFold(a.name, k.name)
	}
	var kept []exportName
	for _, k := range o.names {
		if hiddenName(k.flags, k.name) {
			kept = append(kept, exportName{flags: k.flags, sheet: -1, name: k.name, rgce: k.rgce, extra: k.extra})
			continue
		}
		i := slices.IndexFunc(list, func(a exportName) bool { return a.name != "" && same(a, k) })
		if i < 0 {
			e.stale = true
			e.names = list
			return
		}
		kept = append(kept, list[i])
		list[i].name = ""
	}
	for _, a := range list {
		if a.name != "" {
			kept = append(kept, a)
		}
	}
	e.names = kept
}

// -- the numbers formulas use

func (e *exporter) sheetIndex(name string) int {
	return slices.IndexFunc(e.sheets, func(s *exportSheet) bool { return strings.EqualFold(s.name, name) })
}

// book returns the position of a linked workbook, or of this one for "".
func (e *exporter) bookOf(name string) (int, *externBook, bool) {
	if name == "" {
		return slices.Index(e.books, ""), nil, true
	}
	n, err := strconv.Atoi(name)
	if err != nil || n < 1 || n > len(e.externs) {
		return 0, nil, false
	}
	for i := range e.books {
		if e.books[i] != "" && externNumber(e.books, i) == n {
			return i, &e.externs[n-1], true
		}
	}
	return 0, nil, false
}

func (e *exporter) xtiIndex(x xti) int {
	if i := slices.Index(e.xtis, x); i >= 0 {
		return i
	}
	e.xtis = append(e.xtis, x)
	return len(e.xtis) - 1
}

func (e *exporter) IndexOfSheet(s calc.SheetSpec) (int, bool) {
	if s.Path != "" {
		return 0, false
	}
	book, extern, ok := e.bookOf(s.Book)
	if !ok {
		return 0, false
	}
	find := func(name string) int {
		if extern == nil {
			return e.sheetIndex(name)
		}
		return slices.IndexFunc(extern.sheets, func(s string) bool { return strings.EqualFold(s, name) })
	}
	x := xti{book, -2, -2}
	if s.First != "" {
		x.first = find(s.First)
		x.last = x.first
		if s.Last != "" {
			x.last = find(s.Last)
		}
		if x.first < 0 || x.last < 0 {
			return 0, false
		}
	}
	return e.xtiIndex(x), true
}

// IndexOfDeletedSheet numbers the references into sheets that are gone.
func (e *exporter) IndexOfDeletedSheet() (int, bool) {
	book, _, ok := e.bookOf("")
	if !ok {
		return 0, false
	}
	return e.xtiIndex(xti{book, -1, -1}), true
}

func (e *exporter) IndexOfName(sheet calc.SheetSpec, name string) (int, bool) {
	if sheet.Book != "" || sheet.Path != "" || sheet.Last != "" {
		return 0, false
	}
	find := func(scope int, name string) int {
		flags := 0
		if rest, ok := strings.CutPrefix(name, "_xlnm."); ok {
			name, flags = rest, nameBuiltin
		}
		return slices.IndexFunc(e.names, func(n exportName) bool {
			return n.sheet == scope && n.flags&nameBuiltin == flags && strings.EqualFold(n.name, name)
		})
	}
	if sheet.First != "" {
		scope := e.sheetIndex(sheet.First)
		if scope < 0 {
			return 0, false
		}
		i := find(scope, name)
		return i + 1, i >= 0
	}
	if e.current >= 0 {
		if i := find(e.current, name); i >= 0 {
			return i + 1, true
		}
	}
	if i := find(-1, name); i >= 0 {
		return i + 1, true
	}
	// Newer functions and the names bound in formulas are hidden names of the
	// file ([MS-XLSB] 2.4.718, fFutureFunction).
	// A call of PY names a script of the workbook's Python part ([MS-XLSX]
	// 2.2.2, py-params), and Excel does not open a file whose formula names a
	// script that is not there.
	if !hiddenName(0, name) || strings.EqualFold(name, "_xlfn._xlws.PY") && !pyscript.Present(e.x) {
		return 0, false
	}
	flags := nameHidden | nameFunc | nameProc | nameFuture
	if function, ok := strings.CutPrefix(name, "_xleta."); ok {
		// A function passed as a value is a macro but no function, and one
		// that sums up a range is marked as calculating (BrtName fCalcExp).
		flags = nameHidden | nameProc | nameFuture
		if slices.Contains(aggregates, function) {
			flags |= nameCalcExp
		}
	}
	e.names = append(e.names, exportName{flags: flags, sheet: -1, name: name,
		rgce: []byte{0x1C, 0x1D}})
	return len(e.names), true
}

// aggregates are the functions that take ranges and answer with one value.
var aggregates = []string{"SUM", "AVERAGE", "COUNT", "COUNTA", "MAX", "MIN", "PRODUCT", "MEDIAN", "STDEV.S",
	"STDEV.P", "VAR.S", "VAR.P", "MODE.SNGL"}

func (e *exporter) IndexOfExternName(sheet calc.SheetSpec, name string) (int, int, bool) {
	book, extern, ok := e.bookOf(sheet.Book)
	if !ok || extern == nil || sheet.First != "" {
		return 0, 0, false
	}
	i := slices.IndexFunc(extern.names, func(s string) bool { return strings.EqualFold(s, name) })
	if i < 0 {
		return 0, 0, false
	}
	return e.xtiIndex(xti{book, -2, -2}), i + 1, true
}

func (e *exporter) IndexOfTable(name string) (int, []string, bool) {
	for _, t := range e.tables {
		if name == "" {
			if t == e.table || e.table == nil && t.sheet == e.current && t.ref.holds(e.at[0], e.at[1]) {
				return t.id, t.columns, true
			}
		} else if strings.EqualFold(t.name, name) {
			return t.id, t.columns, true
		}
	}
	return 0, nil, false
}

// IndexOfTableSheet numbers the entry of the extern sheet table that a
// structured reference names: the sheet of the table. Excel does not open a
// file in which it names another one.
func (e *exporter) IndexOfTableSheet(id int) (int, bool) {
	book := slices.Index(e.books, "")
	for _, t := range e.tables {
		if t.id == id && book >= 0 {
			return e.xtiIndex(xti{book, t.sheet, t.sheet}), true
		}
	}
	return 0, false
}

func (r rfx) holds(row, col int) bool {
	return row >= r.r1 && row <= r.r2 && col >= r.c1 && col <= r.c2
}

// tokens encodes the text of a formula stored at row and col, both from 0.
func (e *exporter) tokens(text string, use tokens.Use, row, col int) (rgce, extra []byte, err error) {
	f, err := calc.Parse(text, calc.WithMaxLength(e.lim.MaxFormulaLength), calc.WithMaxDepth(e.lim.MaxFormulaDepth))
	if err != nil {
		return nil, nil, err
	}
	e.at = [2]int{row, col}
	return tokens.Encode(f.Root, tokens.Context{Use: use, Origin: calc.Cell{Row: row + 1, Column: col + 1}, Index: e})
}

// parsed appends a formula as the records hold it: the tokens and what follows
// them, each with its size.
func (b *body) parsed(rgce, extra []byte) {
	b.u32(len(rgce))
	*b = append(*b, rgce...)
	b.u32(len(extra))
	*b = append(*b, extra...)
}

// hashOf is the short password verifier an attribute holds.
func hashOf(n markup.Node, name string) int {
	v, _ := strconv.ParseUint(attr(n, name), 16, 16)
	return int(v)
}

// workbook writes the workbook part. It comes after the sheets, which add the
// names and extern sheets their formulas need.
func (e *exporter) workbook(main *opc.Part) error {
	// The formulas of the names may add to both lists.
	var names records
	for i := 0; i < len(e.names); i++ {
		n := e.names[i]
		rgce, extra := n.rgce, n.extra
		if rgce == nil && n.text != "" {
			e.current, e.table = -1, nil
			var err error
			if rgce, extra, err = e.tokens(n.text, tokens.NameUse, 0, 0); err != nil {
				e.lose("xlsb.formula", main.Name(), "", "the name "+strconv.Quote(n.name)+" is written as #REF!: "+err.Error())
				rgce, extra = []byte{0x1C, 0x17}, nil
			}
		}
		var b body
		b.u32(n.flags)
		b.u8(0)
		b.u32(n.sheet)
		b.wide(n.name)
		b.parsed(rgce, extra)
		b.nullable(n.comment)
		if n.flags&nameProc != 0 {
			for range 4 {
				b.nullable("")
			}
		}
		names.put(rtName, b)
	}

	var r records
	r.add(rtBeginBook)
	var version body
	version = append(version, make([]byte, 16)...)
	for _, s := range [...]string{"xl", "7", "7", "1"} {
		version.nullable(s)
	}
	r.put(rtFileVersion, version)
	if n := child(e.book, "fileSharing"); !n.IsZero() {
		var b body
		flags := 0
		if attrBool(n, "readOnlyRecommended", false) {
			flags = 1
		}
		b.u16(flags, hashOf(n, "reservationPassword"))
		b.nullable(attr(n, "userName"))
		r.put(rtFileSharing, b)
	}
	pr := child(e.book, "workbookPr")
	var b body
	flags := 0
	if attrBool(pr, "date1904", false) {
		flags |= 1
	}
	if attrBool(pr, "filterPrivacy", false) {
		flags |= 8
	}
	b.u32(flags, attrInt(pr, "defaultThemeVersion", 0))
	b.nullable(attr(pr, "codeName"))
	r.put(rtWbProp, b)
	if n := child(e.book, "workbookProtection"); !n.IsZero() {
		if attr(n, "workbookHashValue") != "" || attr(n, "revisionsHashValue") != "" {
			e.lose("xlsb.protection-hash", main.Name(), "", "the workbook's hashed password is not written")
		}
		var b body
		flags := 0
		for i, name := range [...]string{"lockStructure", "lockWindows", "lockRevision"} {
			if attrBool(n, name, false) {
				flags |= 1 << i
			}
		}
		b.u16(hashOf(n, "workbookPassword"), hashOf(n, "revisionsPassword"), flags)
		r.put(rtBookProtection, b)
	}
	views := children(child(e.book, "bookViews"), "workbookView")
	if len(views) > 0 {
		r.add(rtBeginBookViews)
		for _, v := range views {
			var b body
			b.u32(attrInt(v, "xWindow", 0), attrInt(v, "yWindow", 0), attrInt(v, "windowWidth", 28800),
				attrInt(v, "windowHeight", 17280), attrInt(v, "tabRatio", 600), attrInt(v, "firstSheet", 0),
				attrInt(v, "activeTab", 0))
			bits := 0x40
			switch attr(v, "visibility") {
			case "hidden":
				bits |= 1
			case "veryHidden":
				bits |= 2
			}
			if attrBool(v, "minimized", false) {
				bits |= 4
			}
			for i, name := range [...]string{"showHorizontalScroll", "showVerticalScroll", "showSheetTabs"} {
				if attrBool(v, name, true) {
					bits |= 8 << i
				}
			}
			b.u8(bits)
			r.put(rtBookView, b)
		}
		r.add(rtEndBookViews)
	}
	r.add(rtBeginBundleShs)
	for _, s := range e.sheets {
		var b body
		b.u32(s.state, s.id)
		b.nullable(s.rel)
		b.wide(s.name)
		r.put(rtBundleSh, b)
	}
	r.add(rtEndBundleShs)
	if len(e.xtis) > 0 || len(e.externs) > 0 {
		r.add(rtBeginExternals)
		for _, id := range e.books {
			if id == "" {
				r.add(rtSupSelf)
				continue
			}
			var b body
			b.wide(id)
			r.put(rtSupBookSrc, b)
		}
		var b body
		b.u32(len(e.xtis))
		for _, x := range e.xtis {
			b.u32(x.book, x.first, x.last)
		}
		r.put(rtExternSheet, b)
		r.add(rtEndExternals)
	}
	r = append(r, names...)
	calcPr := child(e.book, "calcPr")
	var c body
	mode := 1
	switch attr(calcPr, "calcMode") {
	case "manual":
		mode = 0
	case "autoNoTable":
		mode = 2
	}
	c.u32(attrInt(calcPr, "calcId", 191029), mode, attrInt(calcPr, "iterateCount", 100))
	c.f64(attrFloat(calcPr, "iterateDelta", 0.001))
	c.u32(attrInt(calcPr, "concurrentManualCount", 0))
	bits := 0x08
	if attrBool(calcPr, "fullCalcOnLoad", false) {
		bits |= 1
	}
	if attr(calcPr, "refMode") != "R1C1" {
		bits |= 2
	}
	if attrBool(calcPr, "iterate", false) {
		bits |= 4
	}
	if attr(calcPr, "concurrentManualCount") != "" {
		bits |= 0x40
	}
	c.u16(bits)
	r.put(rtCalcProp, c)
	r.add(rtEndBook)
	if !child(e.book, "pivotCaches").IsZero() {
		e.lose("xlsb.pivot-table", main.Name(), "", "pivot caches are not written")
	}

	// An unchanged workbook part stands unless a number formulas use moved.
	if e.kept(main) && !e.stale && slices.Equal(e.xtis, e.origin.xtis) && len(e.names) == len(e.origin.names) {
		return nil
	}
	return e.store(main, ctBinary, r)
}
