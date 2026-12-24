package docbin

import (
	"slices"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/opc"
)

// partWriter is a part whose text is being converted.
type partWriter struct {
	c    *conversion
	part *opc.Part
	rels map[*opc.Part]string
	// story is the part of the file's text that the XML part holds.
	story StoryKind
	box   bool // inside a text box
}

func (c *conversion) writer(part *opc.Part, story StoryKind) *partWriter {
	return &partWriter{c: c, part: part, story: story, rels: map[*opc.Part]string{}}
}

// relate returns the identifier of the relationship from the part to target.
func (w *partWriter) relate(target *opc.Part, relType string) (string, error) {
	if id, ok := w.rels[target]; ok {
		return id, nil
	}
	rels, err := w.part.Relationships()
	if err != nil {
		return "", err
	}
	w.rels[target] = rels.Add(relType, target).ID
	return w.rels[target], nil
}

// paragraph is one paragraph of a story with what its place needs.
type paragraph struct {
	run             *paraRun
	sprms           []Sprm
	depth           int
	cellEnd, rowEnd bool
}

// story is the state of one range of text being converted.
type story struct {
	w          *partWriter
	start, end int

	// The field characters that belong to complete fields, and the fields
	// that are open.
	fieldChars map[int]bool
	fields     []openField
	sectionOf  map[int]int // the position past a section's mark to its index
	pending    []string    // markers waiting for a paragraph
	done       map[int]bool

	chars int      // index of the current run
	text  []uint16 // the room for the characters of a run, used again

	// inLine sets the next shape in the line, not where its anchor has it.
	inLine bool
}

type openField struct {
	begin       int // the position of the field character
	instruction bool
	object      int // the number of the embedded object, when hasObject
	hasObject   bool
	// shape marks the result of a SHAPE field, and drawn that its shape has
	// been written.
	shape, drawn bool
}

// blocks converts the text from start to end to paragraphs and tables. sections
// names where sections of the main text end.
func (w *partWriter) blocks(start, end int, sections map[int]int) (string, error) {
	c := w.c
	s := &story{w: w, start: start, end: end, sectionOf: sections, fieldChars: map[int]bool{}, done: map[int]bool{}}
	i, _ := slices.BinarySearchFunc(c.f.paras, start, func(p paraRun, cp int) int { return p.start - cp })
	var paras []paragraph
	for ; i < len(c.f.paras) && c.f.paras[i].start < end; i++ {
		p := &c.f.paras[i]
		list := c.f.paraSprms(p)
		if err := c.f.spend(&c.work, list); err != nil {
			return "", err
		}
		x := paragraph{run: p, sprms: list}
		x.depth, x.cellEnd, x.rowEnd = tableMarks(list, p.mark)
		paras = append(paras, x)
	}
	s.chars = c.runAt(start)
	s.pairFields()
	var b strings.Builder
	// Room for the text and the markup of its paragraphs, so that the story is
	// not copied each time it outgrows its place.
	if n := 2*(end-start) + 160*len(paras); n > 0 && n <= 1<<24 {
		b.Grow(n)
	}
	if err := s.write(&b, paras, 0); err != nil {
		return "", err
	}
	// Markers past the last paragraph stand between blocks.
	for _, m := range s.pending {
		b.WriteString(m)
	}
	if !s.done[end] && len(paras) > 0 {
		for _, m := range c.markers[end] {
			if strings.HasSuffix(m.xml, "End") && m.story == w.story {
				b.WriteString(m.xml)
			}
		}
	}
	return b.String(), nil
}

func (c *conversion) runAt(cp int) int {
	i, _ := slices.BinarySearchFunc(c.f.chars, cp, func(r charRun, cp int) int {
		if r.end <= cp {
			return -1
		}
		return 1
	})
	return i
}

// runSprms returns the modifiers of the run that holds the character, moving
// the cursor to it.
func (s *story) run(cp int) *charRun {
	f := s.w.c.f
	for s.chars < len(f.chars)-1 && f.chars[s.chars].end <= cp {
		s.chars++
	}
	s.chars = min(s.chars, len(f.chars)-1)
	for s.chars > 0 && f.chars[s.chars].start > cp {
		s.chars--
	}
	return &f.chars[s.chars]
}

