package biff

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/internal/bridge"
)

const (
	calcName = tokens.NameUse
	calcCell = tokens.CellUse
)

var firstCell = calc.Cell{Row: 1, Column: 1}

const (
	nsMac   = "http://schemas.microsoft.com/office/excel/2006/main"
	visible = ""
)

func (b *book) workbookPart(first *sheet) ([]byte, error) {
	w := newXML("workbook")
	w.empty("workbookPr", "date1904", flag(b.date1904), "codeName", b.codeName)
	if len(b.protection) > 0 {
		w.empty("workbookProtection", b.protection...)
	}
	// Modules take a place among the sheets of the file and none here.
	place := make([]int, len(b.sheets))
	n := 0
	for i, s := range b.sheets {
		place[i] = -1
		if !s.module {
			place[i] = n
			n++
		}
	}
	if len(b.window) > 0 {
		w.open("bookViews")
		w.empty("workbookView", b.window...)
		w.close("bookViews")
	}
	w.open("sheets")
	i := 0
	for _, s := range b.sheets {
		if s.module {
			continue
		}
		i++
		state := visible
		switch s.state {
		case 1:
			state = "hidden"
		case 2:
			state = "veryHidden"
		}
		w.empty("sheet", "name", s.name, "sheetId", itoa(i), "state", state, "r:id", "rId"+itoa(i))
	}
	w.close("sheets")
	var books []int
	for _, sup := range b.supBooks {
		if sup.kind == bookExternal {
			books = append(books, sup.number)
		}
	}
	if len(books) > 0 {
		w.open("externalReferences")
		for _, number := range books {
			w.empty("externalReference", "r:id", "rExt"+itoa(number))
		}
		w.close("externalReferences")
	}

	var names xmlWriter
	seen := map[string]bool{}
	for i := range b.names {
		n := &b.names[i]
		if n.hidden() || len(n.rgce) == 0 {
			continue
		}
		sheet := ""
		if n.sheet > 0 {
			if n.sheet > len(place) || place[n.sheet-1] < 0 {
				b.defect("xls.name-invalid", "a name belongs to a sheet that does not exist")
				continue
			}
			sheet = itoa(place[n.sheet-1])
		}
		key := sheet + "!" + strings.ToUpper(n.shown())
		if !n.builtin && !validName(n.name) || seen[key] {
			b.defect("xls.name-invalid", "a name that is not one, or is used twice, is left out")
			continue
		}
		b.current = n.sheet - 1
		text, err := b.text(n.rgce, n.extra, calcName, firstCell)
		if err != nil {
			return nil, err
		}
		if text == "" {
			continue
		}
		seen[key] = true
		names.elem("definedName", text, "name", n.shown(), "comment", n.comment, "localSheetId", sheet,
			"hidden", flag(n.flags&1 != 0))
	}
	b.current = -1
	if len(names.b) > 0 {
		w.open("definedNames")
		w.b = append(w.b, names.b...)
		w.close("definedNames")
	}
	if len(b.calc) > 0 {
		w.empty("calcPr", b.calc...)
	}
	w.close("workbook")
	return w.b, nil
}

func (b *book) sharedStrings() []byte {
	w := newXML("sst")
	for i := range b.sst {
		w.open("si")
		b.writeString(w, &b.sst[i])
		w.close("si")
	}
	w.close("sst")
	return w.b
}

// writeString writes the content of a string item, with its runs.
func (b *book) writeString(w *xmlWriter, s *richString) {
	if len(s.runs) == 0 {
		w.elem("t", s.String())
		return
	}
	at := 0
	piece := func(end int, font int) {
		if end <= at {
			return
		}
		w.open("r")
		if font >= 0 && len(b.fonts) > 0 {
			w.open("rPr")
			b.writeFont(w, b.fonts[b.fontAt(font)], "rFont")
			w.close("rPr")
		}
		w.elem("t", string(utf16.Decode(s.text[at:end])))
		w.close("r")
		at = end
	}
	font := -1
	for _, run := range s.runs {
		piece(min(run.at, len(s.text)), font)
		font = run.font
	}
	piece(len(s.text), font)
}

