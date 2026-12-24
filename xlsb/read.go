package xlsb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path"
	"recursiveai.org/go/onedocument/internal/unseal"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type config struct {
	lim         diag.Limits
	password    string
	passwordSet bool
	stop        *stop.Check // of a read under a context
	// throughXML makes a write take the cells of every sheet from its XML;
	// the tests compare the two ways.
	throughXML bool
}

// WithPassword opens an encrypted workbook, which without it, or with a wrong
// password, is an error matching [diag.ErrPassword]. A workbook opened with a
// password keeps it: [Write] and saves in other formats encrypt with it. Given
// to [Write], it is the password to encrypt with instead, and an empty one
// writes the file unencrypted.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password, c.passwordSet = password, true })
}

// Option configures reading and writing.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// The content types of binary parts, with those of the XML parts that hold the
// same content.
const (
	ms       = "application/vnd.ms-excel."
	sml      = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	ctBinary = ms + "sheet.binary.macroEnabled.main"
)

type partKind uint8

const (
	kindNone partKind = iota
	kindWorkbook
	kindWorksheet
	kindChartsheet
	kindSST
	kindStyles
	kindTable
	kindComments
	kindExternal
)

var kinds = []struct {
	kind        partKind
	binary, xml string
}{
	{kindWorkbook, ctBinary, sml + "sheet.main+xml"},
	{kindWorksheet, ms + "worksheet", sml + "worksheet+xml"},
	{kindChartsheet, ms + "chartsheet", sml + "chartsheet+xml"},
	{kindSST, ms + "sharedStrings", sml + "sharedStrings+xml"},
	{kindStyles, ms + "styles", sml + "styles+xml"},
	{kindTable, ms + "table", sml + "table+xml"},
	{kindComments, ms + "comments", sml + "comments+xml"},
	{kindExternal, ms + "externalLink", sml + "externalLink+xml"},
}

const (
	ctMacroXML   = ms + "sheet.macroEnabled.main+xml"
	ctCalcChain  = ms + "calcChain"
	ctMacroSheet = ms + "macrosheet"
)

func binaryKind(contentType string) (partKind, string) {
	for _, k := range kinds {
		if k.binary == contentType {
			return k.kind, k.xml
		}
	}
	return kindNone, ""
}

func xmlKind(contentType string) (partKind, string) {
	if contentType == ctMacroXML || contentType == sml+"template.main+xml" || contentType == ms+"template.macroEnabled.main+xml" ||
		contentType == ms+"addin.macroEnabled.main+xml" {
		return kindWorkbook, ctBinary
	}
	for _, k := range kinds {
		if k.xml == contentType {
			return k.kind, k.binary
		}
	}
	return kindNone, ""
}

// origin is what a workbook remembers of the file it was read from, so that
// writing it back keeps what did not change.
type origin struct {
	open func() (*opc.Package, error)
	// parts maps the name of each XML part made here to where it came from.
	parts map[string]originPart
	// The indexes formulas of unchanged parts use.
	xtis  []xti
	books []string
	// The sheets and names of the workbook, in order, as read.
	sheets, sheetRels []string
	names             []storedName
}

type originPart struct {
	binary string
	kind   partKind
	sum    [32]byte
}

// xti is one entry of the extern sheet table ([MS-XLSB] 2.5.173): a book and a
// run of its sheets. -1 is a deleted sheet, -2 the whole workbook.
type xti struct{ book, first, last int }

// storedName is a name record of the file, without what the workbook holds.
type storedName struct {
	flags, sheet int
	name         string
	rgce, extra  []byte // only of hidden names
}

type sheetInfo struct {
	name, rel string
	state, id int
	part      *opc.Part
}

type definedName struct {
	flags       int
	sheet       int // the position of the sheet the name belongs to, or -1
	name        string
	rgce, extra []byte
	comment     string
}

type tableInfo struct {
	name    string
	columns []string
}

type externBook struct {
	sheets, names []string
}

type importer struct {
	src, dst *opc.Package
	lim      diag.Limits
	loss     *diag.LossReport
	defects  []diag.Defect
	origin   *origin
	stop     *stop.Check

	sheets  []sheetInfo
	names   []definedName
	xtis    []xti
	books   []string // a relationship id per book, "" for the workbook itself
	externs []externBook
	tables  map[int]tableInfo
	current int // the sheet being read, or -1
	cells   int
	strings int
	fonts   []fontRecord
}

