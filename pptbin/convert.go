package pptbin

import (
	"bytes"
	"recursiveai.org/go/onedocument/officecrypt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
)

const (
	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsP = "http://schemas.openxmlformats.org/presentationml/2006/main"
	nsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

	relBase          = nsR + "/"
	relOffice        = relBase + "officeDocument"
	relSlide         = relBase + "slide"
	relLayout        = relBase + "slideLayout"
	relMaster        = relBase + "slideMaster"
	relTheme         = relBase + "theme"
	relThemeOverride = relBase + "themeOverride"
	relNotes         = relBase + "notesSlide"
	relNotesMaster   = relBase + "notesMaster"
	relHandoutMaster = relBase + "handoutMaster"
	relComments      = relBase + "comments"
	relAuthors       = relBase + "commentAuthors"
	relHyperlink     = relBase + "hyperlink"
	relImage         = relBase + "image"
	relOLE           = relBase + "oleObject"
	relVBA           = "http://schemas.microsoft.com/office/2006/relationships/vbaProject"

	uriTable = "http://schemas.openxmlformats.org/drawingml/2006/table"
	uriOLE   = "http://schemas.openxmlformats.org/presentationml/2006/ole"

	ctBase          = "application/vnd.openxmlformats-officedocument."
	ctPML           = ctBase + "presentationml."
	ctMain          = ctPML + "presentation.main+xml"
	ctMacroMain     = "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml"
	ctSlide         = ctPML + "slide+xml"
	ctLayout        = ctPML + "slideLayout+xml"
	ctMaster        = ctPML + "slideMaster+xml"
	ctNotes         = ctPML + "notesSlide+xml"
	ctNotesMaster   = ctPML + "notesMaster+xml"
	ctHandoutMaster = ctPML + "handoutMaster+xml"
	ctComments      = ctPML + "comments+xml"
	ctAuthors       = ctPML + "commentAuthors+xml"
	ctTheme         = ctBase + "theme+xml"
	ctThemeOverride = ctBase + "themeOverride+xml"
	ctOLE           = ctBase + "oleObject"
	ctVBA           = "application/vnd.ms-office.vbaProject"

	xmlDeclaration = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	colorMapXML    = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
	inheritColors  = `<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>`
	groupStart     = `<p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`
)

// esc escapes text that comes from the file for an element or an attribute.
// Characters XML does not allow are left out.
func esc(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)
	return markup.Escape(s)
}

func pml(element, attrs, inner string) []byte {
	pieces := [...]string{xmlDeclaration, "<p:", element, ` xmlns:a="` + nsA + `" xmlns:r="` + nsR + `" xmlns:p="` + nsP + `"`,
		attrs, ">", inner, "</p:", element, ">"}
	n := 0
	for _, s := range pieces {
		n += len(s)
	}
	out := make([]byte, 0, n)
	for _, s := range pieces {
		out = append(out, s...)
	}
	return out
}

// master is a main master, or what stands for one: the notes and handout
// masters.
type master struct {
	id      uint32
	data    []byte
	scheme  scheme
	styles  map[int]*textStyle
	part    *opc.Part
	footers headerFooter
	layouts []*layout
	// shown has the kinds of placeholder the master draws, once asked for.
	shown map[int]bool
}

// layout is made for the slides that share a title master, or a kind of
// layout of a main master; the file has no layouts of its own.
type layout struct {
	master *master
	title  []byte // the title master
	geom   uint32
	part   *opc.Part
	// placeholders are those of its slides.
	placeholders []placeholder
}

type connection struct{ from, fromSite, to, toSite uint32 }

// page is the state of one part with a drawing while it is written.
type page struct {
	kind   pageKind
	part   *opc.Part
	master *master

	lastID       int
	ids          map[uint32]int // by the drawing's identifier
	used         map[int]bool   // placeholder indexes
	seen         map[string]bool
	placeholders []placeholder

	outline  []*textBlock
	outline9 map[int][]byte
	footers  headerFooter
	shown    string

	external    map[string]string // relationship identifiers by address
	images      map[*opc.Part]string
	connections map[uint32]connection
}

func newPage(kind pageKind, part *opc.Part, m *master) *page {
	return &page{kind: kind, part: part, master: m, lastID: 1, ids: map[uint32]int{}, used: map[int]bool{},
		seen: map[string]bool{}, external: map[string]string{}, images: map[*opc.Part]string{}, connections: map[uint32]connection{}}
}

type conversion struct {
	f     *File
	pkg   *opc.Package
	loss  *diag.LossReport
	log   *diag.Log
	spent int64

	styles    map[int]*textStyle // the document's master styles
	pfDefault pfProps
	cfDefault cfProps
	language  lang
	ruler     ruler
	fields    int

	links      map[uint32]hyperlink
	objects    map[uint32]oleObject
	shows      map[string]int
	slideParts map[uint32]*opc.Part

	blips    []officeart.StoreEntry
	media    map[int]*opc.Part
	expand   *officeart.Expander
	shared   map[*byte]*opc.Part // by picture data, which entries may share
	images   int
	embeds   map[uint32]*opc.Part
	defaults map[uint16]officeart.Property

	masters  []*master
	layoutOf map[layoutKey]*layout
	outline9 map[uint32]map[int][]byte

	slideFooters, notesFooters headerFooter
}

