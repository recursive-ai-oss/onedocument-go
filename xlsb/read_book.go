package xlsb

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

func (im *importer) writeWorkbook(main *opc.Part) error {
	data, err := im.data(main)
	if err != nil {
		return err
	}
	var sharing, properties, protection, views, calculation xmlWriter
	if err := im.records(main.Name(), data, func(typ int, f *fields) error {
		switch typ {
		case rtFileSharing:
			readOnly, password, user := f.u16(), f.u16(), f.nullable()
			sharing.empty("fileSharing", "readOnlyRecommended", flag(readOnly&1 != 0), "userName", user,
				"reservationPassword", hash16(password))
		case rtWbProp:
			bits, theme, code := f.u32(), f.u32(), f.nullable()
			ver := ""
			if theme != 0 {
				ver = itoa(theme)
			}
			properties = xmlWriter{}
			properties.empty("workbookPr", "date1904", flag(bits&1 != 0), "filterPrivacy", flag(bits&8 != 0),
				"defaultThemeVersion", ver, "codeName", code)
		case rtBookProtection:
			book, revisions, bits := f.u16(), f.u16(), f.u16()
			protection.empty("workbookProtection", "workbookPassword", hash16(book), "revisionsPassword", hash16(revisions),
				"lockStructure", flag(bits&1 != 0), "lockWindows", flag(bits&2 != 0), "lockRevision", flag(bits&4 != 0))
		case rtBookView:
			x, y, w, h, ratio, first, active, bits := f.i32(), f.i32(), f.u32(), f.u32(), f.u32(), f.u32(), f.u32(), f.u8()
			off := func(mask int) string {
				if bits&mask == 0 {
					return "0"
				}
				return ""
			}
			visibility := ""
			if bits&2 != 0 {
				visibility = "veryHidden"
			} else if bits&1 != 0 {
				visibility = "hidden"
			}
			views.empty("workbookView", "visibility", visibility, "minimized", flag(bits&4 != 0),
				"showHorizontalScroll", off(8), "showVerticalScroll", off(0x10), "showSheetTabs", off(0x20),
				"xWindow", itoa(x), "yWindow", itoa(y), "windowWidth", itoa(w), "windowHeight", itoa(h),
				"tabRatio", opt(ratio, 600), "firstSheet", opt(first, 0), "activeTab", opt(active, 0))
		case rtCalcProp:
			id, mode, count, delta, threads, bits := f.u32(), f.u32(), f.u32(), f.f64(), f.u32(), f.u16()
			calculation = xmlWriter{}
			manualThreads := ""
			if bits&0x40 != 0 {
				manualThreads = itoa(threads)
			}
			calculation.empty("calcPr", "calcId", itoa(id), "calcMode", nameAt([]string{"manual", "", "autoNoTable"}, mode),
				"fullCalcOnLoad", flag(bits&1 != 0), "refMode", nameAt([]string{"R1C1", ""}, bits>>1&1),
				"iterate", flag(bits&4 != 0), "iterateCount", opt(count, 100), "iterateDelta", num(delta),
				"concurrentManualCount", manualThreads)
		}
		return nil
	}); err != nil {
		return err
	}

	contentType := sml + "sheet.main+xml"
	rels, err := main.Relationships()
	if err != nil {
		return err
	}
	for rel := range rels.All() {
		if strings.HasSuffix(rel.Type, "/vbaProject") {
			contentType = ctMacroXML
		}
	}
	w := newXML("workbook")
	for _, part := range []*xmlWriter{&sharing, &properties, &protection} {
		w.b = append(w.b, part.b...)
	}
	if len(views.b) > 0 {
		w.open("bookViews")
		w.b = append(w.b, views.b...)
		w.close("bookViews")
	}
	w.open("sheets")
	for _, s := range im.sheets {
		state := ""
		if s.state > 0 {
			state = nameAt(sheetStates, s.state)
		}
		w.empty("sheet", "name", s.name, "sheetId", itoa(s.id), "state", state, "r:id", s.rel)
	}
	w.close("sheets")
	if externs := externNumber(im.books, len(im.books)); externs > 0 {
		w.open("externalReferences")
		for _, rel := range im.books {
			if rel != "" {
				w.empty("externalReference", "r:id", rel)
			}
		}
		w.close("externalReferences")
	}
	im.definedNames(w, main.Name())
	w.b = append(w.b, calculation.b...)
	w.close("workbook")
	return im.put(main, kindWorkbook, contentType, w.b)
}