// worksheet writes the part of a sheet. filtered is the range of its automatic
// filter.
func (b *book) worksheet(s *sheet, filtered string) ([]byte, error) {
	s.ahead = nil
	var w *xmlWriter
	root := "worksheet"
	switch s.kind {
	case kindChart:
		root = "chartsheet"
	case kindDialog:
		root = "dialogsheet"
	case kindMacro:
		root = "xm:macrosheet"
	}
	if s.kind == kindMacro {
		w = newXML(root, "xmlns:xm", nsMac)
	} else {
		w = newXML(root)
	}

	var properties xmlWriter
	if rgb, ok := b.rgb(s.tabColor); ok && s.tabColor >= 8 {
		properties.empty("tabColor", "rgb", rgb)
	}
	if s.fit && s.kind == kindWorksheet {
		properties.empty("pageSetUpPr", "fitToPage", "1")
	}
	if len(properties.b) > 0 || s.codeName != "" {
		w.open("sheetPr", "codeName", s.codeName)
		w.b = append(w.b, properties.b...)
		w.close("sheetPr")
	}

	if s.kind == kindChart {
		w.open("sheetViews")
		w.empty("sheetView", "workbookViewId", "0")
		w.close("sheetViews")
		w.empty("drawing", "r:id", "rDrawing")
		w.close(root)
		return w.b, nil
	}
	if s.view.set {
		b.sheetView(w, s)
	}
	if s.kind == kindWorksheet || s.kind == kindMacro {
		if len(s.format) > 0 {
			w.empty("sheetFormatPr", sheetFormat(s.format)...)
		}
		b.columns(w, s)
		if s.kind == kindWorksheet {
			s.ahead = bridge.NewPreload()
		}
		if err := b.sheetData(w, s); err != nil {
			return nil, err
		}
	}
	if s.protected {
		sheetProtection(w, s)
	}
	if s.kind == kindWorksheet {
		if filtered != "" && s.filter > 0 {
			w.open("autoFilter", "ref", filtered)
			for _, column := range s.filters {
				w.b = append(w.b, column...)
			}
			w.close("autoFilter")
		}
		if len(s.merges) > 0 {
			w.open("mergeCells")
			for _, m := range s.merges {
				w.empty("mergeCell", "ref", m)
			}
			w.close("mergeCells")
		}
		for _, c := range s.conditional {
			if len(c.rules) == 0 || c.sqref == "" {
				continue
			}
			w.open("conditionalFormatting", "sqref", c.sqref)
			for _, r := range c.rules {
				w.b = append(w.b, r...)
			}
			w.close("conditionalFormatting")
		}
		w.list("dataValidations", s.validations)
		if len(s.links) > 0 {
			w.open("hyperlinks")
			for i, l := range s.links {
				id := ""
				if l.target != "" {
					id = "rLink" + itoa(i+1)
				}
				w.empty("hyperlink", "ref", l.ref, "r:id", id, "location", l.location, "tooltip", l.tooltip, "display", l.display)
			}
			w.close("hyperlinks")
		}
	}
	if s.kind != kindDialog {
		pageSetup(w, &s.setup)
	}
	if s.anchors != nil {
		w.empty("drawing", "r:id", "rDrawing")
	}
	if len(s.notes) > 0 {
		w.empty("legacyDrawing", "r:id", "rVml")
	}
	if len(s.parts) > 0 {
		w.open("tableParts", "count", itoa(len(s.parts)))
		for i := range s.parts {
			w.empty("tablePart", "r:id", "rTable"+itoa(i+1))
		}
		w.close("tableParts")
	}
	w.close(root)
	return w.b, nil
}

// sheetFormat keeps the last value of each attribute and gives the default row
// height, which the schema requires.
func sheetFormat(attrs []string) []string {
	values := map[string]string{"defaultRowHeight": "12.75"}
	for i := 0; i+1 < len(attrs); i += 2 {
		values[attrs[i]] = attrs[i+1]
	}
	var out []string
	for _, name := range []string{"baseColWidth", "defaultColWidth", "defaultRowHeight", "customHeight", "zeroHeight"} {
		out = append(out, name, values[name])
	}
	return out
}

