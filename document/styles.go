package document

import (
	"iter"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// cache holds what is derived from the parts, until any of them is edited.
type cache struct {
	gen uint64

	styles    memo[struct{}, *styleSheet]
	numbering memo[struct{}, *numberingSheet]
	theme     memo[struct{}, *theme]
	chains    memo[*styleDef, *chain]
	paras     memo[markup.Node, *ParagraphFormat]
	runs      memo[markup.Node, *RunFormat]
	// formats holds one copy of each run format, which most runs share.
	formats memo[RunFormat, *RunFormat]
	// shapes holds the first paragraph format of each shape, which those equal
	// to it share.
	shapes  memo[paraShape, *ParagraphFormat]
	tables  memo[markup.Node, *tableInfo]
	labels  memo[struct{}, map[markup.Node]Label]
	noteIDs memo[string, map[int]bool]
	order   memo[*markup.Document, map[markup.Node]int]
	// What would otherwise be read from the start for every section, or for
	// every mark of a long paragraph.
	blocks    memo[struct{}, [][]markup.Node]
	inherited memo[headerKey, []*Story]
	offsets   memo[markup.Node, map[markup.Node]int]
	flats     memo[markup.Node, *flat]
}

type memo[K comparable, V any] struct {
	mu sync.RWMutex
	m  map[K]V
}

// get returns the value of key, building it once it is missing. Two readers may
// build the same value at once; the first stored wins.
func (m *memo[K, V]) get(key K, build func() V) V {
	m.mu.RLock()
	v, ok := m.m[key]
	m.mu.RUnlock()
	if ok {
		return v
	}
	v = build()
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.m[key]; ok {
		return old
	}
	if m.m == nil {
		m.m = map[K]V{}
	}
	m.m[key] = v
	return v
}

// current returns the cache for the document as it now is.
func (d *Document) current() *cache {
	d.mu.Lock()
	defer d.mu.Unlock()
	if g := d.generation(); d.cache == nil || d.cache.gen != g {
		d.cache = &cache{gen: g}
	}
	return d.cache
}

// StyleType is the kind of a style.
type StyleType uint8

// The style types.
const (
	ParagraphStyle StyleType = iota + 1
	CharacterStyle
	TableStyle
	NumberingStyle
)

var styleTypeNames = [...]string{"", "paragraph", "character", "table", "numbering"}

// String returns the w:type value of the style type.
func (t StyleType) String() string {
	if int(t) < len(styleTypeNames) {
		return styleTypeNames[t]
	}
	return ""
}

// styleDef is a w:style as parsed.
type styleDef struct {
	id, name, basedOn, next, link string
	typ                           StyleType
	isDefault                     bool
	node                          markup.Node
	para                          ParagraphProperties
	run                           RunProperties
}

type styleSheet struct {
	root       markup.Node
	list       []*styleDef
	byID       map[string]*styleDef
	defaults   [5]*styleDef
	docPara    ParagraphProperties
	docRun     RunProperties
	hasDocPara bool
}

func (d *Document) sheet() *styleSheet {
	c := d.current()
	return c.styles.get(struct{}{}, d.loadStyles)
}

func (d *Document) loadStyles() *styleSheet {
	s := &styleSheet{byID: map[string]*styleDef{}}
	s.root = d.secondary("styles", "styles")
	for n := range kids(s.root) {
		switch wName(n) {
		case "docDefaults":
			if p := child(n, "pPrDefault"); !p.IsZero() {
				s.hasDocPara = true
				s.docPara = parseParagraphProperties(child(p, "pPr"))
			}
			s.docRun = parseRunProperties(child(child(n, "rPrDefault"), "rPr"))
		case "style":
			def := &styleDef{node: n, id: attrS(n, "styleId")}
			t := attrS(n, "type")
			if t == "" {
				t = "paragraph"
			}
			i := slices.Index(styleTypeNames[1:], t)
			if i < 0 {
				continue
			}
			def.typ = StyleType(i + 1)
			v, ok := attr(n, "default")
			def.isDefault = ok && onOff(v)
			def.name, _ = childVal(n, "name")
			def.basedOn, _ = childVal(n, "basedOn")
			def.next, _ = childVal(n, "next")
			def.link, _ = childVal(n, "link")
			def.para = parseParagraphProperties(child(n, "pPr"))
			def.run = parseRunProperties(child(n, "rPr"))
			if def.id == "" || s.byID[def.id] != nil {
				d.report("docx.style-duplicate", diag.Repaired, d.related("styles"), n, "a style without an id of its own: "+def.name)
				continue
			}
			s.byID[def.id] = def
			s.list = append(s.list, def)
			if def.isDefault {
				// The last default of a type wins (ECMA-376 Part 1, 17.7.4.17).
				s.defaults[def.typ] = def
			}
		}
	}
	return s
}

// styleRef resolves a reference to a style of the given type; an empty id means
// the default style. A reference of one type to the other half of a linked pair
// of styles means that half's partner.
func (d *Document) styleRef(id string, typ StyleType) *styleDef {
	s := d.sheet()
	if id == "" {
		return s.defaults[typ]
	}
	def := s.byID[id]
	if def != nil && def.typ != typ && def.link != "" {
		if other := s.byID[def.link]; other != nil && other.typ == typ {
			def = other
		}
	}
	if def == nil || def.typ != typ {
		d.once("docx.style-missing", id, "a reference to a missing "+typ.String()+" style "+id)
		return s.defaults[typ]
	}
	return def
}

// chain is a style with everything it is based on applied.
type chain struct {
	para ParagraphProperties
	run  RunProperties
}

var noStyle chain

func (d *Document) chainOf(def *styleDef) *chain {
	if def == nil {
		return &noStyle
	}
	return d.current().chains.get(def, func() *chain {
		c := &chain{}
		for _, s := range slices.Backward(d.lineage(def)) {
			c.para.overlay(&s.para)
			c.run.overlay(&s.run)
		}
		return c
	})
}

// maxStyleDepth is how many styles of a chain of bases take part. Following
// every one of them from every style would take the square of their number.
const maxStyleDepth = 64

// lineage returns the style and those it is based on, nearest first. A missing
// base, a cycle and a chain longer than maxStyleDepth are defects that end it.
func (d *Document) lineage(def *styleDef) []*styleDef {
	s := d.sheet()
	out := []*styleDef{def}
	seen := map[*styleDef]bool{def: true}
	for def.basedOn != "" {
		base := s.byID[def.basedOn]
		if base == nil || base.typ != def.typ {
			d.once("docx.style-base-missing", def.id, "the style "+def.id+" is based on a missing style")
			break
		}
		if seen[base] {
			d.once("docx.style-cycle", def.id, "the style "+def.id+" is based on itself")
			break
		}
		if len(out) == maxStyleDepth {
			d.once("docx.style-too-deep", def.id, "styles are based on each other more than "+itoa(maxStyleDepth)+" deep")
			break
		}
		seen[base] = true
		out = append(out, base)
		def = base
	}
	return out
}

// Style is a view of one style definition.
type Style struct {
	d    *Document
	node markup.Node
	// ID is what paragraphs, runs and tables refer to; Name is what
	// applications show (built-in names are stored in lower case, such as
	// "heading 1").
	ID, Name string
	Type     StyleType
	// BasedOn, Next and Link are style ids, "" for none.
	BasedOn, Next, Link string
	// Default marks the style used where none is named.
	Default bool
}

func (d *Document) view(s *styleDef) Style {
	return Style{d: d, node: s.node, ID: s.id, Name: s.name, Type: s.typ, BasedOn: s.basedOn, Next: s.next, Link: s.link, Default: s.isDefault}
}

// Node returns the w:style element.
func (s Style) Node() markup.Node { return s.node }

// ParagraphProperties returns the paragraph formatting the style itself states.
func (s Style) ParagraphProperties() ParagraphProperties {
	return parseParagraphProperties(child(s.node, "pPr"))
}

// RunProperties returns the run formatting the style itself states.
func (s Style) RunProperties() RunProperties { return parseRunProperties(child(s.node, "rPr")) }

// SetParagraphProperties applies every property that is set to the style.
func (s Style) SetParagraphProperties(p ParagraphProperties) error {
	pPr, err := ensure(s.node, stylesOrder, "pPr")
	if err != nil {
		return err
	}
	return writeParagraphProperties(pPr, p)
}

// SetRunProperties applies every property that is set to the style.
func (s Style) SetRunProperties(p RunProperties) error {
	rPr, err := ensure(s.node, stylesOrder, "rPr")
	if err != nil {
		return err
	}
	return writeRunProperties(rPr, p)
}

// Styles is the style sheet of a document.
type Styles struct{ d *Document }

// Styles returns the style sheet. A document without one has no styles.
func (d *Document) Styles() Styles { return Styles{d} }

// All iterates over the styles in the order they are defined.
func (s Styles) All() iter.Seq[Style] {
	return func(yield func(Style) bool) {
		for _, def := range s.d.sheet().list {
			if !yield(s.d.view(def)) {
				return
			}
		}
	}
}

// ByID returns the style with the id.
func (s Styles) ByID(id string) (Style, bool) {
	if def := s.d.sheet().byID[id]; def != nil {
		return s.d.view(def), true
	}
	return Style{}, false
}

// Lookup returns the style of the type with the given id or, failing that, the
// given name, ignoring case.
func (s Styles) Lookup(idOrName string, typ StyleType) (Style, bool) {
	return s.find(idOrName, typ)
}

func (s Styles) find(idOrName string, typ StyleType) (Style, bool) {
	sheet := s.d.sheet()
	if def := sheet.byID[idOrName]; def != nil && def.typ == typ {
		return s.d.view(def), true
	}
	for _, def := range sheet.list {
		if def.typ == typ && strings.EqualFold(def.name, idOrName) {
			return s.d.view(def), true
		}
	}
	return Style{}, false
}

// Default returns the style used where none of the type is named.
func (s Styles) Default(typ StyleType) (Style, bool) {
	if typ >= ParagraphStyle && typ <= NumberingStyle {
		if def := s.d.sheet().defaults[typ]; def != nil {
			return s.d.view(def), true
		}
	}
	return Style{}, false
}

// Defaults returns the document defaults, which lie under every style.
func (s Styles) Defaults() (ParagraphProperties, RunProperties) {
	sheet := s.d.sheet()
	return sheet.docPara, sheet.docRun
}

// SetDefaults applies every property that is set to the document defaults.
func (s Styles) SetDefaults(p ParagraphProperties, r RunProperties) error {
	root, err := s.d.ensurePart("styles", "")
	if err != nil {
		return err
	}
	dd, err := ensureFirst(root, "docDefaults")
	if err != nil {
		return err
	}
	o := order("rPrDefault pPrDefault")
	rd, err := ensure(dd, o, "rPrDefault")
	if err != nil {
		return err
	}
	rPr, err := ensureFirst(rd, "rPr")
	if err != nil {
		return err
	}
	if err := writeRunProperties(rPr, r); err != nil {
		return err
	}
	pd, err := ensure(dd, o, "pPrDefault")
	if err != nil {
		return err
	}
	pPr, err := ensureFirst(pd, "pPr")
	if err != nil {
		return err
	}
	return writeParagraphProperties(pPr, p)
}

// StyleDefinition describes a style to add.
type StyleDefinition struct {
	ID, Name            string
	Type                StyleType
	BasedOn, Next, Link string
	Paragraph           ParagraphProperties
	Run                 RunProperties
}

// Add defines a new style, creating the styles part if the document has none.
// An empty Name is the ID. It fails with [diag.ErrInvalid] if the ID is in use
// or empty.
func (s Styles) Add(def StyleDefinition) (Style, error) {
	if def.ID == "" || def.Type < ParagraphStyle || def.Type > NumberingStyle {
		return Style{}, invalid("docx.style", "a style needs an id and a type")
	}
	if _, ok := s.ByID(def.ID); ok {
		return Style{}, invalid("docx.style-exists", "the style "+def.ID+" exists")
	}
	if def.Name == "" {
		def.Name = def.ID
	}
	root, err := s.d.ensurePart("styles", "")
	if err != nil {
		return Style{}, err
	}
	t := writer(root)
	inner := t.el("name", "", "val", def.Name)
	for _, x := range []struct{ name, v string }{{"basedOn", def.BasedOn}, {"next", def.Next}, {"link", def.Link}} {
		if x.v != "" {
			inner += t.el(x.name, "", "val", x.v)
		}
	}
	inner += t.el("qFormat", "")
	n, err := root.AppendXML(t.el("style", inner, "type", def.Type.String(), "styleId", def.ID))
	if err != nil {
		return Style{}, err
	}
	st := Style{d: s.d, node: n, ID: def.ID, Name: def.Name, Type: def.Type, BasedOn: def.BasedOn, Next: def.Next, Link: def.Link}
	if err := st.SetParagraphProperties(def.Paragraph); err != nil {
		return st, err
	}
	if err := dropEmpty(child(n, "pPr")); err != nil {
		return st, err
	}
	if err := st.SetRunProperties(def.Run); err != nil {
		return st, err
	}
	if err := dropEmpty(child(n, "rPr")); err != nil {
		return st, err
	}
	return st, nil
}
