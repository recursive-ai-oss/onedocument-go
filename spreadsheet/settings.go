package spreadsheet

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"hash"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/officecrypt"
)

// View is how a sheet is shown on screen.
type View struct {
	// FrozenRows and FrozenColumns are the rows and columns that stay in place
	// while the rest scrolls.
	FrozenRows, FrozenColumns int
	HideGridLines             bool
	HideHeaders               bool
	ShowFormulas              bool
	RightToLeft               bool
	// ZoomPercent is 10 to 400; 0 is 100.
	ZoomPercent int
	// TabColor is the colour of the sheet's tab, the zero Color for none.
	TabColor Color
}

// View returns the settings of the sheet's first view.
func (s *Sheet) View() View {
	n := s.root().Child(nsMain, "sheetViews").Child(nsMain, "sheetView")
	v := View{HideGridLines: !attrBool(n, "showGridLines", true), HideHeaders: !attrBool(n, "showRowColHeaders", true),
		ShowFormulas: attrBool(n, "showFormulas", false), RightToLeft: attrBool(n, "rightToLeft", false),
		ZoomPercent: attrInt(n, "zoomScale", 0),
		TabColor:    parseColor(s.root().Child(nsMain, "sheetPr").Child(nsMain, "tabColor"))}
	if p := n.Child(nsMain, "pane"); strings.HasPrefix(attr(p, "state"), "frozen") {
		v.FrozenColumns, v.FrozenRows = int(attrFloat(p, "xSplit", 0)), int(attrFloat(p, "ySplit", 0))
	}
	return v
}

// SetView changes the sheet's first view.
func (s *Sheet) SetView(v View) error {
	if err := s.Load(); err != nil {
		return err
	}
	if v.FrozenRows < 0 || v.FrozenRows >= MaxRows || v.FrozenColumns < 0 || v.FrozenColumns >= MaxColumns ||
		v.ZoomPercent != 0 && (v.ZoomPercent < 10 || v.ZoomPercent > 400) {
		return invalid("xlsx.view", "the view is out of range")
	}
	if err := s.setTabColor(v.TabColor); err != nil {
		return err
	}
	views, err := ensure(s.frame.Root(), worksheetOrder, "sheetViews")
	if err != nil {
		return err
	}
	n := views.Child(nsMain, "sheetView")
	if n.IsZero() {
		if n, err = appendElem(views, el("sheetView", "workbookViewId", "0")); err != nil {
			return err
		}
	}
	flag := func(name string, on bool, value string) {
		if !on {
			value = ""
		}
		setAttr(n, name, value)
	}
	flag("showGridLines", v.HideGridLines, "0")
	flag("showRowColHeaders", v.HideHeaders, "0")
	flag("showFormulas", v.ShowFormulas, "1")
	flag("rightToLeft", v.RightToLeft, "1")
	flag("zoomScale", v.ZoomPercent != 0, strconv.Itoa(v.ZoomPercent))
	for _, c := range []string{"pane", "selection"} {
		removeChild(n, c)
	}
	s.changed()
	if v.FrozenRows == 0 && v.FrozenColumns == 0 {
		return nil
	}
	top := Ref{v.FrozenRows + 1, v.FrozenColumns + 1}.String()
	pane := el("pane")
	active := "bottomRight"
	switch {
	case v.FrozenColumns == 0:
		active = "bottomLeft"
	case v.FrozenRows == 0:
		active = "topRight"
	}
	if v.FrozenColumns > 0 {
		pane.num("xSplit", v.FrozenColumns)
	}
	if v.FrozenRows > 0 {
		pane.num("ySplit", v.FrozenRows)
	}
	pane.set("topLeftCell", top).set("activePane", active).set("state", "frozen")
	xml := pane.xml(n.Prefix()) + el("selection", "pane", active, "activeCell", top, "sqref", top).xml(n.Prefix())
	_, err = n.PrependXML(xml)
	return err
}

// setTabColor writes the tab colour, leaving one that is unchanged as written.
func (s *Sheet) setTabColor(c Color) error {
	root := s.frame.Root()
	old := root.Child(nsMain, "sheetPr").Child(nsMain, "tabColor")
	if parseColor(old) == c {
		return nil
	}
	s.changed()
	if c == (Color{}) {
		old.Remove()
		return nil
	}
	pr, err := ensure(root, worksheetOrder, "sheetPr")
	if err != nil {
		return err
	}
	_, err = replaceChild(pr, []string{"tabColor", "outlinePr", "pageSetUpPr"}, colorElem("tabColor", c))
	return err
}

