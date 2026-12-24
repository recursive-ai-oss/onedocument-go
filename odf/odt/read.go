package odt

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
)

// The bounds that keep a small file from describing an enormous document. A
// repeat count is not an allocation until it is checked against them.
const (
	maxTableCells = 1 << 20
	maxColumns    = 16384
	maxSpaces     = 1 << 20
)

// reader turns one OpenDocument package into the parts of a WordprocessingML
// package.
type reader struct {
	p      *odf.Package
	stop   *stop.Check
	styles *odf.StyleSet
	lim    diag.Limits
	loss   diag.LossReport
	log    *diag.Log
	faces  map[string]string
	ids    map[markup.Node]string // style ids of the named styles
	// What a style name stands for and what follows from it, worked out once
	// however many paragraphs name it.
	resolved        map[styleRef]resolved
	paragraphStyles map[styleRef]*paragraphStyle
	free            []*buffers // of paragraphs that are written
	taken           map[string]bool
	suffix          map[string]int
	reported        map[string]bool
	named           strings.Builder // w:style elements
	lists           lists
	changes         map[string]*change

	footnotes, endnotes, comments []string
	noteParts                     map[string]*part
	media                         []media
	mediaByName                   map[string]int
	charts                        []*odfchart.Chart
	ends                          map[string]bool // comments that have a range end

	// keepsLastSpace is set for a producer that means a trailing space.
	keepsLastSpace        bool
	nextID, cells, spaces int
	written               int64
}

type change struct {
	kind, author, date string
	content            []markup.Node
}

// part is one XML part being written, with the relationships it needs.
type part struct {
	rels []relation
	// master reports content of styles.xml, whose automatic styles are its own.
	master bool
}

type relation struct {
	id, kind, target string
	external         bool
}

func (p *part) relate(kind, target string, external bool) string {
	for _, r := range p.rels {
		if r.kind == kind && r.target == target && r.external == external {
			return r.id
		}
	}
	id := "rId" + strconv.Itoa(100+len(p.rels))
	p.rels = append(p.rels, relation{id, kind, target, external})
	return id
}

func (r *reader) id() string {
	r.nextID++
	return strconv.Itoa(r.nextID)
}

func (r *reader) lose(code, message string) {
	r.loss.Add("odt."+code, diag.Omitted, diag.Location{}, message)
}

func (r *reader) approximate(code, message string) {
	r.loss.Add("odt."+code, diag.Approximated, diag.Location{}, message)
}

func (r *reader) defect(code, message string) {
	// Once, however often the content asks for what is wrong.
	if r.reported[code+message] {
		return
	}
	r.reported[code+message] = true
	r.log.Add(diag.Defect{Code: "odt." + code, Severity: diag.Repaired, Message: message, Location: diag.Location{Part: odf.ContentPart}})
}

// grow counts the XML produced, which repeats and reuse can make far larger
// than the input.
func (r *reader) grow(n int) error {
	if r.written += int64(n); r.written > r.lim.MaxPartSize {
		return limits.Exceeded("MaxPartSize", r.lim.MaxPartSize, diag.Location{})
	}
	return nil
}

func convert(p *odf.Package, c config) (*document.Document, *diag.LossReport, error) {
	template := false
	switch p.MediaType() {
	case odf.MediaText:
	case odf.MediaTextTemplate:
		template = true
	default:
		return nil, nil, diag.NewError(diag.ErrFormat, "odt.not-text", diag.Location{},
			"the file is not an OpenDocument text document: it is "+p.MediaType())
	}
	body, err := p.Body()
	if err != nil {
		return nil, nil, err
	}
	if !body.Is(odf.NSOffice, "text") {
		return nil, nil, diag.NewError(diag.ErrFormat, "odt.not-text", diag.Location{Part: odf.ContentPart}, "the body is not office:text")
	}
	styles, err := p.Styles()
	if err != nil {
		return nil, nil, err
	}
	r := &reader{
		p: p, stop: c.stop, styles: styles, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects),
		faces: map[string]string{}, ids: map[markup.Node]string{}, taken: map[string]bool{}, suffix: map[string]int{}, reported: map[string]bool{},
		changes: map[string]*change{}, noteParts: map[string]*part{}, mediaByName: map[string]int{}, ends: map[string]bool{},
	}
	meta, err := p.Metadata()
	if err != nil {
		return nil, nil, err
	}
	// Reported here: the document takes its defects when it is assembled.
	for _, date := range []string{meta.Created, meta.Modified} {
		if _, ok := parseDate(date); date != "" && !ok {
			r.defect("bad-date", "a date of the metadata is not a dateTime")
		}
	}
	for _, producer := range []string{"LibreOffice", "OpenOffice", "Collabora"} {
		r.keepsLastSpace = r.keepsLastSpace || strings.HasPrefix(meta.Generator, producer)
	}
	decls, err := p.Elements("font-face-decls")
	if err != nil {
		return nil, nil, err
	}
	for _, d := range decls {
		for f := range d.Elements() {
			name, _ := f.Attr(odf.NSStyle, "name")
			family, _ := f.Attr(odf.NSSVG, "font-family")
			r.faces[name] = strings.Trim(family, `'"`)
		}
	}
	r.lists.init()
	r.readChanges(body)
	for n := range body.Descendants() {
		if n.Is(odf.NSOffice, "annotation-end") {
			name, _ := n.Attr(odf.NSOffice, "name")
			r.ends[name] = true
		}
	}
	r.namedStyles()
	main, headers, settings, err := r.body(body)
	if err != nil {
		return nil, nil, err
	}
	d, err := r.assemble(main, headers, settings, c)
	if err != nil {
		return nil, nil, err
	}
	if template {
		if err := d.SetFormat(format.DOTX); err != nil {
			return nil, nil, err
		}
	}
	if err := r.properties(d); err != nil {
		return nil, nil, err
	}
	d.SetEncryption(p.Protection())
	return d, &r.loss, nil
}