// hiddenName reports whether a name only stands for a newer function or a
// name bound inside a formula, and so is not one of the workbook's.
func hiddenName(flags int, name string) bool {
	return flags&nameFuture != 0 || strings.HasPrefix(name, "_xlfn.") || strings.HasPrefix(name, "_xlpm.") ||
		strings.HasPrefix(name, "_xlop.") || strings.HasPrefix(name, "_xleta.")
}

func (im *importer) definedNames(w *xmlWriter, part string) {
	opened := false
	for i := range im.names {
		n := &im.names[i]
		if hiddenName(n.flags, n.name) {
			continue
		}
		sheet := ""
		if n.sheet >= 0 {
			if n.sheet >= len(im.sheets) {
				im.defect("xlsb.name-invalid", part, "a name belongs to a sheet that does not exist")
				continue
			}
			sheet = itoa(n.sheet)
		}
		text := ""
		if len(n.rgce) > 0 {
			var err error
			if text, err = im.formula(n.rgce, n.extra, tokens.NameUse, calc.Cell{Row: 1, Column: 1}); err != nil {
				im.defect("xlsb.formula-unreadable", part, "the name "+strconv.Quote(n.name)+": "+err.Error())
				text = "#REF!"
			}
		}
		if !opened {
			w.open("definedNames")
			opened = true
		}
		w.elem("definedName", text, "name", n.shown(), "comment", n.comment, "localSheetId", sheet,
			"hidden", flag(n.flags&nameHidden != 0), "function", flag(n.flags&nameFunc != 0),
			"xlm", flag(n.flags&nameProc != 0 && n.flags&0x04 == 0), "vbProcedure", flag(n.flags&0x04 != 0))
	}
	if opened {
		w.close("definedNames")
	}
}

// externals reads the sheet and name lists of the other workbooks, which
// formulas name.
func (im *importer) externals(rels *opc.Relationships) error {
	for _, id := range im.books {
		if id == "" {
			continue
		}
		var book externBook
		if rel, ok := rels.ByID(id); ok {
			if p := rels.Part(rel); p != nil {
				data, err := im.data(p)
				if err != nil {
					return err
				}
				if err := im.records(p.Name(), data, func(typ int, f *fields) error {
					switch typ {
					case rtSupTabs:
						for range f.u32() {
							name := f.wide()
							if f.bad {
								break
							}
							book.sheets = append(book.sheets, name)
						}
					case rtSupNameStart:
						book.names = append(book.names, f.wide())
					}
					return nil
				}); err != nil {
					return err
				}
			}
		}
		im.externs = append(im.externs, book)
	}
	return nil
}

const rtSupNameStart = 577