func (s *story) special(cp int) bool {
	special := false
	for _, x := range s.w.c.f.runSprms(s.run(cp)) {
		if x.Code == 0x0855 {
			special = x.u8() != 0
		}
	}
	return special
}

// pairFields finds the complete fields of the story: a begin, at most one
// separator and an end (2.8.25).
func (s *story) pairFields() {
	f := s.w.c.f
	type open struct{ begin, separator int }
	var stack []open
	broken := false
	for cp := s.start; cp < s.end && cp < len(f.text); cp++ {
		c := f.text[cp]
		if c < 0x13 || c > 0x15 || !s.special(cp) {
			continue
		}
		switch c {
		case 0x13:
			stack = append(stack, open{cp, -1})
		case 0x14:
			if n := len(stack); n > 0 && stack[n-1].separator < 0 {
				stack[n-1].separator = cp
			} else {
				broken = true
			}
		case 0x15:
			n := len(stack)
			if n == 0 {
				broken = true
				continue
			}
			o := stack[n-1]
			stack = stack[:n-1]
			s.fieldChars[o.begin], s.fieldChars[cp] = true, true
			if o.separator >= 0 {
				s.fieldChars[o.separator] = true
			}
		}
	}
	if broken || len(stack) > 0 {
		s.w.c.defect("doc.field", diag.Dropped, "WordDocument", 0, "a field has no beginning or no end; its characters are left out")
	}
	s.chars = s.w.c.runAt(s.start)
}

// write writes the paragraphs that stand level tables deep.
func (s *story) write(b *strings.Builder, paras []paragraph, level int) error {
	for i := 0; i < len(paras); {
		if err := s.w.c.f.stop.Step(); err != nil {
			return err
		}
		if paras[i].depth <= level {
			if err := s.paragraph(b, &paras[i]); err != nil {
				return err
			}
			i++
			continue
		}
		j := i + 1
		for j < len(paras) && paras[j].depth > level {
			j++
		}
		if err := s.table(b, paras[i:j], level+1); err != nil {
			return err
		}
		i = j
	}
	return nil
}

// marker is the XML of the start or end of a bookmark or comment range.
type marker struct {
	xml   string
	story StoryKind
}

func (s *story) markersAt(cp int) []string {
	if !s.w.c.stopsAt(cp) {
		return nil
	}
	list := s.w.c.markers[cp]
	if len(list) == 0 || s.done[cp] {
		return nil
	}
	s.done[cp] = true
	var out []string
	for _, m := range list {
		if m.story == s.w.story && !s.w.box {
			out = append(out, m.xml)
		}
	}
	return out
}

// revision is the tracked change a run belongs to.
type revision struct {
	inserted, deleted  bool
	insAuthor, insDate string
	delAuthor, delDate string
}

func (c *conversion) author(i int) string {
	if i >= 0 && i < len(c.authors) {
		return c.authors[i]
	}
	return "Unknown"
}

// trackAttrs are the attributes of an element of a tracked change.
func (c *conversion) trackAttrs(author, date string) string {
	c.nextID++
	out := ` w:id="` + itoa(c.nextID) + `" w:author="` + escaped(author) + `"`
	if date != "" {
		out += ` w:date="` + date + `"`
	}
	return out
}

func (c *conversion) revision(p *charProps) revision {
	var r revision
	if p.inserted {
		r.inserted, r.insAuthor, r.insDate = true, c.author(p.insAuthor), dateTime(p.insDate)
	}
	if p.deleted {
		r.deleted, r.delAuthor, r.delDate = true, c.author(p.delAuthor), dateTime(p.delDate)
	}
	return r
}

// formatted is the formatting of one run of the file as the document has it.
type runFormat struct {
	props *charProps
	rPr   string // the content of the rPr
	rev   revision
}