type layoutKey struct{ master, geom uint32 }

// grow counts what is written against MaxTotalSize: one text or picture may be
// referred to any number of times.
func (c *conversion) grow(n int) error {
	c.spent += int64(n)
	if c.spent > c.f.lim.MaxTotalSize {
		return &diag.LimitError{Limit: "MaxTotalSize", Max: c.f.lim.MaxTotalSize}
	}
	return nil
}

func (c *conversion) add(name, contentType string, data []byte) (*opc.Part, error) {
	if err := c.grow(len(data)); err != nil {
		return nil, err
	}
	return c.pkg.Add(name, contentType, data)
}

func (c *conversion) set(p *opc.Part, data []byte) error {
	p.SetData(data)
	return c.grow(len(data))
}

func (c *conversion) relate(from *opc.Part, typ string, to *opc.Part) (string, error) {
	rels, err := from.Relationships()
	if err != nil {
		return "", err
	}
	return rels.Add(typ, to).ID, nil
}

// Presentation converts the file. The report lists what the conversion dropped
// or approximated; damage is in the presentation's Defects. Each call converts
// afresh.
func (f *File) Presentation() (*presentation.Presentation, *diag.LossReport, error) {
	c := &conversion{f: f, pkg: opc.New(opc.WithLimits(f.lim)), loss: &diag.LossReport{}, log: diag.NewLog(f.lim.MaxDefects),
		styles: map[int]*textStyle{}, links: map[uint32]hyperlink{}, objects: map[uint32]oleObject{}, shows: map[string]int{},
		slideParts: map[uint32]*opc.Part{}, media: map[int]*opc.Part{}, shared: map[*byte]*opc.Part{},
		expand: officeart.NewExpander(f.lim, len(f.stream)+len(f.pictures)), embeds: map[uint32]*opc.Part{},
		layoutOf: map[layoutKey]*layout{}}
	if err := c.convert(); err != nil {
		return nil, nil, err
	}
	p, err := presentation.FromPackage(c.pkg, presentation.WithLimits(f.lim),
		presentation.WithDefects(append(f.log.Defects(), c.log.Defects()...)))
	if err != nil {
		return nil, nil, err
	}
	if f.password != "" {
		p.SetEncryption(officecrypt.NewProtection(f.password))
	}
	return p, c.loss, nil
}

func (c *conversion) convert() error {
	c.readDefaults()
	c.readObjects()
	c.readOutline9()

	main, err := c.add("/ppt/presentation.xml", ctMain, nil)
	if err != nil {
		return err
	}
	c.pkg.Relationships().Add(relOffice, main)

	// The slides' parts come first, for the links between them.
	for i, s := range c.f.slides {
		part, err := c.add("/ppt/slides/slide"+itoa(i+1)+".xml", ctSlide, nil)
		if err != nil {
			return err
		}
		c.slideParts[s.SlideID] = part
	}
	if err := c.readMasters(); err != nil {
		return err
	}

	notesMaster, err := c.notesMaster(main)
	if err != nil {
		return err
	}
	handout, err := c.handoutMaster(main)
	if err != nil {
		return err
	}
	comments := &commentAuthors{}
	for i := range c.f.slides {
		if err := c.f.stop.Err(); err != nil {
			return err
		}
		if err := c.slide(main, i, notesMaster, comments); err != nil {
			return err
		}
	}
	if err := c.writeAuthors(main, comments); err != nil {
		return err
	}
	if err := c.writeMasters(main); err != nil {
		return err
	}
	if err := c.writeMacros(main); err != nil {
		return err
	}
	if err := c.writeMain(main, notesMaster, handout); err != nil {
		return err
	}
	return c.writeProperties()
}

