package xlsb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"path"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/hubsave"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// records is the content of a binary part being written.
type records []Record

func (r *records) add(typ int, data ...byte) { *r = append(*r, Record{typ, data}) }

func (r *records) put(typ int, b body) { *r = append(*r, Record{typ, b}) }

func (r records) bytes() ([]byte, error) {
	// Room for the data and for the longest header each record can have.
	size := 0
	for _, rec := range r {
		size += len(rec.Data) + 6
	}
	var out []byte
	if size > 0 {
		out = make([]byte, 0, size)
	}
	for _, rec := range r {
		var err error
		if out, err = AppendRecord(out, rec); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type exportSheet struct {
	name, rel string
	state, id int
	part      *opc.Part // in the workbook's package
}

type exportName struct {
	flags       int
	sheet       int
	name        string // without the built-in prefix
	text        string
	comment     string
	rgce, extra []byte // of a name that is only a placeholder
}

type exporter struct {
	// dataOf and last are what data returned last.
	dataOf *opc.Part
	last   []byte

	// The cells of the sheets read so far, and those their array formulas cover.
	held, covered int
	stop          *stop.Check // of a write under a context
	x, out        *opc.Package
	origin        *origin
	lim           diag.Limits
	loss          *diag.LossReport

	source     *spreadsheet.Workbook // what is written
	throughXML bool                  // as in config

	book    markup.Node
	sheets  []*exportSheet
	names   []exportName
	tables  []*tableDef
	xtis    []xti
	books   []string
	externs []externBook
	styles  styleTable
	// stale is set when the numbers in unchanged parts no longer mean what
	// they did, so that every part with formulas must be written again.
	stale bool

	// The place of the formula being encoded.
	current int
	table   *tableDef
	at      [2]int
}

// Write stores a workbook in the binary format. A workbook that [Read]
// returned keeps the parts that were not changed byte for byte.
//
// The report lists what the binary file does not hold. A formula that cannot
// be written as tokens, such as one naming a sheet that does not exist, leaves
// its cell with the cached value and is reported as "xlsb.formula".
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, wb, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := newConfig(opts)
	c.stop = check
	pkg, loss, err := build(wb, c)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	p := wb.Encryption()
	if c.passwordSet {
		p = nil
		if c.password != "" {
			p = officecrypt.NewProtection(c.password)
		}
	}
	if _, err := hubsave.Write(ctx, w, p, false, pkg.WriteTo); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to a file, through a temporary file that is renamed over
// it.
func WriteFile(name string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return WriteFileContext(context.Background(), name, wb, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, name string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return atomicfile.WriteReportContext(ctx, name, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, wb, opts...)
	})
}

func (e *exporter) lose(code string, part, cell, message string) {
	e.loss.Add(code, diag.Omitted, diag.Location{Part: part, Cell: cell}, message)
}

// data returns the content of a part of the workbook's package. The content of
// an edited sheet is made when asked for, and is asked for twice in a row, so
// the last one is held.
func (e *exporter) data(p *opc.Part) ([]byte, error) {
	if p == e.dataOf {
		return e.last, nil
	}
	data, err := p.Data()
	if err == nil {
		e.dataOf, e.last = p, data
	}
	return data, err
}

func (e *exporter) parse(p *opc.Part) (markup.Node, error) {
	data, err := e.data(p)
	if err != nil {
		return markup.Node{}, err
	}
	return e.parseData(p, data)
}

// parseData reads data as the XML of a part.
func (e *exporter) parseData(p *opc.Part, data []byte) (markup.Node, error) {
	doc, err := markup.Parse(data, markup.WithLimits(e.lim), markup.WithPart(p.Name()))
	if err != nil {
		return markup.Node{}, err
	}
	return doc.Root(), nil
}

// binaryName is the name the binary form of an XML part has.
func (e *exporter) binaryName(name string) string {
	if e.origin != nil {
		if p, ok := e.origin.parts[name]; ok {
			return p.binary
		}
	}
	if strings.EqualFold(path.Ext(name), ".xml") {
		return name[:len(name)-4] + ".bin"
	}
	return name + ".bin"
}

// target returns the name a part of the workbook's package has in the file,
// "" for one that is left out.
func (e *exporter) target(p *opc.Part) string {
	if kind, _ := xmlKind(p.ContentType()); kind != kindNone {
		return e.binaryName(p.Name())
	}
	if strings.HasSuffix(p.ContentType(), ".calcChain+xml") || strings.Contains(p.ContentType(), "pivot") && strings.HasSuffix(p.ContentType(), "+xml") ||
		strings.HasSuffix(p.ContentType(), ".sheetMetadata+xml") {
		return ""
	}
	return p.Name()
}

// kept reports whether an XML part is as it was read, so that the binary part
// it came from can stand.
func (e *exporter) kept(p *opc.Part) bool {
	if e.origin == nil {
		return false
	}
	o, ok := e.origin.parts[p.Name()]
	if !ok || e.out.Part(o.binary) == nil {
		return false
	}
	data, err := e.data(p)
	return err == nil && sha256.Sum256(data) == o.sum
}

func build(wb *spreadsheet.Workbook, c config) (*opc.Package, *diag.LossReport, error) {
	if err := bridge.Prepare(wb); err != nil {
		return nil, nil, err
	}
	e := &exporter{x: wb.Package(), stop: c.stop, lim: c.lim, loss: &diag.LossReport{}, current: -1,
		source: wb, throughXML: c.throughXML}
	if o, ok := (*bridge.Origin(wb)).(*origin); ok {
		out, err := o.open()
		if err != nil {
			return nil, nil, err
		}
		e.origin, e.out = o, out
	} else {
		e.out = opc.New(opc.WithLimits(c.lim))
	}
	main := e.x.MainPart()
	if main == nil {
		return nil, nil, diag.NewError(diag.ErrFormat, "xlsb.no-main-part", diag.Location{}, "the workbook has no main part")
	}
	if err := e.workbookModel(main); err != nil {
		return nil, nil, err
	}
	if err := e.convert(main); err != nil {
		return nil, nil, err
	}
	return e.out, e.loss, nil
}

// convert writes every part of the workbook's package into the file's.
func (e *exporter) convert(main *opc.Part) error {
	var styles, strings, comments, others []*opc.Part
	sheets := map[*opc.Part]int{}
	for i, s := range e.sheets {
		if s.part != nil {
			sheets[s.part] = i
		}
	}
	for p := range e.x.Parts() {
		switch kind, _ := xmlKind(p.ContentType()); kind {
		case kindStyles:
			styles = append(styles, p)
		case kindSST:
			strings = append(strings, p)
		case kindComments:
			comments = append(comments, p)
		case kindWorkbook:
		default:
			others = append(others, p)
		}
	}
	// Rich text may add fonts, so the styles are read first and written last.
	for _, p := range styles {
		if err := e.readStyles(p); err != nil {
			return err
		}
	}
	for _, p := range append(append(strings, comments...), others...) {
		kind, contentType := xmlKind(p.ContentType())
		if kind == kindNone {
			if err := e.copyPart(p); err != nil {
				return err
			}
			continue
		}
		e.current, e.table = -1, nil
		if i, ok := sheets[p]; ok {
			e.current = i
		}
		if e.kept(p) && !(e.stale && (kind == kindWorksheet || kind == kindTable)) {
			continue
		}
		// A worksheet held in memory need not have its cells made into XML:
		// what is around them is read, and they are taken as they are.
		var cells *bridge.SheetRows
		if kind == kindWorksheet && !e.throughXML {
			if s, ok := bridge.Rows(e.source, p, e.lim); ok {
				cells = s
			}
		}
		var root markup.Node
		var err error
		if cells != nil {
			root, err = e.parseData(p, cells.Frame)
		} else {
			root, err = e.parse(p)
		}
		if err != nil {
			return err
		}
		var r records
		switch kind {
		case kindWorksheet:
			r, err = e.sheet(p, root, cells)
		case kindChartsheet:
			r = e.chartsheet(p, root)
		case kindSST:
			r = e.sharedStrings(root)
		case kindTable:
			r = e.tablePart(p, root)
		case kindComments:
			r = e.comments(root)
		case kindExternal:
			r = e.externalLink(p, root)
		}
		if err != nil {
			return err
		}
		if err := e.store(p, contentType, r); err != nil {
			return err
		}
	}
	for _, p := range styles {
		if e.kept(p) && !e.styles.added {
			continue
		}
		_, contentType := xmlKind(p.ContentType())
		if err := e.store(p, contentType, e.writeStyles(p.Name())); err != nil {
			return err
		}
	}
	if err := e.workbook(main); err != nil {
		return err
	}
	if err := e.removeGone(); err != nil {
		return err
	}
	return e.relationships()
}

func (e *exporter) copyPart(p *opc.Part) error {
	name := e.target(p)
	if name == "" {
		if !bytes.Contains([]byte(p.ContentType()), []byte("calcChain")) {
			e.lose("xlsb."+lossName(p.ContentType()), p.Name(), "", "a part has no binary form here")
		}
		return nil
	}
	data, err := p.Data()
	if err != nil {
		return err
	}
	return e.set(name, p.ContentType(), data)
}

func lossName(contentType string) string {
	if strings.Contains(contentType, "pivot") {
		return "pivot-table"
	}
	return "metadata"
}

// set gives a part of the file new content, leaving it alone when it has that
// content already.
func (e *exporter) set(name, contentType string, data []byte) error {
	q := e.out.Part(name)
	if q == nil {
		_, err := e.out.Add(name, contentType, data)
		return err
	}
	old, err := q.Data()
	if err != nil {
		return err
	}
	if !bytes.Equal(old, data) {
		q.SetData(data)
	}
	if q.ContentType() != contentType {
		return q.SetContentType(contentType)
	}
	return nil
}

// store writes a converted part, carrying over the records of the part it
// replaces that this package does not know.
func (e *exporter) store(p *opc.Part, contentType string, r records) error {
	name := e.binaryName(p.Name())
	if old := e.out.Part(name); old != nil {
		data, err := old.Data()
		if err != nil {
			return err
		}
		r = keepUnknown(data, r)
	}
	data, err := r.bytes()
	if err != nil {
		return err
	}
	return e.set(name, contentType, data)
}

// keepUnknown puts the records of old that this package does not know into r,
// each run of them before the record that followed it.
func keepUnknown(old []byte, r records) records {
	type anchor struct{ typ, nth int }
	var pending records
	at := map[anchor]records{}
	seen := map[int]int{}
	depth := 0
	for rec, err := range Records(old) {
		if err != nil {
			break
		}
		if d := nested(rec.Type); d != 0 || depth > 0 || rec.Type == 530 || rec.Type == 531 {
			depth += d
			pending = append(pending, rec)
			continue
		}
		if !knownRecord(rec.Type) {
			pending = append(pending, rec)
			continue
		}
		if len(pending) > 0 {
			a := anchor{rec.Type, seen[rec.Type]}
			at[a] = append(at[a], pending...)
			pending = nil
		}
		seen[rec.Type]++
	}
	if len(at) == 0 && len(pending) == 0 {
		return r
	}
	// Runs whose record is gone go before the last record, which ends the part.
	var out records
	now := map[int]int{}
	for i, rec := range r {
		a := anchor{rec.Type, now[rec.Type]}
		now[rec.Type]++
		out = append(out, at[a]...)
		delete(at, a)
		if i == len(r)-1 {
			rest := make([]anchor, 0, len(at))
			for a := range at {
				rest = append(rest, a)
			}
			slices.SortFunc(rest, func(a, b anchor) int {
				if a.typ != b.typ {
					return a.typ - b.typ
				}
				return a.nth - b.nth
			})
			for _, a := range rest {
				out = append(out, at[a]...)
			}
			out = append(out, pending...)
		}
		out = append(out, rec)
	}
	return out
}

// knownRecord reports whether a record type is one this package writes from
// the workbook, or one that goes stale when its part is written again.
func knownRecord(typ int) bool { return knownRecords[typ] }

var knownRecords = func() map[int]bool {
	m := map[int]bool{}
	for _, typ := range []int{rtRowHdr, rtCellBlank, rtCellRk, rtCellError, rtCellBool, rtCellReal, rtCellSt, rtCellIsst, rtFmlaString, rtFmlaNum, rtFmlaBool, rtFmlaError, rtSSTItem, rtName, rtFont, rtFmt, rtFill, rtBorder, rtXF, rtStyle, rtCellMeta, rtValueMeta, rtColInfo, rtCellRString, rtDVal, rtFileVersion, rtBeginSheet, rtEndSheet, rtBeginBook, rtEndBook, rtBeginWsViews, rtEndWsViews, rtBeginBookViews, rtEndBookViews, rtBeginWsView, rtEndWsView, rtBeginCsViews, rtEndCsViews, rtBeginCsView, rtEndCsView, rtBeginBundleShs, rtEndBundleShs, rtBeginSheetData, rtEndSheetData, rtWsProp, rtWsDim, rtPane, rtSel, rtWbProp, rtBundleSh, rtCalcProp, rtBookView, rtBeginSst, rtEndSst, rtBeginAFilter, rtEndAFilter, rtBeginFltColumn, rtEndFltColumn, rtBeginFilters, rtEndFilters, rtFilter, rtTop10Filter, rtBeginCustomFlts, rtEndCustomFlts, rtCustomFilter, rtMergeCell, rtBeginMergeCells, rtEndMergeCells, rtBeginStyleSheet, rtEndStyleSheet, rtBeginList, rtEndList, rtBeginListCols, rtEndListCols, rtBeginListCol, rtEndListCol, rtListCCFmla, rtListTrFmla, rtBeginExternals, rtEndExternals, rtSupBookSrc, rtSupSelf, rtSupSame, rtSupTabs, rtBeginSupBook, rtExternSheet, rtBeginColInfos, rtEndColInfos, rtBeginRwBrk, rtEndRwBrk, rtBeginColBrk, rtEndColBrk, rtBrk, rtArrFmla, rtShrFmla, rtTable, rtBeginCF, rtEndCF, rtBeginCFRule, rtEndCFRule, rtBeginIconSet, rtEndIconSet, rtBeginDatabar, rtEndDatabar, rtBeginColorScale, rtEndColorScale, rtCFVO, rtBeginPalette, rtEndPalette, rtIndexedColor, rtMargins, rtPrintOptions, rtPageSetup, rtBeginHeadFoot, rtEndHeadFoot, rtWsFmtInfo, rtHLink, rtBeginDXFs, rtEndDXFs, rtDXF, rtBeginTblStyles, rtEndTblStyles, rtTableStyle, rtBookProtection, rtSheetProtection, rtPhoneticInfo, rtFileSharing, rtDrawing, rtLegacyDrawing, rtLegacyDrawingHF, rtBkHim, rtColor, rtBeginIndexed, rtEndIndexed, rtBeginDVals, rtEndDVals, rtEndSupBook, rtBeginFmts, rtEndFmts, rtBeginFonts, rtEndFonts, rtBeginFills, rtEndFills, rtBeginBorders, rtEndBorders, rtBeginCellXFs, rtEndCellXFs, rtBeginStyles, rtEndStyles, rtBeginStyleXFs, rtEndStyleXFs, rtBeginComments, rtEndComments, rtBeginAuthors, rtEndAuthors, rtCommentAuthor, rtBeginComList, rtEndComList, rtBeginComment, rtEndComment, rtCommentText, rtBeginListParts, rtListPart, rtEndListParts, rtCsProp, rtSupAddin, rtSupNameStart, 363, 364, 366, 367, 368, 369, 370, 371, 585, 586, 587} {
		m[typ] = true
	}
	return m
}()

// removeGone takes out of the file the parts whose XML form the workbook no
// longer has.
func (e *exporter) removeGone() error {
	if e.origin == nil {
		return nil
	}
	source, err := e.origin.open()
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for p := range e.x.Parts() {
		if name := e.target(p); name != "" {
			has[strings.ToLower(name)] = true
		}
	}
	for p := range source.Parts() {
		if _, _, ok := left(p.ContentType()); ok {
			// A calculation chain or an index of a changed part is out of date.
			if p.ContentType() == ctCalcChain && e.stale {
				e.out.Remove(p.Name())
			}
			continue
		}
		if !has[strings.ToLower(p.Name())] {
			e.out.Remove(p.Name())
		}
	}
	return nil
}

// relationships makes the relationships of the file those of the workbook's
// package, keeping those of the parts the workbook does not hold.
func (e *exporter) relationships() error {
	var source *opc.Package
	if e.origin != nil {
		var err error
		if source, err = e.origin.open(); err != nil {
			return err
		}
	}
	mirror := func(from, to *opc.Relationships, original *opc.Relationships, changed bool) {
		want := map[string]opc.Relationship{}
		var order []string
		for rel := range from.All() {
			if !rel.External {
				if target := from.Part(rel); target != nil {
					name := e.target(target)
					if name == "" {
						continue
					}
					if name != target.Name() {
						rel.Target = renameTarget(rel.Target, name)
					}
				}
			}
			want[rel.ID] = rel
			order = append(order, rel.ID)
		}
		if original != nil {
			for rel := range original.All() {
				target := original.Part(rel)
				if rel.External || target == nil || e.out.Part(target.Name()) == nil {
					continue
				}
				code, _, hidden := left(target.ContentType())
				// An index of a part that was written again no longer fits it.
				if hidden && !(changed && code == "") {
					if _, taken := want[rel.ID]; !taken {
						want[rel.ID] = rel
						order = append(order, rel.ID)
					}
				}
			}
		}
		var gone []string
		for rel := range to.All() {
			if _, ok := want[rel.ID]; !ok {
				gone = append(gone, rel.ID)
			}
		}
		for _, id := range gone {
			to.Remove(id)
		}
		for _, id := range order {
			to.Set(want[id])
		}
	}
	var original *opc.Relationships
	if source != nil {
		original = source.Relationships()
	}
	mirror(e.x.Relationships(), e.out.Relationships(), original, false)
	for p := range e.x.Parts() {
		name := e.target(p)
		if name == "" {
			continue
		}
		to := e.out.Part(name)
		if to == nil {
			continue
		}
		from, err := p.Relationships()
		if err != nil {
			continue // left as they were
		}
		original = nil
		changed := false
		if source != nil {
			if q := source.Part(name); q != nil {
				original, _ = q.Relationships()
				a, errA := q.Data()
				b, errB := to.Data()
				changed = errA != nil || errB != nil || !bytes.Equal(a, b)
			}
		}
		if from.Len() == 0 && original == nil {
			continue
		}
		rels, err := to.Relationships()
		if err != nil {
			return err
		}
		mirror(from, rels, original, changed)
	}
	return nil
}
