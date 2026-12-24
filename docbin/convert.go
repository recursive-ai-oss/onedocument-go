package docbin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/lcid"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/opc"
)

// Read converts the Word binary file of the given size in r to a document. The
// report says what the document could not carry; what was wrong with the file
// is in [document.Document.Defects]. The errors are those of [Open].
func Read(r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*document.Document, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	f, err := open(r, size, c)
	if err != nil {
		return stop.Result[*document.Document](c.stop, nil, nil, err)
	}
	d, loss, err := f.Document()
	return stop.Result(c.stop, d, loss, err)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*document.Document, *diag.LossReport, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return ReadBytesContext(ctx, b, opts...)
}

const (
	nsW        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR        = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	relBase    = nsR + "/"
	ctBase     = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	xmlHeader  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
	namespaces = ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `"` +
		` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"` +
		` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
		` xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"` +
		` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"` +
		` xmlns:w10="urn:schemas-microsoft-com:office:word"`
)

// conversion is the state of one conversion to WordprocessingML.
type conversion struct {
	f    *File
	pkg  *opc.Package
	main *opc.Part
	loss *diag.LossReport
	log  *diag.Log

	styleIDs  []string
	toggles   map[int][toggleCount]bool
	authors   []string // of tracked changes
	shapes    drawingLayer
	media     map[string]*opc.Part
	expand    *officeart.Expander
	sums      map[*byte][sha256.Size]byte // of the pictures already added
	images    int
	objects   int
	nextID    int // of revisions and bookmarks
	drawingID int
	work      int64
	written   int64

	footnotes, endnotes, comments map[int]int // reference position to number
	customMarks                   map[int]bool
	markers                       map[int][]marker
	formats                       map[formatKey]*cachedFormat
	// stops has a mark at every position that markers, a note reference or a
	// comment reference belong to, so that the text between is taken in one go.
	stops     []bool
	usedBoxes map[int]bool
	stories   map[int][][2]int
	styleOps  map[int][toggleCount]uint8
}

func (c *conversion) region(pair int, name string) []byte { return c.f.regionTo(c.log, pair, name) }

func (c *conversion) defect(code string, sev diag.Severity, stream string, offset int, msg string) {
	c.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.At(stream, int64(offset))})
}

func (c *conversion) lose(code string, kind diag.LossKind, msg string) {
	c.loss.Add(code, kind, diag.Location{}, msg)
}

// unmapped records a modifier that has no counterpart.
func (c *conversion) unmapped(s Sprm) {
	c.loss.Add("doc.formatting", diag.Omitted, diag.Location{},
		"a property modifier has no counterpart, the first being 0x"+strings.ToUpper(strconv.FormatUint(uint64(s.Code), 16)))
}

// part adds a part and relates it to from.
func (c *conversion) part(from *opc.Part, name, contentType, relType string) (*opc.Part, string, error) {
	p, err := c.pkg.Add(name, contentType, nil)
	if err != nil {
		return nil, "", err
	}
	rels, err := from.Relationships()
	if err != nil {
		return nil, "", err
	}
	return p, rels.Add(relType, p).ID, nil
}

// xmlPart adds a part of the word-processing namespace with its content.
func (c *conversion) xmlPart(name, kind, element, inner string) (string, error) {
	p, id, err := c.part(c.main, "/word/"+name+".xml", ctBase+kind+"+xml", relBase+kind)
	if err != nil {
		return "", err
	}
	return id, c.setXML(p, element, inner)
}

func (c *conversion) setXML(p *opc.Part, element string, inner ...string) error {
	n := len(xmlHeader) + len(namespaces) + 2*len(element) + len("<w:></w:>")
	for _, s := range inner {
		n += len(s)
	}
	data := make([]byte, 0, n)
	for _, s := range []string{xmlHeader, "<w:", element, namespaces, ">"} {
		data = append(data, s...)
	}
	for _, s := range inner {
		data = append(data, s...)
	}
	data = append(append(append(data, "</w:"...), element...), '>')
	if err := c.grow(len(data)); err != nil {
		return err
	}
	p.SetData(data)
	return nil
}

