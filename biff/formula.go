package biff

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// formula reads a Formula record ([MS-XLS] 2.4.127).
func (sb *sheetBuilder) formula(f *fields) error {
	b := sb.b
	sb.want = 0
	c := sb.head(f, b.version == 2)
	value := f.fixed(8)
	var flags, n int
	switch {
	case b.version >= 5:
		flags = f.u16()
		f.skip(4)
		n = f.u16()
	case b.version >= 3:
		flags, n = f.u16(), f.u16()
	default:
		flags, n = f.u8(), f.u8()
	}
	if f.bad {
		return nil
	}
	if n > f.left() {
		b.defect("xls.formula-length", "a formula is longer than its record")
	} else {
		c.formula = &formula{rgce: f.take(n), flags: flags}
		c.formula.extra = f.rest()
	}
	text := false
	if value[6] == 0xFF && value[7] == 0xFF {
		switch value[0] {
		case 0:
			c.kind, text = cellText, true
		case 1:
			c.kind, c.num = cellBool, float64(value[2])
		case 2:
			c.kind, c.num = cellError, float64(value[2])
		default:
			c.kind = cellText
		}
	} else {
		c.kind, c.num = cellNumber, math.Float64frombits(le.Uint64(value))
	}
	sb.last = pos{c.row, c.col}
	before := len(sb.s.cells)
	if err := sb.add(c); err != nil {
		return err
	}
	if text && len(sb.s.cells) > before {
		sb.want = len(sb.s.cells)
	}
	return nil
}

// group reads a shared formula, an array formula or a data table, which
// follows the first formula that uses it.
func (sb *sheetBuilder) group(typ uint16, f *fields) {
	b, s := sb.b, sb.s
	g := &group{r1: f.u16(), r2: f.u16(), c1: f.u8(), c2: f.u8()}
	switch typ {
	case recSharedFormula:
		g.kind = groupShared
		f.skip(2)
		g.rgce = f.take(min(f.u16(), f.left()))
	case recArray, recArray2:
		g.kind = groupArray
		var n int
		if typ == recArray2 {
			g.flags = f.u8()
			n = f.u8()
		} else {
			g.flags = f.u16()
			if b.version >= 5 {
				f.skip(4)
			}
			n = f.u16()
		}
		g.rgce = f.take(min(n, f.left()))
	default:
		g.kind = groupTable
		if typ == recTable2 {
			g.flags = f.u8()
		} else {
			g.flags = f.u16()
		}
		g.row1, g.col1, g.row2, g.col2 = f.u16(), f.u16(), f.u16(), f.u16()
	}
	g.extra = f.rest()
	if f.bad || g.r1 > g.r2 || g.c1 > g.c2 {
		b.defect("xls.formula-group-invalid", "a shared or array formula covers no range")
		return
	}
	g.index = sb.groups
	sb.groups++
	if g.contains(sb.last.row, sb.last.col) {
		s.shared[sb.last] = g
	}
	if _, ok := s.shared[pos{g.r1, g.c1}]; !ok {
		s.shared[pos{g.r1, g.c1}] = g
	}
}