// readDefaults reads the formatting of the document's environment (2.9.1) and
// the drawing group's default properties.
func (c *conversion) readDefaults() {
	env := child(c.f.document, rtEnvironment)
	// TextPFExceptionAtom starts with two bytes of nothing.
	if d := child(env, rtPFException); len(d) > 2 {
		x := &cursor{b: d[2:]}
		c.pfDefault = x.pf()
	}
	if d := child(env, rtCFException); len(d) > 0 {
		x := &cursor{b: d}
		c.cfDefault = x.cf()
	}
	if d := child(env, rtSIDefault); len(d) > 0 {
		x := &cursor{b: d}
		c.language = x.si()
	}
	if d := child(env, rtDefaultRuler); len(d) > 0 {
		c.ruler = readRuler(d)
	}
	masterStyles(env, c.styles)

	group := child(child(c.f.document, rtDrawingGroup), officeart.DggContainer)
	for r := range officeart.Records(child(group, officeart.BStoreContainer)) {
		c.blips = append(c.blips, officeart.Entry(r))
	}
	var tables bytes.Buffer
	for r := range officeart.Records(group) {
		if r.Type == officeart.FOPT || r.Type == officeart.TertiaryFOPT {
			var head [8]byte
			le.PutUint16(head[:], uint16(r.Version|r.Instance<<4))
			le.PutUint16(head[2:], uint16(r.Type))
			le.PutUint32(head[4:], uint32(len(r.Data)))
			tables.Write(head[:])
			tables.Write(r.Data)
		}
	}
	c.defaults = officeart.ReadShape(tables.Bytes()).Properties

	c.slideFooters, c.notesFooters = headerFooter{}, headerFooter{}
	if d, ok := instance(c.f.document, rtHeadersFooters, 3); ok {
		c.slideFooters = readHeaderFooter(d)
	}
	if d, ok := instance(c.f.document, rtHeadersFooters, 4); ok {
		c.notesFooters = readHeaderFooter(d)
	}
}

// applyDefaults gives a shape the drawing group's properties where it has none
// of its own. The flags of a boolean property are taken one by one.
func (c *conversion) applyDefaults(s *officeart.Shape) {
	for id, p := range c.defaults {
		own, ok := s.Properties[id]
		switch {
		case !ok:
			// Pictures and names are never inherited from the group.
			if id != opBlip && id != opFillBlip && id != opName && id != opDescription && id != opGroupBools {
				s.Properties[id] = p
			}
		case id&0x3F == 0x3F:
			missing := p.Value >> 16 &^ (own.Value >> 16)
			own.Value |= missing<<16 | p.Value&missing
			s.Properties[id] = own
		}
	}
}

// readOutline9 reads the additional formatting of the texts of the slide list
// (2.9.64).
func (c *conversion) readOutline9() {
	c.outline9 = map[uint32]map[int][]byte{}
	list := progTag(c.f.document, "___PPT9")
	if list == nil {
		list = progTag(child(c.f.document, rtList), "___PPT9")
	}
	var slide uint32
	index := -1
	for r := range officeart.Records(child(list, rtOutlineProps9)) {
		switch r.Type {
		case rtOutlineHeader9:
			index = -1
			if len(r.Data) >= 4 {
				slide, index = le.Uint32(r.Data), r.Instance
			}
		case rtStyleText9:
			if index >= 0 {
				if c.outline9[slide] == nil {
					c.outline9[slide] = map[int][]byte{}
				}
				c.outline9[slide][index] = r.Data
			}
		}
	}
}

// drawing returns the shapes of a page and, apart, the one that is its
// background.
func (c *conversion) drawing(data []byte) (shapes []officeart.Shape, background *officeart.Shape, solver []byte) {
	dg := child(child(data, rtDrawing), officeart.DgContainer)
	if officeart.TooDeep(dg, c.f.lim) {
		c.omit("ppt.shapes", "groups nested too deeply are left out")
	}
	shapes = officeart.Shapes(dg, c.f.lim)
	for i := range shapes {
		if shapes[i].Flags&flagBackground != 0 {
			background = &shapes[i]
		}
	}
	return shapes, background, child(dg, 0xF005)
}

// shapeTree writes p:spTree for the shapes of a page. extra is written after
// them.
func (c *conversion) shapeTree(b *strings.Builder, p *page, data []byte, extra func() error) error {
	shapes, _, solver := c.drawing(data)
	// FConnectorRule ([MS-ODRAW] 2.2.34).
	for r := range officeart.Records(solver) {
		if r.Type == 0xF012 && len(r.Data) >= 24 {
			v := func(i int) uint32 { return le.Uint32(r.Data[4*i:]) }
			p.connections[v(3)] = connection{from: v(1), to: v(2), fromSite: v(4), toSite: v(5)}
		}
	}
	p.number(shapes)
	b.WriteString(groupStart)
	if err := c.tree(b, p, shapes); err != nil {
		return err
	}
	if extra != nil {
		if err := extra(); err != nil {
			return err
		}
	}
	b.WriteString("</p:spTree>")
	return nil
}

// backgroundXML writes p:bg from the background shape of a page.
func (c *conversion) backgroundXML(b *strings.Builder, p *page, data []byte) error {
	_, bg, _ := c.drawing(data)
	if bg == nil {
		return nil
	}
	c.applyDefaults(bg)
	var fill strings.Builder
	if err := c.fillXML(&fill, p, bg, false, true); err != nil {
		return err
	}
	b.WriteString("<p:bg><p:bgPr>" + fill.String() + "<a:effectLst/></p:bgPr></p:bg>")
	return nil
}

// flagsOf returns the SlideFlags (2.5.11) at the offset of an atom.
func flagsOf(atom []byte, at int) uint16 {
	if len(atom) >= at+2 {
		return le.Uint16(atom[at:])
	}
	return 7
}

const (
	followObjects    = 1
	followScheme     = 2
	followBackground = 4
)