// runFormat converts the modifiers of a run in a paragraph of the style.
func (c *conversion) runFormat(sprms []Sprm, paraStyle int) runFormat {
	p := c.charProps(sprms)
	out := runFormat{props: p, rev: c.revision(p)}
	// The list of the properties is this run's own, and is finished here.
	set := &p.set
	c.resolve(p, set, paraStyle)
	if p.changed && p.before != nil {
		old := p.before.set.clone()
		c.resolve(p.before, &old, paraStyle)
		var b strings.Builder
		old.write(&b, runOrder)
		set.reset("rPrChange").inner = "<w:rPr>" + b.String() + "</w:rPr>"
		var x strings.Builder
		set.write(&x, runOrder)
		x.WriteString("<w:rPrChange" + c.trackAttrs(c.author(p.changeAuthor), dateTime(p.changeDate)) + "><w:rPr>" + b.String() + "</w:rPr></w:rPrChange>")
		out.rPr = x.String()
		return out
	}
	var b strings.Builder
	set.write(&b, runOrder)
	out.rPr = b.String()
	return out
}

// formatKey is what the formatting of a run follows from: its own modifiers,
// those of its piece and the style of its paragraph.
type formatKey struct {
	grpprl string
	prm    uint16
	style  int
}

type cachedFormat struct {
	format   runFormat
	unmapped []Sprm // reported for every run that has them
}

// runFormatOf is [conversion.runFormat] of the modifiers of a run, worked out
// once for runs that are formatted alike. A tracked change of formatting has a
// number of its own each time and is not kept.
func (c *conversion) runFormatOf(r *charRun, sprms []Sprm, paraStyle int) runFormat {
	k := formatKey{string(r.grpprl), r.prm, paraStyle}
	if x := c.formats[k]; x != nil {
		for _, s := range x.unmapped {
			c.unmapped(s)
		}
		return x.format
	}
	x := &cachedFormat{}
	x.format = c.runFormat(sprms, paraStyle)
	if !x.format.props.changed {
		for _, s := range sprms {
			if !newCharProps().apply(s, c.f.fonts) {
				x.unmapped = append(x.unmapped, s)
			}
		}
		c.formats[k] = x
	}
	return x.format
}

// resolve adds the style and the toggle properties to a list. A toggle operand
// may refer to the value of the styles, which the document has no way to say,
// so the value is written.
func (c *conversion) resolve(p *charProps, set *xset, paraStyle int) {
	para := c.styleToggles(paraStyle)
	value := para
	var char [toggleCount]bool
	styled := false
	if id, ok := c.styleID(p.style, CharacterStyle); ok {
		if p.style != 10 {
			set.val("rStyle", id)
		}
		styled = true
		for t, op := range c.styleOperands(p.style) {
			switch op {
			case 0, 1:
				value[t] = op == 1
			case tNotStyle:
				value[t] = !value[t]
			}
		}
		char = c.styleToggles(p.style)
	}
	for t, v := range p.toggles {
		switch v {
		case 0, 1:
			set.onOff(toggleNames[t], v == 1)
		case tNotStyle:
			set.onOff(toggleNames[t], !value[t])
		default:
			// ECMA-376 17.7.3: toggles of a paragraph and a character style
			// cancel each other, unlike here.
			if styled && value[t] != (para[t] != char[t]) {
				set.onOff(toggleNames[t], value[t])
			}
		}
	}
}

// runs collects the runs of one paragraph.
type runs struct {
	b    strings.Builder
	rev  revision
	open bool // a run is open
	rPr  string
	tag  string // the text element being collected
	text []uint16
}

func (r *runs) flushText() {
	if len(r.text) == 0 {
		return
	}
	r.b.WriteString("<w:")
	r.b.WriteString(r.tag)
	r.b.WriteString(` xml:space="preserve">`)
	escapeUTF16(&r.b, r.text)
	r.b.WriteString("</w:")
	r.b.WriteString(r.tag)
	r.b.WriteByte('>')
	r.text = r.text[:0]
}

func (r *runs) closeRun() {
	if r.open {
		r.flushText()
		r.b.WriteString("</w:r>")
		r.open = false
	}
}

func (r *runs) closeRevision() {
	r.closeRun()
	if r.rev.deleted {
		r.b.WriteString("</w:del>")
	}
	if r.rev.inserted {
		r.b.WriteString("</w:ins>")
	}
	r.rev = revision{}
}