// cellFormula writes the f element of a formula cell. It writes none for the
// cells of an array beyond the first, or for tokens that cannot be read.
// cellFormula writes the f element of a cell and says in out what it wrote. It
// returns false for a data table, which out has no room for.
func (b *book) cellFormula(w *xmlWriter, s *sheet, c *cell, out *bridge.SheetCell) (bool, error) {
	rgce := c.formula.rgce
	origin := calc.Cell{Row: c.row + 1, Column: c.col + 1}
	// An empty string still to be calculated is no value yet.
	if c.kind == cellText && c.text == "" && c.formula.flags&1 != 0 {
		c.kind = cellBlank
	}
	if len(rgce) == 0 || rgce[0] != 0x01 && rgce[0] != 0x02 {
		text, err := b.text(rgce, c.formula.extra, tokens.CellUse, origin)
		if err != nil || text == "" {
			return true, err
		}
		w.elem("f", text)
		out.HasFormula, out.Formula, out.Preserve = true, asRead(text), keepsSpace(text)
		return true, nil
	}
	var key pos
	switch {
	case len(rgce) >= 5:
		key = pos{int(le.Uint16(rgce[1:])), int(le.Uint16(rgce[3:]))}
	case len(rgce) == 4 && b.version == 2:
		key = pos{int(le.Uint16(rgce[1:])), int(rgce[3])}
	}
	g := s.shared[key]
	if g == nil || !g.contains(c.row, c.col) {
		b.defect("xls.formula-group-missing", "a formula names a shared formula that does not exist")
		return true, nil
	}
	ref := rangeName(g.r1, g.r2, min(g.c1, maxCol), min(g.c2, maxCol))
	first := c.row == g.r1 && c.col == g.c1
	switch g.kind {
	case groupShared:
		if g.used {
			w.empty("f", "t", "shared", "si", itoa(g.index))
			out.HasFormula, out.Shared, out.SharedIndex = true, true, g.index
			return true, nil
		}
		if g.failed {
			return true, nil
		}
		text, err := b.text(g.rgce, g.extra, tokens.SharedUse, origin)
		if err != nil || text == "" {
			g.failed = true
			return true, err
		}
		g.used = true
		w.elem("f", text, "t", "shared", "ref", ref, "si", itoa(g.index))
		out.HasFormula, out.Shared, out.SharedIndex = true, true, g.index
		out.Formula, out.FormulaRange, out.Preserve = asRead(text), ref, keepsSpace(text)
	case groupArray:
		if !first {
			return true, nil
		}
		text, err := b.text(g.rgce, g.extra, tokens.ArrayUse, origin)
		if err != nil || text == "" {
			return true, err
		}
		w.elem("f", text, "t", "array", "ref", ref)
		out.HasFormula, out.Array = true, true
		out.Formula, out.FormulaRange, out.Preserve = asRead(text), ref, keepsSpace(text)
	case groupTable:
		if !first {
			return true, nil
		}
		attrs := []string{"t", "dataTable", "ref", ref, "dt2D", flag(g.flags&8 != 0), "dtr", flag(g.flags&4 != 0)}
		input := func(name string, row, col int, deleted bool) {
			if deleted || col > maxCol {
				attrs = append(attrs, "del"+name[1:], "1")
			} else {
				attrs = append(attrs, name, cellName(row, col))
			}
		}
		input("r1", g.row1, g.col1, g.flags&0x10 != 0)
		if g.flags&8 != 0 {
			input("r2", g.row2, g.col2, g.flags&0x20 != 0)
		}
		w.empty("f", attrs...)
		return false, nil
	}
	return true, nil
}

// text spells the tokens of a formula held at origin. Tokens that cannot be
// read give no text and a defect; the error is a limit.
func (b *book) text(rgce, extra []byte, use tokens.Use, origin calc.Cell) (string, error) {
	if len(rgce) == 0 {
		return "", nil
	}
	var err error
	if b.version < 8 {
		rgce, extra, err = b.upgradeTokens(rgce, extra, use)
	}
	var n calc.Node
	if err == nil {
		n, err = tokens.Decode(rgce, extra, tokens.Context{Format: tokens.BIFF8, Use: use, Origin: origin, Names: b,
			MaxDepth: b.lim.Recursion(0)})
	}
	if err != nil {
		b.defect("xls.formula", err.Error())
		return "", nil
	}
	f := calc.Formula{Root: dropDeleted(n)}
	text := f.Format(calc.Stored())
	if len(text) > b.lim.MaxFormulaLength {
		if b.formulaText += len(text); b.formulaText > int(min(b.lim.MaxPartSize, math.MaxInt32)) {
			return "", limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
		}
		b.defect("xls.formula-too-long", "a formula is too long")
		return "", nil
	}
	if b.formulaText += len(text); b.formulaText > int(min(b.lim.MaxPartSize, math.MaxInt32)) {
		return "", limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
	}
	return text, nil
}