func (c *conversion) readMasters() error {
	byID := map[uint32]*master{}
	for _, e := range c.f.masters {
		if e.Title {
			continue
		}
		r, ok := c.f.object(e.persistID, rtMainMaster)
		if !ok {
			continue
		}
		m := &master{id: e.MasterID, data: r.Data, styles: map[int]*textStyle{}, scheme: defaultScheme, footers: c.slideFooters}
		if s, ok := readScheme(r.Data); ok {
			m.scheme = s
		}
		masterStyles(r.Data, m.styles)
		if d := child(r.Data, rtHeadersFooters); d != nil {
			m.footers = readHeaderFooter(d)
		}
		byID[m.id] = m
		c.masters = append(c.masters, m)
	}
	if len(c.masters) == 0 {
		c.defect("ppt.missing-master", "there is no main master")
		c.masters = []*master{{styles: map[int]*textStyle{}, scheme: defaultScheme}}
	}
	for i, m := range c.masters {
		var err error
		if m.part, err = c.add("/ppt/slideMasters/slideMaster"+itoa(i+1)+".xml", ctMaster, nil); err != nil {
			return err
		}
	}
	return nil
}

// layoutFor returns the layout of a slide, which follows a main or title
// master.
func (c *conversion) layoutFor(masterID, geom uint32) (*layout, error) {
	var title []byte
	m := c.masters[0]
	found := false
	for _, e := range c.f.masters {
		if e.MasterID != masterID {
			continue
		}
		if e.Title {
			if r, ok := c.f.object(e.persistID, rtSlide); ok {
				title, geom, found = r.Data, 2, true
				if atom := child(r.Data, rtSlideAtom); len(atom) >= 16 {
					masterID = le.Uint32(atom[12:])
				}
			}
		}
		break
	}
	key := layoutKey{masterID, geom}
	if title != nil {
		// Its own identifier keeps two title masters apart.
		for _, e := range c.f.masters {
			if e.Title {
				if r, ok := c.f.object(e.persistID, rtSlide); ok && len(r.Data) == len(title) && &r.Data[0] == &title[0] {
					key.master = e.MasterID
				}
			}
		}
	}
	if l := c.layoutOf[key]; l != nil {
		return l, nil
	}
	for _, x := range c.masters {
		if x.id == masterID {
			m, found = x, true
		}
	}
	if !found {
		c.defect("ppt.missing-master", "a slide names a master that is not there")
	}
	l := &layout{master: m, title: title, geom: geom}
	if err := c.addLayout(l); err != nil {
		return nil, err
	}
	c.layoutOf[key] = l
	return l, nil
}

func (c *conversion) addLayout(l *layout) error {
	n := 1
	for _, m := range c.masters {
		n += len(m.layouts)
	}
	var err error
	if l.part, err = c.add("/ppt/slideLayouts/slideLayout"+itoa(n)+".xml", ctLayout, nil); err != nil {
		return err
	}
	if _, err := c.relate(l.part, relMaster, l.master.part); err != nil {
		return err
	}
	l.master.layouts = append(l.master.layouts, l)
	return nil
}

// layoutKinds names the layouts by the hint of the SlideAtom (2.13.25).
var layoutKinds = map[uint32][2]string{0x00: {"title", "Title Slide"}, 0x01: {"obj", "Title and Content"},
	0x02: {"title", "Title Slide"}, 0x07: {"titleOnly", "Title Only"}, 0x08: {"twoObj", "Two Content"}, 0x10: {"blank", "Blank"}}

func (c *conversion) writeLayout(l *layout) error {
	p := newPage(pageTitleLayout, l.part, l.master)
	p.footers = l.master.footers
	p.shown = "‹#›"
	var b strings.Builder
	name, ok := layoutKinds[l.geom]
	if !ok {
		name = [2]string{"cust", "Custom Layout"}
	}
	attrs := ` type="` + name[0] + `" preserve="1"`
	b.WriteString(`<p:cSld name="` + name[1] + `">`)
	declared := map[[2]string]bool{}
	missing := func() error {
		for _, ph := range l.placeholders {
			key := [2]string{ph.kind, itoa(ph.idx)}
			if declared[key] {
				continue
			}
			declared[key] = true
			id := p.newID()
			b.WriteString(`<p:sp><p:nvSpPr><p:cNvPr id="` + itoa(id) + `" name="Placeholder ` + itoa(id) +
				`"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr>` + ph.xml() + `</p:nvPr></p:nvSpPr><p:spPr/></p:sp>`)
		}
		return nil
	}
	if l.title == nil {
		b.WriteString(groupStart)
		_ = missing()
		b.WriteString("</p:spTree>")
	} else {
		atom := child(l.title, rtSlideAtom)
		flags := flagsOf(atom, 20)
		if s, ok := readScheme(l.title); ok && flags&followScheme == 0 && s != l.master.scheme {
			if err := c.override(l.part, "layout", s); err != nil {
				return err
			}
		}
		if flags&followBackground == 0 {
			if err := c.backgroundXML(&b, p, l.title); err != nil {
				return err
			}
		}
		if flags&followObjects == 0 {
			attrs += ` showMasterSp="0"`
		}
		// The placeholders the title master draws need no declaration.
		shapes, _, _ := c.drawing(l.title)
		for i := range shapes {
			if d := clientData(p, &shapes[i]); d.placeholder != nil {
				for _, ph := range l.placeholders {
					if ph.kind == d.placeholder.kind {
						declared[[2]string{ph.kind, itoa(ph.idx)}] = ph.idx == d.placeholder.idx
					}
				}
			}
		}
		if err := c.shapeTree(&b, p, l.title, missing); err != nil {
			return err
		}
	}
	b.WriteString("</p:cSld>" + inheritColors)
	return c.set(l.part, pml("sldLayout", attrs, b.String()))
}

