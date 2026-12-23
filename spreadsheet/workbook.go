package spreadsheet

import (
	"context"
	"io"
	"iter"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
)

type config struct {
	lim     diag.Limits
	defects []diag.Defect
}

// Option configures [Open] and [New].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// Workbook is an open workbook.
type Workbook struct {
	linksRead atomic.Bool // external link defects have been reported
	// written is the package\'s count of edits when it was last written.
	written uint64
	pkg     *opc.Package
	lim     diag.Limits
	log     *diag.Log
	book    *xpart
	format  format.Format
	dates   numfmt.DateSystem
	sheets  []*Sheet

	sstOnce sync.Once
	sst     *sharedStrings
	sstErr  error

	stylesOnce sync.Once
	styles     *Styles

	themeOnce sync.Once
	theme     *drawing.ThemeColors

	propsOnce sync.Once
	props     *docprops.Properties

	key      *PasswordKey // see SetPasswordKey
	propsErr error

	// calc is what the last calculation left; nil before the first.
	calc *calcState
	// writing guards what writing brings up to date.
	writing sync.Mutex

	// path is the file the workbook was opened from or last saved to.
	path     string
	resolver *Resolver
	resOnce  sync.Once

	// chainDropped records that the calculation chain has been removed.
	chainDropped bool
	recalcMarked bool

	// origin is kept for the package of another format that read the workbook.
	origin any
}

var mainTypes = map[string]format.Format{}

func init() {
	for _, f := range []format.Format{format.XLSX, format.XLSM, format.XLTX, format.XLTM, format.XLAM} {
		mainTypes[mainType(f)] = f
	}
}