// grow bounds what the conversion writes.
func (c *conversion) grow(n int) error {
	c.written += int64(n)
	if c.written > c.f.lim.MaxTotalSize {
		return &diag.LimitError{Limit: "MaxTotalSize", Max: c.f.lim.MaxTotalSize}
	}
	return nil
}

// Document converts the file to a document. Every call converts anew.
func (f *File) Document() (*document.Document, *diag.LossReport, error) {
	c := &conversion{f: f, pkg: opc.New(opc.WithLimits(f.lim)), loss: &diag.LossReport{}, log: diag.NewLog(f.lim.MaxDefects),
		toggles: map[int][toggleCount]bool{}, media: map[string]*opc.Part{}, sums: map[*byte][sha256.Size]byte{},
		expand: officeart.NewExpander(f.lim, len(f.word)+len(f.data)), markers: map[int][]marker{},
		footnotes: map[int]int{}, endnotes: map[int]int{}, comments: map[int]int{}, customMarks: map[int]bool{},
		usedBoxes: map[int]bool{}, stops: make([]bool, len(f.text)+1), stories: map[int][][2]int{}, styleOps: map[int][toggleCount]uint8{},
		formats: map[formatKey]*cachedFormat{}}
	for _, d := range f.Defects() {
		c.log.Add(d)
	}
	mainType := ctBase + "document.main+xml"
	if f.info.Template {
		mainType = ctBase + "template.main+xml"
	}
	main, err := c.pkg.Add("/word/document.xml", mainType, nil)
	if err != nil {
		return nil, nil, err
	}
	c.main = main
	c.pkg.Relationships().Add(relBase+"officeDocument", main)

	c.authors, _ = sttb(c.region(pairRevisionAuthors, "the revision authors"))
	c.nameStyles()
	c.readDrawings()
	c.readBookmarks()
	for _, step := range []func() error{c.writeStyles, c.writeNumbering, c.writeFonts, c.writeSettings} {
		if err := step(); err != nil {
			return nil, nil, err
		}
	}
	if err := c.writeNotes(); err != nil {
		return nil, nil, err
	}
	if err := c.writeBody(); err != nil {
		return nil, nil, err
	}
	if err := c.writeMacros(); err != nil {
		return nil, nil, err
	}
	if f.info.Legacy() {
		c.lose("doc.legacy-formatting", diag.Omitted, "the formatting, styles and pictures of Word 6 and 95 files are not read")
	}
	d, err := document.FromPackage(c.pkg, document.WithLimits(f.lim), document.WithDefects(c.log.Defects()))
	if err != nil {
		return nil, nil, err
	}
	if err := c.writeProperties(d); err != nil {
		return nil, nil, err
	}
	if f.password != "" {
		d.SetEncryption(officecrypt.NewProtection(f.password))
	}
	return d, c.loss, nil
}

// writeMacros carries the VBA project, which a Word file holds in its Macros
// storage ([MS-DOC] 2.1.9), into the package.
func (c *conversion) writeMacros() error {
	if !c.f.hasStorage("Macros") {
		return nil
	}
	limit := c.f.lim.MaxPartSize
	items, err := c.f.storageItems("Macros", &limit)
	if errors.Is(err, diag.ErrLimit) {
		return err
	}
	var data bytes.Buffer
	if err == nil {
		err = cfbio.Write(&data, items)
	}
	if err != nil {
		c.lose("doc.macros", diag.Omitted, "the VBA project is damaged and left out")
		return nil
	}
	if err := c.grow(data.Len()); err != nil {
		return err
	}
	part, err := c.pkg.Add("/word/vbaProject.bin", "application/vnd.ms-office.vbaProject", data.Bytes())
	if err != nil {
		return err
	}
	rels, err := c.main.Relationships()
	if err != nil {
		return err
	}
	rels.Add("http://schemas.microsoft.com/office/2006/relationships/vbaProject", part)
	// A document with macros is a macro-enabled one (ECMA-376 Part 1, 15.2).
	mainType := "application/vnd.ms-word.document.macroEnabled.main+xml"
	if c.f.info.Template {
		mainType = "application/vnd.ms-word.template.macroEnabledTemplate.main+xml"
	}
	return c.main.SetContentType(mainType)
}