// override gives a part a colour scheme of its own.
func (c *conversion) override(part *opc.Part, kind string, s scheme) error {
	c.fields++
	t, err := c.add("/ppt/theme/themeOverride"+itoa(c.fields)+".xml", ctThemeOverride, []byte(themeOverrideXML(s)))
	if err != nil {
		return err
	}
	_, err = c.relate(part, relThemeOverride, t)
	return err
}

func (c *conversion) theme(part *opc.Part, number int, s scheme, major, minor string) error {
	t, err := c.add("/ppt/theme/theme"+itoa(number)+".xml", ctTheme, []byte(themeXML("Theme "+itoa(number), s, major, minor)))
	if err != nil {
		return err
	}
	_, err = c.relate(part, relTheme, t)
	return err
}

func (c *conversion) writeMasters(main *opc.Part) error {
	for i, m := range c.masters {
		// A master has at least one layout.
		if len(m.layouts) == 0 {
			if err := c.addLayout(&layout{master: m, geom: 0x10}); err != nil {
				return err
			}
		}
		for _, l := range m.layouts {
			if err := c.writeLayout(l); err != nil {
				return err
			}
		}
		if err := c.theme(m.part, i+1, m.scheme, c.fontOf(m, txTitle), c.fontOf(m, txBody)); err != nil {
			return err
		}
		p := newPage(pageMaster, m.part, m)
		p.footers, p.shown = m.footers, "‹#›"
		var b strings.Builder
		b.WriteString("<p:cSld>")
		before := b.Len()
		if err := c.backgroundXML(&b, p, m.data); err != nil {
			return err
		}
		if b.Len() == before {
			b.WriteString(`<p:bg><p:bgRef idx="1001"><a:schemeClr val="bg1"/></p:bgRef></p:bg>`)
		}
		if err := c.shapeTree(&b, p, m.data, nil); err != nil {
			return err
		}
		b.WriteString("</p:cSld>" + colorMapXML + "<p:sldLayoutIdLst>")
		id := int64(1 << 31)
		for _, x := range c.masters[:i] {
			id += int64(len(x.layouts)) + 1
		}
		for _, l := range m.layouts {
			id++
			rid, err := c.relate(m.part, relLayout, l.part)
			if err != nil {
				return err
			}
			b.WriteString(`<p:sldLayoutId id="` + strconv.FormatInt(id, 10) + `" r:id="` + rid + `"/>`)
		}
		b.WriteString("</p:sldLayoutIdLst>")
		if m.footers.present {
			b.WriteString(m.footers.xml())
		}
		b.WriteString("<p:txStyles><p:titleStyle>" + c.listLevels(m, txTitle, false) + "</p:titleStyle><p:bodyStyle>" +
			c.listLevels(m, txBody, false) + "</p:bodyStyle><p:otherStyle>" + c.listLevels(m, txOther, false) +
			"</p:otherStyle></p:txStyles>")
		if err := c.set(m.part, pml("sldMaster", "", b.String())); err != nil {
			return err
		}
		if _, err := c.relate(main, relMaster, m.part); err != nil {
			return err
		}
	}
	return nil
}

// otherMaster reads the notes or handout master.
func (c *conversion) otherMaster(ref uint32, typ int, footers headerFooter) *master {
	r, ok := c.f.object(ref, typ)
	if ref == 0 || !ok {
		return nil
	}
	m := &master{data: r.Data, styles: map[int]*textStyle{}, scheme: defaultScheme, footers: footers}
	if s, ok := readScheme(r.Data); ok {
		m.scheme = s
	}
	masterStyles(r.Data, m.styles)
	return m
}