func (im *importer) defect(code, part, message string) {
	if len(im.defects) < im.lim.MaxDefects {
		im.defects = append(im.defects, diag.Defect{Code: code, Severity: diag.Dropped, Message: message,
			Location: diag.Location{Part: part}})
	}
}

// Read reads a binary workbook of the given size. The workbook is used like
// any other; [Write] stores it in the binary format again. r must stay usable
// while the workbook is.
//
// The report lists what the workbook does not hold of the file, such as pivot
// tables. Damaged content is left out and recorded in the workbook's defects.
func Read(r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. The
// workbook it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	wb, loss, err := unsealed(r, size, c)
	return stop.Result(c.stop, wb, loss, err)
}

// ReadBytes is [Read] of a file held in memory, which must not be changed
// while the workbook is in use.
func ReadBytes(b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [ReadBytes] of a file, which is read whole.
func ReadFile(path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, c.lim.MaxTotalSize+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(b)) > c.lim.MaxTotalSize {
		return nil, nil, limits.Exceeded("MaxTotalSize", c.lim.MaxTotalSize, diag.Location{})
	}
	return ReadBytesContext(ctx, b, opts...)
}

// unsealed reads a file, decrypting it first if it is encrypted.
func unsealed(r io.ReaderAt, size int64, c config) (*spreadsheet.Workbook, *diag.LossReport, error) {
	in, err := unseal.Open(r, size, c.password, c.lim)
	if err != nil {
		return nil, nil, err
	}
	wb, loss, err := read(func() (*opc.Package, error) { return opc.Open(in.R, in.Size, opc.WithLimits(c.lim)) }, c)
	if err != nil {
		return nil, nil, err
	}
	wb.SetEncryption(in.Protection)
	return wb, loss, nil
}

func notXLSB(message string) error {
	return diag.NewError(diag.ErrFormat, "xlsb.no-main-part", diag.Location{}, message)
}

func read(open func() (*opc.Package, error), c config) (*spreadsheet.Workbook, *diag.LossReport, error) {
	src, err := open()
	if err != nil {
		return nil, nil, err
	}
	main := src.MainPart()
	if main == nil || main.ContentType() != ctBinary {
		return nil, nil, notXLSB("the package holds no binary workbook")
	}
	im := &importer{src: src, dst: opc.New(opc.WithLimits(c.lim)), lim: c.lim, loss: &diag.LossReport{},
		tables: map[int]tableInfo{}, current: -1,
		origin: &origin{open: open, parts: map[string]originPart{}}, stop: c.stop}
	if err := im.convert(main); err != nil {
		return nil, nil, err
	}
	wb, err := bridge.Open(im.dst, c.lim, im.defects)
	if err != nil {
		return nil, nil, err
	}
	w := wb.(*spreadsheet.Workbook)
	*bridge.Origin(w) = im.origin
	if err := bridge.Prepare(w); err != nil {
		return nil, nil, err
	}
	return w, im.loss, nil
}

// data reads a part that is to be converted.
func (im *importer) data(p *opc.Part) ([]byte, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	// The records are held to the limits before anything is made from them.
	for b, n := data, 1; len(b) > 0; n++ {
		_, size, head := header(b)
		if head == 0 || size > len(b)-head {
			break // damage, which the conversion reports
		}
		if err := recordLimit(im.lim, n, size); err != nil {
			return nil, err
		}
		b = b[head+size:]
	}
	return data, nil
}

// xmlName is the name the XML form of a binary part has.
func xmlName(name string) string {
	if strings.EqualFold(path.Ext(name), ".bin") {
		return name[:len(name)-4] + ".xml"
	}
	return name + ".xml"
}