// begin makes sure a run of the formatting is open.
func (r *runs) begin(c *conversion, f *runFormat) {
	if f.rev != r.rev {
		r.closeRevision()
		r.rev = f.rev
		if f.rev.inserted {
			r.b.WriteString("<w:ins" + c.trackAttrs(f.rev.insAuthor, f.rev.insDate) + ">")
		}
		if f.rev.deleted {
			r.b.WriteString("<w:del" + c.trackAttrs(f.rev.delAuthor, f.rev.delDate) + ">")
		}
	}
	if r.open && r.rPr != f.rPr {
		r.closeRun()
	}
	if !r.open {
		r.b.WriteString("<w:r>")
		if f.rPr != "" {
			r.b.WriteString("<w:rPr>" + f.rPr + "</w:rPr>")
		}
		r.open, r.rPr = true, f.rPr
	}
}

func (r *runs) element(c *conversion, f *runFormat, xml string) {
	r.begin(c, f)
	r.flushText()
	r.b.WriteString(xml)
}

// chars adds characters to the text element of that name.
func (r *runs) chars(c *conversion, f *runFormat, tag string, u ...uint16) {
	r.begin(c, f)
	if r.tag != tag {
		r.flushText()
		r.tag = tag
	}
	r.text = append(r.text, u...)
}

func (s *story) paragraph(b *strings.Builder, p *paragraph) error {
	c := s.w.c
	f := c.f
	style := p.run.istd
	if t, ok := f.style(style); !ok || t.Kind != ParagraphStyle {
		style = 0
	}
	end := p.run.end
	mark := f.text[end-1]
	hasMark := mark == 0x0D || mark == 0x07 || mark == 0x0C
	if hasMark {
		end--
	}

	out := runs{text: s.text[:0]}
	for _, m := range s.pending {
		out.b.WriteString(m)
	}
	s.pending = nil
	var format runFormat
	var current *charRun
	out.b.Grow(2*max(end-p.run.start, 0) + 128)
	for cp := p.run.start; cp < end; cp++ {
		for _, m := range s.markersAt(cp) {
			out.closeRevision()
			out.b.WriteString(m)
		}
		if r := s.run(cp); r != current {
			current = r
			list := f.runSprms(r)
			if err := f.spend(&c.work, list); err != nil {
				return err
			}
			format = c.runFormatOf(r, list, style)
		}
		// Text with nothing of its own at any position is taken in one piece.
		if n := s.plain(format.props, current, cp, end); n > cp {
			out.chars(c, &format, s.textTag(format.props), f.text[cp:n]...)
			cp = n - 1
		} else if err := s.character(&out, &format, cp); err != nil {
			return err
		}
		if out.b.Len()+2*len(out.text) > 1<<28 {
			return &diag.LimitError{Limit: "MaxPartSize", Max: 1 << 28}
		}
	}
	for _, m := range s.markersAt(p.run.end - 1) {
		out.closeRevision()
		out.b.WriteString(m)
	}
	out.closeRevision()
	s.text = out.text

	pp := c.paraProps(p.sprms)
	pp.numbering()
	if id, ok := c.styleID(style, ParagraphStyle); ok && style != 0 {
		pp.set.val("pStyle", id)
	}
	b.WriteString("<w:p>")
	var props strings.Builder
	pp.set.write(&props, paraOrder)

	// The properties of the paragraph mark.
	if hasMark && p.run.end > p.run.start {
		r := s.run(p.run.end - 1)
		format = c.runFormatOf(r, f.runSprms(r), style)
		track := ""
		if format.rev.inserted {
			track += "<w:ins" + c.trackAttrs(format.rev.insAuthor, format.rev.insDate) + "/>"
		}
		if format.rev.deleted {
			track += "<w:del" + c.trackAttrs(format.rev.delAuthor, format.rev.delDate) + "/>"
		}
		if track+format.rPr != "" {
			props.WriteString("<w:rPr>" + track + format.rPr + "</w:rPr>")
		}
	}
	if i, ok := s.sectionOf[p.run.end]; ok {
		sect, err := c.sectPr(i)
		if err != nil {
			return err
		}
		props.WriteString(sect)
	}
	if pp.changed && pp.before != nil {
		old := pp.before
		old.finish()
		old.numbering()
		if id, ok := c.styleID(style, ParagraphStyle); ok {
			old.set.val("pStyle", id)
		}
		var x strings.Builder
		old.set.write(&x, paraOrder)
		props.WriteString("<w:pPrChange" + c.trackAttrs(c.author(pp.changeAuthor), dateTime(pp.changeDate)) + "><w:pPr>" + x.String() + "</w:pPr></w:pPrChange>")
	}
	if props.Len() > 0 {
		b.WriteString("<w:pPr>")
		b.WriteString(props.String())
		b.WriteString("</w:pPr>")
	}
	b.WriteString(out.b.String())
	b.WriteString("</w:p>")
	return c.grow(out.b.Len() + props.Len() + 16)
}