// PageMargins are the margins of a printed page, in inches.
type PageMargins struct{ Left, Right, Top, Bottom, Header, Footer float64 }

// PageSetup is how a sheet is printed.
type PageSetup struct {
	// Orientation is "", "portrait" or "landscape".
	Orientation string
	// PaperSize is a number of ECMA-376 Part 1, 18.3.1.63: 1 Letter, 9 A4.
	PaperSize    int
	ScalePercent int
	// FitToPage scales the sheet to FitToWidth pages across and FitToHeight
	// down; 0 leaves that direction free.
	FitToPage               bool
	FitToWidth, FitToHeight int
	// Margins is nil where the sheet records none.
	Margins *PageMargins
	// Header and Footer use Excel's codes, such as "&CPage &P of &N".
	Header, Footer     string
	PrintGridLines     bool
	PrintHeadings      bool
	CenterHorizontally bool
	CenterVertically   bool
	// OverThenDown prints the pages across before down; the zero value goes
	// down first.
	OverThenDown bool
	// BlackAndWhite prints without colours, Draft without graphics.
	BlackAndWhite, Draft bool
	// Errors says how error values print: "" or "displayed" as they are,
	// "blank", "dash" or "NA" (ECMA-376 Part 1, 18.18.60).
	Errors string
	// Comments says where comments print: "" or "none" nowhere,
	// "asDisplayed" or "atEnd".
	Comments string
	// UseFirstPageNumber numbers the pages from FirstPageNumber; without it
	// the application chooses.
	UseFirstPageNumber bool
	FirstPageNumber    int
	// DifferentFirst uses FirstHeader and FirstFooter on the first page,
	// DifferentOddEven uses EvenHeader and EvenFooter on even pages; Header and
	// Footer are then those of the other pages.
	DifferentFirst, DifferentOddEven bool
	FirstHeader, FirstFooter         string
	EvenHeader, EvenFooter           string
	// NoScaleWithDocument keeps headers and footers at full size when the sheet
	// is scaled, and NoAlignWithMargins lets them stand apart from the side
	// margins. The zero values are Excel's: they scale and align.
	NoScaleWithDocument, NoAlignWithMargins bool
	// RowBreaks and ColumnBreaks are the manual page breaks: the rows and
	// columns after which a new page starts.
	RowBreaks, ColumnBreaks []int
}

// PageSetup returns how the sheet is printed.
func (s *Sheet) PageSetup() PageSetup {
	root := s.root()
	setup := root.Child(nsMain, "pageSetup")
	options := root.Child(nsMain, "printOptions")
	hf := root.Child(nsMain, "headerFooter")
	p := PageSetup{Orientation: attr(setup, "orientation"), PaperSize: attrInt(setup, "paperSize", 0),
		ScalePercent: attrInt(setup, "scale", 0),
		FitToPage:    attrBool(root.Child(nsMain, "sheetPr").Child(nsMain, "pageSetUpPr"), "fitToPage", false),
		FitToWidth:   attrInt(setup, "fitToWidth", 1), FitToHeight: attrInt(setup, "fitToHeight", 1),
		Header: textOf(hf.Child(nsMain, "oddHeader")), Footer: textOf(hf.Child(nsMain, "oddFooter")),
		PrintGridLines: attrBool(options, "gridLines", false), PrintHeadings: attrBool(options, "headings", false),
		CenterHorizontally: attrBool(options, "horizontalCentered", false),
		CenterVertically:   attrBool(options, "verticalCentered", false)}
	p.OverThenDown = attr(setup, "pageOrder") == "overThenDown"
	p.BlackAndWhite, p.Draft = attrBool(setup, "blackAndWhite", false), attrBool(setup, "draft", false)
	p.Errors, p.Comments = attr(setup, "errors"), attr(setup, "cellComments")
	p.UseFirstPageNumber = attrBool(setup, "useFirstPageNumber", false)
	first := 0
	if p.UseFirstPageNumber {
		first = 1
	}
	p.FirstPageNumber = attrInt(setup, "firstPageNumber", first)
	p.DifferentFirst, p.DifferentOddEven = attrBool(hf, "differentFirst", false), attrBool(hf, "differentOddEven", false)
	p.NoScaleWithDocument = !attrBool(hf, "scaleWithDoc", true)
	p.NoAlignWithMargins = !attrBool(hf, "alignWithMargins", true)
	for _, part := range p.headerParts()[2:] {
		*part.text = textOf(hf.Child(nsMain, part.name))
	}
	if m := root.Child(nsMain, "pageMargins"); !m.IsZero() {
		p.Margins = &PageMargins{attrFloat(m, "left", 0), attrFloat(m, "right", 0), attrFloat(m, "top", 0),
			attrFloat(m, "bottom", 0), attrFloat(m, "header", 0), attrFloat(m, "footer", 0)}
	}
	p.RowBreaks, p.ColumnBreaks = pageBreaks(root, "rowBreaks"), pageBreaks(root, "colBreaks")
	return p
}

