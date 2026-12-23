package odt

import (
	"math"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsW     = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	relBase = nsR + "/"
	ctBase  = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	xmlDecl = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
)

func wml(root, inner string) []byte {
	return []byte(xmlDecl + "<w:" + root + ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `">` + inner + "</w:" + root + ">")
}

type docPart struct {
	name, kind, contentType string
	data                    []byte
	part                    *part
}

// headers writes the header and footer parts, one for each content that a
// master page has.
type headers struct {
	r     *reader
	parts []docPart
	cache map[markup.Node]string // relationship id of the main part
	empty map[string]string
	main  *part
}

func (h *headers) add(kind, content string, p *part) string {
	n := strconv.Itoa(len(h.parts) + 1)
	root, name := "hdr", "header"+n+".xml"
	if kind == "footer" {
		root, name = "ftr", "footer"+n+".xml"
	}
	h.parts = append(h.parts, docPart{name, kind, ctBase + kind + "+xml", wml(root, content), p})
	return h.main.relate(kind, name, false)
}

func (h *headers) of(kind string, n markup.Node) (string, error) {
	if id, ok := h.cache[n]; ok {
		return id, nil
	}
	p := &part{master: true}
	s := h.r.newStory(p)
	content := n
	// Three regions side by side have no counterpart; they follow each other.
	regions := []markup.Node{}
	for c := range n.Elements() {
		if c.NamespaceURI() == odf.NSStyle && strings.HasPrefix(c.LocalName(), "region-") {
			regions = append(regions, c)
		}
	}
	if len(regions) > 0 {
		h.r.approximate("header-regions", "the regions of a header follow each other")
		for _, c := range regions {
			if err := s.blocksOf(c, nil, 0); err != nil {
				return "", err
			}
		}
	} else if err := s.blocksOf(content, nil, 0); err != nil {
		return "", err
	}
	id := h.add(kind, s.ended(), p)
	h.cache[n] = id
	return id, nil
}

func (h *headers) blank(kind string) string {
	if h.empty[kind] == "" {
		h.empty[kind] = h.add(kind, "<w:p/>", &part{})
	}
	return h.empty[kind]
}

func shown(n markup.Node) markup.Node {
	if attr(n, odf.NSStyle, "display") == "false" {
		return markup.Node{}
	}
	return n
}

func (r *reader) master(name string) markup.Node {
	if s, ok := r.styles.FindMaster(odf.MasterPageFamily, name); ok {
		return s.Node
	}
	if name != "" {
		r.defect("missing-style", "there is no master page "+name)
	}
	return markup.Node{}
}

func (r *reader) defaultMaster() string {
	first := ""
	for s := range r.styles.All() {
		if s.Family == odf.MasterPageFamily {
			if s.Name == "Standard" {
				return s.Name
			}
			if first == "" {
				first = s.Name
			}
		}
	}
	return first
}

// inherited tracks which header and footer references earlier sections made,
// which a later section takes over unless it says otherwise.
type inherited map[string]bool

