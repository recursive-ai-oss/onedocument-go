package template

import (
	"bytes"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// sheetBinder binds workbooks.
//
// Each sheet that holds a tag is a story: the sheet, under which stand its
// name, its rows (or, when a block of the sheet asks for them, its columns),
// its headers and footers and the paragraphs of its text boxes. A row or
// column that holds tags is a node of its own with a unit for each of its
// tagged cells and comments; the runs of rows between are one node each, so
// that the tree is as small as the template.
type sheetBinder struct {
	t      *Template
	data   []byte
	sheets []*boundSheet
}

type boundSheet struct {
	index      int
	columns    bool
	through    int // the last row or column of the tree
	root       *node
	sheet      *node
	name       *node // nil when the name holds no tag
	axis       *node // the rows or columns
	otherUnits []*node
}

// boundLine is a run of rows or columns.
type boundLine struct {
	from, count int
	cells       []*node // tagged cells
	notes       []*node // tagged comments
}

type boundCell struct {
	at   spreadsheet.Ref
	runs []spreadsheet.TextRun // of rich text
}

type boundHeader struct{ field int }

type boundBox struct{ paragraph int }

var headerFields = []string{"oddHeader", "oddFooter", "evenHeader", "evenFooter", "firstHeader", "firstFooter"}

func (t *Template) hasTag(s string) bool {
	d := t.cfg.delimiters
	return strings.Contains(s, d.ExpressionOpen) || strings.Contains(s, d.BlockOpen) || strings.Contains(s, d.CommentOpen)
}

// columnScope reports whether a block of the text asks for columns.
func (t *Template) columnScope(s string) bool {
	for {
		_, after, ok := strings.Cut(s, t.cfg.delimiters.BlockOpen)
		if !ok {
			return false
		}
		tag, rest, ok := strings.Cut(after, t.cfg.delimiters.BlockClose)
		if !ok {
			return false
		}
		i := strings.LastIndex(tag, "scope")
		if i >= 0 {
			v, ok := strings.CutPrefix(strings.TrimSpace(tag[i+len("scope"):]), "=")
			v = strings.TrimLeft(strings.TrimSpace(v), `"'“”‘’`)
			if ok && strings.HasPrefix(v, "column") {
				return true
			}
		}
		s = rest
	}
}

type taggedCell struct {
	at   spreadsheet.Ref
	text string
	runs []spreadsheet.TextRun
}

func newSheetBinder(t *Template, data []byte) (*sheetBinder, error) {
	wb, err := spreadsheet.OpenBytes(data, spreadsheet.WithLimits(t.cfg.lim.File))
	if err != nil {
		return nil, err
	}
	b := &sheetBinder{t: t, data: data}
	for i := range wb.NumSheets() {
		s := wb.SheetAt(i)
		if s.Kind() != spreadsheet.Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			return nil, err
		}
		b.bind(i, s)
	}
	return b, nil
}

func textUnit(text string, loc diag.Location, ref any) *node {
	return &node{unit: true, keep: true, loc: loc, segments: []segment{{text: text}}, size: len(text) + 32, ref: ref}
}

