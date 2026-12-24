package biff

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/internal/limits"
)

// book is a workbook being read.
type book struct {
	src      *source
	lim      diag.Limits
	version  int
	codepage int
	loss     *diag.LossReport
	defects  []diag.Defect

	// The style sheet.
	fonts  []fontRecord
	xfs    []xfRecord
	styles []styleRecord
	// xfSum is the checksum of the XF records so far; xfExtended says that
	// the XFExt records belong to them. codeName is the name the macros know
	// the workbook by.
	xfSum        uint32
	xfExtended   bool
	codeName     string
	formats      map[int]string
	formatOrder  []int
	formatMap    map[int]int // BIFF2 to BIFF4: position of a format to its number
	earlyFormats int
	palette      []uint32
	dxfs         []string
	cellStyle    []int           // XF index to cell format of the style sheet
	madeXF       map[[3]byte]int // BIFF2 without XF records: attributes to XF

	sst      []richString
	sheets   []*sheet
	date1904 bool

	// What formulas refer to.
	supBooks []supBook
	xtis     []xti
	names    []definedName
	current  int // the sheet whose formulas are read, or -1

	window     []string // attributes of the workbook view
	calc       []string // attributes of the calculation properties
	protection []string // attributes of the workbook protection

	blips     []blip
	drawGroup []byte

	cells int
	// reserved is how many cells room was made for ahead of reading them.
	reserved    int
	formulaText int
	madeXTI     map[xti]int
	externals   int
	notes       int
}

func newBook(src *source) *book {
	b := &book{src: src, lim: src.cfg.lim, version: src.version, codepage: 1252, loss: &diag.LossReport{},
		formats: map[int]string{}, formatMap: map[int]int{}, current: -1}
	for _, d := range src.defects {
		if len(b.defects) < b.lim.MaxDefects {
			b.defects = append(b.defects, d)
		}
	}
	return b
}

func (b *book) defect(code, message string) {
	if len(b.defects) >= b.lim.MaxDefects {
		return
	}
	loc := diag.Location{}
	if b.current >= 0 && b.current < len(b.sheets) {
		loc.Part = b.sheets[b.current].name
	}
	b.defects = append(b.defects, diag.Defect{Code: code, Severity: diag.Dropped, Message: message, Location: loc})
}

// writable returns a format code as the workbook can hold it: one that is too
// long becomes General, and the loss is recorded.
func (b *book) writable(code string) string {
	if limits.FormatFits(code, limits.NumberFormatLength) {
		return code
	}
	b.lose("xls.number-format", "a number format code of more than 254 characters is replaced with General")
	return "General"
}

func (b *book) lose(code, message string) {
	loc := diag.Location{}
	if b.current >= 0 && b.current < len(b.sheets) {
		loc.Part = b.sheets[b.current].name
	}
	b.loss.Add(code, diag.Omitted, loc, message)
}

// count counts cells against the limit.
func (b *book) count(n int) error {
	if b.cells += n; b.cells > b.lim.MaxCells {
		return limits.Exceeded("MaxCells", int64(b.lim.MaxCells), diag.Location{})
	}
	return nil
}

func (b *book) read() error {
	c := cursor{b: b.src.stream, stop: b.src.cfg.stop}
	c.next() // the BOF that start checked
	if b.version <= 4 && b.src.substream != 0x0100 {
		// One sheet, with what belongs to the workbook among its records.
		s := &sheet{name: "Sheet1", kind: sheetType(b.src.substream)}
		b.sheets = append(b.sheets, s)
		b.current = 0
		if err := b.readSheet(s, &c, nil); err != nil {
			return err
		}
		b.current = -1
		return b.finish()
	}
	if err := b.globals(&c); err != nil {
		return err
	}
	if b.version > 4 {
		if err := b.boundSheets(); err != nil {
			return err
		}
	}
	return b.finish()
}

func sheetType(substream int) int {
	switch substream {
	case 0x0020:
		return kindChart
	case 0x0040:
		return kindMacro
	}
	return kindWorksheet
}