// deletedSheet is what tokens decode to for a sheet that no longer exists.
const deletedSheet = "#REF"

// dropDeleted replaces references to deleted sheets with the error, in a tree
// this package built.
func dropDeleted(n calc.Node) calc.Node {
	switch v := n.(type) {
	case *calc.RefNode:
		if v.Sheet.First == deletedSheet {
			v.Sheet = calc.SheetSpec{}
			return &calc.ErrorLit{Code: calc.ErrorRef, Cells: v}
		}
	case *calc.UnaryNode:
		v.X = dropDeleted(v.X)
	case *calc.BinaryNode:
		v.X, v.Y = dropDeleted(v.X), dropDeleted(v.Y)
	case *calc.ParenNode:
		v.X = dropDeleted(v.X)
	case *calc.CallNode:
		for i := range v.Args {
			v.Args[i] = dropDeleted(v.Args[i])
		}
	case *calc.InvokeNode:
		v.Fn = dropDeleted(v.Fn)
		for i := range v.Args {
			v.Args[i] = dropDeleted(v.Args[i])
		}
	}
	return n
}

// -- what formula tokens refer to

const (
	bookSelf = iota
	bookAddIn
	bookExternal
	bookOther // DDE and OLE links
)

// supBook is a book formulas can refer to ([MS-XLS] 2.4.271).
type supBook struct {
	kind          int
	number        int // of an external book, from 1
	path          string
	sheets, names []string
	cache         []cachedSheet
}

type cachedSheet struct {
	sheet int
	rows  map[int][]string // cell elements
}

// xti is a book and a run of its sheets ([MS-XLS] 2.5.344): -1 is a deleted
// sheet, -2 the whole workbook.
type xti struct{ book, first, last int }

func (b *book) readSupBook(f *fields) error {
	if len(b.supBooks) >= b.lim.MaxParts {
		return limits.Exceeded("MaxParts", int64(b.lim.MaxParts), diag.Location{})
	}
	s := supBook{}
	sheets, n := f.u16(), f.u16()
	switch n {
	case 0x0401:
		s.kind = bookSelf
	case 0x3A01:
		s.kind = bookAddIn
	default:
		s.kind = bookExternal
		wide := f.u8()&1 != 0
		s.path = virtualPath(f.chars(n, wide))
		if sheets == 0 {
			s.kind = bookOther
			b.lose("xls.external-link", "DDE and OLE links are left out")
			break
		}
		for range sheets {
			if f.left() < 3 {
				f.bad = true
				break
			}
			s.sheets = append(s.sheets, f.unicodeString().String())
		}
		b.externals++
		s.number = b.externals
	}
	b.supBooks = append(b.supBooks, s)
	return nil
}

// virtualPath turns an encoded path ([MS-XLS] 2.5.277) into a path or address.
func virtualPath(u []uint16) string {
	s := string(utf16.Decode(u))
	if !strings.HasPrefix(s, "\x01") {
		return strings.TrimPrefix(s, "\x02")
	}
	var out strings.Builder
	r := []rune(s[1:])
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case 1:
			if i+1 < len(r) {
				i++
				if r[i] == '@' {
					out.WriteString(`\\`)
				} else {
					out.WriteRune(r[i])
					out.WriteString(":/")
				}
			}
		case 2:
			out.WriteByte('/')
		case 3:
			out.WriteByte('/')
		case 4:
			out.WriteString("../")
		case 5:
			i++ // the length of the address that follows
		case 6, 7, 8:
		default:
			out.WriteRune(r[i])
		}
	}
	return out.String()
}