// plain returns the position after the characters from cp that are text of the
// run and nothing else, which is cp where the first is something more.
func (s *story) plain(p *charProps, run *charRun, cp, end int) int {
	if cp < run.start {
		return cp
	}
	c := s.w.c
	end = min(end, run.end)
	n := cp
	for ; n < end && !c.stopsAt(n); n++ {
		if u := c.f.text[n]; u < 0x20 || p.special && u == 0x28 {
			break
		}
	}
	return n
}

// textTag names the element that holds the text of a run.
func (s *story) textTag(p *charProps) string {
	instruction := len(s.fields) > 0 && s.fields[len(s.fields)-1].instruction
	switch {
	case instruction && p.deleted:
		return "delInstrText"
	case instruction:
		return "instrText"
	case p.deleted:
		return "delText"
	}
	return "t"
}

// character converts one character of a paragraph.
func (s *story) character(out *runs, format *runFormat, cp int) error {
	c := s.w.c
	u := c.f.text[cp]
	p := format.props

	instruction := len(s.fields) > 0 && s.fields[len(s.fields)-1].instruction
	textTag := s.textTag(p)
	element := func(xml string) { out.element(c, format, xml) }

	if s.w.story == StoryMain && !s.w.box && c.stopsAt(cp) {
		if n, ok := c.footnotes[cp]; ok {
			return s.noteReference(out, format, "footnote", n, cp)
		}
		if n, ok := c.endnotes[cp]; ok {
			return s.noteReference(out, format, "endnote", n, cp)
		}
		if n, ok := c.comments[cp]; ok {
			element(`<w:commentReference w:id="` + itoa(n) + `"/>`)
			return nil
		}
	}

	if p.special {
		switch u {
		case 0x00:
			element("<w:pgNum/>")
			return nil
		case 0x01:
			// The picture after the shape of a SHAPE field is only that shape's
			// place in the line.
			if f := s.shapeField(); f != nil && f.drawn {
				f.drawn = false
				return nil
			}
			xml, err := s.picture(p, cp)
			if err != nil || xml == "" {
				return err
			}
			element(xml)
			return nil
		case 0x02:
			switch s.w.story {
			case StoryFootnotes:
				element("<w:footnoteRef/>")
			case StoryEndnotes:
				element("<w:endnoteRef/>")
			}
			return nil
		case 0x03:
			element("<w:separator/>")
			return nil
		case 0x04:
			element("<w:continuationSeparator/>")
			return nil
		case 0x05:
			if s.w.story == StoryComments {
				element("<w:annotationRef/>")
			}
			return nil
		case 0x08:
			f := s.shapeField()
			if f != nil && s.repeatsBox(f.begin, cp) {
				return nil
			}
			s.inLine = f != nil && cp+1 < len(c.f.text) && c.f.text[cp+1] == 0x01 && s.special(cp+1)
			before := c.drawingID
			err := s.shape(out, format, cp)
			s.inLine = false
			if f != nil && c.drawingID > before {
				f.drawn = true
			}
			return err
		case 0x13, 0x14, 0x15:
			if !s.fieldChars[cp] {
				return nil
			}
			switch u {
			case 0x13:
				s.fields = append(s.fields, openField{begin: cp, instruction: true})
				element(`<w:fldChar w:fldCharType="begin"/>`)
			case 0x14:
				if n := len(s.fields); n > 0 {
					s.fields[n-1].instruction = false
					s.fields[n-1].shape = c.isShapeField(s.fields[n-1].begin, cp)
					if p.ole2 && p.hasPicture {
						s.fields[n-1].object, s.fields[n-1].hasObject = p.picture, true
					}
				}
				element(`<w:fldChar w:fldCharType="separate"/>`)
			case 0x15:
				if n := len(s.fields); n > 0 {
					if s.fields[n-1].hasObject {
						s.objectWithoutPicture(s.fields[n-1].object)
					}
					s.fields = s.fields[:n-1]
				}
				element(`<w:fldChar w:fldCharType="end"/>`)
			}
			return nil
		case 0x28:
			if p.symbol != 0 && p.symbolFont >= 0 && p.symbolFont < len(c.f.fonts) {
				code := p.symbol
				element(`<w:sym w:font="` + escaped(c.f.fonts[p.symbolFont].Name) + `" w:char="` + hex2(byte(code>>8)) + hex2(byte(code)) + `"/>`)
				return nil
			}
		}
	}
	switch u {
	case 0x09:
		if instruction {
			out.chars(c, format, textTag, u)
		} else {
			element("<w:tab/>")
		}
	case 0x0B:
		element("<w:br/>")
	case 0x0C:
		element(`<w:br w:type="page"/>`)
	case 0x0E:
		element(`<w:br w:type="column"/>`)
	case 0x1E:
		element("<w:noBreakHyphen/>")
	case 0x1F:
		element("<w:softHyphen/>")
	default:
		if u >= 0x20 {
			out.chars(c, format, textTag, u)
		}
	}
	return nil
}