// boundSheets reads each sheet at the position the workbook gives for it.
func (b *book) boundSheets() error {
	starts := map[int]bool{}
	for _, s := range b.sheets {
		starts[s.position] = true
	}
	done := map[int]bool{}
	for i, s := range b.sheets {
		if s.module {
			continue
		}
		b.current = i
		c := cursor{b: b.src.stream, pos: s.position, stop: b.src.cfg.stop}
		var first rec
		ok := !done[s.position]
		if ok {
			first, ok = c.next()
		}
		if ok {
			_, _, ok = bof(first.typ, first.data)
		}
		if !ok {
			b.defect("xls.sheet-missing", "a sheet is not where the workbook says")
			continue
		}
		done[s.position] = true
		if err := b.readSheet(s, &c, starts); err != nil {
			return err
		}
	}
	b.current = -1
	return nil
}

// globals reads the workbook substream ([MS-XLS] 2.1.7.20.3).
func (b *book) globals(c *cursor) error {
	for {
		r, ok := c.next()
		if !ok {
			b.defect("xls.missing-eof", "the workbook part of the stream is cut short")
			return nil
		}
		f := r.fields()
		switch r.typ {
		case recEOF:
			return nil
		case recSheetHeader4:
			// A BIFF4 workbook holds its sheets inside this substream.
			f.u32()
			s := &sheet{name: b.str(&f, 1)}
			first, ok := c.next()
			if !ok {
				continue
			}
			if _, substream, ok := bof(first.typ, first.data); ok {
				s.kind = sheetType(substream)
				if len(b.sheets) >= b.lim.MaxParts {
					return limits.Exceeded("MaxParts", int64(b.lim.MaxParts), diag.Location{})
				}
				b.sheets = append(b.sheets, s)
				b.current = len(b.sheets) - 1
				if err := b.readSheet(s, c, nil); err != nil {
					return err
				}
				b.current = -1
			}
			continue
		}
		if err := b.global(r, &f); err != nil {
			return err
		}
		if f.bad {
			b.defect("xls.record-short", "a record of the workbook is shorter than it says")
		}
	}
}

// global reads one record that concerns the whole workbook. In the versions
// before BIFF5 these stand among the records of the sheet.
func (b *book) global(r rec, f *fields) error {
	switch r.typ {
	case recCodePage:
		b.setCodepage(f.u16())
	case recDateMode:
		b.date1904 = f.u16() == 1
	case recFont, recFont34:
		b.readFont(r.typ, f)
	case recFontColor:
		if n := len(b.fonts); n > 0 {
			b.fonts[n-1].color = f.u16()
		}
	case recFormat, recFormat2:
		b.readFormat(f)
	case recXF, recXF2, recXF3, recXF4:
		b.readXF(f)
		b.xfSum = msoCRC(b.xfSum, r.data)
	case recStyle:
		b.readStyle(f)
	case recXFCRC:
		b.readXFCRC(f)
	case recXFExt:
		b.readXFExt(f)
	case recCodeName:
		b.codeName = b.str(f, 2)
	case recPalette:
		n := min(f.u16(), 56)
		b.palette = b.palette[:0]
		for range n {
			p := f.fixed(4)
			b.palette = append(b.palette, uint32(p[0])<<16|uint32(p[1])<<8|uint32(p[2]))
		}
	case recBoundSheet:
		s := &sheet{position: f.u32()}
		s.state = f.u8() & 3
		switch f.u8() {
		case 1:
			s.kind = kindMacro
		case 2:
			s.kind = kindChart
		case 6:
			s.module = true
		}
		s.name = b.str(f, 1)
		if len(b.sheets) >= b.lim.MaxParts {
			return limits.Exceeded("MaxParts", int64(b.lim.MaxParts), diag.Location{})
		}
		b.sheets = append(b.sheets, s)
	case recSST:
		return b.readSST(f)
	case recSupBook:
		return b.readSupBook(f)
	case recExternSheet:
		b.readExternSheet(f)
	case recExternName, recExternName3:
		b.readExternName(f)
	case recXCT:
		b.readXCT(f)
	case recCRN:
		return b.readCRN(f)
	case recName, recName3:
		return b.readName(f)
	case recNameCmt:
		f.skip(12)
		nameLen, commentLen := f.u16(), f.u16()
		name := f.noCch(nameLen)
		comment := f.noCch(commentLen)
		// The record follows the name it belongs to.
		if n := len(b.names); n > 0 && strings.EqualFold(b.names[n-1].name, name) {
			b.names[n-1].comment = comment
		}
	case recWindow1:
		if len(b.window) > 0 {
			return nil
		}
		x, y, w, h := f.i16(), f.i16(), f.u16(), f.u16()
		if b.version < 5 {
			return nil
		}
		flags, active, first, _, ratio := f.u16(), f.u16(), f.u16(), f.u16(), f.u16()
		visibility := ""
		if flags&1 != 0 {
			visibility = "hidden"
		}
		off := func(mask int) string {
			if flags&mask == 0 {
				return "0"
			}
			return ""
		}
		b.window = []string{"visibility", visibility, "minimized", flag(flags&2 != 0),
			"showHorizontalScroll", off(8), "showVerticalScroll", off(0x10), "showSheetTabs", off(0x20),
			"xWindow", itoa(x), "yWindow", itoa(y), "windowWidth", itoa(w), "windowHeight", itoa(h),
			"tabRatio", opt(min(ratio, 1000), 600), "firstSheet", opt(first, 0), "activeTab", opt(active, 0)}
	case recProtect:
		if f.u16() != 0 {
			b.protect("lockStructure", "1")
		}
	case recWinProtect:
		if f.u16() != 0 {
			b.protect("lockWindows", "1")
		}
	case recPassword:
		if hash := f.u16(); hash != 0 {
			b.protect("workbookPassword", hex16(hash))
		}
	case recDrawingGroup:
		if int64(len(b.drawGroup))+int64(f.left()) > b.lim.MaxPartSize {
			return limits.Exceeded("MaxPartSize", b.lim.MaxPartSize, diag.Location{})
		}
		b.drawGroup = append(b.drawGroup, f.rest()...)
	default:
		b.calculation(r.typ, f)
	}
	return nil
}