// sectionXML writes w:sectPr for a section on a master page (Part 3, 16.5,
// 16.9).
func (r *reader) sectionXML(sec section, h *headers, seen inherited, evenAndOdd bool) (string, error) {
	master := r.master(sec.master)
	var layout markup.Node
	if s, ok := r.styles.FindMaster(odf.PageLayoutFamily, attr(master, odf.NSStyle, "page-layout-name")); ok {
		layout = s.Node
	}
	lp := layout.Child(odf.NSStyle, "page-layout-properties")
	p := props{}
	p.add(lp)

	var refs, types strings.Builder
	titlePage := !shown(master.Child(odf.NSStyle, "header-first")).IsZero() || !shown(master.Child(odf.NSStyle, "footer-first")).IsZero()
	present := map[string]bool{}
	for _, kind := range []string{"header", "footer"} {
		own := func(suffix string) markup.Node { return shown(master.Child(odf.NSStyle, kind+suffix)) }
		fallback := own("")
		present[kind] = !fallback.IsZero()
		for _, v := range []struct {
			typ, suffix string
			used        bool
		}{{"default", "", true}, {"even", "-left", evenAndOdd}, {"first", "-first", titlePage}} {
			if !v.used {
				continue
			}
			n := own(v.suffix)
			if n.IsZero() {
				n = fallback
			}
			key := kind + v.typ
			id := ""
			switch {
			case !n.IsZero():
				var err error
				if id, err = h.of(kind, n); err != nil {
					return "", err
				}
			case seen[key]:
				id = h.blank(kind)
			default:
				continue
			}
			seen[key] = true
			refs.WriteString(element("w:"+kind+"Reference", "w:type", v.typ, "r:id", id))
		}
	}

	length := func(key string, fallback int) int {
		if n, ok := twips(p[key]); ok {
			return n
		}
		return fallback
	}
	width, height := length("fo:page-width", 12240), length("fo:page-height", 15840)
	margin := func(side string) int {
		v, _ := p.side("fo:margin", side)
		if n, ok := twips(v); ok {
			return max(0, n)
		}
		return 1134
	}
	top, bottom := margin("top"), margin("bottom")
	// Word measures the body from the page edge, with the header inside the
	// margin; OpenDocument puts the header between the margin and the body.
	distance := func(kind, gap string, edge int) (int, int) {
		if !present[kind] {
			return edge, min(720, edge)
		}
		hp := layout.Child(odf.NSStyle, kind+"-style").Child(odf.NSStyle, "header-footer-properties")
		extent, ok := twips(attr(hp, odf.NSSVG, "height"))
		if !ok {
			extent, _ = twips(attr(hp, odf.NSFO, "min-height"))
		}
		space, _ := twips(attr(hp, odf.NSFO, gap))
		return edge + max(0, extent) + max(0, space), edge
	}
	top, header := distance("header", "margin-bottom", top)
	bottom, footer := distance("footer", "margin-top", bottom)

	num := func(n int) string { return strconv.Itoa(n) }
	orient := []string{"w:w", num(width), "w:h", num(height)}
	if p["style:print-orientation"] == "landscape" || width > height {
		orient = append(orient, "w:orient", "landscape")
	}
	if seen["later"] {
		types.WriteString(`<w:type w:val="nextPage"/>`)
	}
	var out strings.Builder
	out.WriteString("<w:sectPr>" + refs.String() + types.String() + element("w:pgSz", orient...))
	out.WriteString(element("w:pgMar", "w:top", num(top), "w:right", num(margin("right")), "w:bottom", num(bottom),
		"w:left", num(margin("left")), "w:header", num(header), "w:footer", num(footer), "w:gutter", "0"))
	var page []string
	if format := numberFormats[p["style:num-format"]]; format != "" && format != "decimal" {
		page = append(page, "w:fmt", format)
	}
	if sec.start > 0 {
		page = append(page, "w:start", num(sec.start))
	}
	if page != nil {
		out.WriteString(element("w:pgNumType", page...))
	}
	columns := lp.Child(odf.NSStyle, "columns")
	cols := []string{"w:space", "720"}
	if count, _ := strconv.Atoi(attr(columns, odf.NSFO, "column-count")); count > 1 {
		gap, _ := twips(attr(columns, odf.NSFO, "column-gap"))
		cols = []string{"w:num", num(min(count, 45)), "w:space", num(max(0, gap))}
	}
	out.WriteString(element("w:cols", cols...))
	if titlePage {
		out.WriteString("<w:titlePg/>")
	}
	if strings.HasPrefix(p["style:writing-mode"], "rl") {
		out.WriteString("<w:bidi/>")
	}
	out.WriteString("</w:sectPr>")
	return out.String(), nil
}

// body converts the content of office:text and lays out its sections.
func (r *reader) body(body markup.Node) (*story, *headers, string, error) {
	main := &part{}
	s := r.newStory(main)
	s.sections = &sections{current: section{master: r.defaultMaster()}}
	if err := s.blocksOf(body, nil, 0); err != nil {
		return nil, nil, "", err
	}
	if len(s.blocks) == 0 {
		s.blocks = append(s.blocks, &block{})
	}
	all := append(s.sections.ended, s.sections.current)
	evenAndOdd := false
	for _, sec := range all {
		m := r.master(sec.master)
		evenAndOdd = evenAndOdd || !shown(m.Child(odf.NSStyle, "header-left")).IsZero() ||
			!shown(m.Child(odf.NSStyle, "footer-left")).IsZero()
	}
	h := &headers{r: r, cache: map[markup.Node]string{}, empty: map[string]string{}, main: main}
	seen := inherited{}
	for _, sec := range all {
		xml, err := r.sectionXML(sec, h, seen, evenAndOdd)
		if err != nil {
			return nil, nil, "", err
		}
		seen["later"] = true
		if sec.last != nil {
			sec.last.sectPr = xml
		} else {
			s.final = xml
		}
	}
	settings := ""
	if evenAndOdd {
		settings = "<w:evenAndOddHeaders/>"
	}
	return s, h, settings, nil
}

func (r *reader) notePart(kind string) *part {
	p := r.noteParts[kind]
	if p == nil {
		p = &part{}
		r.noteParts[kind] = p
	}
	return p
}