type headerPart struct {
	name string
	text *string
}

// headerParts lists the headers and footers in the order of the schema
// (ECMA-376 Part 1, 18.3.1.46).
func (p *PageSetup) headerParts() []headerPart {
	return []headerPart{{"oddHeader", &p.Header}, {"oddFooter", &p.Footer}, {"evenHeader", &p.EvenHeader},
		{"evenFooter", &p.EvenFooter}, {"firstHeader", &p.FirstHeader}, {"firstFooter", &p.FirstFooter}}
}

func pageBreaks(root markup.Node, list string) []int {
	var out []int
	for n := range root.Child(nsMain, list).Elements() {
		if n.Is(nsMain, "brk") {
			out = append(out, attrInt(n, "id", 0))
		}
	}
	slices.Sort(out)
	return out
}

// setPageBreaks writes one list of breaks, if it differs from the one there.
// last is the end of the other direction, which a break runs across.
func (s *Sheet) setPageBreaks(name string, at []int, limit, last int) error {
	root := s.frame.Root()
	sorted := slices.Compact(slices.Sorted(slices.Values(at)))
	if slices.Equal(sorted, pageBreaks(root, name)) {
		return nil
	}
	if len(sorted) == 0 {
		removeChild(root, name)
		return nil
	}
	if sorted[0] < 1 || sorted[len(sorted)-1] >= limit {
		return invalid("xlsx.page-break", "a page break is off the sheet")
	}
	e := el(name).num("count", len(sorted)).num("manualBreakCount", len(sorted))
	for _, id := range sorted {
		e.add(el("brk").num("id", id).num("max", last-1).set("man", "1"))
	}
	_, err := replaceChild(root, worksheetOrder, e)
	return err
}