func (b *book) sheetView(w *xmlWriter, s *sheet) {
	v := &s.view
	off := func(mask int) string {
		if v.flags&mask == 0 {
			return "0"
		}
		return ""
	}
	top := ""
	if v.top != 0 || v.left != 0 {
		top = cellName(v.top, min(v.left, maxCol))
	}
	mode := ""
	if v.flags&0x800 != 0 {
		mode = "pageBreakPreview"
	}
	w.open("sheetViews")
	w.open("sheetView", "showFormulas", flag(v.flags&1 != 0), "showGridLines", off(2), "showRowColHeaders", off(4),
		"showZeros", off(0x10), "rightToLeft", flag(v.flags&0x40 != 0), "tabSelected", flag(v.flags&0x200 != 0),
		"view", mode, "topLeftCell", top, "zoomScale", opt(v.zoom, 100), "workbookViewId", "0")
	if v.pane != 0 && (v.x > 0 || v.y > 0) {
		state := "split"
		if v.flags&8 != 0 {
			state = "frozenSplit"
			if v.flags&0x100 != 0 {
				state = "frozen"
			}
		}
		xsplit, ysplit := "", ""
		if v.x > 0 {
			xsplit = itoa(v.x)
		}
		if v.y > 0 {
			ysplit = itoa(v.y)
		}
		w.empty("pane", "xSplit", xsplit, "ySplit", ysplit, "topLeftCell", cellName(v.paneTop, min(v.paneLeft, maxCol)),
			"activePane", nameAt([]string{"bottomRight", "topRight", "bottomLeft", ""}, v.activePane), "state", state)
	}
	if v.activeRow > 0 || v.activeCol > 0 {
		at := cellName(v.activeRow, v.activeCol)
		w.empty("selection", "activeCell", at, "sqref", at)
	}
	w.close("sheetView")
	w.close("sheetViews")
}

func (b *book) styleOf(xf int) int {
	if xf < 0 || xf >= len(b.cellStyle) {
		return 0
	}
	return b.cellStyle[xf]
}

func (b *book) columns(w *xmlWriter, s *sheet) {
	if len(s.cols) == 0 {
		return
	}
	slices.SortStableFunc(s.cols, func(a, c colInfo) int { return cmp.Compare(a.first, c.first) })
	w.open("cols")
	next := 0
	for _, c := range s.cols {
		if c.first < next {
			b.defect("xls.column-range-invalid", "column ranges overlap")
			continue
		}
		next = c.last + 1
		style := ""
		if n := b.styleOf(c.xf); n != 0 {
			style = itoa(n)
		}
		w.empty("col", "min", itoa(c.first+1), "max", itoa(c.last+1), "width", num(float64(c.width)/256),
			"style", style, "hidden", flag(c.flags&1 != 0), "customWidth", flag(c.flags&2 != 0 || c.xf < 0),
			"bestFit", flag(c.flags&4 != 0), "outlineLevel", opt(c.flags>>8&7, 0), "collapsed", flag(c.flags&0x1000 != 0))
	}
	w.close("cols")
}

