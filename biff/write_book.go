package biff

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/pyscript"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Records and flags that only writing names.
const (
	recInterfaceHdr    = 0x00E1
	recMms             = 0x00C1
	recInterfaceEnd    = 0x00E2
	recWriteAccess     = 0x005C
	recDSF             = 0x0161
	recRRTabID         = 0x013D
	recProt4Rev        = 0x01AF
	recProt4RevPass    = 0x01BC
	recBackup          = 0x0040
	recHideObj         = 0x008D
	recRefreshAll      = 0x01B7
	recBookBool        = 0x00DA
	recCountry         = 0x008C
	recUsesELFs        = 0x0160
	recExtSST          = 0x00FF
	recGridSet         = 0x0082
	recGuts            = 0x0080
	lblHidden          = 0x0001
	lblFunc            = 0x0002
	lblVB              = 0x0004
	lblProc            = 0x0008
	lblBuiltin         = 0x0020
	supSelf            = 0x0401
	supAddIn           = 0x3A01
	filterDatabaseName = "_xlnm._FilterDatabase"
)

const nsSheet = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
const nsStrictSheet = "http://purl.oclc.org/ooxml/spreadsheetml/main"
const nsStrictRel = "http://purl.oclc.org/ooxml/officeDocument/relationships"

type outSheet struct {
	name        string
	state       int
	part        *opc.Part
	root        markup.Node // zero for a sheet with nothing to write
	stream      records
	filterRange string // the range of the automatic filter
	drawing     *sheetDrawing
}

type outName struct {
	flags       int
	sheet       int // from 0, -1 for the workbook
	name, text  string
	rgce, extra []byte
}

type outBook struct {
	kind   int // bookSelf, bookAddIn or bookExternal
	target string
	sheets []string
	names  []string
	cache  []markup.Node // sheetData of the linked workbook
}

type sstEntry struct {
	text []uint16
	runs []formatRun
	ext  []byte // the phonetic reading, an ExtRst structure
}

// plain reports whether the text is all there is to a string.
func (s sstEntry) plain() bool { return len(s.runs) == 0 && len(s.ext) == 0 }

type exporter struct {
	stop   *stop.Check // of a write under a context
	wb     *spreadsheet.Workbook
	lim    diag.Limits
	loss   *diag.LossReport
	book   markup.Node
	sheets []*outSheet
	names  []outName
	books  []outBook
	xtis   []xti
	styles *styleWriter
	dates  numfmt.DateSystem

	sst       []sstEntry
	sstSource int
	sstIndex  map[string]int
	sstTotal  int

	media []media

	current int // the sheet whose formulas are encoded, or -1

	tables []*outTable
	at     [2]int // the cell whose formula is encoded
	naming bool   // the formula is that of a defined name
	// The cells of the sheets read so far, and those their array formulas and
	// data tables cover.
	held, covered int
}

func (e *exporter) lose(code, sheet, cell, message string) {
	e.loss.Add(code, diag.Omitted, diag.Location{Sheet: sheet, Cell: cell}, message)
}

func (e *exporter) parse(p *opc.Part) (markup.Node, error) {
	data, err := p.Data()
	if err != nil {
		return markup.Node{}, err
	}
	doc, err := markup.Parse(data, markup.WithLimits(e.lim), markup.WithPart(p.Name()))
	if err != nil {
		return markup.Node{}, err
	}
	return doc.Root(), nil
}

func child(n markup.Node, name string) markup.Node {
	if c := n.Child(nsSheet, name); !c.IsZero() {
		return c
	}
	return n.Child(nsStrictSheet, name)
}

func isSheetElement(n markup.Node, name string) bool {
	return n.Is(nsSheet, name) || n.Is(nsStrictSheet, name)
}

// children returns the elements of one name inside an element.
func children(n markup.Node, name string) []markup.Node {
	var out []markup.Node
	if n.IsZero() {
		return nil
	}
	for c := range n.Elements() {
		if isSheetElement(c, name) {
			out = append(out, c)
		}
	}
	return out
}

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
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f == f && f-f == 0 {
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
	if v, ok := n.Attr(nsRel, "id"); ok {
		return v
	}
	v, _ := n.Attr(nsStrictRel, "id")
	return v
}