// Styles.

var builtInIDs = map[int]string{65: "DefaultParagraphFont", 105: "TableNormal", 107: "NoList"}

// nameStyles gives each style the identifier it has in the document.
func (c *conversion) nameStyles() {
	c.styleIDs = make([]string, len(c.f.styles))
	used := map[string]bool{}
	for i, s := range c.f.styles {
		if s.Kind == 0 {
			continue
		}
		id, ok := builtInIDs[s.BuiltIn]
		if !ok {
			var b strings.Builder
			upper := s.BuiltIn != 0x0FFE
			for _, r := range s.Name {
				switch {
				case r == ' ':
					upper = s.BuiltIn != 0x0FFE
				case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-':
					if upper {
						r = unicode.ToUpper(r)
					}
					upper = false
					b.WriteRune(r)
				}
			}
			id = b.String()
		}
		if id == "" {
			id = "Style" + itoa(i)
		}
		base := id
		for n := 1; used[strings.ToLower(id)]; n++ {
			id = base + itoa(n)
		}
		used[strings.ToLower(id)] = true
		c.styleIDs[i] = id
	}
}

// styleID returns the identifier of a style of the kind.
func (c *conversion) styleID(i int, kind StyleKind) (string, bool) {
	s, ok := c.f.style(i)
	if !ok || s.Kind != kind {
		return "", false
	}
	return c.styleIDs[i], true
}

// applyToggles applies the toggle operands of a style to the values of what it
// is based on (ToggleOperand, 2.9.327).
func applyToggles(v *[toggleCount]bool, sprms []Sprm) {
	for _, s := range sprms {
		if t, ok := toggleCodes[s.Code]; ok {
			switch s.u8() {
			case 0:
				v[t] = false
			case 1:
				v[t] = true
			case tNotStyle:
				v[t] = !v[t]
			}
		}
	}
}

// styleToggles returns the toggle properties a style ends up with.
func (c *conversion) styleToggles(i int) [toggleCount]bool {
	if v, ok := c.toggles[i]; ok {
		return v
	}
	var chain []int
	var v [toggleCount]bool
	for j := i; ; {
		if known, ok := c.toggles[j]; ok {
			v = known
			break
		}
		s, ok := c.f.style(j)
		if !ok || len(chain) > len(c.f.styles) {
			break
		}
		chain = append(chain, j)
		j = s.BasedOn
	}
	for k := len(chain) - 1; k >= 0; k-- {
		applyToggles(&v, c.f.styles[chain[k]].Character)
		c.toggles[chain[k]] = v
	}
	return v
}

// styleOperands composes what the toggle operands of a style and of what it is
// based on do to a value: nothing, set it, or take its opposite.
func (c *conversion) styleOperands(i int) [toggleCount]uint8 {
	if v, ok := c.styleOps[i]; ok {
		return v
	}
	var chain []*Style
	for s, ok := c.f.style(i); ok && len(chain) < 64; s, ok = c.f.style(s.BasedOn) {
		chain = append(chain, s)
	}
	var v [toggleCount]uint8
	for t := range v {
		v[t] = tStyle
	}
	for k := len(chain) - 1; k >= 0; k-- {
		for _, s := range chain[k].Character {
			t, ok := toggleCodes[s.Code]
			if !ok {
				continue
			}
			switch op := uint8(s.u8()); {
			case op <= 1:
				v[t] = op
			case op != tNotStyle:
			case v[t] <= 1:
				v[t] ^= 1
			case v[t] == tStyle:
				v[t] = tNotStyle
			default:
				v[t] = tStyle
			}
		}
	}
	c.styleOps[i] = v
	return v
}