// protect sets an attribute of the workbook protection once.
func (b *book) protect(name, value string) {
	if !slices.Contains(b.protection, name) {
		b.protection = append(b.protection, name, value)
	}
}

// calculation reads the calculation settings, which BIFF8 stores with each
// sheet; the first sheet's are the workbook's.
func (b *book) calculation(typ uint16, f *fields) {
	set := func(name, value string) {
		for i := 0; i < len(b.calc); i += 2 {
			if b.calc[i] == name {
				return
			}
		}
		b.calc = append(b.calc, name, value)
	}
	switch typ {
	case recCalcMode:
		switch f.i16() {
		case 0:
			set("calcMode", "manual")
		case -1, 2:
			set("calcMode", "autoNoTable")
		default:
			set("calcMode", "")
		}
	case recCalcCount:
		set("iterateCount", opt(f.u16(), 100))
	case recCalcIter:
		set("iterate", flag(f.u16() != 0))
	case recCalcDelta:
		set("iterateDelta", num(f.f64()))
	case recCalcRefMode:
		if f.u16() == 0 {
			set("refMode", "R1C1")
		}
	case recCalcPrecision:
		if f.u16() == 0 {
			set("fullPrecision", "0")
		}
	case recSaveRecalc:
		if f.u16() == 0 {
			set("calcOnSave", "0")
		}
	}
}

func (b *book) setCodepage(page int) {
	switch page {
	case 1200:
		return // the strings of BIFF8 are Unicode
	case 32768:
		page = 10000
	case 32769:
		page = 1252
	case 367:
		page = 1252
	}
	if !codepage.Known(page) {
		if b.version < 8 {
			b.defect("xls.codepage", "the code page "+strconv.Itoa(page)+" is not known")
		}
		return
	}
	b.codepage = page
}

func hex16(v int) string {
	return hexByte([]byte{byte(v >> 8), byte(v)})
}

// readSST reads the shared strings ([MS-XLS] 2.4.265).
func (b *book) readSST(f *fields) error {
	f.u32()
	n := f.u32()
	if n > b.lim.MaxCells {
		return limits.Exceeded("MaxCells", int64(b.lim.MaxCells), diag.Location{})
	}
	for range n {
		if f.left() < 3 {
			b.defect("xls.shared-strings-short", "the shared strings end early")
			break
		}
		s := f.unicodeString()
		if f.bad {
			b.defect("xls.shared-strings-short", "a shared string is cut short")
			f.bad = false
			if len(s.text) > 0 {
				b.sst = append(b.sst, s)
			}
			break
		}
		if s.phonetic {
			b.lose("xls.phonetic", "phonetic readings are left out")
		}
		b.sst = append(b.sst, s)
	}
	return nil
}