// unescape decodes the _xHHHH_ form of characters (ECMA-376 Part 1,
// 22.9.2.19).
func unescape(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var units []uint16
	var out []rune
	flush := func() {
		out = append(out, utf16.Decode(units)...)
		units = units[:0]
	}
	for i := 0; i < len(s); {
		if i+7 <= len(s) && s[i] == '_' && s[i+1] == 'x' && s[i+6] == '_' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err == nil {
				units = append(units, uint16(v))
				i += 7
				continue
			}
		}
		flush()
		for _, r := range s[i:] {
			out = append(out, r)
			i += len(string(r))
			break
		}
	}
	flush()
	return string(out)
}

// build makes the streams of the compound file of a workbook.
func build(wb *spreadsheet.Workbook, c config) ([]cfbio.Item, *diag.LossReport, error) {
	e := &exporter{wb: wb, stop: c.stop, lim: c.lim, loss: &diag.LossReport{}, current: -1, sstIndex: map[string]int{},
		books: []outBook{{kind: bookSelf}}, dates: wb.DateSystem()}
	main := wb.Package().MainPart()
	if main == nil {
		return nil, nil, diag.NewError(diag.ErrFormat, "xls.no-main-part", diag.Location{}, "the workbook has no main part")
	}
	var err error
	if e.book, err = e.parse(main); err != nil {
		return nil, nil, err
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, nil, err
	}
	e.styles = newStyleWriter(wb, e.loss)
	e.styles.build()
	if err := e.sheetList(rels); err != nil {
		return nil, nil, err
	}
	if err := e.externalBooks(rels); err != nil {
		return nil, nil, err
	}
	if err := e.readTables(); err != nil {
		return nil, nil, err
	}
	for p := range wb.Package().Parts() {
		switch ct := p.ContentType(); {
		case strings.HasSuffix(ct, ".sharedStrings+xml"):
			if err := e.readStrings(p); err != nil {
				return nil, nil, err
			}
		case strings.Contains(ct, "vbaProject"):
			e.lose("xls.macros", "", "", "the VBA project is not written")
		case strings.Contains(ct, "pivotTable+xml"):
			e.lose("xls.pivot-table", "", "", "pivot tables are not written; their cells are")
		}
	}
	e.definedNames()
	for i, s := range e.sheets {
		e.current = i
		if err := e.sheet(i, s); err != nil {
			return nil, nil, err
		}
	}
	e.current = -1
	stream, err := e.stream()
	if err != nil {
		return nil, nil, err
	}
	if int64(len(stream)) > e.lim.MaxPartSize {
		return nil, nil, diag.NewError(diag.ErrLimit, "xls.too-large", diag.Location{}, "the workbook stream is larger than MaxPartSize")
	}
	items := []cfbio.Item{cfbio.Bytes("Workbook", stream)}
	props, err := e.properties()
	if err != nil {
		return nil, nil, err
	}
	return append(items, props...), e.loss, nil
}

func (e *exporter) sheetList(rels *opc.Relationships) error {
	for i, n := range children(child(e.book, "sheets"), "sheet") {
		s := &outSheet{name: attr(n, "name")}
		switch attr(n, "state") {
		case "hidden":
			s.state = 1
		case "veryHidden":
			s.state = 2
		}
		if rel, ok := rels.ByID(relID(n)); ok {
			s.part = rels.Part(rel)
		}
		if s.part != nil {
			root, err := e.parse(s.part)
			if err != nil {
				return err
			}
			switch {
			case isSheetElement(root, "worksheet"):
				s.root = root
			default:
				e.lose("xls.sheet-kind", s.name, "", "a chart, dialog or macro sheet is written empty")
			}
		}
		if i >= 0x7FFF {
			return diag.NewError(diag.ErrUnsupported, "xls.too-many-sheets", diag.Location{}, "BIFF8 holds 32,767 sheets")
		}
		s.filterRange = attr(child(s.root, "autoFilter"), "ref")
		e.sheets = append(e.sheets, s)
	}
	if len(e.sheets) == 0 {
		return diag.NewError(diag.ErrInvalid, "xls.no-sheet", diag.Location{}, "a workbook needs a sheet")
	}
	return nil
}

