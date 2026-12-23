package chart

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Embedded is a chart of a package and the frame that shows it.
type Embedded struct {
	Chart *Chart
	// Part is the chart part, and Host the part whose drawing frame points at
	// it. After a refresh, Part.SetData(Chart.Bytes()) keeps the new caches.
	Part, Host     *opc.Part
	RelationshipID string
	// Name and Description are those of the frame; the description is the
	// chart's alternative text.
	Name, Description string
	// Size is the extent of the frame where the file states it, as documents
	// and slides do. It is zero on sheets, whose frames are anchored to cells.
	Size drawing.Size
}

var chartRelationships = map[string]bool{
	"http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart": true,
	"http://purl.oclc.org/ooxml/officeDocument/relationships/chart":             true,
	"http://schemas.microsoft.com/office/2014/relationships/chartEx":            true,
}

// Find returns the charts that the drawing frames of a package point at, in the
// order of the chart part names. Each has its Theme and ColorMap from the part
// that shows it: the slide master's theme in a presentation and the
// document's otherwise, under the chart's own override. A chart part that
// cannot be read fails the call. It uses the option [WithLimits].
func Find(p *opc.Package, opts ...Option) ([]Embedded, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	var out []Embedded
	seen := map[*opc.Part]bool{}
	f := &finder{lim: cfg.lim, pkg: p, themes: map[*opc.Part]*drawing.ThemeStyles{}, maps: map[*opc.Part]*drawing.ColorMap{}}
	for host := range p.Parts() {
		rels, err := host.Relationships()
		if err != nil {
			return nil, err
		}
		ids := map[string]*opc.Part{}
		for rel := range rels.All() {
			if chartRelationships[rel.Type] {
				if q := rels.Part(rel); q != nil {
					ids[rel.ID] = q
				}
			}
		}
		if len(ids) == 0 {
			continue
		}
		doc, err := f.parsePart(host)
		if err != nil {
			return nil, err
		}
		for n := range doc.Root().Descendants() {
			if n.LocalName() != "chart" || !n.Is(nsC, "chart") && !n.Is(nsCX, "chart") {
				continue
			}
			id, _ := n.Attr(nsR, "id")
			part := ids[id]
			if part == nil || seen[part] {
				continue
			}
			seen[part] = true
			c, err := f.load(part, opts)
			if err != nil {
				return nil, err
			}
			if err := f.host(c, host, part); err != nil {
				return nil, err
			}
			e := Embedded{Chart: c, Part: part, Host: host, RelationshipID: id}
			e.frame(n)
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Embedded) int { return compareNames(a.Part.Name(), b.Part.Name()) })
	return out, nil
}

// compareNames orders part names so that chart2 comes before chart10.
func compareNames(a, b string) int {
	split := func(s string) (string, int) {
		s = strings.TrimSuffix(s, ".xml")
		i := len(s)
		for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
			i--
		}
		n, _ := strconv.Atoi(s[i:])
		return s[:i], n
	}
	pa, na := split(a)
	pb, nb := split(b)
	return cmp.Or(strings.Compare(pa, pb), cmp.Compare(na, nb), strings.Compare(a, b))
}

// frame fills the name, description and size from the elements around the
// chart reference.
func (e *Embedded) frame(ref markup.Node) {
	n := ref.Parent()
	for range 16 {
		if n.IsZero() {
			return
		}
		switch n.LocalName() {
		case "graphicFrame", "inline", "anchor":
			for d := range n.Descendants() {
				switch d.LocalName() {
				case "cNvPr", "docPr":
					e.Name, e.Description = attr(d, "name"), attr(d, "descr")
				case "extent", "ext":
					cx, _ := strconv.ParseInt(attr(d, "cx"), 10, 64)
					cy, _ := strconv.ParseInt(attr(d, "cy"), 10, 64)
					if cx > 0 && cy > 0 {
						e.Size = drawing.Size{CX: drawing.EMU(cx), CY: drawing.EMU(cy)}
					}
				}
			}
			return
		}
		n = n.Parent()
	}
}