// notesMaster writes the notes master. Notes need one, so one is made when the
// file has notes and no master for them.
func (c *conversion) notesMaster(main *opc.Part) (*master, error) {
	m := c.otherMaster(c.f.notesMaster, rtNotes, c.notesFooters)
	if m == nil {
		if len(c.f.notes) == 0 {
			return nil, nil
		}
		m = &master{styles: map[int]*textStyle{}, scheme: defaultScheme}
	}
	var err error
	if m.part, err = c.add("/ppt/notesMasters/notesMaster1.xml", ctNotesMaster, nil); err != nil {
		return nil, err
	}
	if err := c.theme(m.part, len(c.masters)+1, m.scheme, c.fontOf(m, txNotes), c.fontOf(m, txNotes)); err != nil {
		return nil, err
	}
	p := newPage(pageNotesMaster, m.part, m)
	p.footers, p.shown = m.footers, "‹#›"
	var b strings.Builder
	b.WriteString("<p:cSld>")
	if err := c.backgroundXML(&b, p, m.data); err != nil {
		return nil, err
	}
	err = c.shapeTree(&b, p, m.data, func() error {
		if m.data != nil {
			return nil
		}
		b.WriteString(`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Slide Image"/><p:cNvSpPr/><p:nvPr><p:ph type="sldImg"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>` +
			`<p:sp><p:nvSpPr><p:cNvPr id="3" name="Notes"/><p:cNvSpPr/><p:nvPr><p:ph type="body" idx="1"/></p:nvPr></p:nvSpPr><p:spPr/></p:sp>`)
		return nil
	})
	if err != nil {
		return nil, err
	}
	b.WriteString("</p:cSld>" + colorMapXML)
	if m.footers.present {
		b.WriteString(m.footers.xml())
	}
	b.WriteString("<p:notesStyle>" + c.listLevels(m, txNotes, false) + "</p:notesStyle>")
	if err := c.set(m.part, pml("notesMaster", "", b.String())); err != nil {
		return nil, err
	}
	_, err = c.relate(main, relNotesMaster, m.part)
	return m, err
}

func (c *conversion) handoutMaster(main *opc.Part) (*master, error) {
	m := c.otherMaster(c.f.handoutRef, rtHandout, c.notesFooters)
	if m == nil {
		return nil, nil
	}
	var err error
	if m.part, err = c.add("/ppt/handoutMasters/handoutMaster1.xml", ctHandoutMaster, nil); err != nil {
		return nil, err
	}
	if err := c.theme(m.part, len(c.masters)+2, m.scheme, c.fontOf(m, txOther), c.fontOf(m, txOther)); err != nil {
		return nil, err
	}
	p := newPage(pageHandout, m.part, m)
	p.footers, p.shown = m.footers, "‹#›"
	var b strings.Builder
	b.WriteString("<p:cSld>")
	if err := c.backgroundXML(&b, p, m.data); err != nil {
		return nil, err
	}
	if err := c.shapeTree(&b, p, m.data, nil); err != nil {
		return nil, err
	}
	b.WriteString("</p:cSld>" + colorMapXML)
	if err := c.set(m.part, pml("handoutMaster", "", b.String())); err != nil {
		return nil, err
	}
	_, err = c.relate(main, relHandoutMaster, m.part)
	return m, err
}

// outlineOf returns the texts of a slide that stand in the slide list.
func (c *conversion) outlineOf(i int) []*textBlock { return textBlocks(c.f.slides[i].outline) }

func (c *conversion) slide(main *opc.Part, i int, notes *master, comments *commentAuthors) error {
	e := c.f.slides[i]
	r, ok := c.f.object(e.persistID, rtSlide)
	if !ok {
		return nil
	}
	data := r.Data
	atom := child(data, rtSlideAtom)
	geom := uint32(0x10)
	if len(atom) >= 4 {
		geom = le.Uint32(atom)
	}
	l, err := c.layoutFor(e.MasterID, geom)
	if err != nil {
		return err
	}
	part := c.slideParts[e.SlideID]
	if _, err := c.relate(part, relLayout, l.part); err != nil {
		return err
	}
	p := newPage(pageSlide, part, l.master)
	p.outline, p.outline9 = c.outlineOf(i), c.outline9[e.SlideID]
	p.shown = itoa(c.f.firstSlide + i)
	p.footers = c.slideFooters
	own := child(data, rtHeadersFooters)
	if own != nil {
		p.footers = readHeaderFooter(own)
	}

	flags := flagsOf(atom, 20)
	// The scheme in effect: the slide's, the title master's or the master's.
	inherited := l.master.scheme
	if l.title != nil {
		if s, ok := readScheme(l.title); ok && flagsOf(child(l.title, rtSlideAtom), 20)&followScheme == 0 {
			inherited = s
		}
	}
	if s, ok := readScheme(data); ok && flags&followScheme == 0 && s != inherited {
		if err := c.override(part, "slide", s); err != nil {
			return err
		}
	}

	var b strings.Builder
	// The markup of a slide is a few times its records.
	b.Grow(min(4*len(data)+1024, 1<<20))
	b.WriteString("<p:cSld")
	if name := cstringAt(data, 3); name != "" {
		b.WriteString(` name="` + esc(name) + `"`)
	}
	b.WriteByte('>')
	if flags&followBackground == 0 {
		if err := c.backgroundXML(&b, p, data); err != nil {
			return err
		}
	}
	if err := c.shapeTree(&b, p, data, func() error { return c.footerShapes(&b, p, geom) }); err != nil {
		return err
	}
	b.WriteString("</p:cSld>" + inheritColors)

	attrs := ""
	if flags&followObjects == 0 {
		attrs = ` showMasterSp="0"`
	}
	if show := child(data, rtSlideShow); len(show) >= 12 {
		x, hidden := c.transitionXML(show)
		if hidden {
			attrs += ` show="0"`
		}
		b.WriteString(x)
	}
	c.animations(data)
	if err := c.set(part, pml("sld", attrs, b.String())); err != nil {
		return err
	}
	l.placeholders = append(l.placeholders, p.placeholders...)
	if _, err := c.relate(main, relSlide, part); err != nil {
		return err
	}
	if err := c.comments(part, i, data, comments); err != nil {
		return err
	}
	return c.notes(e, part, notes)
}