// externalBooks reads the sheet lists, names and cached cells of the linked
// workbooks.
func (e *exporter) externalBooks(rels *opc.Relationships) error {
	for _, n := range children(child(e.book, "externalReferences"), "externalReference") {
		book := outBook{kind: bookExternal}
		if rel, ok := rels.ByID(relID(n)); ok {
			if p := rels.Part(rel); p != nil {
				x, err := e.parse(p)
				if err != nil {
					return err
				}
				link := child(x, "externalBook")
				inner, err := p.Relationships()
				if err != nil {
					return err
				}
				if r, ok := inner.ByID(relID(link)); ok {
					book.target = r.Target
				}
				for _, s := range children(child(link, "sheetNames"), "sheetName") {
					book.sheets = append(book.sheets, attr(s, "val"))
				}
				for _, s := range children(child(link, "definedNames"), "definedName") {
					book.names = append(book.names, attr(s, "name"))
				}
				book.cache = children(child(link, "sheetDataSet"), "sheetData")
			}
		}
		if book.target == "" || len(book.sheets) == 0 {
			e.lose("xls.external-link", "", "", "a link that is not to a workbook is not written")
		}
		e.books = append(e.books, book)
	}
	return nil
}

func (e *exporter) definedNames() {
	for _, n := range children(child(e.book, "definedNames"), "definedName") {
		x := outName{name: attr(n, "name"), sheet: attrInt(n, "localSheetId", -1), text: unescape(n.Text())}
		if x.sheet >= len(e.sheets) || x.sheet < -1 {
			x.sheet = -1
		}
		if attrBool(n, "hidden", false) {
			x.flags |= lblHidden
		}
		if attrBool(n, "function", false) {
			x.flags |= lblFunc | lblProc
		}
		if attrBool(n, "vbProcedure", false) {
			x.flags |= lblVB | lblProc
		}
		if attrBool(n, "xlm", false) {
			x.flags |= lblProc
		}
		if attr(n, "comment") != "" {
			e.lose("xls.name-comment", "", "", "the comment of a defined name is not written")
		}
		e.names = append(e.names, x)
	}
	// An automatic filter needs its hidden name ([MS-XLS] 2.4.30).
	for i, s := range e.sheets {
		if s.filterRange == "" || slices.ContainsFunc(e.names, func(n outName) bool {
			return n.sheet == i && strings.EqualFold(n.name, filterDatabaseName)
		}) {
			continue
		}
		if r, ok := parseArea(s.filterRange); ok {
			f := calc.Formula{Root: &calc.RefNode{Sheet: calc.SheetSpec{First: s.name}, Shape: calc.RefArea,
				From: calc.CellRef{Row: r.r1 + 1, Column: r.c1 + 1, AbsRow: true, AbsColumn: true},
				To:   calc.CellRef{Row: r.r2 + 1, Column: r.c2 + 1, AbsRow: true, AbsColumn: true}}}
			e.names = append(e.names, outName{flags: lblHidden, sheet: i, name: filterDatabaseName, text: f.Format(calc.Stored())})
		}
	}
}

// -- the numbers formulas use

func (e *exporter) sheetIndex(name string) int {
	return slices.IndexFunc(e.sheets, func(s *outSheet) bool { return strings.EqualFold(s.name, name) })
}

// bookOf returns the position of a linked workbook, or of this one for "".
func (e *exporter) bookOf(name string) (int, bool) {
	if name == "" {
		return 0, true
	}
	n, err := strconv.Atoi(name)
	if err != nil || n < 1 {
		return 0, false
	}
	for i := range e.books {
		if e.books[i].kind == bookExternal {
			if n--; n == 0 {
				return i, e.books[i].target != "" && len(e.books[i].sheets) > 0
			}
		}
	}
	return 0, false
}

func (e *exporter) xtiIndex(x xti) int {
	if i := slices.Index(e.xtis, x); i >= 0 {
		return i
	}
	e.xtis = append(e.xtis, x)
	return len(e.xtis) - 1
}