// sheetData writes the rows and their cells.
func (b *book) sheetData(w *xmlWriter, s *sheet) error {
	s.sortCells()
	slices.SortStableFunc(s.rows, func(a, c rowInfo) int { return cmp.Compare(a.row, c.row) })
	defaultHeight := 255
	if v := sheetFormat(s.format); v[5] != "" {
		if h, err := strconv.ParseFloat(v[5], 64); err == nil {
			defaultHeight = int(h*20 + 0.5)
		}
	}
	// About what a cell and its row take.
	w.b = slices.Grow(w.b, 44*len(s.cells))
	w.open("sheetData")
	s.rowsFrom = len(w.b)
	cells, rows := s.cells, s.rows
	for len(cells) > 0 || len(rows) > 0 {
		if err := b.src.cfg.stop.Step(); err != nil {
			return err
		}
		row := maxRow + 1
		if len(cells) > 0 {
			row = cells[0].row
		}
		if len(rows) > 0 {
			row = min(row, rows[0].row)
		}
		var info *rowInfo
		for len(rows) > 0 && rows[0].row == row {
			info, rows = &rows[0], rows[1:]
		}
		n := 0
		for n < len(cells) && cells[n].row == row {
			n++
		}
		attrs := []string{"r", itoa(row + 1)}
		said := &s.saidRow
		*said = bridge.SheetRow{Num: row + 1}
		if info != nil {
			height := info.height & 0x7FFF
			custom := info.flags&0x40 != 0
			if custom || info.height&0x8000 == 0 && height != defaultHeight && height > 0 {
				attrs = append(attrs, "ht", num(float64(height)/20), "customHeight", flag(custom))
				said.Height, said.HasHeight, said.CustomHeight = float64(height)/20, true, custom
			}
			if info.flags&0x80 != 0 {
				if style := b.styleOf(info.xf); style != 0 {
					attrs = append(attrs, "s", itoa(style), "customFormat", "1")
					said.Style, said.CustomFormat = uint32(style), true
				}
			}
			attrs = append(attrs, "hidden", flag(info.flags&0x20 != 0), "outlineLevel", opt(info.flags&7, 0),
				"collapsed", flag(info.flags&0x10 != 0))
			said.Hidden, said.Outline, said.Collapsed = info.flags&0x20 != 0, info.flags&7, info.flags&0x10 != 0
		}
		plain := true
		for i := 3; i < len(attrs); i += 2 {
			plain = plain && attrs[i] == ""
		}
		if n == 0 {
			if !plain {
				w.empty("row", attrs...)
				if s.ahead != nil {
					s.ahead.Row(said)
				}
			}
			continue
		}
		w.open("row", attrs...)
		if s.ahead != nil {
			s.ahead.Row(said)
		}
		for i := range cells[:n] {
			if err := b.cell(w, s, &cells[i]); err != nil {
				return err
			}
		}
		w.close("row")
		cells = cells[n:]
		if int64(len(w.b)) > b.lim.MaxPartSize {
			return limitPart(b)
		}
	}
	s.rowsTo = len(w.b)
	w.close("sheetData")
	return nil
}

func (b *book) cell(w *xmlWriter, s *sheet, c *cell) error {
	if c.xf >= len(b.cellStyle) && len(b.cellStyle) > 0 {
		b.defect("xls.cell-format", "a cell names a format that does not exist")
	}
	var f xmlWriter
	// One record of the sheet for all its cells: a local one would be allocated
	// for each.
	said := &s.saidCell
	*said = bridge.SheetCell{}
	if c.formula != nil {
		ok, err := b.cellFormula(&f, s, c, said)
		if err != nil {
			return err
		}
		if !ok {
			s.ahead = nil
		}
	}
	// Cells are most of a workbook, so they are appended as they are, with no
	// string made for any part of one.
	kind, has := "", true
	switch c.kind {
	case cellBlank:
		has = false
	case cellShared:
		kind = "s"
	case cellBool:
		kind = "b"
	case cellError:
		kind = "e"
	case cellText:
		kind = "str"
	}
	w.b = append(w.b, `<c r="`...)
	w.b = append(w.b, calc.ColumnName(c.col+1)...)
	w.b = strconv.AppendInt(w.b, int64(c.row+1), 10)
	w.b = append(w.b, '"')
	style := b.styleOf(c.xf)
	if s.ahead != nil {
		said.Column, said.Style, said.Type, said.HasValue = c.col+1, uint32(style), kind, has
		if has {
			switch c.kind {
			case cellNumber:
				if !math.IsNaN(c.num) && !math.IsInf(c.num, 0) {
					said.Number = c.num
				}
			case cellShared:
				said.Index = uint64(c.str)
			case cellBool:
				if c.num != 0 {
					said.Index = 1
				}
			case cellError:
				said.Text = errorText(byte(c.num))
			case cellText:
				said.Text = asRead(c.text)
			}
		}
		s.ahead.Cell(said)
	}
	if n := style; n != 0 {
		w.b = strconv.AppendInt(append(w.b, ` s="`...), int64(n), 10)
		w.b = append(w.b, '"')
	}
	if kind != "" {
		w.b = append(append(append(w.b, ` t="`...), kind...), '"')
	}
	if !has && len(f.b) == 0 {
		w.b = append(w.b, '/', '>')
		return nil
	}
	w.b = append(w.b, '>')
	w.b = append(w.b, f.b...)
	switch {
	case !has:
	case c.kind == cellText:
		w.elem("v", c.text)
	default:
		w.b = append(w.b, "<v>"...)
		switch c.kind {
		case cellNumber:
			if math.IsNaN(c.num) || math.IsInf(c.num, 0) {
				w.b = append(w.b, '0')
			} else {
				w.b = strconv.AppendFloat(w.b, c.num, 'g', -1, 64)
			}
		case cellShared:
			w.b = strconv.AppendInt(w.b, int64(c.str), 10)
		case cellBool:
			w.b = append(w.b, bit(c.num != 0)...)
		case cellError:
			w.text(errorText(byte(c.num)))
		}
		w.b = append(w.b, "</v>"...)
	}
	w.b = append(w.b, "</c>"...)
	return nil
}