// bind adds the story of a sheet that holds a tag.
func (b *sheetBinder) bind(index int, s *spreadsheet.Sheet) {
	t, name := b.t, s.Name()
	bs := &boundSheet{index: index}
	var cells []taggedCell
	through := 0
	columns := false
	for c := range s.Cells() {
		if _, formula := c.Formula(); formula {
			continue
		}
		v := c.Value()
		if v.Type != spreadsheet.String || !t.hasTag(v.Text) {
			continue
		}
		cells = append(cells, taggedCell{c.Ref(), v.Text, c.RichText()})
		columns = columns || t.columnScope(v.Text)
	}
	var notes []spreadsheet.Comment
	for _, c := range s.Comments() {
		if t.hasTag(c.Text) {
			notes = append(notes, c)
		}
	}
	if t.hasTag(name) {
		bs.name = textUnit(name, diag.Location{Sheet: name}, nil)
	}
	for field, element := range headerFields {
		n := s.Node()
		text := childElement(childElement(n, "headerFooter"), element).Text()
		if t.hasTag(text) {
			bs.otherUnits = append(bs.otherUnits, textUnit(text, diag.Location{Sheet: name}, &boundHeader{field}))
		}
	}
	paragraph := 0
	// A drawing that cannot be read is left as it is.
	_ = bridge.EditTextBoxes(s, func(list []markup.Node) bool {
		for _, p := range list {
			u := &node{unit: true, loc: diag.Location{Sheet: name}, ref: &boundBox{paragraph}, keep: true}
			paragraph++
			tagged := ""
			for _, run := range paragraphRuns(p) {
				text := childElement(run, "t").Text()
				tagged += text
				u.segments = append(u.segments, segment{text: text})
				u.size += len(text) + 64
			}
			if t.hasTag(tagged) {
				bs.otherUnits = append(bs.otherUnits, u)
			}
		}
		return false
	})
	if len(cells) == 0 && len(notes) == 0 && bs.name == nil && len(bs.otherUnits) == 0 {
		return
	}
	bs.columns = columns
	line := func(r spreadsheet.Ref) int {
		if columns {
			return r.Column
		}
		return r.Row
	}
	if g, ok := s.Dimension(); ok {
		through = line(g.To)
	}
	for _, g := range s.MergedCells() {
		through = max(through, line(g.To))
	}
	for _, c := range s.Comments() {
		through = max(through, line(c.Ref))
	}
	lines := map[int]*boundLine{}
	at := func(n int) *boundLine {
		if lines[n] == nil {
			lines[n] = &boundLine{from: n, count: 1}
		}
		return lines[n]
	}
	slices.SortStableFunc(cells, func(x, y taggedCell) int { return line(x.at) - line(y.at) })
	for _, c := range cells {
		u := textUnit(c.text, diag.Location{Sheet: name, Cell: c.at.String()}, &boundCell{at: c.at, runs: c.runs})
		if len(c.runs) > 1 {
			u.segments = u.segments[:0]
			for _, r := range c.runs {
				u.segments = append(u.segments, segment{text: r.Text})
			}
		}
		l := at(line(c.at))
		l.cells = append(l.cells, u)
	}
	for _, c := range notes {
		u := textUnit(c.Text, diag.Location{Sheet: name, Cell: c.Ref.String()}, &boundCell{at: c.Ref})
		l := at(line(c.Ref))
		l.notes = append(l.notes, u)
		through = max(through, line(c.Ref))
	}
	bs.through = through
	bs.axis = &node{}
	gap := func(from, to int) {
		if from <= to {
			bs.axis.add(&node{ref: &boundLine{from: from, count: to - from + 1}, size: 16})
		}
	}
	numbers := make([]int, 0, len(lines))
	for n := range lines {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	next := 1
	for _, n := range numbers {
		gap(next, n-1)
		l := lines[n]
		row := &node{ref: l, size: 64}
		row.add(l.cells...)
		row.add(l.notes...)
		bs.axis.add(row)
		next = n + 1
	}
	gap(next, through)
	bs.sheet = &node{ref: bs, size: 1024}
	if bs.name != nil {
		bs.sheet.add(bs.name)
	}
	bs.sheet.add(bs.axis)
	bs.sheet.add(bs.otherUnits...)
	bs.root = &node{}
	bs.root.add(bs.sheet)
	b.sheets = append(b.sheets, bs)
}

// childElement returns the first child element with a local name.
func childElement(n markup.Node, local string) markup.Node {
	if n.IsZero() {
		return n
	}
	for c := range n.Elements() {
		if c.LocalName() == local {
			return c
		}
	}
	return markup.Node{}
}

// paragraphRuns returns the runs of a DrawingML paragraph that hold text.
func paragraphRuns(p markup.Node) []markup.Node {
	var out []markup.Node
	for c := range p.Elements() {
		if c.LocalName() == "r" && !childElement(c, "t").IsZero() {
			out = append(out, c)
		}
	}
	return out
}

func (b *sheetBinder) stories() []*node {
	out := make([]*node, len(b.sheets))
	for i, s := range b.sheets {
		out[i] = s.root
	}
	return out
}

func (b *sheetBinder) span(hint string, first, last *node) (span, bool) {
	switch hint {
	case "", "row", "table-row", "column":
		if first == last && hint == "" {
			return span{inline: true}, true
		}
	case "inline", "cell", "paragraph":
		return span{inline: true}, first == last
	case "sheet":
	default:
		return span{}, false
	}
	var bs *boundSheet
	for _, s := range b.sheets {
		if under(first, s.root) {
			bs = s
		}
	}
	// A tag outside the cells, such as in the name, takes the whole sheet.
	if hint != "sheet" && under(first, bs.axis) && under(last, bs.axis) {
		x, y := childOf(bs.axis, first).index, childOf(bs.axis, last).index
		return span{parent: bs.axis, first: x, last: y, whole: true}, true
	}
	return span{parent: bs.root, first: 0, last: 0, whole: true}, true
}

// under reports whether n is below p.
func under(n, p *node) bool {
	for n = n.parent; n != nil; n = n.parent {
		if n == p {
			return true
		}
	}
	return false
}

// sheetCopy is one sheet of the result that comes from a template sheet.
type sheetCopy struct {
	bs    *boundSheet
	o     *out // nil when nothing of the sheet is rendered
	sheet *spreadsheet.Sheet
	name  string // the rendered name, "" to keep it
}

func (b *sheetBinder) render(r *run, w io.Writer) error {
	wb, err := spreadsheet.OpenBytes(b.data, spreadsheet.WithLimits(r.t.cfg.lim.File))
	if err != nil {
		return err
	}
	var copies []*sheetCopy
	var gone []*spreadsheet.Sheet
	for _, bs := range b.sheets {
		outs := r.renderRange(bs.root, bs.root.lo, bs.root.hi, nil)
		if r.stopped() {
			return nil
		}
		s := wb.SheetAt(bs.index)
		if len(outs) == 0 {
			gone = append(gone, s)
			continue
		}
		for _, o := range outs {
			copies = append(copies, &sheetCopy{bs: bs, o: o, sheet: s})
		}
		if wb.NumSheets()+len(copies) > r.t.cfg.lim.File.WithDefaults().MaxParts {
			return limitError("MaxParts", int64(r.t.cfg.lim.File.WithDefaults().MaxParts))
		}
	}
	// A workbook keeps a visible sheet, emptied of its tags.
	visible := 0
	for s := range wb.Sheets() {
		if s.Visibility() == spreadsheet.Visible && !slices.Contains(gone, s) {
			visible++
		}
	}
	if visible == 0 {
		for i, s := range gone {
			if s.Visibility() == spreadsheet.Visible {
				gone = slices.Delete(gone, i, i+1)
				for _, bs := range b.sheets {
					if wb.SheetAt(bs.index) == s {
						copies = append(copies, &sheetCopy{bs: bs, sheet: s})
					}
				}
				break
			}
		}
	}
	// Copies are made of sheets as the template has them.
	temporary := 0
	var last *boundSheet
	var previous *spreadsheet.Sheet
	for _, c := range copies {
		if c.bs != last {
			last, previous = c.bs, c.sheet
			continue
		}
		name := ""
		for name == "" || wb.Sheet(name) != nil {
			temporary++
			name = "Copy " + strconv.Itoa(temporary)
		}
		s, err := wb.CopySheet(c.sheet, name)
		if err != nil {
			return err
		}
		at := 0
		for i := range wb.NumSheets() {
			if wb.SheetAt(i) == previous {
				at = i + 1
			}
		}
		if err := wb.MoveSheet(s, at); err != nil {
			return err
		}
		c.sheet, previous = s, s
	}
	var changed []*spreadsheet.Sheet
	for _, c := range copies {
		if err := b.write(r, wb, c); err != nil {
			return err
		}
		if r.stopped() {
			return nil
		}
		changed = append(changed, c.sheet)
	}
	if err := b.name(r, wb, copies, gone); err != nil {
		return err
	}
	if r.t.cfg.recalc || wb.Calculation().Manual && len(changed) > 0 {
		opts := []spreadsheet.CalcOption{spreadsheet.WithFunctions(r.t.registry), spreadsheet.WithRandomSeed(r.t.cfg.seed)}
		if r.t.cfg.clock != nil {
			opts = append(opts, spreadsheet.WithClock(r.t.cfg.clock))
		}
		if _, err := wb.RecalculateContext(r.ctx, opts...); err != nil {
			return err
		}
		// Every chart may plot a result.
		changed = slices.Collect(wb.Sheets())
	}
	if err := wb.UpdateChartCaches(changed...); err != nil {
		return err
	}
	if f := r.t.cfg.output; f != format.Unknown {
		if err := wb.SetFormat(f); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	if _, err := wb.WriteTo(&buf); err != nil {
		return err
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// write arranges one sheet of the result and fills its units.
func (b *sheetBinder) write(r *run, wb *spreadsheet.Workbook, c *sheetCopy) error {
	bs, s := c.bs, c.sheet
	var axis []*out
	rendered := map[*node]*out{}
	if c.o == nil {
		// Nothing was rendered: the tagged cells are emptied where they are.
		for _, row := range bs.axis.kids {
			axis = append(axis, &out{src: row})
		}
	} else {
		for _, k := range c.o.kids {
			switch {
			case k.src == bs.axis:
				axis = k.kids
			case k.src == bs.name:
				c.name = pieceString(r, k.src, k.pieces)
				if c.name == "" {
					c.name = "Sheet"
				}
			default:
				rendered[k.src] = k
			}
		}
	}
	limit, size := spreadsheet.MaxRows, int64(0)
	if bs.columns {
		limit = spreadsheet.MaxColumns
	}
	layout := make([]spreadsheet.Stretch, 0, len(axis))
	blocks := map[*block]int{}
	total := 0
	for _, o := range axis {
		l := o.src.ref.(*boundLine)
		st := spreadsheet.Stretch{From: l.from, Count: l.count}
		for _, p := range o.in {
			id, ok := blocks[p.loop]
			if !ok {
				id = len(blocks)
				blocks[p.loop] = id
			}
			st.Copy = append(st.Copy, spreadsheet.Repetition{Block: id, Index: p.index})
		}
		layout = append(layout, st)
		total += l.count
		size += int64(total)
	}
	if total > limit {
		return diag.NewError(diag.ErrInvalid, codeSheetOverflow, diag.Location{Sheet: s.Name()},
			"the sheet would have more rows or columns than it can hold")
	}
	arrange := s.ArrangeRows
	if bs.columns {
		arrange = s.ArrangeColumns
	}
	places, err := arrange(bs.through, layout)
	if err != nil {
		return err
	}
	for i, o := range axis {
		if r.stopped() {
			return nil
		}
		l := o.src.ref.(*boundLine)
		shown := map[*node]*out{}
		for _, u := range o.kids {
			shown[u.src] = u
		}
		moved := func(at spreadsheet.Ref) spreadsheet.Ref {
			if bs.columns {
				at.Column = places[i]
			} else {
				at.Row = places[i]
			}
			return at
		}
		for _, u := range l.cells {
			ref := u.ref.(*boundCell)
			if err := b.cell(r, s, moved(ref.at), u, shown[u]); err != nil {
				return err
			}
		}
		for _, u := range l.notes {
			text := ""
			if o := shown[u]; o != nil {
				text = pieceString(r, u, o.pieces)
			}
			if err := s.SetCommentText(moved(u.ref.(*boundCell).at), text); err != nil {
				return err
			}
		}
	}
	return b.others(r, s, bs, rendered)
}

// pieceString is the text of a unit that holds only text.
func pieceString(r *run, n *node, pieces []piece) string {
	var s strings.Builder
	for _, p := range pieces {
		switch p.kind {
		case pieceText, pieceLink:
			s.WriteString(p.text)
		case pieceBreak:
			s.WriteByte('\n')
		case pieceImage, pieceHTML, pieceMarkdown:
			r.report(n, 0, codeNotBound, diag.Dropped, "the tag is not bound here")
		}
	}
	return s.String()
}

// typed returns the value of a cell that holds one expression and nothing
// else, which keeps its type.
func typed(u *node, pieces []piece) (piece, bool) {
	outputs := 0
	for i := range u.tokens {
		switch t := &u.tokens[i]; {
		case t.kind == tokOutput:
			outputs++
			if t.expr == nil || t.expr.link != nil {
				return piece{}, false
			}
		case t.kind == tokText && strings.TrimSpace(t.text) != "":
			return piece{}, false
		case t.kind == tokTag && (t.name == "for" || t.name == "include"):
			return piece{}, false
		}
	}
	if outputs != 1 {
		return piece{}, false
	}
	for _, p := range pieces {
		if p.kind == pieceText && p.value.kind != vNull {
			return p, true
		}
	}
	return piece{}, false
}

// cell writes what a tagged cell came to; o is nil when a block left it out.
func (b *sheetBinder) cell(r *run, s *spreadsheet.Sheet, at spreadsheet.Ref, u *node, o *out) error {
	c := s.CellAt(at.Row, at.Column)
	if o == nil {
		return c.Clear()
	}
	bound := u.ref.(*boundCell)
	loc := diag.Location{Sheet: s.Name(), Cell: at.String()}
	if p, ok := typed(u, o.pieces); ok {
		switch v := p.value; {
		case p.failed && v.kind == vText:
			if c.SetError(v.str) == nil {
				return nil
			}
		case v.kind == vNumber, v.kind == vDate:
			if c.SetNumber(v.num) == nil {
				return nil
			}
		case v.kind == vBool:
			return c.SetBool(v.num != 0)
		}
	}
	var text strings.Builder
	var runs []spreadsheet.TextRun
	var link string
	var picture *piece
	for i := range o.pieces {
		p := &o.pieces[i]
		added := ""
		switch p.kind {
		case pieceText:
			added = p.text
		case pieceLink:
			added, link = p.text, p.url
		case pieceBreak:
			added = "\n"
		case pieceImage:
			picture = p
		case pieceHTML, pieceMarkdown:
			r.report(u, 0, codeNotBound, diag.Dropped, "the tag is not bound in a cell")
		}
		if added == "" {
			continue
		}
		text.WriteString(added)
		if len(bound.runs) > 1 {
			runs = append(runs, spreadsheet.TextRun{Text: added, Font: bound.runs[p.seg].Font})
		}
	}
	full := text.String()
	var err error
	switch {
	case utf8.RuneCountInString(full) > spreadsheet.MaxTextLength:
		return &diag.LimitError{Limit: "MaxTextLength", Max: spreadsheet.MaxTextLength, Location: loc}
	case full == "":
		err = c.Clear()
	case len(runs) > 1:
		err = c.SetRichText(runs)
	default:
		err = c.SetString(full)
	}
	if err != nil {
		return err
	}
	if link != "" && !strings.HasPrefix(link, "#") {
		if err := s.SetHyperlink(spreadsheet.Hyperlink{Range: spreadsheet.Cells(at, at), URL: link}); err != nil {
			return err
		}
	} else if link != "" {
		if err := s.SetHyperlink(spreadsheet.Hyperlink{Range: spreadsheet.Cells(at, at), Location: link[1:]}); err != nil {
			return err
		}
	}
	if picture != nil {
		return b.picture(r, s, at, u, picture)
	}
	return nil
}

func (b *sheetBinder) picture(r *run, s *spreadsheet.Sheet, at spreadsheet.Ref, u *node, p *piece) error {
	image, ok := sniffPicture(pictureData(p.value))
	if !ok {
		if p.value.kind != vNull {
			r.report(u, 0, codeImageInvalid, diag.Dropped, "the value is not a PNG, JPEG, GIF or BMP picture")
		}
		return nil
	}
	r.grow(len(image.data))
	if r.stopped() {
		return nil
	}
	opts := p.opts
	if opts["fit"] == "" {
		// A width and a height given together are the size.
		opts = maps.Clone(opts)
		if opts == nil {
			opts = map[string]string{}
		}
		opts["fit"] = "stretch"
	}
	cx, cy := image.size(opts)
	return s.AddPicture(at, spreadsheet.Picture{Data: image.data, ContentType: image.contentType, Extension: image.ext,
		Width: drawing.EMU(cx), Height: drawing.EMU(cy), Description: p.opts["alt"]})
}

// others writes headers, footers and text boxes.
func (b *sheetBinder) others(r *run, s *spreadsheet.Sheet, bs *boundSheet, rendered map[*node]*out) error {
	boxes := map[int]*node{}
	for _, u := range bs.otherUnits {
		switch ref := u.ref.(type) {
		case *boundHeader:
			n := childElement(childElement(s.Node(), "headerFooter"), headerFields[ref.field])
			if n.IsZero() {
				continue
			}
			var pieces []piece
			if o := rendered[u]; o != nil {
				pieces = o.pieces
			}
			if err := n.SetText(pieceString(r, u, pieces)); err != nil {
				return err
			}
			s.Touch()
		case *boundBox:
			boxes[ref.paragraph] = u
		}
	}
	if len(boxes) == 0 {
		return nil
	}
	paragraph := 0
	var failed error
	err := bridge.EditTextBoxes(s, func(list []markup.Node) bool {
		changed := false
		for _, p := range list {
			u := boxes[paragraph]
			paragraph++
			if u == nil {
				continue
			}
			runs := paragraphRuns(p)
			texts := make([]strings.Builder, len(runs))
			if o := rendered[u]; o != nil {
				for _, p := range o.pieces {
					if p.seg < len(texts) {
						texts[p.seg].WriteString(pieceString(r, u, []piece{p}))
					}
				}
			}
			for i, run := range runs {
				if err := childElement(run, "t").SetText(texts[i].String()); err != nil {
					failed = err
				}
				changed = true
			}
		}
		return changed
	})
	if err != nil {
		return err
	}
	return failed
}

// cleanSheetName makes a text fit for the name of a sheet.
func cleanSheetName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) || r < ' ' {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(truncate(strings.Trim(s, "'"), 31), "'")
	if strings.TrimSpace(s) == "" {
		return "Sheet"
	}
	return s
}

// truncate keeps at most n UTF-16 code units, which is how a sheet name is
// measured.
func truncate(s string, n int) string {
	for i, r := range s {
		if r > 0xffff {
			n -= 2
		} else {
			n--
		}
		if n < 0 {
			return s[:i]
		}
	}
	return s
}

// name gives the sheets of the result their names and removes those a block
// left out.
func (b *sheetBinder) name(r *run, wb *spreadsheet.Workbook, copies []*sheetCopy, gone []*spreadsheet.Sheet) error {
	for _, s := range gone {
		if err := wb.RemoveSheet(s); err != nil {
			return err
		}
	}
	// Copies of a sheet with a fixed name are numbered after it.
	wanted := map[*spreadsheet.Sheet]string{}
	seen := map[*boundSheet]bool{}
	for _, c := range copies {
		switch {
		case c.name != "":
			wanted[c.sheet] = c.name
		case seen[c.bs]:
			wanted[c.sheet] = b.originalName(c.bs, copies)
		}
		seen[c.bs] = true
	}
	taken := map[string]bool{}
	for s := range wb.Sheets() {
		if _, ok := wanted[s]; !ok {
			taken[strings.ToLower(s.Name())] = true
		}
	}
	type rename struct {
		sheet *spreadsheet.Sheet
		name  string
	}
	var renames []rename
	for _, c := range copies {
		want, ok := wanted[c.sheet]
		if !ok {
			continue
		}
		name := cleanSheetName(want)
		base := name
		for n := 2; taken[strings.ToLower(name)]; n++ {
			suffix := " (" + strconv.Itoa(n) + ")"
			name = truncate(base, 31-len(suffix)) + suffix
		}
		taken[strings.ToLower(name)] = true
		if name != want && c.name != "" {
			at := diag.Location{Sheet: name}
			r.report(&node{loc: at}, 0, codeSheetName, diag.Repaired, "the sheet is named "+strconv.Quote(name))
		}
		renames = append(renames, rename{c.sheet, name})
	}
	// Names that are swapped pass through others.
	temporary := 0
	for _, n := range renames {
		if o := wb.Sheet(n.name); o != nil && o != n.sheet {
			name := ""
			for name == "" || wb.Sheet(name) != nil || taken[strings.ToLower(name)] {
				temporary++
				name = "Name " + strconv.Itoa(temporary)
			}
			if err := o.SetName(name); err != nil {
				return err
			}
		}
		if err := n.sheet.SetName(n.name); err != nil {
			return err
		}
	}
	return nil
}

func (b *sheetBinder) originalName(bs *boundSheet, copies []*sheetCopy) string {
	for _, c := range copies {
		if c.bs == bs {
			return c.sheet.Name()
		}
	}
	return ""
}