func (c *conversion) charProps(sprms []Sprm) *charProps {
	p := newCharProps()
	for _, s := range sprms {
		if !p.apply(s, c.f.fonts) {
			c.unmapped(s)
		}
	}
	return p
}

func (c *conversion) paraProps(sprms []Sprm) *paraProps {
	p := newParaProps()
	for _, s := range sprms {
		switch s.kind() {
		case sgcParagraph:
			if !p.apply(s) {
				c.unmapped(s)
			}
		}
	}
	p.finish()
	return p
}

// numbering adds numPr for the list a paragraph or style names.
func (p *paraProps) numbering() {
	var b strings.Builder
	ilfo := p.ilfo
	if ilfo >= 0xF801 { // the list without the level's indents
		ilfo = 0x10000 - ilfo
	}
	if p.ilvl >= 0 && p.ilvl < 9 && ilfo != 0 {
		b.WriteString(`<w:ilvl w:val="` + itoa(p.ilvl) + `"/>`)
	} else if ilfo > 0 {
		b.WriteString(`<w:ilvl w:val="0"/>`)
	}
	if ilfo >= 0 && ilfo < 0x07FF {
		b.WriteString(`<w:numId w:val="` + itoa(ilfo) + `"/>`)
	}
	if b.Len() > 0 {
		p.set.reset("numPr").inner = b.String()
	}
}

// styleRunProps writes the rPr of a style, a level or a default.
func (c *conversion) levelRunProps(p *charProps) {
	for t, v := range p.toggles {
		if v != tUnset && v != tStyle {
			p.set.onOff(toggleNames[t], v == 1)
		}
	}
}