// shapeField is the SHAPE field whose result is being written, or nil.
func (s *story) shapeField() *openField {
	if n := len(s.fields); n > 0 && s.fields[n-1].shape && !s.fields[n-1].instruction {
		return &s.fields[n-1]
	}
	return nil
}

// isShapeField reports a field whose instruction, between begin and separator,
// is SHAPE (ECMA-376 Part 1, 17.16.5).
func (c *conversion) isShapeField(begin, separator int) bool {
	code := c.f.text[begin+1 : min(separator, begin+64, len(c.f.text))]
	for len(code) > 0 && code[0] == ' ' {
		code = code[1:]
	}
	return len(code) >= 5 && strings.EqualFold(string(utf16.Decode(code[:5])), "SHAPE")
}

func (s *story) noteReference(out *runs, format *runFormat, kind string, n, cp int) error {
	c := s.w.c
	custom := c.customMarks[cp]
	xml := "<w:" + kind + `Reference w:id="` + itoa(n) + `"`
	if custom {
		xml += ` w:customMarkFollows="1"`
	}
	out.element(c, format, xml+"/>")
	// A mark the author chose is text of its own.
	if u := c.f.text[cp]; custom && u >= 0x20 {
		out.chars(c, format, "t", u)
	}
	return nil
}

// Tables.

type cell struct{ paras []paragraph }

type row struct {
	cells []cell
	props *rowProps
	sprms []Sprm
}

func (c *conversion) rowProps(sprms []Sprm) *rowProps {
	r := newRowProps()
	for _, x := range sprms {
		if x.kind() == sgcTable && !r.apply(x) {
			c.unmapped(x)
		}
	}
	return r
}

// finishTable puts the borders and margins into the table's properties.
func (r *rowProps) finishTable() {
	var borders xset
	for i, b := range r.borders {
		if b != nil {
			borders.border(tableBorderNames[i], *b)
		}
	}
	if !borders.empty() {
		var x strings.Builder
		borders.write(&x, borderOrder)
		r.table.reset("tblBorders").inner = x.String()
	}
	var margins xset
	for i, v := range r.padding {
		if v != nil {
			*margins.reset(tableBorderNames[i]) = *measure(3, *v)
		}
	}
	// The space between two cells' texts is twice the gap, shared between them.
	for _, i := range []int{1, 3} {
		if r.padding[i] == nil && len(r.cells) > 0 && r.gapHalf >= 0 {
			*margins.reset(tableBorderNames[i]) = *measure(3, r.gapHalf)
		}
	}
	if !margins.empty() {
		var x strings.Builder
		margins.write(&x, borderOrder)
		r.table.reset("tblCellMar").inner = x.String()
	}
}