// externalLink writes the XML form of another workbook's link: its sheets and
// names, and the values cached from its cells.
func (im *importer) externalLink(p *opc.Part, data []byte) ([]byte, error) {
	w := newXML("externalLink")
	var id, topic string
	var sheets, names []string
	var kind int
	var items []int // the properties of each item of a DDE or OLE link
	cached := &xmlWriter{}
	sheet, row := false, -1
	endRow := func() {
		if row >= 0 {
			cached.close("row")
			row = -1
		}
	}
	endSheet := func() {
		endRow()
		if sheet {
			cached.close("sheetData")
			sheet = false
		}
	}
	err := im.records(p.Name(), data, func(typ int, f *fields) error {
		switch typ {
		case rtBeginSupBook:
			// The strings are a relationship to a workbook; a DDE service and
			// topic; or a relationship to an object and its program.
			kind, id = f.u16(), f.wide()
			if kind != linkWorkbook {
				topic = f.wide()
			}
		case rtSupTabs:
			for range f.u32() {
				name := f.wide()
				if f.bad {
					break
				}
				sheets = append(sheets, name)
			}
		case rtSupNameStart:
			names = append(names, f.wide())
			items = append(items, 0)
		case rtSupNameBits:
			if len(items) > 0 {
				items[len(items)-1] = f.u8()
			}
		case rtSupNameValueStart:
			im.loss.Add("xlsb.external-link", diag.Omitted, diag.Location{Part: p.Name()},
				"the cached values of DDE and OLE items are not held")
		case 363: // the cached cells of a sheet
			endSheet()
			sheet = true
			cached.open("sheetData", "sheetId", itoa(f.u32()))
		case 364:
			endSheet()
		case 366:
			endRow()
			if r := f.u32(); sheet && r <= maxRow {
				row = r
				cached.open("row", "r", itoa(r+1))
			}
		case 367, 368, 369, 370, 371:
			col := f.u32()
			if row < 0 || col > maxCol {
				return nil
			}
			kind, value := "", ""
			switch typ {
			case 368:
				value = num(f.f64())
			case 369:
				kind, value = "b", bit(f.u8() != 0)
			case 370:
				kind, value = "e", errorText(byte(f.u8()))
			case 371:
				kind, value = "str", f.wide()
			}
			cached.open("cell", "r", cellName(row, col), "t", kind)
			if typ != 367 {
				cached.elem("v", value)
			}
			cached.close("cell")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	endSheet()
	if kind != linkWorkbook {
		dataLink(w, kind, id, topic, names, items)
		w.close("externalLink")
		return w.b, nil
	}
	w.open("externalBook", "r:id", id)
	if len(sheets) > 0 {
		w.open("sheetNames")
		for _, name := range sheets {
			w.empty("sheetName", "val", name)
		}
		w.close("sheetNames")
	}
	if len(names) > 0 {
		w.open("definedNames")
		for _, name := range names {
			w.empty("definedName", "name", name)
		}
		w.close("definedNames")
	}
	if len(cached.b) > 0 {
		w.open("sheetDataSet")
		w.b = append(w.b, cached.b...)
		w.close("sheetDataSet")
	}
	w.close("externalBook")
	w.close("externalLink")
	return w.b, nil
}

// The kinds of external link ([MS-XLSB] 2.5.44).
const (
	linkWorkbook = 0
	linkDDE      = 1
)

const (
	rtSupNameValueStart = 578
	rtSupNameBits       = 586
)

// dataLink writes a DDE or OLE link with its items (ECMA-376 Part 1, 18.14).
func dataLink(w *xmlWriter, kind int, first, second string, names []string, items []int) {
	element, list, item := "oleLink", "oleItems", "oleItem"
	if kind == linkDDE {
		element, list, item = "ddeLink", "ddeItems", "ddeItem"
		w.open(element, "ddeService", first, "ddeTopic", second)
	} else {
		w.open(element, "r:id", first, "progId", second)
	}
	if len(names) > 0 {
		w.open(list)
		for i, name := range names {
			bits := items[i]
			attrs := []string{"name", name, "advise", flag(bits&0x02 != 0), "preferPic", flag(bits&0x04 != 0)}
			if kind == linkDDE {
				attrs = append(attrs, "ole", flag(bits&0x08 != 0))
			} else {
				attrs = append(attrs, "icon", flag(bits&0x20 != 0))
			}
			w.empty(item, attrs...)
		}
		w.close(list)
	}
	w.close(element)
}

// -- shared strings and rich text

func (im *importer) sharedStrings(part string, data []byte) ([]byte, error) {
	items := &xmlWriter{}
	err := im.records(part, data, func(typ int, f *fields) error {
		if typ == rtSSTItem {
			items.open("si")
			im.richString(items, f)
			items.close("si")
			im.strings++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	w := newXML("sst", "uniqueCount", itoa(im.strings))
	w.b = append(w.b, items.b...)
	w.close("sst")
	return w.b, nil
}

// richString writes the content of an si, is or text element from a RichStr
// ([MS-XLSB] 2.5.122).
func (im *importer) richString(w *xmlWriter, f *fields) {
	bits := f.u8()
	text := f.chars()
	type run struct{ at, font int }
	var runs []run
	if bits&1 != 0 && len(f.b) > 0 {
		for range f.u32() {
			r := run{f.u16(), f.u16()}
			if f.bad {
				break
			}
			runs = append(runs, r)
		}
	}
	units := len(text) / 2
	part := func(from, to int) string { return decodeUTF16(text[2*from : 2*to]) }
	if len(runs) == 0 {
		w.elem("t", part(0, units))
	} else {
		if at := min(runs[0].at, units); at > 0 {
			w.open("r")
			w.elem("t", part(0, at))
			w.close("r")
		}
		for i, r := range runs {
			from, to := min(r.at, units), units
			if i+1 < len(runs) {
				to = min(max(runs[i+1].at, from), units)
			}
			if from == to {
				continue
			}
			w.open("r")
			if r.font < len(im.fonts) {
				w.open("rPr")
				fontXML(w, im.fonts[r.font], "rFont")
				w.close("rPr")
			}
			w.elem("t", part(from, to))
			w.close("r")
		}
	}
	if bits&2 == 0 || len(f.b) == 0 {
		return
	}
	phonetic := f.chars()
	type ph struct{ first, base, length int }
	var list []ph
	for range f.u32() {
		p := ph{f.u16(), f.u16(), f.u16()}
		f.take(4) // font and settings, which BrtPhoneticInfo repeats
		if f.bad {
			break
		}
		list = append(list, p)
	}
	for i, p := range list {
		from, to := min(p.first, len(phonetic)/2), len(phonetic)/2
		if i+1 < len(list) {
			to = min(max(list[i+1].first, from), to)
		}
		w.open("rPh", "sb", itoa(p.base), "eb", itoa(p.base+p.length))
		w.elem("t", decodeUTF16(phonetic[2*from:2*to]))
		w.close("rPh")
	}
}

// -- tables

// readTables reads the names of the tables of a sheet, which formulas name by
// number.
func (im *importer) readTables(sheet *opc.Part) error {
	rels, err := sheet.Relationships()
	if err != nil {
		return nil
	}
	for rel := range rels.All() {
		p := rels.Part(rel)
		if p == nil || p.ContentType() != ms+"table" {
			continue
		}
		data, err := im.data(p)
		if err != nil {
			return err
		}
		var t tableInfo
		id := 0
		for rec, err := range Records(data) {
			if err != nil {
				break // reported when the part is converted
			}
			f := &fields{b: rec.Data}
			switch rec.Type {
			case rtBeginList:
				h := readListHeader(f)
				id, t.name = h.id, h.displayName
			case rtBeginListCol:
				if len(t.columns) < maxCol+1 {
					t.columns = append(t.columns, readListColumn(f).name)
				}
			}
		}
		im.tables[id] = t
	}
	return nil
}

type listHeader struct {
	ref                                 rfx
	source, id                          int
	headerRows, totals                  int
	flags                               int
	dxf                                 [6]int
	connection                          int
	name, displayName                   string
	comment                             string
	headerStyle, dataStyle, totalsStyle string
}

func readListHeader(f *fields) listHeader {
	h := listHeader{ref: f.rfx(), source: f.u32(), id: f.u32(), headerRows: f.u32(), totals: f.u32(), flags: f.u32()}
	for i := range h.dxf {
		h.dxf[i] = f.u32()
	}
	h.connection = f.u32()
	h.name, h.displayName, h.comment = f.nullable(), f.nullable(), f.nullable()
	h.headerStyle, h.dataStyle, h.totalsStyle = f.nullable(), f.nullable(), f.nullable()
	if h.displayName == "" {
		h.displayName = h.name
	}
	return h
}

type listColumn struct {
	id, function                           int
	headerDXF, insertDXF, totalsDXF, query int
	unique, name, totalsLabel              string
}

func readListColumn(f *fields) listColumn {
	c := listColumn{id: f.u32(), function: f.u32(), headerDXF: f.u32(), insertDXF: f.u32(), totalsDXF: f.u32(), query: f.u32()}
	c.unique, c.name, c.totalsLabel = f.nullable(), f.nullable(), f.nullable()
	if c.name == "" {
		c.name = c.unique
	}
	return c
}

func dxfID(v int) string {
	if v == 0xFFFFFFFF {
		return ""
	}
	return itoa(v)
}

func (im *importer) table(part string, data []byte) ([]byte, error) {
	var h listHeader
	var filter filterReader
	filterXML, columns, style := &xmlWriter{}, &xmlWriter{}, &xmlWriter{}
	count, open := 0, false
	formula := func(name string, f *fields, attrs ...string) {
		array := f.u8()&1 != 0
		rgce := f.take(f.u32())
		extra := f.take(f.u32())
		if f.bad || !open {
			return
		}
		text, err := im.formula(rgce, extra, tokens.CellUse, calc.Cell{Row: h.ref.r1 + h.headerRows + 1, Column: h.ref.c1 + count})
		if err != nil {
			im.defect("xlsb.formula-unreadable", part, "a table formula: "+err.Error())
			return
		}
		columns.elem(name, text, "array", flag(array))
	}
	err := im.records(part, data, func(typ int, f *fields) error {
		switch typ {
		case rtBeginList:
			h = readListHeader(f)
		case rtBeginAFilter, rtBeginFltColumn, rtEndFltColumn, rtBeginFilters, rtEndFilters, rtFilter, rtTop10Filter,
			rtBeginCustomFlts, rtEndCustomFlts, rtCustomFilter, rtEndAFilter:
			filter.record(filterXML, typ, f)
		case rtBeginListCol:
			c := readListColumn(f)
			function := ""
			if c.function > 0 {
				function = nameAt(totalsRowFuncs, c.function)
			}
			count++
			open = true
			columns.open("tableColumn", "id", itoa(c.id), "uniqueName", c.unique, "name", c.name,
				"totalsRowFunction", function, "totalsRowLabel", c.totalsLabel, "headerRowDxfId", dxfID(c.headerDXF),
				"dataDxfId", dxfID(c.insertDXF), "totalsRowDxfId", dxfID(c.totalsDXF))
		case rtListCCFmla:
			formula("calculatedColumnFormula", f)
		case rtListTrFmla:
			formula("totalsRowFormula", f)
		case rtEndListCol:
			if open {
				columns.close("tableColumn")
				open = false
			}
		case rtTableStyle:
			bits, name := f.u16(), f.nullable()
			style.empty("tableStyleInfo", "name", name, "showFirstColumn", bit(bits&1 != 0),
				"showLastColumn", bit(bits&2 != 0), "showRowStripes", bit(bits&4 != 0), "showColumnStripes", bit(bits&8 != 0))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if open {
		columns.close("tableColumn")
	}
	filter.end(filterXML)
	headerRows := ""
	if h.headerRows != 1 {
		headerRows = itoa(h.headerRows)
	}
	shown := ""
	// A table with a totals row has shown it, whatever the flag says: Excel does
	// not open one that claims otherwise.
	if h.flags&1 == 0 && h.totals == 0 {
		shown = "0"
	}
	w := newXML("table", "id", itoa(h.id), "name", h.name, "displayName", h.displayName, "comment", h.comment,
		"ref", h.ref.String(), "tableType", nameAt([]string{"", "", "xml", "queryTable"}, h.source),
		"headerRowCount", headerRows, "totalsRowCount", opt(h.totals, 0), "totalsRowShown", shown,
		"headerRowDxfId", dxfID(h.dxf[0]), "dataDxfId", dxfID(h.dxf[1]), "totalsRowDxfId", dxfID(h.dxf[2]),
		"headerRowBorderDxfId", dxfID(h.dxf[3]), "tableBorderDxfId", dxfID(h.dxf[4]),
		"totalsRowBorderDxfId", dxfID(h.dxf[5]), "headerRowCellStyle", h.headerStyle, "dataCellStyle", h.dataStyle,
		"totalsRowCellStyle", h.totalsStyle)
	w.b = append(w.b, filterXML.b...)
	w.open("tableColumns", "count", itoa(count))
	w.b = append(w.b, columns.b...)
	w.close("tableColumns")
	w.b = append(w.b, style.b...)
	w.close("table")
	return w.b, nil
}

// -- comments and chart sheets

func (im *importer) comments(part string, data []byte) ([]byte, error) {
	authors, list := &xmlWriter{}, &xmlWriter{}
	open := false
	shut := func() {
		if open {
			list.close("comment")
			open = false
		}
	}
	err := im.records(part, data, func(typ int, f *fields) error {
		switch typ {
		case rtCommentAuthor:
			authors.elem("author", f.wide())
		case rtBeginComment:
			shut()
			author, r := f.u32(), f.rfx()
			if !f.bad && r.valid() {
				list.open("comment", "ref", r.String(), "authorId", itoa(author))
				open = true
			}
		case rtCommentText:
			if open {
				list.open("text")
				im.richString(list, f)
				list.close("text")
			}
		case rtEndComment:
			shut()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	shut()
	w := newXML("comments")
	w.open("authors")
	w.b = append(w.b, authors.b...)
	w.close("authors")
	w.open("commentList")
	w.b = append(w.b, list.b...)
	w.close("commentList")
	w.close("comments")
	return w.b, nil
}

func (im *importer) chartsheet(part string, data []byte) ([]byte, error) {
	w := newXML("chartsheet")
	var views, margins, drawing, legacy xmlWriter
	err := im.records(part, data, func(typ int, f *fields) error {
		switch typ {
		case rtBeginCsView:
			bits, zoom, book := f.u16(), f.u32(), f.u32()
			views.empty("sheetView", "tabSelected", flag(bits&1 != 0), "zoomScale", opt(zoom, 100),
				"workbookViewId", itoa(book))
		case rtMargins:
			attrs := []string{}
			for _, name := range [...]string{"left", "right", "top", "bottom", "header", "footer"} {
				attrs = append(attrs, name, num(f.f64()))
			}
			margins.empty("pageMargins", attrs...)
		case rtDrawing:
			drawing.empty("drawing", "r:id", f.wide())
		case rtLegacyDrawing:
			legacy.empty("legacyDrawing", "r:id", f.wide())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	w.open("sheetViews")
	if len(views.b) == 0 {
		views.empty("sheetView", "workbookViewId", "0")
	}
	w.b = append(w.b, views.b...)
	w.close("sheetViews")
	for _, p := range []xmlWriter{margins, drawing, legacy} {
		w.b = append(w.b, p.b...)
	}
	w.close("chartsheet")
	return w.b, nil
}