// readChanges collects the regions of text:tracked-changes (Part 3, 5.5).
func (r *reader) readChanges(body markup.Node) {
	for region := range body.Child(odf.NSText, "tracked-changes").Elements() {
		id, ok := region.Attr(odf.NSText, "id")
		if !ok {
			id, _ = region.Attr(odf.NSXML, "id")
		}
		kind := region.FirstElement()
		if kind.IsZero() {
			continue
		}
		c := &change{kind: kind.LocalName()}
		for n := range kind.Elements() {
			if n.Is(odf.NSOffice, "change-info") {
				c.author = n.Child(odf.NSDC, "creator").Text()
				c.date = dateTime(n.Child(odf.NSDC, "date").Text())
			} else {
				c.content = append(c.content, n)
			}
		}
		r.changes[id] = c
	}
}

// parseDate reads a dateTime, which OpenDocument files mostly write without a
// time zone.
func parseDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func dateTime(s string) string {
	t, ok := parseDate(s)
	if !ok {
		return ""
	}
	return t.Format("2006-01-02T15:04:05Z")
}

// attrs returns the author and date attributes of a tracked change.
func (r *reader) stamp(c *change) []string {
	out := []string{"w:id", r.id(), "w:author", c.author}
	if c.date != "" {
		out = append(out, "w:date", c.date)
	}
	return out
}

// chain returns the chain of a style, noting a loop of parents.
func (r *reader) chain(s odf.Style) []odf.Style {
	chain, loop := r.styles.Chain(s)
	if loop {
		r.defect("style-cycle", "the parents of style "+s.Name+" form a loop")
	}
	return chain
}

// styleProps lays the properties of a chain of styles over text and para, the
// furthest ancestor first.
func (r *reader) styleProps(chain []odf.Style, text, para props) []tabStop {
	var tabs []tabStop
	for i := len(chain) - 1; i >= 0; i-- {
		n := chain[i].Node
		if text != nil {
			text.add(n.Child(odf.NSStyle, "text-properties"))
		}
		if para != nil {
			pp := n.Child(odf.NSStyle, "paragraph-properties")
			para.add(pp)
			tabs = readTabs(pp, tabs)
		}
	}
	return tabs
}

var builtInStyles = map[string][2]string{
	"Standard": {"Normal", "Normal"}, "Title": {"Title", "Title"}, "Subtitle": {"Subtitle", "Subtitle"},
	"Header": {"Header", "header"}, "Footer": {"Footer", "footer"}, "Caption": {"Caption", "caption"},
	"Footnote": {"FootnoteText", "footnote text"}, "Endnote": {"EndnoteText", "endnote text"},
	"Internet link": {"Hyperlink", "Hyperlink"}, "Quotations": {"Quote", "Quote"},
}

// styleName gives the id and name a named style has in Word.
func (r *reader) styleName(s odf.Style) (id, name string) {
	name = s.DisplayName
	if name == s.Name {
		name = odf.DecodeName(s.Name)
	}
	if b, ok := builtInStyles[name]; ok {
		id, name = b[0], b[1]
	} else if n, ok := strings.CutPrefix(name, "Heading "); ok && len(n) == 1 && n >= "1" && n <= "9" {
		id, name = "Heading"+n, "heading "+n
	} else {
		id = strings.Map(func(c rune) rune {
			if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-' {
				return c
			}
			return -1
		}, name)
		if id == "" {
			id = "Style"
		}
	}
	// The next suffix of a name is remembered: a file may give many styles the
	// same one.
	for base := id; r.taken[id]; {
		r.suffix[base]++
		id = base + strconv.Itoa(r.suffix[base])
	}
	r.taken[id] = true
	return id, name
}