// SetPageSetup changes how the sheet is printed. Settings this type does not
// have stay.
func (s *Sheet) SetPageSetup(p PageSetup) error {
	switch p.Errors {
	case "", "displayed", "blank", "dash", "NA":
	default:
		return invalid("xlsx.page-setup", "not a way to print errors")
	}
	switch p.Comments {
	case "", "none", "asDisplayed", "atEnd":
	default:
		return invalid("xlsx.page-setup", "not a place to print comments")
	}
	if p.FirstPageNumber < 0 {
		return invalid("xlsx.page-setup", "a page number cannot be negative")
	}
	if err := s.Load(); err != nil {
		return err
	}
	root := s.frame.Root()
	s.changed()
	if err := s.setPageBreaks("rowBreaks", p.RowBreaks, MaxRows, MaxColumns); err != nil {
		return err
	}
	if err := s.setPageBreaks("colBreaks", p.ColumnBreaks, MaxColumns, MaxRows); err != nil {
		return err
	}
	set := func(n markup.Node, name string, on bool, value string) {
		if !on {
			value = ""
		}
		setAttr(n, name, value)
	}
	if p.PrintGridLines || p.PrintHeadings || p.CenterHorizontally || p.CenterVertically ||
		!root.Child(nsMain, "printOptions").IsZero() {
		o, err := ensure(root, worksheetOrder, "printOptions")
		if err != nil {
			return err
		}
		set(o, "gridLines", p.PrintGridLines, "1")
		set(o, "headings", p.PrintHeadings, "1")
		set(o, "horizontalCentered", p.CenterHorizontally, "1")
		set(o, "verticalCentered", p.CenterVertically, "1")
	}
	m := p.Margins
	if m == nil {
		// Excel's "Normal" margins, which a pageSetup must have before it.
		m = &PageMargins{0.7, 0.7, 0.75, 0.75, 0.3, 0.3}
	}
	margins, err := ensure(root, worksheetOrder, "pageMargins")
	if err != nil {
		return err
	}
	for _, a := range []struct {
		name string
		v    float64
	}{{"left", m.Left}, {"right", m.Right}, {"top", m.Top}, {"bottom", m.Bottom}, {"header", m.Header}, {"footer", m.Footer}} {
		setAttr(margins, a.name, strconv.FormatFloat(a.v, 'f', -1, 64))
	}
	setup, err := ensure(root, worksheetOrder, "pageSetup")
	if err != nil {
		return err
	}
	set(setup, "paperSize", p.PaperSize != 0, strconv.Itoa(p.PaperSize))
	set(setup, "scale", p.ScalePercent != 0, strconv.Itoa(p.ScalePercent))
	set(setup, "fitToWidth", p.FitToPage, strconv.Itoa(p.FitToWidth))
	set(setup, "fitToHeight", p.FitToPage, strconv.Itoa(p.FitToHeight))
	set(setup, "pageOrder", p.OverThenDown, "overThenDown")
	set(setup, "blackAndWhite", p.BlackAndWhite, "1")
	set(setup, "draft", p.Draft, "1")
	setAttr(setup, "errors", p.Errors)
	setAttr(setup, "cellComments", p.Comments)
	set(setup, "useFirstPageNumber", p.UseFirstPageNumber, "1")
	set(setup, "firstPageNumber", p.UseFirstPageNumber || p.FirstPageNumber != 0, strconv.Itoa(p.FirstPageNumber))
	setAttr(setup, "orientation", p.Orientation)
	if p.FitToPage || !root.Child(nsMain, "sheetPr").IsZero() {
		pr, err := ensure(root, worksheetOrder, "sheetPr")
		if err != nil {
			return err
		}
		fit, err := ensure(pr, []string{"tabColor", "outlinePr", "pageSetUpPr"}, "pageSetUpPr")
		if err != nil {
			return err
		}
		set(fit, "fitToPage", p.FitToPage, "1")
	}
	hf := root.Child(nsMain, "headerFooter")
	parts := p.headerParts()
	wanted := p.DifferentFirst || p.DifferentOddEven || p.NoScaleWithDocument || p.NoAlignWithMargins ||
		slices.ContainsFunc(parts, func(h headerPart) bool { return *h.text != "" })
	if wanted || !hf.IsZero() {
		if hf, err = ensure(root, worksheetOrder, "headerFooter"); err != nil {
			return err
		}
		set(hf, "differentOddEven", p.DifferentOddEven, "1")
		set(hf, "differentFirst", p.DifferentFirst, "1")
		set(hf, "scaleWithDoc", p.NoScaleWithDocument, "0")
		set(hf, "alignWithMargins", p.NoAlignWithMargins, "0")
		var order []string
		for _, part := range parts {
			order = append(order, part.name)
		}
		for _, part := range parts {
			if textOf(hf.Child(nsMain, part.name)) == *part.text {
				continue
			}
			removeChild(hf, part.name)
			if *part.text != "" {
				if _, err := insert(hf, order, textElem(part.name, *part.text)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

const (
	printAreaName   = "_xlnm.Print_Area"
	printTitlesName = "_xlnm.Print_Titles"
)

// PrintArea returns the ranges that are printed, none when the whole sheet is.
func (s *Sheet) PrintArea() []Range {
	d, ok := s.wb.LookupName(printAreaName, s.name)
	if !ok {
		return nil
	}
	var out []Range
	for _, part := range splitList(d.Formula) {
		if i := strings.LastIndexByte(part, '!'); i >= 0 {
			if g, err := ParseRange(part[i+1:]); err == nil {
				out = append(out, g)
			}
		}
	}
	return out
}

// SetPrintArea sets the ranges that are printed; with none, the whole sheet
// is.
func (s *Sheet) SetPrintArea(ranges ...Range) error {
	if s == nil {
		return noSheet()
	}
	if len(ranges) == 0 {
		s.wb.RemoveName(printAreaName, s.name)
		return nil
	}
	var parts []string
	for _, g := range ranges {
		if !g.Valid() {
			return invalid("xlsx.invalid-range", "not a range")
		}
		parts = append(parts, quoteSheet(s.name)+"!"+absolute(g))
	}
	return s.wb.DefineName(DefinedName{Name: printAreaName, Sheet: s.name, Formula: strings.Join(parts, ",")})
}

// SetPrintTitles sets the rows and columns printed on every page, given as
// first and last; zeros leave that direction without any.
func (s *Sheet) SetPrintTitles(firstRow, lastRow, firstCol, lastCol int) error {
	if s == nil {
		return noSheet()
	}
	var parts []string
	if firstCol != 0 || lastCol != 0 {
		g := Range{Ref{1, firstCol}, Ref{MaxRows, lastCol}}
		if !g.Valid() {
			return invalid("xlsx.invalid-range", "not columns")
		}
		parts = append(parts, quoteSheet(s.name)+"!"+absolute(g))
	}
	if firstRow != 0 || lastRow != 0 {
		g := Range{Ref{firstRow, 1}, Ref{lastRow, MaxColumns}}
		if !g.Valid() {
			return invalid("xlsx.invalid-range", "not rows")
		}
		parts = append(parts, quoteSheet(s.name)+"!"+absolute(g))
	}
	if parts == nil {
		s.wb.RemoveName(printTitlesName, s.name)
		return nil
	}
	return s.wb.DefineName(DefinedName{Name: printTitlesName, Sheet: s.name, Formula: strings.Join(parts, ",")})
}

// Protection says what stays possible on a protected sheet. The zero value is
// Excel's default: cells can be selected and nothing else.
type Protection struct {
	FormatCells, FormatColumns, FormatRows      bool
	InsertColumns, InsertRows, InsertHyperlinks bool
	DeleteColumns, DeleteRows                   bool
	Sort, AutoFilter, PivotTables               bool
	EditObjects, EditScenarios                  bool
	NoSelectLocked, NoSelectUnlocked            bool
}

// The attributes of sheetProtection, each true when the thing is forbidden
// (ECMA-376 Part 1, 18.3.1.85), and what they are when left out.
var protectionAttrs = []struct {
	name      string
	byDefault bool
	field     func(*Protection) *bool
}{
	{"formatCells", true, func(p *Protection) *bool { return &p.FormatCells }},
	{"formatColumns", true, func(p *Protection) *bool { return &p.FormatColumns }},
	{"formatRows", true, func(p *Protection) *bool { return &p.FormatRows }},
	{"insertColumns", true, func(p *Protection) *bool { return &p.InsertColumns }},
	{"insertRows", true, func(p *Protection) *bool { return &p.InsertRows }},
	{"insertHyperlinks", true, func(p *Protection) *bool { return &p.InsertHyperlinks }},
	{"deleteColumns", true, func(p *Protection) *bool { return &p.DeleteColumns }},
	{"deleteRows", true, func(p *Protection) *bool { return &p.DeleteRows }},
	{"sort", true, func(p *Protection) *bool { return &p.Sort }},
	{"autoFilter", true, func(p *Protection) *bool { return &p.AutoFilter }},
	{"pivotTables", true, func(p *Protection) *bool { return &p.PivotTables }},
	{"objects", false, func(p *Protection) *bool { return &p.EditObjects }},
	{"scenarios", false, func(p *Protection) *bool { return &p.EditScenarios }},
	{"selectLockedCells", false, nil},
	{"selectUnlockedCells", false, nil},
}

// Protection returns what a protected sheet allows, and whether it is
// protected.
func (s *Sheet) Protection() (Protection, bool) {
	n := s.root().Child(nsMain, "sheetProtection")
	var p Protection
	if !attrBool(n, "sheet", false) {
		return p, false
	}
	for _, a := range protectionAttrs {
		if a.field != nil {
			*a.field(&p) = !attrBool(n, a.name, a.byDefault)
		}
	}
	p.NoSelectLocked = attrBool(n, "selectLockedCells", false)
	p.NoSelectUnlocked = attrBool(n, "selectUnlockedCells", false)
	return p, true
}

// HasPassword reports whether removing the sheet's protection asks for a
// password.
func (s *Sheet) HasPassword() bool {
	if _, ok := s.passwordKey(); ok {
		return true
	}
	return s.ownPassword()
}

func (s *Sheet) ownPassword() bool {
	n := s.root().Child(nsMain, "sheetProtection")
	return attr(n, "hashValue") != "" || attr(n, "password") != ""
}

// Protect protects the sheet against editing, with a password if it is not
// "". This keeps a user from changing cells by mistake; it does not encrypt.
// By default the password is hashed with SHA-512 and 100,000 iterations;
// options of [officecrypt.NewPasswordHash] change that and draw a new salt.
func (s *Sheet) Protect(password string, p Protection, opts ...officecrypt.Option) error {
	if err := s.Load(); err != nil {
		return err
	}
	e := el("sheetProtection")
	if password != "" {
		if err := protectionHash(e, "", password, s.name, opts); err != nil {
			return err
		}
	}
	s.key = nil
	e.set("sheet", "1")
	for _, a := range protectionAttrs {
		var forbidden bool
		switch {
		case a.name == "selectLockedCells":
			forbidden = p.NoSelectLocked
		case a.name == "selectUnlockedCells":
			forbidden = p.NoSelectUnlocked
		default:
			forbidden = !*a.field(&p)
		}
		if forbidden != a.byDefault {
			value := "0"
			if forbidden {
				value = "1"
			}
			e.set(a.name, value)
		}
	}
	if _, err := replaceChild(s.frame.Root(), worksheetOrder, e); err != nil {
		return err
	}
	s.changed()
	return nil
}

// Unprotect removes the protection; no password is needed.
func (s *Sheet) Unprotect() error {
	if err := s.Load(); err != nil {
		return err
	}
	s.key = nil
	if removeChild(s.frame.Root(), "sheetProtection") {
		s.changed()
	}
	return nil
}

// CheckPassword reports whether password switches the protection of the sheet
// off: nil if it does or no password is set, an error matching
// [diag.ErrPassword] if not, and [diag.ErrUnsupported] for a hash that is not
// known.
func (s *Sheet) CheckPassword(password string) error {
	if err := s.Load(); err != nil {
		return err
	}
	if k, ok := s.passwordKey(); ok {
		return (*passwordKey)(&k).verify(password)
	}
	n := s.frame.Root().Child(nsMain, "sheetProtection")
	return verifyPassword(n, "", password, attr(n, "hashValue") != "" || attr(n, "password") != "")
}

// Unprotect removes the protection of the workbook; no password is needed.
func (w *Workbook) Unprotect() error {
	w.key = nil
	if removeChild(w.book.root(), "workbookProtection") {
		w.book.touch()
	}
	return nil
}

// WorkbookProtection is what a protected workbook locks.
type WorkbookProtection struct {
	// LockStructure stops sheets from being added, removed, moved or renamed,
	// LockWindows its windows from being moved or resized.
	LockStructure, LockWindows bool
	HasPassword                bool
	// LockRevision keeps change tracking of a shared workbook on.
	// HasRevisionsPassword says that turning it off asks for a password; see
	// [Workbook.CheckRevisionsPassword].
	LockRevision, HasRevisionsPassword bool
}

// Protection returns the protection of the workbook, and whether it has any.
func (w *Workbook) Protection() (WorkbookProtection, bool) {
	n := w.book.root().Child(nsMain, "workbookProtection")
	if n.IsZero() {
		return WorkbookProtection{}, false
	}
	_, key := w.passwordKey()
	return WorkbookProtection{LockStructure: attrBool(n, "lockStructure", false),
		LockWindows:          attrBool(n, "lockWindows", false),
		HasPassword:          key || attr(n, "workbookHashValue") != "" || attr(n, "workbookPassword") != "",
		LockRevision:         attrBool(n, "lockRevision", false),
		HasRevisionsPassword: attr(n, "revisionsHashValue") != "" || attr(n, "revisionsPassword") != ""}, true
}

// Protected reports whether the structure of the workbook is locked.
func (w *Workbook) Protected() bool {
	return attrBool(w.book.root().Child(nsMain, "workbookProtection"), "lockStructure", false)
}

// CheckPassword reports whether password switches the protection of the
// workbook off: nil if it does or no password is set, an error matching
// [diag.ErrPassword] if not, and [diag.ErrUnsupported] for a hash that is not
// known.
func (w *Workbook) CheckPassword(password string) error {
	if k, ok := w.passwordKey(); ok {
		return (*passwordKey)(&k).verify(password)
	}
	n := w.book.root().Child(nsMain, "workbookProtection")
	return verifyPassword(n, "workbook", password, attr(n, "workbookHashValue") != "" || attr(n, "workbookPassword") != "")
}

// MaxSpinCount is the most hash iterations [Sheet.CheckPassword] will do.
const MaxSpinCount = 10_000_000

const spinCount = 100_000

// passwordHash is the hash of ECMA-376 Part 1, 18.2.29: the hash of the salt
// and the password, then of that and a counter, spin times.
func passwordHash(h hash.Hash, salt []byte, password string, spin int) []byte {
	h.Write(salt)
	for _, u := range utf16.Encode([]rune(password)) {
		h.Write([]byte{byte(u), byte(u >> 8)})
	}
	sum := h.Sum(nil)
	var count [4]byte
	for i := range spin {
		h.Reset()
		h.Write(sum)
		binary.LittleEndian.PutUint32(count[:], uint32(i))
		h.Write(count[:])
		sum = h.Sum(sum[:0])
	}
	return sum
}

func attrName(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + strings.ToUpper(name[:1]) + name[1:]
}

// hashAttrs records a password. The salt comes from the password and what it
// protects, so that the same calls give the same file.
func hashAttrs(e *elem, prefix, password, what string) {
	salt := sha256.Sum256([]byte("protection\x00" + what + "\x00" + password))
	sum := passwordHash(sha512.New(), salt[:16], password, spinCount)
	e.set(attrName(prefix, "algorithmName"), "SHA-512")
	e.set(attrName(prefix, "hashValue"), base64.StdEncoding.EncodeToString(sum))
	e.set(attrName(prefix, "saltValue"), base64.StdEncoding.EncodeToString(salt[:16]))
	e.num(attrName(prefix, "spinCount"), spinCount)
}

// legacyHash is the 16-bit hash of older files (ECMA-376 Part 4, 14.7.1).
func legacyHash(password string) uint16 {
	var h uint16
	b := []byte(password)
	if len(b) == 0 {
		return 0
	}
	for i := len(b) - 1; i >= 0; i-- {
		h = (h>>14)&1 | (h<<1)&0x7FFF
		h ^= uint16(b[i])
	}
	h = (h>>14)&1 | (h<<1)&0x7FFF
	h ^= uint16(len(b))
	return h ^ 0xCE4B
}

func checkPassword(n markup.Node, prefix, password string) (bool, error) {
	if stored := attr(n, attrName(prefix, "hashValue")); stored != "" {
		var h hash.Hash
		switch strings.ToUpper(attr(n, attrName(prefix, "algorithmName"))) {
		case "SHA-512":
			h = sha512.New()
		case "SHA-384":
			h = sha512.New384()
		case "SHA-256":
			h = sha256.New()
		case "SHA-1":
			h = sha1.New()
		default:
			return false, diag.NewError(diag.ErrUnsupported, "xlsx.password-hash", diag.Location{},
				"the password is hashed in a way that is not supported")
		}
		salt, err := base64.StdEncoding.DecodeString(attr(n, attrName(prefix, "saltValue")))
		if err != nil {
			return false, diag.NewError(diag.ErrFormat, "xlsx.password-hash", diag.Location{}, "the salt is not base64")
		}
		spin := attrInt(n, attrName(prefix, "spinCount"), 0)
		if spin > MaxSpinCount {
			return false, &diag.LimitError{Limit: "MaxSpinCount", Max: MaxSpinCount}
		}
		return base64.StdEncoding.EncodeToString(passwordHash(h, salt, password, max(spin, 0))) == stored, nil
	}
	name := "password"
	if prefix != "" {
		name = prefix + "Password"
	}
	if stored := attr(n, name); stored != "" {
		v, err := strconv.ParseUint(stored, 16, 16)
		return err == nil && uint16(v) == legacyHash(password), nil
	}
	return false, nil
}