type finder struct {
	pkg    *opc.Package
	lim    diag.Limits
	themes map[*opc.Part]*drawing.ThemeStyles
	maps   map[*opc.Part]*drawing.ColorMap
}

func (f *finder) parsePart(p *opc.Part) (*markup.Document, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	return markup.Parse(data, markup.WithLimits(f.lim), markup.WithPart(p.Name()))
}

func (f *finder) load(part *opc.Part, opts []Option) (*Chart, error) {
	data, err := part.Data()
	if err != nil {
		return nil, err
	}
	name := part.Name()
	return Read(data, append([]Option{option(func(c *config) { c.part = name })}, opts...)...)
}

// related returns the first part that q points at with a relationship whose
// type ends in suffix.
func related(q *opc.Part, suffix string) *opc.Part {
	if q == nil {
		return nil
	}
	rels, err := q.Relationships()
	if err != nil {
		return nil
	}
	for rel := range rels.All() {
		if strings.HasSuffix(rel.Type, suffix) {
			if t := rels.Part(rel); t != nil {
				return t
			}
		}
	}
	return nil
}

func (f *finder) theme(q *opc.Part) *drawing.Theme {
	if q == nil {
		return nil
	}
	doc, err := f.parsePart(q)
	if err != nil {
		return nil
	}
	t, err := drawing.ParseTheme(doc)
	if err != nil {
		return nil
	}
	return t
}

// host gives the chart the theme and colour map of its surroundings. A damaged
// theme is passed over, as the chart can be shown without it.
func (f *finder) host(c *Chart, host, part *opc.Part) error {
	layout := host
	if l := related(host, "/slideLayout"); l != nil {
		layout = l
	}
	master := layout
	if m := related(layout, "/slideMaster"); m != nil {
		master = m
	}
	themed := master
	if related(themed, "/theme") == nil {
		themed = f.pkg.MainPart()
	}
	if themed != nil {
		styles, ok := f.themes[themed]
		if !ok {
			if t := f.theme(related(themed, "/theme")); t != nil {
				s := t.Styles()
				styles = &s
			}
			f.themes[themed] = styles
		}
		c.Theme = styles
		if c.ColorMap == nil {
			m, ok := f.maps[themed]
			if !ok {
				m = f.colorMap(themed)
				f.maps[themed] = m
			}
			c.ColorMap = m
		}
	}
	// A damaged style or colour style part is passed over, as the theme is.
	style, colors := f.data(related(part, "/chartStyle")), f.data(related(part, "/chartColorStyle"))
	if c.SetStyleParts(style, colors, WithLimits(f.lim)) != nil {
		if c.SetStyleParts(style, nil, WithLimits(f.lim)) != nil {
			_ = c.SetStyleParts(nil, colors, WithLimits(f.lim))
		}
	}
	if o := f.theme(related(part, "/themeOverride")); o != nil {
		base := drawing.ThemeStyles{}
		if c.Theme != nil {
			base = *c.Theme
		} else if t := defaultTheme(); t != nil {
			base = *t
		}
		s := o.Override(base)
		c.Theme = &s
	}
	return nil
}

// data is the content of a part, nil for none or one that cannot be read.
func (f *finder) data(q *opc.Part) []byte {
	if q == nil {
		return nil
	}
	data, err := q.Data()
	if err != nil {
		return nil
	}
	return data
}

// colorMap is the map of a slide master, or of a document's settings.
func (f *finder) colorMap(themed *opc.Part) *drawing.ColorMap {
	q, local := themed, "clrMap"
	if s := related(themed, "/settings"); s != nil {
		q, local = s, "clrSchemeMapping"
	}
	doc, err := f.parsePart(q)
	if err != nil {
		return nil
	}
	for n := range doc.Root().Elements() {
		if n.LocalName() == local {
			m := drawing.ParseColorMap(n)
			return &m
		}
	}
	return nil
}