func mainType(f format.Format) string {
	const ms = "application/vnd.ms-excel."
	switch f {
	case format.XLSX:
		return ctPrefix + "sheet.main+xml"
	case format.XLSM:
		return ms + "sheet.macroEnabled.main+xml"
	case format.XLTX:
		return ctPrefix + "template.main+xml"
	case format.XLTM:
		return ms + "template.macroEnabled.main+xml"
	case format.XLAM:
		return ms + "addin.macroEnabled.main+xml"
	}
	return ""
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// Open reads a workbook of the given size. r is read as sheets are used and
// must stay usable while the Workbook is.
//
// XLSX, XLSM, XLTX, XLTM and XLAM are read, as zip files or Flat OPC, in
// Transitional or Strict form. Other input gives an error matching
// [diag.ErrFormat] or [diag.ErrUnsupported].
func Open(r io.ReaderAt, size int64, opts ...Option) (*Workbook, error) {
	c := newConfig(opts)
	p, err := opc.Open(r, size, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	return open(p, c)
}

// OpenBytes is [Open] of a workbook held in memory, which must not be changed
// while the Workbook is in use.
func OpenBytes(b []byte, opts ...Option) (*Workbook, error) {
	c := newConfig(opts)
	p, err := opc.OpenBytes(b, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	return open(p, c)
}

// OpenFile is [Open] of a file. Close releases it.
func OpenFile(path string, opts ...Option) (*Workbook, error) {
	c := newConfig(opts)
	p, err := opc.OpenFile(path, opc.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	w, err := open(p, c)
	if err != nil {
		p.Close()
		return nil, err
	}
	w.path = path
	return w, err
}

func open(p *opc.Package, c config) (*Workbook, error) {
	w := &Workbook{pkg: p, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects)}
	for _, d := range c.defects {
		w.log.Add(d)
	}
	main := p.MainPart()
	if main == nil {
		return nil, diag.NewError(diag.ErrFormat, "xlsx.no-workbook", diag.Location{}, "the package has no main part")
	}
	f, known := mainTypes[main.ContentType()]
	switch {
	case known:
	case strings.Contains(main.ContentType(), "sheet.binary"):
		return nil, diag.NewError(diag.ErrUnsupported, "xlsx.binary-workbook", diag.Location{Part: main.Name()},
			"binary workbooks are not read by this package")
	default:
		f = format.XLSX
	}
	w.format = f
	data, err := main.Data()
	if err != nil {
		return nil, err
	}
	doc, err := markup.Parse(data, markup.WithLimits(c.lim), markup.WithPart(main.Name()))
	if err != nil {
		return nil, err
	}
	root := doc.Root()
	if !root.Is(nsMain, "workbook") {
		return nil, diag.NewError(diag.ErrFormat, "xlsx.no-workbook", diag.Location{Part: main.Name()},
			"the main part is not a workbook")
	}
	if !known {
		w.defect("xlsx.content-type", diag.Repaired, main.Name(), "the workbook has an unexpected content type")
	}
	w.book = &xpart{main, doc}
	if attrBool(root.Child(nsMain, "workbookPr"), "date1904", false) {
		w.dates = numfmt.Date1904
	}
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	seen, names := map[string]bool{}, map[string]bool{}
	if root.Child(nsMain, "sheets").IsZero() {
		w.defect("xlsx.no-sheets", diag.Repaired, main.Name(), "the workbook lists no sheets")
	}
	for n := range root.Child(nsMain, "sheets").Elements() {
		if !n.Is(nsMain, "sheet") {
			continue
		}
		if len(w.sheets) >= c.lim.MaxParts {
			return nil, &diag.LimitError{Limit: "MaxParts", Max: int64(c.lim.MaxParts), Location: diag.Location{Part: main.Name()}}
		}
		s := &Sheet{wb: w, node: n, name: attr(n, "name"), id: attrInt(n, "sheetId", 0)}
		switch attr(n, "state") {
		case "hidden":
			s.state = Hidden
		case "veryHidden":
			s.state = VeryHidden
		}
		s.relID, _ = n.Attr(nsRel, "id")
		if rel, ok := rels.ByID(s.relID); ok {
			s.part = rels.Part(rel)
			switch markup.Canonical(rel.Type) {
			case relChartsheet:
				s.kind = ChartSheet
			case relDialogsheet:
				s.kind = DialogSheet
			case relMacrosheet:
				s.kind = MacroSheet
			}
		}
		if s.part != nil && seen[s.part.Name()] {
			s.part = nil
		}
		if lower := strings.ToLower(s.name); names[lower] {
			w.defect("xlsx.sheet-name-duplicate", diag.Repaired, main.Name(), "two sheets are called "+strconv.Quote(s.name))
		} else {
			names[lower] = true
		}
		if s.part == nil {
			w.defect("xlsx.sheet-missing", diag.Dropped, main.Name(), "sheet "+strconv.Quote(s.name)+" has no part")
			if s.kind == Worksheet {
				if err := w.replaceSheet(s); err != nil {
					return nil, err
				}
			}
		}
		if s.part != nil {
			seen[s.part.Name()] = true
		}
		w.sheets = append(w.sheets, s)
	}
	for _, n := range w.nameNodes() {
		if v, ok := n.Attr("", "localSheetId"); ok {
			if i, err := strconv.Atoi(v); err != nil || i < 0 || i >= len(w.sheets) {
				w.defect("xlsx.name-scope", diag.Repaired, main.Name(),
					"the name "+strconv.Quote(attr(n, "name"))+" belongs to a sheet that is not there and reads as the workbook's")
			}
		}
	}
	w.written = p.Edits()
	return w, nil
}

// replaceSheet gives a worksheet whose part is missing an empty one, so that
// it reads as an empty sheet and the workbook can be saved as a valid file.
func (w *Workbook) replaceSheet(s *Sheet) error {
	part, err := w.newPart("worksheets/sheet#", ".xml", ctWorksheet, el("worksheet").add(el("sheetData")).document("", w.space()))
	if err != nil {
		return err
	}
	rel := w.main().Add(relType(w.pkg, relWorksheet), part)
	if err := s.node.SetAttr(nsRel, "id", rel.ID); err != nil {
		return err
	}
	w.book.touch()
	s.part, s.relID = part, rel.ID
	return nil
}

// Modified reports whether the workbook has changes that have not been written:
// ones made since it was opened or made, or since the last successful write by
// one of its methods. Changes made to the trees that Node methods return count
// once the sheet is told of them with [Sheet.Touch].
func (w *Workbook) Modified() bool {
	w.writing.Lock()
	defer w.writing.Unlock()
	return w.pkg.Edits() != w.written
}

// wrote records that the workbook as it stands has been written.
func (w *Workbook) wrote() {
	w.writing.Lock()
	defer w.writing.Unlock()
	for _, s := range w.sheets {
		// The next change marks the sheet, and so the workbook, again.
		s.dirty = false
	}
	w.written = w.pkg.Edits()
}

// New returns a workbook with one empty sheet, "Sheet1". The same calls on it
// give the same bytes.
func New(opts ...Option) *Workbook {
	c := newConfig(opts)
	p := opc.New(opc.WithLimits(c.lim))
	add := func(name, ct string, data []byte) *opc.Part {
		part, err := p.Add(name, ct, data)
		if err != nil {
			panic("spreadsheet: " + err.Error())
		}
		return part
	}
	book := el("workbook").add(
		el("bookViews").add(el("workbookView")),
		el("sheets").add(el("sheet", "name", "Sheet1", "sheetId", "1", "r:id", "rId1")),
		el("calcPr", "calcId", "191029"),
	).document("", nsMain, "r", nsRel)
	main := add("/xl/workbook.xml", mainType(format.XLSX), book)
	p.Relationships().Add(relOffice, main)
	sheet := add("/xl/worksheets/sheet1.xml", ctWorksheet, el("worksheet").add(el("sheetData")).document("", nsMain))
	styles := add("/xl/styles.xml", ctStyles, newStyleSheet().document("", nsMain))
	theme := add("/xl/theme/theme1.xml", drawing.ThemeContentType, drawing.DefaultTheme())
	rels, err := main.Relationships()
	if err != nil {
		panic("spreadsheet: " + err.Error())
	}
	rels.Add(relWorksheet, sheet)
	rels.Add(relStyles, styles)
	rels.Add(relTheme, theme)
	w, err := open(p, c)
	if err != nil {
		// Only limits too small to hold an empty workbook lead here.
		panic("spreadsheet: " + err.Error())
	}
	return w
}

// Close releases the file of a workbook opened with [OpenFile]; what has not
// been read yet becomes unreadable. It does nothing for any other workbook: a
// reader given to [Open] is the caller's to close.
func (w *Workbook) Close() error { return w.pkg.Close() }

// Package returns the package the workbook is stored in. Changing parts that
// the workbook has read gives undefined results.
func (w *Workbook) Package() *opc.Package { return w.pkg }

// Node returns the root element of the workbook part.
func (w *Workbook) Node() markup.Node { return w.book.root() }

// Defects returns what was repaired or dropped while reading, so far: sheets
// and other parts are checked when they are first used.
func (w *Workbook) Defects() []diag.Defect {
	return append(w.pkg.Defects(), w.log.Defects()...)
}

func (w *Workbook) defect(code string, sev diag.Severity, part, msg string) {
	w.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.Location{Part: part}})
}

// Format returns the format the workbook is written in.
func (w *Workbook) Format() format.Format { return w.format }

// SetFormat changes the format the workbook is written in: XLSX, XLSM, XLTX,
// XLTM or XLAM. A workbook holding macros cannot become XLSX or XLTX.
func (w *Workbook) SetFormat(f format.Format) error {
	ct := mainType(f)
	if ct == "" {
		return diag.NewError(diag.ErrUnsupported, "xlsx.format", diag.Location{}, "the workbook cannot be written as "+f.String())
	}
	if f == w.format {
		return nil
	}
	if (f == format.XLSX || f == format.XLTX) && w.relatedPart(relVBA) != nil {
		return diag.NewError(diag.ErrUnsupported, "xlsx.macros", diag.Location{},
			"a workbook with macros cannot be written as "+f.String())
	}
	if err := w.book.part.SetContentType(ct); err != nil {
		return err
	}
	w.format = f
	return nil
}

// DateSystem returns the date system of the workbook: 1900 unless it was made
// for 1904.
func (w *Workbook) DateSystem() numfmt.DateSystem { return w.dates }

// SetDateSystem changes the date system. Stored serial numbers are not
// converted, so the dates they stand for move by 1,462 days.
func (w *Workbook) SetDateSystem(s numfmt.DateSystem) error {
	root := w.book.root()
	pr, err := ensure(root, workbookOrder, "workbookPr")
	if err != nil {
		return err
	}
	if s == numfmt.Date1904 {
		setAttr(pr, "date1904", "1")
	} else {
		setAttr(pr, "date1904", "")
	}
	w.dates = s
	w.book.touch()
	return nil
}

// WriteTo writes the workbook. Parts that were not changed are copied as they
// were. out is not closed.
func (w *Workbook) WriteTo(out io.Writer) (int64, error) {
	return w.WriteToContext(context.Background(), out)
}

// WriteToContext is [Workbook.WriteTo], abandoned between parts when ctx is
// done, with the context's error. What has been written by then stays in out,
// which is not closed.
func (w *Workbook) WriteToContext(ctx context.Context, out io.Writer) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(w.pkg.WriteToContext(ctx, out))
}