// table writes the rows of a table, which stands level tables deep.
func (s *story) table(b *strings.Builder, paras []paragraph, level int) error {
	c := s.w.c
	var rows []row
	var cells []cell
	var current []paragraph
	for _, p := range paras {
		switch {
		case p.depth == level && p.rowEnd:
			if len(current) > 0 {
				cells = append(cells, cell{current})
				current = nil
			}
			rows = append(rows, row{cells: cells, sprms: p.sprms})
			cells = nil
			// What stands at the row's mark goes to the next paragraph.
			for cp := p.run.start; cp < p.run.end; cp++ {
				for _, m := range c.markers[cp] {
					if m.story == s.w.story {
						s.pending = append(s.pending, m.xml)
					}
				}
			}
		case p.depth == level && p.cellEnd:
			cells = append(cells, cell{append(current, p)})
			current = nil
		default:
			current = append(current, p)
		}
	}
	if len(current) > 0 {
		cells = append(cells, cell{current})
	}
	if len(cells) > 0 {
		c.defect("doc.table-row", diag.Repaired, "WordDocument", 0, "a table row has no end")
		rows = append(rows, row{cells: cells})
	}
	// Markers found at the marks of rows belong after the table's start.
	pending := s.pending
	s.pending = nil

	edges := map[int]bool{}
	for i := range rows {
		r := &rows[i]
		r.props = c.rowProps(r.sprms)
		p := r.props
		if len(r.cells) > maxCells {
			last := r.cells[maxCells-1]
			for _, x := range r.cells[maxCells:] {
				last.paras = append(last.paras, x.paras...)
			}
			r.cells = append(r.cells[:maxCells-1], last)
		}
		if len(p.edges) == 0 {
			p.edges = []int{0}
		}
		for j := 1; j < len(p.edges); j++ {
			p.edges[j] = max(p.edges[j], p.edges[j-1])
		}
		for len(p.cells) < len(r.cells) {
			p.cells = append(p.cells, cellProps{})
			p.edges = append(p.edges, p.edges[len(p.edges)-1]+1440)
		}
		for _, e := range p.edges {
			edges[e] = true
		}
	}
	grid := make([]int, 0, len(edges))
	for e := range edges {
		grid = append(grid, e)
	}
	slices.Sort(grid)
	column := func(edge int) int {
		i, _ := slices.BinarySearch(grid, edge)
		return i
	}

	b.WriteString("<w:tbl><w:tblPr>")
	var first *rowProps
	if len(rows) > 0 {
		first = rows[0].props
		t := first.table.clone()
		if first.hasStyle {
			if id, ok := c.styleID(first.styleRef, TableStyle); ok {
				t.val("tblStyle", id)
			}
		}
		if !t.has("tblW") {
			*t.reset("tblW") = *measure(1, 0)
		}
		if len(grid) > 0 {
			if v := grid[0] + first.gapHalf; v != 0 {
				*t.reset("tblInd") = *measure(3, v)
			}
		}
		if !first.position.empty() {
			*t.reset("tblpPr") = *first.position.el("tblpPr")
		}
		if !first.autofit {
			t.reset("tblLayout").attr("type", "fixed")
		}
		tmp := *first
		tmp.table = t
		tmp.finishTable()
		tmp.table.write(b, tableOrder)
	}
	b.WriteString("</w:tblPr><w:tblGrid>")
	for i := 1; i < len(grid); i++ {
		b.WriteString(`<w:gridCol w:w="` + itoa(grid[i]-grid[i-1]) + `"/>`)
	}
	b.WriteString("</w:tblGrid>")

	for _, r := range rows {
		p := r.props
		b.WriteString("<w:tr>")
		trPr := p.row.clone()
		if n := column(p.edges[0]); n > 0 {
			trPr.num("gridBefore", n)
			*trPr.reset("wBefore") = *measure(3, p.edges[0]-grid[0])
		}
		if last := p.edges[len(r.cells)]; column(last) < len(grid)-1 {
			trPr.num("gridAfter", len(grid)-1-column(last))
			*trPr.reset("wAfter") = *measure(3, grid[len(grid)-1]-last)
		}
		var x strings.Builder
		trPr.write(&x, rowOrder)
		if p.changed {
			x.WriteString("<w:trPrChange" + c.trackAttrs(c.author(p.changeBy), dateTime(p.changedAt)) + "><w:trPr/></w:trPrChange>")
		}
		if x.Len() > 0 {
			b.WriteString("<w:trPr>" + x.String() + "</w:trPr>")
		}
		for i := 0; i < len(r.cells); {
			// Cells merged along the row are one cell that spans them.
			j := i + 1
			for j < len(r.cells) && p.cells[j].merge == 1 {
				j++
			}
			content := r.cells[i].paras
			for k := i + 1; k < j; k++ {
				if extra := r.cells[k].paras; !s.blank(extra) {
					content = append(content[:len(content):len(content)], extra...)
				}
			}
			if err := s.cell(b, &p.cells[i], column(p.edges[j])-column(p.edges[i]), p.edges[j]-p.edges[i], content, level, &pending); err != nil {
				return err
			}
			i = j
		}
		if len(r.cells) == 0 {
			b.WriteString("<w:tc><w:p/></w:tc>")
		}
		b.WriteString("</w:tr>")
		if err := c.grow(x.Len() + 64); err != nil {
			return err
		}
	}
	b.WriteString("</w:tbl>")
	s.pending = append(pending, s.pending...)
	return nil
}