func (b *book) readExternSheet(f *fields) {
	if b.version < 8 {
		return // the three-dimensional tokens of BIFF5 name their sheets
	}
	for n := f.u16(); n > 0 && f.left() >= 6; n-- {
		x := xti{book: f.u16(), first: f.i16(), last: f.i16()}
		b.xtis = append(b.xtis, x)
	}
}

func (b *book) readExternName(f *fields) {
	n := len(b.supBooks)
	if n == 0 || len(b.supBooks[n-1].names) >= 0xFFFF {
		return
	}
	f.skip(6)
	b.supBooks[n-1].names = append(b.supBooks[n-1].names, b.str(f, 1))
}

func (b *book) readXCT(f *fields) {
	f.skip(2)
	sheet := 0
	if f.left() >= 2 {
		sheet = f.u16()
	}
	if n := len(b.supBooks); n > 0 && len(b.supBooks[n-1].cache) < b.lim.MaxParts {
		b.supBooks[n-1].cache = append(b.supBooks[n-1].cache, cachedSheet{sheet: sheet, rows: map[int][]string{}})
	}
}

// readCRN reads cached cells of another workbook ([MS-XLS] 2.4.65).
func (b *book) readCRN(f *fields) error {
	n := len(b.supBooks)
	if n == 0 || len(b.supBooks[n-1].cache) == 0 {
		return nil
	}
	cache := b.supBooks[n-1].cache
	rows := cache[len(cache)-1].rows
	last, col, row := f.u8(), f.u8(), f.u16()
	for ; col <= last && f.left() > 0; col++ {
		var w xmlWriter
		kind, value := "", ""
		switch f.u8() {
		case 1:
			value = num(f.f64())
		case 2:
			kind, value = "str", b.str(f, 2)
		case 4:
			kind, value = "b", bit(f.u8() != 0)
			f.skip(7)
		case 16:
			kind, value = "e", errorText(byte(f.u8()))
			f.skip(7)
		default:
			f.skip(8)
			continue
		}
		if f.bad {
			break
		}
		w.open("cell", "r", cellName(row, col), "t", kind)
		w.elem("v", value)
		w.close("cell")
		if err := b.count(1); err != nil {
			return err
		}
		rows[row] = append(rows[row], string(w.b))
	}
	return nil
}

func errorText(code byte) string {
	if e, ok := tokens.ErrorOf(code); ok {
		return e.String()
	}
	return "#VALUE!"
}

type definedName struct {
	name, comment string
	flags, sheet  int // sheet counts from 1; 0 is the whole workbook
	builtin       bool
	rgce, extra   []byte
}

var builtinNames = []string{"Consolidate_Area", "Auto_Open", "Auto_Close", "Extract", "Database", "Criteria",
	"Print_Area", "Print_Titles", "Recorder", "Data_Form", "Auto_Activate", "Auto_Deactivate", "Sheet_Title",
	"_FilterDatabase"}

// readName reads an Lbl record ([MS-XLS] 2.4.150). Names keep their places,
// by which formulas know them, so one that cannot be read stays as a gap.
func (b *book) readName(f *fields) error {
	if len(b.names) >= 0xFFFF {
		return limits.Exceeded("MaxParts", 0xFFFF, diag.Location{})
	}
	var n definedName
	var chars, size int
	switch {
	case b.version == 2:
		n.flags = f.u8()
		f.skip(2)
		chars, size = f.u8(), f.u8()
		if n.flags&6 != 0 {
			n.flags = n.flags&^6 | 2
		}
	case b.version < 5:
		n.flags = f.u16()
		f.skip(1)
		chars, size = f.u8(), f.u16()
	default:
		n.flags = f.u16()
		f.skip(1)
		chars, size = f.u8(), f.u16()
		f.skip(2)
		n.sheet = f.u16()
		f.skip(4)
	}
	if b.version >= 8 {
		n.name = f.noCch(chars)
	} else {
		n.name = b.decode(f.take(min(chars, f.left())))
	}
	n.rgce = f.take(min(size, f.left()))
	if b.version > 2 {
		n.extra = f.rest()
	}
	if n.flags&0x20 != 0 && len(n.name) > 0 {
		if code := int([]rune(n.name)[0]); code < len(builtinNames) {
			n.name, n.builtin = builtinNames[code], true
		}
	}
	b.names = append(b.names, n)
	return nil
}