// assemble puts the parts together and opens them as a document.
func (r *reader) assemble(s *story, h *headers, settings string, c config) (*document.Document, error) {
	defaults, tab := r.defaults()
	if tab != "" {
		settings = element("w:defaultTabStop", "w:val", tab) + settings
	}
	parts := []docPart{
		{"document.xml", "officeDocument", ctBase + "document.main+xml", wml("document", "<w:body>"+s.String()+s.final+"</w:body>"), s.part},
		{"styles.xml", "styles", ctBase + "styles+xml", wml("styles", defaults+r.named.String()), nil},
		{"settings.xml", "settings", ctBase + "settings+xml", wml("settings", settings), nil},
	}
	if len(r.lists.nums) > 0 {
		parts = append(parts, docPart{"numbering.xml", "numbering", ctBase + "numbering+xml",
			wml("numbering", strings.Join(r.lists.abstracts, "")+strings.Join(r.lists.nums, "")), nil})
	}
	separators := func(kind string) string {
		return "<w:" + kind + ` w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:` + kind + ">" +
			"<w:" + kind + ` w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:` + kind + ">"
	}
	for _, n := range []struct {
		kind string
		list []string
	}{{"footnotes", r.footnotes}, {"endnotes", r.endnotes}, {"comments", r.comments}} {
		if len(n.list) == 0 {
			continue
		}
		inner := strings.Join(n.list, "")
		if n.kind != "comments" {
			inner = separators(strings.TrimSuffix(n.kind, "s")) + inner
		}
		parts = append(parts, docPart{n.kind + ".xml", n.kind, ctBase + n.kind + "+xml", wml(n.kind, inner), r.noteParts[n.kind]})
	}
	parts = append(parts, h.parts...)

	pkg := opc.New(opc.WithLimits(c.lim))
	var main *opc.Part
	added := make([]*opc.Part, len(parts))
	for i, p := range parts {
		part, err := pkg.Add("/word/"+p.name, p.contentType, p.data)
		if err != nil {
			return nil, err
		}
		added[i] = part
		if i == 0 {
			main = part
			pkg.Relationships().Add(relBase+"officeDocument", main)
		}
	}
	for _, m := range r.media {
		if _, err := pkg.Add("/word/media/"+m.name, m.contentType, m.data); err != nil {
			return nil, err
		}
	}
	for i, c := range r.charts {
		n := strconv.Itoa(i + 1)
		if _, err := c.Add(pkg, "/word/charts/chart"+n+".xml", "/word/embeddings/Microsoft_Excel_Worksheet"+n+".xlsx"); err != nil {
			return nil, err
		}
	}
	mainRels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	for i, p := range parts {
		if i > 0 && p.kind != "header" && p.kind != "footer" {
			mainRels.Add(relBase+p.kind, added[i])
		}
		if p.part == nil || len(p.part.rels) == 0 {
			continue
		}
		rels, err := added[i].Relationships()
		if err != nil {
			return nil, err
		}
		for _, x := range p.part.rels {
			rels.Set(opc.Relationship{ID: x.id, Type: relBase + x.kind, Target: x.target, External: x.external})
		}
	}
	return document.FromPackage(pkg, document.WithLimits(c.lim),
		document.WithDefects(append(r.p.Defects(), r.log.Defects()...)))
}

// properties copies office:meta to the properties of the document.
func (r *reader) properties(d *document.Document) error {
	m, err := r.p.Metadata()
	if err != nil {
		return err
	}
	var p *docprops.Properties
	open := func() error {
		if p == nil {
			p, err = d.Properties()
		}
		return err
	}
	for _, f := range []struct {
		field docprops.Field
		value string
	}{
		{docprops.Title, m.Title}, {docprops.Subject, m.Subject}, {docprops.Description, m.Description},
		{docprops.Creator, m.InitialCreator}, {docprops.LastModifiedBy, m.Creator},
		{docprops.Keywords, strings.Join(m.Keywords, ", ")}, {docprops.Language, m.Language},
		{docprops.Application, m.Generator},
	} {
		if f.value != "" {
			if err := open(); err != nil {
				return err
			}
			if err := p.Set(f.field, f.value); err != nil {
				return err
			}
		}
	}
	for _, f := range []struct {
		field docprops.Field
		value string
	}{{docprops.Created, m.Created}, {docprops.Modified, m.Modified}} {
		if f.value == "" {
			continue
		}
		t, ok := parseDate(f.value)
		if !ok {
			continue
		}
		if err := open(); err != nil {
			return err
		}
		if err := p.SetTime(f.field, t); err != nil {
			return err
		}
	}
	for _, u := range m.UserDefined {
		if u.Name == "" {
			continue
		}
		var value any = u.Value
		switch u.Type {
		case "float":
			if v, err := strconv.ParseFloat(u.Value, 64); err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) {
				value = v
			}
		case "boolean":
			if v, err := strconv.ParseBool(u.Value); err == nil {
				value = v
			}
		case "date":
			var t time.Time
			var ok bool
			if t, ok = parseDate(u.Value); ok {
				value = t
			}
		}
		if err := open(); err != nil {
			return err
		}
		if err := p.SetCustom(u.Name, value); err != nil {
			return err
		}
	}
	return nil
}