func cstringAt(b []byte, inst int) string {
	d, _ := instance(b, rtCString, inst)
	return utf16String(d)
}

func (c *conversion) notes(e SlideEntry, slide *opc.Part, m *master) error {
	if e.NotesID == 0 || m == nil {
		return nil
	}
	i := slices.IndexFunc(c.f.notes, func(n NotesEntry) bool { return n.NotesID == e.NotesID })
	if i < 0 {
		c.defect("ppt.missing-notes", "a slide names notes that are not there")
		return nil
	}
	r, ok := c.f.object(c.f.notes[i].persistID, rtNotes)
	if !ok {
		return nil
	}
	name := strings.TrimPrefix(slide.Name(), "/ppt/slides/slide")
	part := c.pkg.Part("/ppt/notesSlides/notesSlide" + name)
	if part != nil {
		return nil
	}
	part, err := c.add("/ppt/notesSlides/notesSlide"+name, ctNotes, nil)
	if err != nil {
		return err
	}
	if _, err := c.relate(part, relNotesMaster, m.part); err != nil {
		return err
	}
	if _, err := c.relate(part, relSlide, slide); err != nil {
		return err
	}
	if _, err := c.relate(slide, relNotes, part); err != nil {
		return err
	}
	p := newPage(pageNotes, part, m)
	p.footers = c.notesFooters
	p.shown = itoa(c.f.firstSlide + int(i))
	atom := child(r.Data, rtNotesAtom)
	flags := flagsOf(atom, 4)
	if s, ok := readScheme(r.Data); ok && flags&followScheme == 0 && s != m.scheme {
		if err := c.override(part, "notes", s); err != nil {
			return err
		}
	}
	var b strings.Builder
	b.WriteString("<p:cSld>")
	if flags&followBackground == 0 {
		if err := c.backgroundXML(&b, p, r.Data); err != nil {
			return err
		}
	}
	if err := c.shapeTree(&b, p, r.Data, nil); err != nil {
		return err
	}
	b.WriteString("</p:cSld>" + inheritColors)
	return c.set(part, pml("notes", "", b.String()))
}

// footerShapes adds the placeholders for the date, footer and slide number that
// PowerPoint shows from the header and footer settings (2.4.15), which have no
// shapes on the slide.
func (c *conversion) footerShapes(b *strings.Builder, p *page, geom uint32) error {
	f := p.footers
	if !f.present || geom == 0 && c.omitsOnTitle() {
		return nil
	}
	for _, x := range []struct {
		flag uint16
		id   int
		ph   placeholder
		name string
		meta metaChar
	}{
		{hfDate, ptMasterDate, placeholder{kind: "dt", idx: 10, size: 1}, "Date", metaChar{kind: rtGenericDateMC}},
		{hfFooter, ptMasterFooter, placeholder{kind: "ftr", idx: 11, size: 2}, "Footer", metaChar{kind: rtFooterMC}},
		{hfNumber, ptMasterNumber, placeholder{kind: "sldNum", idx: 12, size: 2}, "Slide Number", metaChar{kind: rtSlideNumberMC}},
	} {
		if f.flags&x.flag == 0 || p.used[x.ph.idx] || !masterHas(p.master, x.id, c.f.lim) {
			continue
		}
		p.used[x.ph.idx] = true
		p.placeholders = append(p.placeholders, x.ph)
		id := p.newID()
		b.WriteString(`<p:sp><p:nvSpPr><p:cNvPr id="` + itoa(id) + `" name="` + x.name + " " + itoa(id) +
			`"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr><p:nvPr>` + x.ph.xml() + `</p:nvPr></p:nvSpPr><p:spPr/><p:txBody><a:bodyPr/><a:lstStyle/><a:p>`)
		c.metaXML(b, p, x.meta, "")
		b.WriteString("</a:p></p:txBody></p:sp>")
	}
	return nil
}

// omitsOnTitle is DocumentAtom.fOmitTitlePlace (2.4.2).
func (c *conversion) omitsOnTitle() bool {
	atom := child(c.f.document, rtDocumentAtom)
	return len(atom) > 37 && atom[37] != 0
}