// shown is the name as SpreadsheetML spells it.
func (n *definedName) shown() string {
	if n.builtin {
		return "_xlnm." + n.name
	}
	return n.name
}

// hidden reports whether a name only stands for a newer function or a name
// bound inside a formula, and so is not one of the workbook's.
func (n *definedName) hidden() bool {
	return strings.HasPrefix(n.name, "_xlfn.") || strings.HasPrefix(n.name, "_xlpm.") || strings.HasPrefix(n.name, "_xlop.") ||
		strings.HasPrefix(n.name, "_xleta.")
}

func validName(s string) bool {
	// A name may not read as a cell (ECMA-376 Part 1, 18.2.5).
	if _, err := spreadsheet.ParseRef(s); err == nil || strings.EqualFold(s, "R") || strings.EqualFold(s, "C") {
		return false
	}
	if s == "" || len(s) > 1020 {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '\\' || unicode.IsLetter(r):
		case i > 0 && (r == '.' || r == '?' || unicode.IsNumber(r) || unicode.IsMark(r)):
		case r >= 0x80 && !unicode.IsSpace(r) && !unicode.IsControl(r):
		default:
			return false
		}
	}
	return true
}

func (b *book) TokenSheet(index int) (calc.SheetSpec, bool) {
	if index < 0 || index >= len(b.xtis) {
		return calc.SheetSpec{}, false
	}
	x := b.xtis[index]
	if x.book < 0 || x.book >= len(b.supBooks) {
		return calc.SheetSpec{}, false
	}
	sup := &b.supBooks[x.book]
	var spec calc.SheetSpec
	count := len(b.sheets)
	name := func(i int) string { return b.sheets[i].name }
	if sup.kind != bookSelf {
		if sup.kind != bookExternal {
			return spec, true
		}
		spec.Book = strconv.Itoa(sup.number)
		count, name = len(sup.sheets), func(i int) string { return sup.sheets[i] }
	}
	switch {
	case x.first == -2:
		return spec, true
	case x.first < 0 || x.first >= count || x.last >= count:
		spec.First = deletedSheet
		return spec, true
	}
	spec.First = name(x.first)
	if x.last > x.first {
		spec.Last = name(x.last)
	}
	return spec, true
}

func (b *book) TokenName(index int) (calc.SheetSpec, string, bool) {
	if index < 1 || index > len(b.names) {
		return calc.SheetSpec{}, "", false
	}
	n := &b.names[index-1]
	var sheet calc.SheetSpec
	if n.sheet > 0 && n.sheet <= len(b.sheets) && n.sheet-1 != b.current {
		sheet.First = b.sheets[n.sheet-1].name
	}
	return sheet, n.shown(), n.name != ""
}

func (b *book) TokenExternName(sheet, index int) (calc.SheetSpec, string, bool) {
	if sheet < 0 || sheet >= len(b.xtis) {
		return calc.SheetSpec{}, "", false
	}
	book := b.xtis[sheet].book
	if book < 0 || book >= len(b.supBooks) || b.supBooks[book].kind == bookSelf {
		return b.TokenName(index)
	}
	sup := &b.supBooks[book]
	if index < 1 || index > len(sup.names) {
		return calc.SheetSpec{}, "", false
	}
	var spec calc.SheetSpec
	if sup.kind == bookExternal {
		spec.Book = strconv.Itoa(sup.number)
	}
	return spec, sup.names[index-1], true
}

func (b *book) TokenTable(int) (string, []string, bool) { return "", nil, false }