// The bits of EnhancedProtection from formatting cells on ([MS-XLS] 2.5.104);
// a set bit allows the action.
var protectionActions = []string{"formatCells", "formatColumns", "formatRows", "insertColumns", "insertRows",
	"insertHyperlinks", "deleteColumns", "deleteRows", "selectLockedCells", "sort", "autoFilter", "pivotTables",
	"selectUnlockedCells"}

func sheetProtection(w *xmlWriter, s *sheet) {
	password := ""
	if s.hash != 0 {
		password = hex16(s.hash)
	}
	attrs := []string{"password", password, "sheet", "1",
		"objects", flag(s.objects || s.enhanced && s.allowed&1 == 0),
		"scenarios", flag(s.scenarios || s.enhanced && s.allowed&2 == 0)}
	if s.enhanced {
		for i, name := range protectionActions {
			attrs = append(attrs, name, bit(s.allowed&(4<<i) == 0))
		}
	}
	w.empty("sheetProtection", attrs...)
}

func pageSetup(w *xmlWriter, p *setup) {
	if p.hCenter || p.vCenter || p.grid || p.headings {
		w.empty("printOptions", "horizontalCentered", flag(p.hCenter), "verticalCentered", flag(p.vCenter),
			"headings", flag(p.headings), "gridLines", flag(p.grid))
	}
	if p.hasMargins {
		m := p.margins
		w.empty("pageMargins", "left", num(m[0]), "right", num(m[1]), "top", num(m[2]), "bottom", num(m[3]),
			"header", num(m[4]), "footer", num(m[5]))
	}
	if len(p.page) > 0 {
		w.empty("pageSetup", p.page...)
	}
	if p.header != "" || p.footer != "" {
		w.open("headerFooter")
		if p.header != "" {
			w.elem("oddHeader", p.header)
		}
		if p.footer != "" {
			w.elem("oddFooter", p.footer)
		}
		w.close("headerFooter")
	}
	breaks := func(name string, list []int, max string) {
		if len(list) == 0 {
			return
		}
		w.open(name, "count", itoa(len(list)), "manualBreakCount", itoa(len(list)))
		for _, at := range list {
			w.empty("brk", "id", itoa(at), "max", max, "man", "1")
		}
		w.close(name)
	}
	breaks("rowBreaks", p.rowBreaks, "16383")
	breaks("colBreaks", p.columnBreaks, "1048575")
}