// namedStyles writes the paragraph and text styles of office:styles.
func (r *reader) namedStyles() {
	var list []odf.Style
	for s := range r.styles.All() {
		if s.Family == "paragraph" || s.Family == "text" {
			list = append(list, s)
		}
	}
	names := make([]string, len(list))
	byName := map[[2]string]string{}
	for i, s := range list {
		id, name := r.styleName(s)
		r.ids[s.Node], names[i] = id, name
		byName[[2]string{s.Family, s.Name}] = id
	}
	hasDefault := false
	for i, s := range list {
		id := r.ids[s.Node]
		// The properties are the style's own; percentages are of the parents'.
		text, para := props{}, props{}
		chain := r.chain(s)
		r.styleProps(chain[1:], text, nil)
		if d, ok := r.styles.Default(s.Family); ok {
			base := props{}
			base.add(d.Child(odf.NSStyle, "text-properties"))
			if text["fo:font-size"] == "" {
				text["fo:font-size"] = base["fo:font-size"]
			}
		}
		own := props{}
		for k, v := range text {
			if strings.Contains(k, "font-size") {
				own[k] = v
			}
		}
		inherited := own["fo:font-size"]
		tp := s.Node.Child(odf.NSStyle, "text-properties")
		own.add(tp)
		if _, ok := tp.Attr(odf.NSFO, "font-size"); !ok && own["fo:font-size"] == inherited {
			delete(own, "fo:font-size")
		}
		pp := s.Node.Child(odf.NSStyle, "paragraph-properties")
		para.add(pp)
		var w xw
		attrs := []string{"w:type", "paragraph", "w:styleId", id}
		if s.Family == "text" {
			attrs[1] = "character"
		} else if id == "Normal" {
			attrs = append(attrs, "w:default", "1")
			hasDefault = true
		}
		w.open("w:style", attrs...)
		w.tag("w:name", "w:val", names[i])
		if parent := byName[[2]string{s.Family, s.Parent}]; parent != "" && len(chain) < 64 {
			// A loop is cut where it would close.
			if _, loop := r.styles.Chain(s); !loop {
				w.tag("w:basedOn", "w:val", parent)
			}
		}
		if next, ok := s.Node.Attr(odf.NSStyle, "next-style-name"); ok && byName[[2]string{s.Family, next}] != "" {
			w.tag("w:next", "w:val", byName[[2]string{s.Family, next}])
		}
		if s.Family == "paragraph" {
			before, after := paraProps(para, readTabs(pp, nil))
			if level, err := strconv.Atoi(attr(s.Node, odf.NSStyle, "default-outline-level")); err == nil && level >= 1 && level <= 9 {
				after += element("w:outlineLvl", "w:val", strconv.Itoa(level-1))
			}
			if before+after != "" {
				w.WriteString("<w:pPr>" + before + after + "</w:pPr>")
			}
		}
		if rp := runProps(own, r.faces); rp != "" {
			w.WriteString("<w:rPr>" + rp + "</w:rPr>")
		}
		w.end("w:style")
		r.named.WriteString(w.String())
	}
	if !hasDefault {
		r.named.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>`)
		r.taken["Normal"] = true
	}
}

// defaults writes w:docDefaults from the default style of paragraphs.
func (r *reader) defaults() (xml, tabStopDistance string) {
	d, ok := r.styles.Default("paragraph")
	if !ok {
		return "", ""
	}
	text, para := props{}, props{}
	text.add(d.Child(odf.NSStyle, "text-properties"))
	pp := d.Child(odf.NSStyle, "paragraph-properties")
	para.add(pp)
	before, after := paraProps(para, readTabs(pp, nil))
	xml = "<w:docDefaults><w:rPrDefault><w:rPr>" + runProps(text, r.faces) + "</w:rPr></w:rPrDefault><w:pPrDefault><w:pPr>" +
		before + after + "</w:pPr></w:pPrDefault></w:docDefaults>"
	if n, ok := twips(attr(pp, odf.NSStyle, "tab-stop-distance")); ok && n > 0 {
		tabStopDistance = strconv.Itoa(n)
	}
	return xml, tabStopDistance
}

func attr(n markup.Node, space, local string) string {
	if n.IsZero() {
		return ""
	}
	v, _ := n.Attr(space, local)
	return v
}

type styleRef struct {
	family, name string
	master       bool
}

type resolved struct {
	named     []odf.Style
	automatic *odf.Style
}

// named returns the named style that a style is or is a direct formatting of,
// with its chain, and the automatic style when there is one.
func (r *reader) resolveStyle(family, name string, master bool) (named []odf.Style, automatic *odf.Style) {
	if name == "" {
		return nil, nil
	}
	key := styleRef{family, name, master}
	if known, ok := r.resolved[key]; ok {
		return known.named, known.automatic
	}
	defer func() {
		if r.resolved == nil {
			r.resolved = map[styleRef]resolved{}
		}
		r.resolved[key] = resolved{named, automatic}
	}()
	find := r.styles.Find
	if master {
		find = r.styles.FindMaster
	}
	s, ok := find(family, name)
	if !ok {
		r.defect("missing-style", "there is no "+family+" style "+name)
		return nil, nil
	}
	chain := r.chain(s)
	if s.Automatic {
		return chain[1:], &chain[0]
	}
	return chain, nil
}