// noteWrite notes a successful write and passes its result on.
func (w *Workbook) noteWrite(n int64, err error) (int64, error) {
	if err == nil {
		w.wrote()
	}
	return n, err
}

// prepare brings up to date what is only needed when writing.
func (w *Workbook) prepare() error {
	w.writing.Lock()
	defer w.writing.Unlock()
	for _, s := range w.sheets {
		if s.dirty {
			if err := s.updateDimension(); err != nil {
				return err
			}
		}
	}
	return nil
}

// SaveFile writes the workbook to a file, through a temporary file that is
// renamed over it. A path ending in .xlsx, .xlsm, .xltx, .xltm or .xlam gets
// that format, whatever [Workbook.Format] is; any other gets Format.
func (w *Workbook) SaveFile(path string) error { return w.SaveFileContext(context.Background(), path) }

// SaveFileContext is [Workbook.SaveFile], abandoned between parts when ctx is
// done, with the context's error; an existing file is then left as it was and
// no temporary file remains.
func (w *Workbook) SaveFileContext(ctx context.Context, path string) (err error) {
	// Deferred first, so that it runs once the content type is put back.
	defer func() {
		if err == nil {
			w.wrote()
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w.prepare(); err != nil {
		return err
	}
	old := w.format
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".xlsb" || ext == ".xls" {
		return diag.NewError(diag.ErrUnsupported, "xlsx.format", diag.Location{},
			"a workbook is written in a binary format by the package of that format")
	}
	for _, f := range mainTypes {
		if f.Extension() == ext && f != old {
			if err := w.SetFormat(f); err != nil {
				return err
			}
			defer func() {
				w.format = old
				if e := w.book.part.SetContentType(mainType(old)); err == nil {
					err = e
				}
			}()
		}
	}
	if err := w.pkg.SaveFileContext(ctx, path); err != nil {
		return err
	}
	w.path = path
	return nil
}

// Sheets iterates over the sheets in tab order.
func (w *Workbook) Sheets() iter.Seq[*Sheet] { return slices.Values(slices.Clone(w.sheets)) }

// NumSheets returns the number of sheets.
func (w *Workbook) NumSheets() int { return len(w.sheets) }

// SheetAt returns the sheet at position i in tab order, from 0, or nil.
func (w *Workbook) SheetAt(i int) *Sheet {
	if i < 0 || i >= len(w.sheets) {
		return nil
	}
	return w.sheets[i]
}

// Sheet returns the sheet with the given name, compared without regard to
// case, or nil.
func (w *Workbook) Sheet(name string) *Sheet {
	for _, s := range w.sheets {
		if strings.EqualFold(s.name, name) {
			return s
		}
	}
	return nil
}

// space returns the namespace the workbook writes its own elements in.
func (w *Workbook) space() string {
	uri := w.book.root().NamespaceURI()
	if uri == "" {
		uri = nsMain
	}
	return uri
}

func (w *Workbook) main() *opc.Relationships {
	// They were read when the workbook was opened.
	r, _ := w.book.part.Relationships()
	return r
}

func (w *Workbook) relatedPart(typ string) *opc.Part {
	rels := w.main()
	rel, ok := rels.First(typ)
	if !ok {
		return nil
	}
	return rels.Part(rel)
}

// newPart adds a part named stem plus ext, or with the first number after stem
// that is free. A stem ending in "/name" followed by "#" is always numbered.
func (w *Workbook) newPart(stem, ext, contentType string, data []byte) (*opc.Part, error) {
	if !strings.HasPrefix(stem, "/") {
		stem = "/xl/" + stem
	}
	stem, numbered := strings.CutSuffix(stem, "#")
	name := stem + ext
	for i := 1; ; i++ {
		if numbered || i > 1 {
			name = stem + strconv.Itoa(i) + ext
		}
		if w.pkg.Part(name) == nil {
			part, err := w.pkg.Add(name, contentType, data)
			return part, err
		}
	}
}

// xml reads a part as a tree.
func (w *Workbook) xml(p *opc.Part) (*xpart, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	doc, err := markup.Parse(data, markup.WithLimits(w.lim), markup.WithPart(p.Name()))
	if err != nil {
		return nil, err
	}
	return &xpart{p, doc}, nil
}

// removeTree removes a part that nothing refers to any more, and the parts
// that only it referred to.
func (w *Workbook) removeTree(p *opc.Part) {
	queue := []*opc.Part{p}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if w.pkg.Part(p.Name()) != p || w.referenced(p) {
			continue
		}
		var targets []*opc.Part
		if rels, err := p.Relationships(); err == nil {
			for rel := range rels.All() {
				if t := rels.Part(rel); t != nil {
					targets = append(targets, t)
				}
			}
		}
		w.pkg.Remove(p.Name())
		queue = append(queue, targets...)
	}
}

// referenced reports whether any relationship leads to the part.
func (w *Workbook) referenced(p *opc.Part) bool {
	in := func(rels *opc.Relationships) bool {
		for rel := range rels.All() {
			if rels.Part(rel) == p {
				return true
			}
		}
		return false
	}
	if in(w.pkg.Relationships()) {
		return true
	}
	for q := range w.pkg.Parts() {
		if q == p {
			continue
		}
		if rels, err := q.Relationships(); err == nil && in(rels) {
			return true
		}
	}
	return false
}

// WriteFlatTo is [Workbook.WriteTo] in the Flat OPC form, one XML document,
// whatever form the workbook was opened in.
func (w *Workbook) WriteFlatTo(out io.Writer) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(w.pkg.WriteFlatTo(out))
}

// WriteZipTo is [Workbook.WriteTo] in the ordinary ZIP form, whatever form the
// workbook was opened in.
func (w *Workbook) WriteZipTo(out io.Writer) (int64, error) {
	if err := w.prepare(); err != nil {
		return 0, err
	}
	return w.noteWrite(w.pkg.WriteZipTo(out))
}