func (b *book) commentsPart(s *sheet) []byte {
	var authors table
	var list xmlWriter
	for i := range s.notes {
		n := &s.notes[i]
		list.open("comment", "ref", cellName(n.at.row, n.at.col), "authorId", itoa(authors.id(n.author)))
		list.open("text")
		b.writeString(&list, &n.text)
		list.close("text")
		list.close("comment")
	}
	w := newXML("comments")
	w.open("authors")
	for _, a := range authors.list {
		w.elem("author", a)
	}
	w.close("authors")
	w.open("commentList")
	w.b = append(w.b, list.b...)
	w.close("commentList")
	w.close("comments")
	return w.b
}

// noteShapes writes the VML drawing that shows the notes of a sheet.
func (b *book) noteShapes(s *sheet, number int) []byte {
	first := b.notes
	b.notes += len(s.notes)
	// A block of 1,024 shape numbers belongs to one drawing.
	var blocks []string
	for block := (first + 1025) / 1024; block <= (b.notes+1024)/1024; block++ {
		blocks = append(blocks, itoa(block))
	}
	var w xmlWriter
	w.b = append(w.b, `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"`+
		` xmlns:x="urn:schemas-microsoft-com:office:excel"><o:shapelayout v:ext="edit"><o:idmap v:ext="edit" data="`+
		strings.Join(blocks, ",")+`"/></o:shapelayout><v:shapetype id="_x0000_t202" coordsize="21600,21600" o:spt="202"`+
		` path="m,l,21600r21600,l21600,xe"><v:stroke joinstyle="miter"/><v:path gradientshapeok="t" o:connecttype="rect"/></v:shapetype>`...)
	for i := range s.notes {
		n := &s.notes[i]
		visibility := "hidden"
		if n.shown {
			visibility = "visible"
		}
		w.open("v:shape", "id", "_x0000_s"+itoa(first+1025+i), "type", "#_x0000_t202",
			"style", "position:absolute;width:108pt;height:60pt;visibility:"+visibility, "fillcolor", "#ffffe1")
		w.b = append(w.b, `<v:shadow on="t" color="black" obscured="t"/><v:path o:connecttype="none"/><v:textbox/>`+
			`<x:ClientData ObjectType="Note"><x:MoveWithCells/><x:SizeWithCells/>`...)
		col, row := min(n.at.col+1, maxCol-2), max(n.at.row-1, 0)
		w.elem("x:Anchor", strings.Join([]string{itoa(col), "15", itoa(row), "2", itoa(col + 2), "15", itoa(row + 4), "4"}, ", "))
		w.elem("x:AutoFill", "False")
		w.elem("x:Row", itoa(n.at.row))
		w.elem("x:Column", itoa(n.at.col))
		if n.shown {
			w.empty("x:Visible")
		}
		w.close("x:ClientData")
		w.close("v:shape")
	}
	w.b = append(w.b, "</xml>"...)
	return w.b
}

// externalPart writes what a workbook keeps of another one it refers to.
func externalPart(sup *supBook) []byte {
	w := newXML("externalLink")
	w.open("externalBook", "r:id", "rId1")
	if len(sup.sheets) > 0 {
		w.open("sheetNames")
		for _, name := range sup.sheets {
			w.empty("sheetName", "val", name)
		}
		w.close("sheetNames")
	}
	if len(sup.names) > 0 {
		w.open("definedNames")
		for _, name := range sup.names {
			w.empty("definedName", "name", name)
		}
		w.close("definedNames")
	}
	if len(sup.cache) > 0 {
		w.open("sheetDataSet")
		seen := map[int]bool{}
		for _, c := range sup.cache {
			if c.sheet >= len(sup.sheets) || seen[c.sheet] {
				continue
			}
			seen[c.sheet] = true
			w.open("sheetData", "sheetId", itoa(c.sheet))
			rows := make([]int, 0, len(c.rows))
			for row := range c.rows {
				rows = append(rows, row)
			}
			slices.Sort(rows)
			for _, row := range rows {
				w.open("row", "r", itoa(row+1))
				for _, cell := range c.rows[row] {
					w.b = append(w.b, cell...)
				}
				w.close("row")
			}
			w.close("sheetData")
		}
		w.close("sheetDataSet")
	}
	w.close("externalBook")
	w.close("externalLink")
	return w.b
}