// left reports whether a part is not taken into the workbook, and why.
func left(contentType string) (code, what string, ok bool) {
	for _, p := range [...]struct{ match, code, what string }{
		{"pivot", "xlsb.pivot-table", "pivot tables"},
		{"sheetMetadata", "xlsb.metadata", "cell metadata, which marks dynamic arrays"},
		{"queryTable", "xlsb.query-table", "query tables"},
		{"connections", "xlsb.connection", "data connections"},
		{"slicer", "xlsb.slicer", "slicers"},
		{"timeline", "xlsb.timeline", "timelines"},
		{"binaryIndex", "", ""},
		{"calcChain", "", ""},
		{"userNames", "xlsb.shared-workbook", "shared workbook records"},
		{"revision", "xlsb.shared-workbook", "shared workbook records"},
		{ms + "dialogsheet", "xlsb.dialog-sheet", "dialog sheets"},
		{ctMacroSheet, "xlsb.macro-sheet", "macro sheets"},
		{ms + "intlmacrosheet", "xlsb.macro-sheet", "macro sheets"},
	} {
		if strings.Contains(contentType, p.match) && !strings.HasSuffix(contentType, "+xml") {
			return p.code, p.what, true
		}
	}
	return "", "", false
}

// newName is where a part of the file goes in the XML package, "" when it does
// not go there.
func (im *importer) newName(p *opc.Part) string {
	if kind, _ := binaryKind(p.ContentType()); kind != kindNone {
		return xmlName(p.Name())
	}
	if _, _, ok := left(p.ContentType()); ok {
		return ""
	}
	return p.Name()
}

func (im *importer) convert(main *opc.Part) error {
	data, err := im.data(main)
	if err != nil {
		return err
	}
	if err := im.workbook(main, data); err != nil {
		return err
	}
	rels, err := main.Relationships()
	if err != nil {
		return err
	}
	if err := im.externals(rels); err != nil {
		return err
	}
	for i := range im.sheets {
		s := &im.sheets[i]
		if rel, ok := rels.ByID(s.rel); ok {
			s.part = rels.Part(rel)
		}
		if s.part != nil {
			if err := im.readTables(s.part); err != nil {
				return err
			}
		}
	}
	// The shared strings and styles are read first: cells are checked against them.
	// Styles come before the strings, whose runs name their fonts.
	for _, first := range [...]partKind{kindStyles, kindSST} {
		for p := range im.src.Parts() {
			if kind, _ := binaryKind(p.ContentType()); kind == first {
				if err := im.part(p, kind); err != nil {
					return err
				}
			}
		}
	}
	var sheets, others []*opc.Part
	for p := range im.src.Parts() {
		switch kind, _ := binaryKind(p.ContentType()); kind {
		case kindSST, kindStyles:
		case kindWorksheet:
			sheets = append(sheets, p)
		case kindWorkbook:
		default:
			others = append(others, p)
		}
	}
	for _, p := range append(sheets, others...) {
		kind, _ := binaryKind(p.ContentType())
		if kind != kindNone {
			if err := im.part(p, kind); err != nil {
				return err
			}
			continue
		}
		if code, what, ok := left(p.ContentType()); ok {
			if code != "" {
				im.loss.Add(code, diag.Omitted, diag.Location{Part: p.Name()},
					"the workbook does not hold "+what+"; writing it back as XLSB keeps them")
			}
			continue
		}
		data, err := p.Data()
		if err != nil {
			return err
		}
		if _, err := im.dst.Add(p.Name(), p.ContentType(), data); err != nil {
			return err
		}
	}
	if err := im.writeWorkbook(main); err != nil {
		return err
	}
	return im.relationships()
}

// relationships copies the relationships of the file to the parts made from
// them.
func (im *importer) relationships() error {
	copyRels := func(from, to *opc.Relationships) {
		for rel := range from.All() {
			if !rel.External {
				if target := from.Part(rel); target != nil {
					name := im.newName(target)
					if name == "" {
						continue
					}
					if name != target.Name() {
						rel.Target = renameTarget(rel.Target, name)
					}
				}
			}
			to.Set(rel)
		}
	}
	copyRels(im.src.Relationships(), im.dst.Relationships())
	for p := range im.src.Parts() {
		name := im.newName(p)
		if name == "" {
			continue
		}
		to := im.dst.Part(name)
		if to == nil {
			continue
		}
		from, err := p.Relationships()
		if err != nil {
			im.defect("xlsb.part-unreadable", p.Name(), "the relationships of a part cannot be read")
			continue
		}
		if from.Len() == 0 {
			continue
		}
		rels, err := to.Relationships()
		if err != nil {
			return err
		}
		copyRels(from, rels)
	}
	return nil
}

// renameTarget gives a relationship target the file name of a renamed part.
func renameTarget(target, name string) string {
	return target[:strings.LastIndexByte(target, '/')+1] + path.Base(name)
}