func (c *conversion) writeStyles() error {
	var b strings.Builder
	f := c.f
	b.WriteString("<w:docDefaults><w:rPrDefault><w:rPr>")
	var fonts xel
	for i, attr := range []string{"ascii", "eastAsia", "hAnsi", "cs"} {
		if j := f.defFonts[i]; j >= 0 && j < len(f.fonts) && f.fonts[j].Name != "" {
			fonts.attr(attr, f.fonts[j].Name)
		}
	}
	if len(fonts.attrs) > 0 {
		writeElement(&b, "rFonts", &fonts)
	}
	// Text without a size is 10 point (sprmCHps).
	b.WriteString(`<w:sz w:val="20"/><w:szCs w:val="20"/>`)
	if tag := lcid.Tag(int(f.info.Language)); tag != "" {
		b.WriteString(`<w:lang w:val="` + tag + `"/>`)
	}
	// Widow and orphan control is on unless switched off (sprmPFWidowControl).
	b.WriteString("</w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:widowControl/></w:pPr></w:pPrDefault></w:docDefaults>")

	if _, ok := f.style(0); !ok {
		b.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>`)
	}
	kinds := []string{"", "paragraph", "character", "table", "numbering"}
	defaults := []int{0, 0, 10, 11, 12}
	for i, s := range f.styles {
		if s.Kind == 0 {
			continue
		}
		b.WriteString(`<w:style w:type="` + kinds[s.Kind] + `"`)
		if i == defaults[s.Kind] {
			b.WriteString(` w:default="1"`)
		}
		if s.BuiltIn == 0x0FFE {
			b.WriteString(` w:customStyle="1"`)
		}
		b.WriteString(` w:styleId="` + escaped(c.styleIDs[i]) + `"><w:name w:val="` + escaped(s.Name) + `"/>`)
		if s.Aliases != "" {
			b.WriteString(`<w:aliases w:val="` + escaped(s.Aliases) + `"/>`)
		}
		ref := func(element string, j int) {
			if t, ok := f.style(j); ok {
				if element != "basedOn" || t.Kind == s.Kind {
					b.WriteString("<w:" + element + ` w:val="` + escaped(c.styleIDs[j]) + `"/>`)
				}
			}
		}
		ref("basedOn", s.BasedOn)
		if s.Kind == ParagraphStyle && s.Next != i {
			ref("next", s.Next)
		}
		ref("link", s.Link)
		if s.BuiltIn < 10 || s.BuiltIn == 62 || s.BuiltIn == 74 {
			b.WriteString("<w:qFormat/>")
		}
		if len(s.Paragraph) > 0 {
			p := c.paraProps(s.Paragraph)
			p.numbering()
			b.WriteString(p.set.wrap("pPr", paraOrder))
		}
		p := c.charProps(s.Character)
		eff := c.styleToggles(i)
		for t, v := range p.toggles {
			if v != tUnset && v != tStyle {
				p.set.onOff(toggleNames[t], eff[t])
			}
		}
		b.WriteString(p.set.wrap("rPr", runOrder))
		if s.Kind == TableStyle {
			row := c.rowProps(s.Table)
			row.finishTable()
			b.WriteString(row.table.wrap("tblPr", tableOrder))
		}
		b.WriteString("</w:style>")
		if err := c.grow(0); err != nil {
			return err
		}
	}
	_, err := c.xmlPart("styles", "styles", "styles", b.String())
	return err
}

// Numbering.

func (c *conversion) level(b *strings.Builder, i int, l *Level, style int) {
	b.WriteString(`<w:lvl w:ilvl="` + itoa(i) + `"><w:start w:val="` + itoa(max(l.Start, 0)) + `"/><w:numFmt w:val="` +
		numberFormat(l.NumberFormat) + `"/>`)
	if l.RestartAfter >= 0 {
		b.WriteString(`<w:lvlRestart w:val="` + itoa(l.RestartAfter) + `"/>`)
	}
	if id, ok := c.styleID(style, ParagraphStyle); ok {
		b.WriteString(`<w:pStyle w:val="` + escaped(id) + `"/>`)
	}
	if l.Legal {
		b.WriteString("<w:isLgl/>")
	}
	if l.Follow == 1 || l.Follow == 2 {
		b.WriteString(`<w:suff w:val="` + []string{"space", "nothing"}[l.Follow-1] + `"/>`)
	}
	b.WriteString(`<w:lvlText w:val="`)
	for _, r := range l.Text {
		switch {
		case r <= 8 && l.NumberFormat != 23:
			b.WriteString("%" + itoa(int(r)+1))
		default:
			escape(b, string(r))
		}
	}
	b.WriteString(`"/><w:lvlJc w:val="` + []string{"left", "center", "right", "left"}[l.Alignment] + `"/>`)
	p := c.paraProps(l.Paragraph)
	b.WriteString(p.set.wrap("pPr", paraOrder))
	r := c.charProps(l.Character)
	c.levelRunProps(r)
	b.WriteString(r.set.wrap("rPr", runOrder))
	b.WriteString("</w:lvl>")
}

func (c *conversion) writeNumbering() error {
	f := c.f
	if len(f.lists) == 0 && len(f.overrides) == 0 {
		return nil
	}
	var b strings.Builder
	index := map[int]int{}
	for i := range f.lists {
		l := &f.lists[i]
		index[l.ID] = i
		kind := "multilevel"
		if l.Simple {
			kind = "singleLevel"
		}
		nsid := strings.ToUpper(strconv.FormatUint(uint64(uint32(l.ID)), 16))
		b.WriteString(`<w:abstractNum w:abstractNumId="` + itoa(i) + `"><w:nsid w:val="` + strings.Repeat("0", 8-len(nsid)) + nsid +
			`"/><w:multiLevelType w:val="` + kind + `"/>`)
		for j := range l.Levels {
			c.level(&b, j, &l.Levels[j], l.Styles[j])
		}
		b.WriteString("</w:abstractNum>")
		if err := c.grow(0); err != nil {
			return err
		}
	}
	for k, o := range f.overrides {
		i, ok := index[o.ID]
		if !ok {
			c.defect("doc.lists", diag.Dropped, "table", 0, "a list override names a list that is not there")
			continue
		}
		b.WriteString(`<w:num w:numId="` + itoa(k+1) + `"><w:abstractNumId w:val="` + itoa(i) + `"/>`)
		for _, l := range o.Levels {
			b.WriteString(`<w:lvlOverride w:ilvl="` + itoa(l.Level) + `">`)
			if l.Start != nil {
				b.WriteString(`<w:startOverride w:val="` + itoa(max(*l.Start, 0)) + `"/>`)
			}
			if l.Redefined != nil {
				c.level(&b, l.Level, l.Redefined, NoStyle)
			}
			b.WriteString("</w:lvlOverride>")
		}
		b.WriteString("</w:num>")
		if b.Len() > 64<<20 {
			return &diag.LimitError{Limit: "MaxPartSize", Max: 64 << 20}
		}
	}
	_, err := c.xmlPart("numbering", "numbering", "numbering", b.String())
	return err
}