// blank reports whether the paragraphs have nothing but their marks.
func (s *story) blank(paras []paragraph) bool {
	return !slices.ContainsFunc(paras, func(p paragraph) bool { return p.run.end-p.run.start > 1 || p.depth != paras[0].depth })
}

func (s *story) cell(b *strings.Builder, p *cellProps, span, width int, paras []paragraph, level int, pending *[]string) error {
	b.WriteString("<w:tc>")
	tc := xset{}
	if p.width != nil && span <= 1 {
		*tc.reset("tcW") = *p.width
	} else {
		*tc.reset("tcW") = *measure(3, width)
	}
	if span > 1 {
		tc.num("gridSpan", span)
	}
	switch p.vmerge {
	case 1:
		tc.reset("vMerge")
	case 3:
		tc.val("vMerge", "restart")
	}
	var borders xset
	for i, x := range p.borders {
		if x != nil {
			borders.border(cellBorderNames[i], *x)
		}
	}
	if !borders.empty() {
		var x strings.Builder
		borders.write(&x, borderOrder)
		tc.reset("tcBorders").inner = x.String()
	}
	tc.shade(p.shade)
	if p.noWrap {
		tc.reset("noWrap")
	}
	if !p.margins.empty() {
		var x strings.Builder
		p.margins.write(&x, borderOrder)
		tc.reset("tcMar").inner = x.String()
	}
	if v, ok := tableFlow[p.flow]; ok {
		tc.val("textDirection", v)
	}
	if p.fit {
		tc.reset("tcFitText")
	}
	switch p.valign {
	case 1:
		tc.val("vAlign", "center")
	case 2:
		tc.val("vAlign", "bottom")
	}
	if p.hideMark {
		tc.reset("hideMark")
	}
	b.WriteString(tc.wrap("tcPr", cellOrder))
	s.pending, *pending = append(*pending, s.pending...), nil
	mark := b.Len()
	if err := s.write(b, paras, level); err != nil {
		return err
	}
	// A cell ends with a paragraph.
	if b.Len() == mark || strings.HasSuffix(b.String(), "</w:tbl>") {
		b.WriteString("<w:p/>")
	}
	b.WriteString("</w:tc>")
	return nil
}