// put adds the XML form of a part and remembers where it came from.
func (im *importer) put(p *opc.Part, kind partKind, contentType string, data []byte) error {
	name := xmlName(p.Name())
	if int64(len(data)) > im.lim.MaxPartSize {
		return limits.Exceeded("MaxPartSize", im.lim.MaxPartSize, diag.Location{Part: p.Name()})
	}
	if _, err := im.dst.Add(name, contentType, data); err != nil {
		return err
	}
	im.origin.parts[name] = originPart{p.Name(), kind, sha256.Sum256(data)}
	return nil
}

func (im *importer) part(p *opc.Part, kind partKind) error {
	_, contentType := binaryKind(p.ContentType())
	data, err := im.data(p)
	if err != nil {
		if errors.Is(err, diag.ErrLimit) {
			return err
		}
		im.defect("xlsb.part-unreadable", p.Name(), "a part cannot be read")
		data = nil
	}
	var out []byte
	switch kind {
	case kindSST:
		out, err = im.sharedStrings(p.Name(), data)
	case kindStyles:
		out, err = im.styles(p.Name(), data)
	case kindWorksheet:
		im.current = -1
		for i, s := range im.sheets {
			if s.part == p {
				im.current = i
			}
		}
		out, err = im.sheet(p, data)
		im.current = -1
	case kindChartsheet:
		out, err = im.chartsheet(p.Name(), data)
	case kindTable:
		out, err = im.table(p.Name(), data)
	case kindComments:
		out, err = im.comments(p.Name(), data)
	case kindExternal:
		// Read with the workbook, for its formulas.
		out, err = im.externalLink(p, data)
	}
	if err != nil {
		return err
	}
	return im.put(p, kind, contentType, out)
}

// records runs visit over the records of a part. Damage is recorded and ends
// the walk; an error from visit ends it too.
func (im *importer) records(part string, data []byte, visit func(typ int, f *fields) error) error {
	// One cursor serves every record.
	var f fields
	for rec, err := range Records(data) {
		if err := im.stop.Step(); err != nil {
			return err
		}
		if err != nil {
			im.defect("xlsb.record-truncated", part, "a record passes the end of its part")
			return nil
		}
		f = fields{b: rec.Data}
		if err := visit(rec.Type, &f); err != nil {
			return err
		}
		if f.bad {
			im.defect("xlsb.record-short", part, "a record is shorter than its fields: type "+strconv.Itoa(rec.Type))
		}
	}
	return nil
}

func (im *importer) workbook(p *opc.Part, data []byte) error {
	for rec, err := range Records(data) {
		if err != nil {
			// Without the whole workbook part there is no telling what is missing.
			return diag.NewError(diag.ErrFormat, "xlsb.record-truncated", diag.Location{Part: p.Name()},
				"the workbook part is cut short")
		}
		f := &fields{b: rec.Data}
		switch rec.Type {
		case rtBundleSh:
			s := sheetInfo{state: f.u32(), id: f.u32(), rel: f.nullable(), name: f.wide()}
			if len(im.sheets) >= im.lim.MaxParts {
				return limits.Exceeded("MaxParts", int64(im.lim.MaxParts), diag.Location{Part: p.Name()})
			}
			if !f.bad {
				im.sheets = append(im.sheets, s)
			}
		case rtSupSelf, rtSupSame, rtSupAddin:
			im.books = append(im.books, "")
		case rtSupBookSrc:
			im.books = append(im.books, f.wide())
		case rtExternSheet:
			for range f.u32() {
				x := xti{f.u32(), f.i32(), f.i32()}
				if f.bad {
					break
				}
				im.xtis = append(im.xtis, x)
			}
		case rtName:
			n := definedName{flags: f.u32()}
			f.u8() // the shortcut key
			n.sheet = f.i32()
			n.name = f.wide()
			n.rgce = f.take(f.u32())
			n.extra = f.take(f.u32())
			n.comment = f.nullable()
			if len(im.names) >= im.lim.MaxCells {
				return limits.Exceeded("MaxCells", int64(im.lim.MaxCells), diag.Location{Part: p.Name()})
			}
			// A damaged name still takes its place in the numbering.
			im.names = append(im.names, n)
		}
		if f.bad {
			im.defect("xlsb.record-short", p.Name(), "a record is shorter than its fields")
		}
	}
	if len(im.sheets) == 0 {
		return notXLSB("the workbook part names no sheets")
	}
	for _, s := range im.sheets {
		im.origin.sheets = append(im.origin.sheets, s.name)
		im.origin.sheetRels = append(im.origin.sheetRels, s.rel)
	}
	im.origin.xtis, im.origin.books = im.xtis, im.books
	for _, n := range im.names {
		k := storedName{flags: n.flags, sheet: n.sheet, name: n.name}
		if hiddenName(n.flags, n.name) {
			k.rgce, k.extra = bytes.Clone(n.rgce), bytes.Clone(n.extra)
		}
		im.origin.names = append(im.origin.names, k)
	}
	return nil
}