// Fonts and settings.

var fontFamilies = []string{"auto", "roman", "swiss", "modern", "script", "decorative"}

var pitches = []string{"default", "fixed", "variable", "default"}

func (c *conversion) writeFonts() error {
	if len(c.f.fonts) == 0 {
		return nil
	}
	var b strings.Builder
	seen := map[string]bool{}
	for _, font := range c.f.fonts {
		if font.Name == "" || seen[font.Name] {
			continue
		}
		seen[font.Name] = true
		b.WriteString(`<w:font w:name="` + escaped(font.Name) + `">`)
		if font.AlternateName != "" {
			b.WriteString(`<w:altName w:val="` + escaped(font.AlternateName) + `"/>`)
		}
		if font.Panose != [10]byte{} {
			b.WriteString(`<w:panose1 w:val="`)
			for _, x := range font.Panose {
				b.WriteString(hex2(x))
			}
			b.WriteString(`"/>`)
		}
		family := "auto"
		if font.Family < len(fontFamilies) {
			family = fontFamilies[font.Family]
		}
		b.WriteString(`<w:charset w:val="` + hex2(byte(font.Charset)) + `"/><w:family w:val="` + family + `"/><w:pitch w:val="` +
			pitches[font.Pitch] + `"/></w:font>`)
	}
	_, err := c.xmlPart("fontTable", "fontTable", "fonts", b.String())
	return err
}

// writeSettings reads what the document properties (DopBase, 2.7.2) say of
// how the document is shown and edited.
func (c *conversion) writeSettings() error {
	d := c.region(pairDop, "the document settings")
	if c.f.info.Legacy() || len(d) < 12 {
		d = make([]byte, 12)
	}
	var b strings.Builder
	flag := func(at, bit int, element string) {
		if d[at]&(1<<bit) != 0 {
			b.WriteString("<w:" + element + "/>")
		}
	}
	flag(6, 5, "mirrorMargins")
	flag(5, 7, "trackRevisions")
	edit := ""
	switch {
	case d[7]&2 != 0:
		edit = "forms"
	case d[6]&0x10 != 0:
		edit = "comments"
	case d[7]&0x40 != 0:
		edit = "trackedChanges"
	}
	if edit != "" {
		b.WriteString(`<w:documentProtection w:edit="` + edit + `" w:enforcement="1"/>`)
	}
	if v := le.Uint16(d[10:]); v != 0 {
		b.WriteString(`<w:defaultTabStop w:val="` + itoa(int(v)) + `"/>`)
	}
	flag(5, 4, "autoHyphenation")
	flag(0, 0, "evenAndOddHeaders")
	b.WriteString(`<w:characterSpacingControl w:val="doNotCompress"/>`)
	// The separators of the note parts are named here when there are any.
	if c.f.storyOf(StoryFootnotes).Length > 0 {
		b.WriteString(`<w:footnotePr><w:footnote w:id="-1"/><w:footnote w:id="0"/></w:footnotePr>`)
	}
	if c.f.storyOf(StoryEndnotes).Length > 0 {
		b.WriteString(`<w:endnotePr><w:endnote w:id="-1"/><w:endnote w:id="0"/></w:endnotePr>`)
	}
	_, err := c.xmlPart("settings", "settings", "settings", b.String())
	return err
}

func itoa(v int) string { return strconv.Itoa(v) }