// IndexOfSheet implements [tokens.Index].
func (e *exporter) IndexOfSheet(s calc.SheetSpec) (int, bool) {
	if s.Path != "" {
		return 0, false
	}
	book, ok := e.bookOf(s.Book)
	if !ok {
		return 0, false
	}
	find := func(name string) int {
		if book == 0 {
			return e.sheetIndex(name)
		}
		return slices.IndexFunc(e.books[book].sheets, func(s string) bool { return strings.EqualFold(s, name) })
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
func (e *exporter) IndexOfDeletedSheet() (int, bool) { return e.xtiIndex(xti{0, -1, -1}), true }

// IndexOfName implements [tokens.Index].
func (e *exporter) IndexOfName(sheet calc.SheetSpec, name string) (int, bool) {
	if sheet.Book != "" || sheet.Path != "" || sheet.Last != "" {
		return 0, false
	}
	find := func(scope int) int {
		return slices.IndexFunc(e.names, func(n outName) bool { return n.sheet == scope && strings.EqualFold(n.name, name) })
	}
	if sheet.First != "" {
		scope := e.sheetIndex(sheet.First)
		if scope < 0 {
			return 0, false
		}
		i := find(scope)
		return i + 1, i >= 0
	}
	if e.current >= 0 {
		if i := find(e.current); i >= 0 {
			return i + 1, true
		}
	}
	if i := find(-1); i >= 0 {
		return i + 1, true
	}
	// LET and LAMBDA came after the format, and so did the names they bind.
	// Other functions newer than 2007 are calls of a hidden name
	// ([MS-XLS] 2.4.150).
	// A function passed as a value is left out too: Excel 97 to 2003 files
	// give no way to store it that Excel reads back.
	if !strings.HasPrefix(name, "_xlfn.") || name == "_xlfn.LET" || name == "_xlfn.LAMBDA" || len(e.names) >= 0xFFFE {
		return 0, false
	}
	e.names = append(e.names, outName{flags: lblHidden | lblFunc | lblProc, sheet: -1, name: name,
		rgce: []byte{0x1C, 0x1D}})
	return len(e.names), true
}

// IndexOfExternName implements [tokens.Index].
func (e *exporter) IndexOfExternName(sheet calc.SheetSpec, name string) (int, int, bool) {
	if sheet.IsZero() {
		return e.addIn(name)
	}
	book, ok := e.bookOf(sheet.Book)
	if !ok || book == 0 || sheet.First != "" {
		return 0, 0, false
	}
	i := slices.IndexFunc(e.books[book].names, func(s string) bool { return strings.EqualFold(s, name) })
	if i < 0 {
		return 0, 0, false
	}
	return e.xtiIndex(xti{book, -2, -2}), i + 1, true
}

// addIn numbers a function of the add-in book, adding the book and the name
// when a formula first calls them ([MS-XLS] 2.4.271, SupBook of add-ins).
func (e *exporter) addIn(name string) (int, int, bool) {
	book := slices.IndexFunc(e.books, func(b outBook) bool { return b.kind == bookAddIn })
	if book < 0 {
		book = len(e.books)
		e.books = append(e.books, outBook{kind: bookAddIn})
	}
	i := slices.Index(e.books[book].names, name)
	if i < 0 {
		i = len(e.books[book].names)
		e.books[book].names = append(e.books[book].names, name)
	}
	return e.xtiIndex(xti{book, -2, -2}), i + 1, true
}

// tokens encodes the text of a formula stored at row and col, both from 0.
func (e *exporter) tokens(text string, use tokens.Use, row, col int) (rgce, extra []byte, err error) {
	e.at, e.naming = [2]int{row, col}, use == tokens.NameUse
	f, err := calc.Parse(text, calc.WithMaxLength(e.lim.MaxFormulaLength), calc.WithMaxDepth(e.lim.MaxFormulaDepth))
	if err != nil {
		return nil, nil, err
	}
	// The format has no place for the scripts PY numbers.
	if pyscript.Called(text) {
		return nil, nil, errors.New("PY calls a script, which this format cannot hold")
	}
	rgce, extra, err = tokens.Encode(f.Root, tokens.Context{Format: tokens.BIFF8, Use: use,
		Origin: calc.Cell{Row: row + 1, Column: col + 1}, Index: e})
	if err == nil && len(rgce) > 0xFFFF {
		err = tokens.ErrTokens
	}
	return rgce, extra, err
}

// -- shared strings

func (e *exporter) readStrings(p *opc.Part) error {
	root, err := e.parse(p)
	if err != nil {
		return err
	}
	for _, si := range children(root, "si") {
		entry := e.richString(si)
		if len(e.sst) >= e.lim.MaxCells {
			return diag.NewError(diag.ErrLimit, "xls.too-many-strings", diag.Location{}, "more shared strings than MaxCells")
		}
		if entry.plain() {
			key := string(utf16.Decode(entry.text))
			if _, ok := e.sstIndex[key]; !ok {
				e.sstIndex[key] = len(e.sst)
			}
		}
		e.sst = append(e.sst, entry)
	}
	e.sstSource = len(e.sst)
	return nil
}

// richString reads the text and runs of a string item (ECMA-376 Part 1,
// 18.4.8). A cell holds at most 32,767 characters.
func (e *exporter) richString(n markup.Node) sstEntry {
	const most = 32767
	var s sstEntry
	add := func(t string) {
		s.text = append(s.text, units(unescape(t), most-len(s.text))...)
	}
	var phonetic []uint16
	var runs body
	count := 0
	for c := range n.Elements() {
		switch {
		case isSheetElement(c, "t"):
			add(c.Text())
		case isSheetElement(c, "r"):
			at := len(s.text)
			font := -1
			if pr := child(c, "rPr"); !pr.IsZero() {
				font = e.styles.font(runFont(pr))
			} else if len(s.runs) > 0 {
				font = 0
			}
			add(child(c, "t").Text())
			if font >= 0 && at < len(s.text) && len(s.runs) < 8192 {
				s.runs = append(s.runs, formatRun{at, font})
			}
		case isSheetElement(c, "rPh"):
			first, end := attrInt(c, "sb", 0), attrInt(c, "eb", 0)
			u := units(unescape(child(c, "t").Text()), 8192-len(phonetic))
			if count < 8192 && len(u) > 0 {
				runs.u16(len(phonetic), first, max(end-first, 0))
				phonetic = append(phonetic, u...)
				count++
			}
		}
	}
	if count > 0 {
		s.ext = e.phonetic(child(n, "phoneticPr"), phonetic, count, runs)
	}
	return s
}

var (
	phoneticTypes = []string{"halfwidthKatakana", "fullwidthKatakana", "Hiragana", "noConversion"}
	phoneticAlign = []string{"noControl", "left", "center", "distributed"}
)

// phonetic is the ExtRst structure of a phonetic reading ([MS-XLS] 2.5.109).
func (e *exporter) phonetic(pr markup.Node, text []uint16, count int, runs body) []byte {
	var data body
	data.u16(e.styles.fontAt(attrInt(pr, "fontId", 0)),
		indexOf(phoneticTypes, attr(pr, "type"), 1)|indexOf(phoneticAlign, attr(pr, "alignment"), 1)<<2,
		count, len(text), len(text))
	for _, c := range text {
		data.u16(int(c))
	}
	data.bytes(runs)
	var b body
	b.u16(1, len(data))
	b.bytes(data)
	return b
}

// runFont reads the properties of a run of rich text.
func runFont(pr markup.Node) spreadsheet.Font {
	var f spreadsheet.Font
	for c := range pr.Elements() {
		on := attr(c, "val") != "0" && attr(c, "val") != "false"
		switch c.LocalName() {
		case "b":
			f.Bold = on
		case "i":
			f.Italic = on
		case "strike":
			f.Strike = on
		case "outline":
			f.Outline = on
		case "shadow":
			f.Shadow = on
		case "u":
			if f.Underline = attr(c, "val"); f.Underline == "" {
				f.Underline = "single"
			}
		case "vertAlign":
			f.VertAlign = attr(c, "val")
		case "sz":
			f.SizePoints = attrFloat(c, "val", 11)
		case "rFont":
			f.Name = attr(c, "val")
		case "family":
			f.Family = attrInt(c, "val", 0)
		case "charset":
			f.Charset = attrInt(c, "val", 0)
		case "color":
			f.Color = colorOf(c)
		}
	}
	return f
}

// colorOf reads a color element.
func colorOf(n markup.Node) spreadsheet.Color {
	c := spreadsheet.Color{Tint: attrFloat(n, "tint", 0)}
	if v := attr(n, "rgb"); v != "" {
		if x, err := strconv.ParseUint(v, 16, 32); err == nil {
			c.Kind, c.Value = spreadsheet.RGBColor, uint32(x)|0xFF000000
		}
	} else if attr(n, "theme") != "" {
		c.Kind, c.Value = spreadsheet.ThemeColor, uint32(attrInt(n, "theme", 0))
	} else if attr(n, "indexed") != "" {
		c.Kind, c.Value = spreadsheet.IndexedColor, uint32(attrInt(n, "indexed", 0))
	}
	return c
}

// shared returns the number of a plain string in the shared table.
func (e *exporter) shared(s sstEntry) int {
	if s.plain() {
		key := string(utf16.Decode(s.text))
		if i, ok := e.sstIndex[key]; ok {
			return i
		}
		e.sstIndex[key] = len(e.sst)
	}
	e.sst = append(e.sst, s)
	return len(e.sst) - 1
}

// splitter writes a record and the Continue records its strings are split
// into ([MS-XLS] 2.5.293).
type splitter struct {
	r   *records
	typ uint16
	b   body
}

func (s *splitter) flush() {
	s.r.put(s.typ, s.b)
	s.typ, s.b = recContinue, s.b[:0]
}

// room makes sure n bytes fit in the current record.
func (s *splitter) room(n int) {
	if len(s.b)+n > MaxRecordData {
		s.flush()
	}
}

// chars writes characters that may go on in Continue records, each of which
// begins with a new option byte.
func (s *splitter) chars(u []uint16) {
	wide := wideChars(u)
	size := 1 + boolInt(wide)
	for len(u) > 0 {
		n := min((MaxRecordData-len(s.b))/size, len(u))
		if n < len(u) && n > 0 && utf16.IsSurrogate(rune(u[n-1])) && u[n-1] < 0xDC00 {
			n--
		}
		for _, c := range u[:n] {
			if wide {
				s.b.u16(int(c))
			} else {
				s.b.u8(int(c))
			}
		}
		if u = u[n:]; len(u) > 0 {
			s.flush()
			s.b.u8(boolInt(wide))
		}
	}
}

// data writes bytes that may be cut anywhere.
func (s *splitter) data(p []byte) {
	for len(p) > 0 {
		s.room(1)
		n := min(MaxRecordData-len(s.b), len(p))
		s.b.bytes(p[:n])
		p = p[n:]
	}
}

// writeStrings writes the SST record and the ExtSST index of it (2.4.265,
// 2.4.107). base is the stream position of the records written so far.
func (e *exporter) writeStrings(r *records) {
	if len(e.sst) == 0 {
		return
	}
	bucket := max(8, len(e.sst)/127+1)
	type place struct{ position, offset int }
	var index []place
	s := splitter{r: r, typ: recSST}
	s.b.u32(max(e.sstTotal, len(e.sst)), len(e.sst))
	for i, x := range e.sst {
		header := 3
		if len(x.runs) > 0 {
			header += 2
		}
		if len(x.ext) > 0 {
			header += 4
		}
		// The count, the flags and the first character stay together.
		if len(x.text) > 0 {
			s.room(header + 2)
		} else {
			s.room(header)
		}
		if i%bucket == 0 {
			index = append(index, place{len(*r) + 4 + len(s.b), 4 + len(s.b)})
		}
		s.b.u16(len(x.text))
		flags := boolInt(wideChars(x.text))
		if len(x.runs) > 0 {
			flags |= 8
		}
		if len(x.ext) > 0 {
			flags |= 4
		}
		s.b.u8(flags)
		if len(x.runs) > 0 {
			s.b.u16(len(x.runs))
		}
		if len(x.ext) > 0 {
			s.b.u32(len(x.ext))
		}
		s.chars(x.text)
		for _, run := range x.runs {
			s.room(4)
			s.b.u16(run.at, run.font)
		}
		s.data(x.ext)
	}
	s.flush()
	var b body
	b.u16(bucket)
	for _, p := range index {
		b.u32(p.position)
		b.u16(p.offset, 0)
	}
	r.put(recExtSST, b)
}

// -- the workbook stream

func bofRecord(r *records, substream int) {
	var b body
	b.u16(0x0600, substream, 0x0DBB, 0x07CC)
	b.u32(0, 6)
	r.put(recBOF, b)
}

// stream writes the globals and the sheets after them.
func (e *exporter) stream() ([]byte, error) {
	// Encoding the names may add hidden names and sheet references.
	for i := 0; i < len(e.names); i++ {
		n := &e.names[i]
		if n.rgce != nil {
			continue
		}
		e.current = n.sheet
		rgce, extra, err := e.tokens(n.text, tokens.NameUse, 0, 0)
		n = &e.names[i]
		if err != nil {
			e.lose("xls.formula", "", "", "the defined name "+n.name+" is written as #NAME?: "+err.Error())
			rgce, extra = []byte{0x1C, 0x1D}, nil
		}
		n.rgce, n.extra = rgce, extra
	}
	e.current = -1

	var r records
	bofRecord(&r, 0x0005)
	r.word(recInterfaceHdr, 1200)
	r.word(recMms, 0)
	r.put(recInterfaceEnd, nil)
	var user body
	user.long("onedocument")
	for len(user) < 112 {
		user.u8(' ')
	}
	r.put(recWriteAccess, user)
	r.word(recCodePage, 1200)
	r.word(recDSF, 0)
	var tabs body
	for i := range e.sheets {
		tabs.u16(i + 1)
	}
	r.put(recRRTabID, tabs)
	protection := child(e.book, "workbookProtection")
	r.word(recWinProtect, boolInt(attrBool(protection, "lockWindows", false)))
	r.word(recProtect, boolInt(attrBool(protection, "lockStructure", false)))
	hash, _ := strconv.ParseUint(attr(protection, "workbookPassword"), 16, 16)
	r.word(recPassword, int(hash))
	if attr(protection, "workbookHashValue") != "" {
		e.lose("xls.protection-hash", "", "", "the workbook's hashed password is not written")
	}
	r.word(recProt4Rev, 0)
	r.word(recProt4RevPass, 0)
	e.window(&r)
	r.word(recBackup, 0)
	r.word(recHideObj, 0)
	r.word(recDateMode, boolInt(e.dates == numfmt.Date1904))
	r.word(recCalcPrecision, boolInt(attrBool(child(e.book, "calcPr"), "fullPrecision", true)))
	r.word(recRefreshAll, 0)
	r.word(recBookBool, 0)

	// The strings and the differential formats have their fonts and colours by
	// now, so the style sheet is complete.
	e.styles.write(&r)
	e.styles.writePalette(&r)
	r.word(recUsesELFs, 0)

	var positions []int // of the position fields of the BoundSheet records
	for _, s := range e.sheets {
		var b body
		b.u32(0)
		b.u8(s.state, 0)
		name := units(s.name, 31)
		b.u8(len(name))
		b.flagged(name)
		positions = append(positions, len(r)+4)
		r.put(recBoundSheet, b)
	}
	r.word(recCountry, 1, 1)
	e.links(&r)
	for _, n := range e.names {
		var b body
		name, flags := units(n.name, 255), n.flags
		if rest, ok := strings.CutPrefix(n.name, "_xlnm."); ok {
			if code := slices.IndexFunc(builtinNames, func(s string) bool { return strings.EqualFold(s, rest) }); code >= 0 {
				name, flags = []uint16{uint16(code)}, flags|lblBuiltin
			}
		}
		b.u16(flags)
		b.u8(0, len(name))
		b.u16(len(n.rgce), 0, n.sheet+1)
		b.u32(0)
		b.flagged(name)
		b.bytes(n.rgce)
		b.bytes(n.extra)
		r.put(recName, b)
	}
	e.drawingGroup(&r)
	e.writeStrings(&r)
	r.put(recEOF, nil)

	for i, s := range e.sheets {
		le.PutUint32(r[positions[i]:], uint32(len(r)))
		r = append(r, s.stream...)
		if int64(len(r)) > e.lim.MaxPartSize {
			break
		}
	}
	return r, nil
}

// window writes the Window1 record of the workbook view.
func (e *exporter) window(r *records) {
	var v markup.Node
	if views := children(child(e.book, "bookViews"), "workbookView"); len(views) > 0 {
		v = views[0]
	}
	flags := 0
	switch attr(v, "visibility") {
	case "hidden", "veryHidden":
		flags |= 1
	}
	if attrBool(v, "minimized", false) {
		flags |= 2
	}
	for _, f := range []struct {
		name string
		mask int
	}{{"showHorizontalScroll", 8}, {"showVerticalScroll", 0x10}, {"showSheetTabs", 0x20}} {
		if attrBool(v, f.name, true) {
			flags |= f.mask
		}
	}
	active := min(max(attrInt(v, "activeTab", 0), 0), len(e.sheets)-1)
	r.word(recWindow1, attrInt(v, "xWindow", 0), attrInt(v, "yWindow", 0), attrInt(v, "windowWidth", 28800),
		attrInt(v, "windowHeight", 15000), flags, active, min(max(attrInt(v, "firstSheet", 0), 0), len(e.sheets)-1), 1,
		attrInt(v, "tabRatio", 600))
}

// links writes the books formulas refer to and the table of their sheets
// ([MS-XLS] 2.4.271, 2.4.105).
func (e *exporter) links(r *records) {
	if len(e.xtis) == 0 && len(e.books) == 1 {
		return
	}
	for i, book := range e.books {
		var b body
		switch book.kind {
		case bookSelf:
			b.u16(len(e.sheets), supSelf)
			r.put(recSupBook, b)
		case bookAddIn:
			b.u16(1, supAddIn)
			r.put(recSupBook, b)
			externNames(r, book.names)
		default:
			b.u16(len(book.sheets))
			// An encoded path ([MS-XLS] 2.5.277): the slashes of a relative
			// address are directory separators.
			path := units("\x01"+strings.ReplaceAll(strings.ReplaceAll(book.target, "../", "\x04"), "/", "\x03"), 255)
			if strings.Contains(book.target, ":") {
				path = units(book.target, 255)
			}
			b.u16(len(path))
			b.flagged(path)
			for _, s := range book.sheets {
				b.long(s)
			}
			r.put(recSupBook, b)
			externNames(r, book.names)
			e.cache(r, i)
		}
	}
	var b body
	b.u16(len(e.xtis))
	for _, x := range e.xtis {
		b.u16(x.book, x.first, x.last)
	}
	r.put(recExternSheet, b)
}

// externNames writes the names of another book, each defined as #REF! there
// ([MS-XLS] 2.4.105).
func externNames(r *records, names []string) {
	for _, name := range names {
		var b body
		b.u16(0)
		b.u32(0)
		b.short(name)
		b.u16(2)
		b.u8(0x1C, 0x17)
		r.put(recExternName, b)
	}
}

// cache writes the cached cells of a linked workbook (2.4.350, 2.4.65).
func (e *exporter) cache(r *records, book int) {
	for _, data := range e.books[book].cache {
		type cached struct {
			row, col int
			value    body
		}
		var cells []cached
		for _, row := range children(data, "row") {
			for _, c := range children(row, "cell") {
				ref, err := spreadsheet.ParseRef(attr(c, "r"))
				if err != nil || ref.Row > maxRow+1 || ref.Column > maxCol+1 {
					continue
				}
				text := child(c, "v").Text()
				var v body
				switch attr(c, "t") {
				case "str", "s", "inlineStr":
					v.u8(2)
					v.long(string(utf16.Decode(units(unescape(text), 255))))
				case "b":
					v.u8(4, boolInt(text == "1" || text == "true"))
					v.zero(7)
				case "e":
					v.u8(16, int(errorCode(text)))
					v.zero(7)
				default:
					f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
					if err != nil {
						continue
					}
					v.u8(1)
					v.f64(f)
				}
				cells = append(cells, cached{ref.Row - 1, ref.Column - 1, v})
			}
		}
		var crns []body
		for i := 0; i < len(cells); {
			j, b := i+1, body(nil)
			for j < len(cells) && cells[j].row == cells[i].row && cells[j].col == cells[j-1].col+1 {
				j++
			}
			b.u8(cells[j-1].col, cells[i].col)
			b.u16(cells[i].row)
			for _, c := range cells[i:j] {
				b.bytes(c.value)
			}
			crns = append(crns, b)
			i = j
		}
		var b body
		b.u16(len(crns), attrInt(data, "sheetId", 0))
		r.put(recXCT, b)
		for _, c := range crns {
			r.put(recCRN, c)
		}
	}
}

// errorCode is the byte of an error value; newer ones are written as #VALUE!.
func errorCode(text string) byte {
	if f, err := calc.Parse(text); err == nil {
		if lit, ok := f.Root.(*calc.ErrorLit); ok {
			code, _ := tokens.ErrorByte(lit.Code)
			return code
		}
	}
	return 0x0F
}