// -- what formula tokens refer to

// deletedSheet is what tokens decode to for a sheet that no longer exists.
const deletedSheet = "#REF"

// externNumber is the number formulas write for another workbook: its position
// among them, from 1.
func externNumber(books []string, book int) int {
	n := 0
	for i := 0; i <= book && i < len(books); i++ {
		if books[i] != "" {
			n++
		}
	}
	return n
}

func (im *importer) TokenSheet(index int) (calc.SheetSpec, bool) {
	if index < 0 || index >= len(im.xtis) {
		return calc.SheetSpec{}, false
	}
	x := im.xtis[index]
	if x.book < 0 || x.book >= len(im.books) {
		return calc.SheetSpec{}, false
	}
	var names []string
	var spec calc.SheetSpec
	if im.books[x.book] == "" {
		names = im.origin.sheets
	} else {
		n := externNumber(im.books, x.book)
		spec.Book = strconv.Itoa(n)
		if n <= len(im.externs) {
			names = im.externs[n-1].sheets
		}
	}
	switch {
	case x.first == -2:
		return spec, true
	case x.first < 0 || x.first >= len(names) || x.last >= len(names):
		spec.First = deletedSheet
		return spec, true
	}
	spec.First = names[x.first]
	if x.last > x.first {
		spec.Last = names[x.last]
	}
	return spec, true
}

func (im *importer) TokenName(index int) (calc.SheetSpec, string, bool) {
	if index < 1 || index > len(im.names) {
		return calc.SheetSpec{}, "", false
	}
	n := im.names[index-1]
	var sheet calc.SheetSpec
	if n.sheet >= 0 && n.sheet < len(im.sheets) && n.sheet != im.current {
		sheet.First = im.sheets[n.sheet].name
	}
	return sheet, n.shown(), true
}

// Flags of BrtName.
const (
	nameHidden  = 0x01
	nameFunc    = 0x02
	nameProc    = 0x08
	nameBuiltin = 0x20
	nameFuture  = 0x20000
	nameCalcExp = 0x10
)

// shown is the name as SpreadsheetML spells it.
func (n *definedName) shown() string {
	if n.flags&nameBuiltin != 0 {
		return "_xlnm." + n.name
	}
	return n.name
}

func (im *importer) TokenExternName(sheet, index int) (calc.SheetSpec, string, bool) {
	if sheet < 0 || sheet >= len(im.xtis) {
		return calc.SheetSpec{}, "", false
	}
	book := im.xtis[sheet].book
	if book < 0 || book >= len(im.books) || im.books[book] == "" {
		return im.TokenName(index)
	}
	n := externNumber(im.books, book)
	if n > len(im.externs) || index < 1 || index > len(im.externs[n-1].names) {
		return calc.SheetSpec{}, "", false
	}
	return calc.SheetSpec{Book: strconv.Itoa(n)}, im.externs[n-1].names[index-1], true
}

func (im *importer) TokenTable(id int) (string, []string, bool) {
	t, ok := im.tables[id]
	return t.name, t.columns, ok
}

// formula spells the tokens of a formula held at origin.
func (im *importer) formula(rgce, extra []byte, use tokens.Use, origin calc.Cell) (string, error) {
	n, err := tokens.Decode(rgce, extra, tokens.Context{Use: use, Origin: origin, Names: im,
		MaxDepth: im.lim.Recursion(0)})
	if err != nil {
		return "", err
	}
	return formulaText(n)
}

// formulaText writes a decoded tree as files spell it.
func formulaText(n calc.Node) (string, error) {
	// References into deleted sheets read as #REF!.
	n = dropDeleted(n)
	f := calc.Formula{Root: n}
	return f.Format(calc.Stored()), nil
}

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