func masterHas(m *master, id int, lim diag.Limits) bool {
	if m.shown == nil {
		m.shown = map[int]bool{}
		dg := child(child(m.data, rtDrawing), officeart.DgContainer)
		for _, s := range officeart.Shapes(dg, lim) {
			if d := child(child(s.Data, officeart.ClientData), rtPlaceholder); len(d) >= 5 {
				m.shown[int(d[4])] = true
			}
		}
	}
	return m.shown[id]
}

func (c *conversion) writeMain(main *opc.Part, notes, handout *master) error {
	rels, err := main.Relationships()
	if err != nil {
		return err
	}
	// The identifiers of the relationships of a type by their part, read again
	// when one is not among them.
	known := map[string]map[*opc.Part]string{}
	rid := func(typ string, part *opc.Part) string {
		if id, ok := known[typ][part]; ok {
			return id
		}
		ids := map[*opc.Part]string{}
		for r := range rels.ByType(typ) {
			if p := rels.Part(r); ids[p] == "" {
				ids[p] = r.ID
			}
		}
		known[typ] = ids
		return ids[part]
	}
	var b strings.Builder
	b.WriteString("<p:sldMasterIdLst>")
	id := int64(1 << 31)
	for _, m := range c.masters {
		b.WriteString(`<p:sldMasterId id="` + strconv.FormatInt(id, 10) + `" r:id="` + rid(relMaster, m.part) + `"/>`)
		id += int64(len(m.layouts)) + 1
	}
	b.WriteString("</p:sldMasterIdLst>")
	if notes != nil {
		b.WriteString(`<p:notesMasterIdLst><p:notesMasterId r:id="` + rid(relNotesMaster, notes.part) + `"/></p:notesMasterIdLst>`)
	}
	if handout != nil {
		b.WriteString(`<p:handoutMasterIdLst><p:handoutMasterId r:id="` + rid(relHandoutMaster, handout.part) + `"/></p:handoutMasterIdLst>`)
	}
	slideRel := map[uint32]string{}
	if len(c.f.slides) > 0 {
		b.WriteString("<p:sldIdLst>")
		used := map[uint32]bool{}
		next := uint32(256)
		for _, s := range c.f.slides {
			// The file's identifiers are kept where PowerPoint takes them.
			n := s.SlideID
			if n < 256 || n >= 1<<31 || used[n] {
				for used[next] {
					next++
				}
				n = next
			}
			used[n] = true
			slideRel[s.SlideID] = rid(relSlide, c.slideParts[s.SlideID])
			b.WriteString(`<p:sldId id="` + strconv.FormatUint(uint64(n), 10) + `" r:id="` + slideRel[s.SlideID] + `"/>`)
		}
		b.WriteString("</p:sldIdLst>")
	}
	side := func(v int32) string { return itoa(emu(max(min(int(v), 32256), 576))) }
	notesSide := func(v int32) string { return itoa(emu(max(min(int(v), 32256), 0))) }
	b.WriteString(`<p:sldSz cx="` + side(c.f.slideSize.CX) + `" cy="` + side(c.f.slideSize.CY) + `"/><p:notesSz cx="` +
		notesSide(c.f.notesSize.CX) + `" cy="` + notesSide(c.f.notesSize.CY) + `"/>`)
	c.customShows(&b, slideRel)
	none := &master{styles: map[int]*textStyle{}}
	b.WriteString("<p:defaultTextStyle>" + c.listLevels(none, txOther, false) + "</p:defaultTextStyle>")
	attrs := ""
	if c.f.firstSlide != 1 {
		attrs = ` firstSlideNum="` + itoa(c.f.firstSlide) + `"`
	}
	return c.set(main, pml("presentation", attrs, b.String()))
}

// namedShows returns the NamedShows container (2.6.2).
func (c *conversion) namedShows() []byte {
	if d := child(c.f.document, rtNamedShows); d != nil {
		return d
	}
	return child(child(c.f.document, rtList), rtNamedShows)
}

func (c *conversion) customShows(b *strings.Builder, slideRel map[uint32]string) {
	var out strings.Builder
	id := 0
	for r := range officeart.Records(c.namedShows()) {
		if r.Type != rtNamedShow {
			continue
		}
		name := cstringAt(r.Data, 0)
		out.WriteString(`<p:custShow name="` + esc(name) + `" id="` + itoa(id) + `"><p:sldLst>`)
		ids := child(r.Data, rtNamedSlides)
		for i := 0; i+4 <= len(ids) && i < 4*len(c.f.slides)+4000; i += 4 {
			if x := slideRel[le.Uint32(ids[i:])]; x != "" {
				out.WriteString(`<p:sld r:id="` + x + `"/>`)
			}
		}
		out.WriteString("</p:sldLst></p:custShow>")
		id++
	}
	if id > 0 {
		b.WriteString("<p:custShowLst>" + out.String() + "</p:custShowLst>")
	}
}
