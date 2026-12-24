package odp

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odftext"
	"recursiveai.org/go/onedocument/odf/internal/origin"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
)

const (
	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsR = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsP = "http://schemas.openxmlformats.org/presentationml/2006/main"

	ct = "application/vnd.openxmlformats-officedocument."

	// LibreOffice writes comments in a namespace of its own, and newer
	// versions as office:annotation.
	nsOfficeOOO = "http://openoffice.org/2009/office"

	xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

	maxSlides = 10000
	maxDepth  = 100
	maxCells  = 100000
	maxChars  = 1 << 23
)

// escape makes a value of the file safe in character data and attributes.
func escape(s string) string { return odftext.Escape(s) }

func attr(n markup.Node, space, local string) string {
	v, _ := n.Attr(space, local)
	return v
}

type reader struct {
	related map[relation]string
	p       *odf.Package
	c       config
	s       *styles
	pkg     *opc.Package

	loss diag.LossReport
	said map[string]bool
	log  *diag.Log

	masters []*master
	slides  []*slide
	byName  map[string]*slide
	decls   map[[2]string]markup.Node // footer and date declarations
	media   map[string]*opc.Part
	spent   int // bytes of pictures
	chars   int
	cells   int
	images  int
	charts  int
}

// master is a master page, which becomes a slide master with one layout.
type master struct {
	node         markup.Node
	name, shown  string
	part, layout *opc.Part
	number       int
	// The placeholders its slides use, for the layout.
	index        map[string]int
	placeholders []placeholder
}

type placeholder struct {
	kind  string
	index int
	box   box
}

type slide struct {
	node   markup.Node
	part   *opc.Part
	master *master
	name   string
	notes  string // the paragraphs of the notes, as markup
	words  string // and as text
}

func (r *reader) lose(code, message string) {
	if !r.said[code] {
		r.said[code] = true
		r.loss.Add("odp."+code, diag.Omitted, diag.Location{Part: odf.ContentPart}, message)
	}
}

func (r *reader) defect(code, message string) {
	r.log.Add(diag.Defect{Code: "odp." + code, Severity: diag.Repaired, Message: message,
		Location: diag.Location{Part: odf.ContentPart}})
}

func (r *reader) add(name, contentType string) (*opc.Part, error) {
	return r.pkg.Add(name, contentType, []byte{})
}

// relation is a relationship from one part to another.
type relation struct {
	from, to *opc.Part
	typ      string
}

// relate returns the identifier of the relationship from one part to another,
// adding it when it is not there. Every relationship of this kind is made here
// and remembered: looking for it among those of the part would cost their
// number each time, and a part may have thousands.
func (r *reader) relate(from *opc.Part, typ string, to *opc.Part) (string, error) {
	key := relation{from, to, typ}
	if id, ok := r.related[key]; ok {
		return id, nil
	}
	rels, err := from.Relationships()
	if err != nil {
		return "", err
	}
	if r.related == nil {
		r.related = map[relation]string{}
	}
	id := rels.Add(nsR+"/"+typ, to).ID
	r.related[key] = id
	return id, nil
}

func part(root, attrs, content string) []byte {
	return []byte(xmlHeader + "<p:" + root + ` xmlns:a="` + nsA + `" xmlns:r="` + nsR + `" xmlns:p="` + nsP + `"` +
		attrs + ">" + content + "</p:" + root + ">")
}

func convert(p *odf.Package, c config) (*presentation.Presentation, *diag.LossReport, error) {
	template := false
	switch p.MediaType() {
	case odf.MediaPresentation:
	case odf.MediaPresentationTemplate:
		template = true
	default:
		return nil, nil, diag.NewError(diag.ErrFormat, "odp.not-presentation", diag.Location{},
			"not an OpenDocument presentation")
	}
	r := &reader{p: p, c: c, said: map[string]bool{}, log: diag.NewLog(c.lim.MaxDefects),
		byName: map[string]*slide{}, decls: map[[2]string]markup.Node{}, media: map[string]*opc.Part{},
		pkg: opc.New(opc.WithLimits(c.lim))}
	body, err := p.Body()
	if err != nil {
		return nil, nil, err
	}
	if !body.Is(odf.NSOffice, "presentation") {
		return nil, nil, diag.NewError(diag.ErrFormat, "odp.not-presentation", diag.Location{Part: odf.ContentPart},
			"the body is not a presentation")
	}
	if r.s, err = readStyles(p); err != nil {
		return nil, nil, err
	}
	var pages []markup.Node
	var shows markup.Node
	for n := range body.Elements() {
		switch {
		case n.Is(odf.NSDraw, "page"):
			if len(pages) == min(maxSlides, c.lim.MaxParts) {
				return nil, nil, limits.Exceeded("MaxParts", int64(len(pages)), diag.Location{Part: odf.ContentPart})
			}
			pages = append(pages, n)
		case n.Is(odf.NSPresentation, "settings"):
			shows = n
		case n.NamespaceURI() == odf.NSPresentation:
			r.decls[[2]string{n.LocalName(), attr(n, odf.NSPresentation, "name")}] = n
		}
	}
	main, err := r.add("/ppt/presentation.xml", ct+"presentationml.presentation.main+xml")
	if err != nil {
		return nil, nil, err
	}
	r.pkg.Relationships().Add(nsR+"/officeDocument", main)
	if err := r.addMasters(pages); err != nil {
		return nil, nil, err
	}
	// Every slide has a part before any is written, so that links can name it.
	for i, n := range pages {
		s := &slide{node: n, name: attr(n, odf.NSDraw, "name")}
		if s.part, err = r.add("/ppt/slides/slide"+itoa(int64(i+1))+".xml", ct+"presentationml.slide+xml"); err != nil {
			return nil, nil, err
		}
		name := attr(n, odf.NSDraw, "master-page-name")
		for _, m := range r.masters {
			if m.name == name {
				s.master = m
				break
			}
		}
		if s.master == nil {
			r.defect("no-master-page", "a slide names no master page of the file")
			s.master = r.masters[0]
		}
		r.slides = append(r.slides, s)
		r.byName[s.name] = s
	}
	for _, s := range r.slides {
		if err := r.slide(s); err != nil {
			return nil, nil, err
		}
	}
	for _, m := range r.masters {
		if err := r.writeMaster(m); err != nil {
			return nil, nil, err
		}
	}
	if err := r.writeMain(main, shows); err != nil {
		return nil, nil, err
	}

	defects := append(p.Defects(), r.log.Defects()...)
	out, err := presentation.FromPackage(r.pkg, presentation.WithLimits(c.lim), presentation.WithDefects(defects))
	if err != nil {
		return nil, nil, err
	}
	if err := r.finish(out, body); err != nil {
		return nil, nil, err
	}
	if template {
		if err := out.SetFormat(templateFormat); err != nil {
			return nil, nil, err
		}
	}
	*bridge.PresentationOrigin(out) = origin.Keep(p, &r.loss, len(defects))
	out.SetEncryption(p.Protection())
	return out, &r.loss, nil
}

// finish adds what is easier to add through the model: notes, comments and
// document properties.
func (r *reader) finish(out *presentation.Presentation, body markup.Node) error {
	for i, s := range r.slides {
		slide := out.Slide(i)
		if slide == nil {
			continue
		}
		if s.notes != "" {
			if err := slide.SetNotesText(s.words); err != nil {
				return err
			}
			if notes := slide.Notes(); notes != nil {
				for sh := range notes.Shapes() {
					if ph, ok := sh.Placeholder(); !ok || ph.Type != presentation.PlaceholderBody {
						continue
					}
					tx := sh.Node().Child(nsP, "txBody")
					if _, err := tx.ReplaceXML("<p:txBody><a:bodyPr/><a:lstStyle/>" + s.notes + "</p:txBody>"); err != nil {
						return err
					}
					break
				}
			}
		}
		for n := range s.node.Elements() {
			if n.LocalName() != "annotation" || n.NamespaceURI() != odf.NSOffice && n.NamespaceURI() != nsOfficeOOO {
				continue
			}
			var lines []string
			var c presentation.Comment
			for e := range n.Elements() {
				switch {
				case e.Is(odf.NSText, "p"):
					line, err := r.plain(e, 0)
					if err != nil {
						return err
					}
					lines = append(lines, line)
				case e.Is(odf.NSDC, "creator"):
					c.Author = e.Text()
				case e.Is(odf.NSDC, "date"):
					if t, ok := parseTime(e.Text()); ok {
						c.Time = t
					}
				}
			}
			c.Text = strings.Join(lines, "\n")
			// A legacy comment counts in units of 1/576 inch.
			c.X, c.Y = emu(attr(n, odf.NSSVG, "x"))*576/914400, emu(attr(n, odf.NSSVG, "y"))*576/914400
			c.X, c.Y = max(0, min(c.X, 1<<30)), max(0, min(c.Y, 1<<30))
			if err := slide.AddComment(c); err != nil {
				r.lose("comments", "a comment could not be kept")
			}
		}
	}
	return r.properties(out)
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (r *reader) properties(out *presentation.Presentation) error {
	m, err := r.p.Metadata()
	if err != nil {
		r.defect("bad-metadata", "the metadata of the file cannot be read")
		return nil
	}
	values := map[docprops.Field]string{
		docprops.Title: m.Title, docprops.Subject: m.Subject, docprops.Description: m.Description,
		docprops.Creator: m.InitialCreator, docprops.LastModifiedBy: m.Creator, docprops.Language: m.Language,
		docprops.Keywords: strings.Join(m.Keywords, ", "),
	}
	dates := map[docprops.Field]string{docprops.Created: m.Created, docprops.Modified: m.Modified}
	empty := len(m.UserDefined) == 0
	for _, v := range values {
		empty = empty && v == ""
	}
	for _, v := range dates {
		empty = empty && v == ""
	}
	if empty {
		return nil
	}
	props, err := out.Properties()
	if err != nil {
		return err
	}
	for _, f := range slices.Sorted(maps.Keys(values)) {
		if values[f] != "" {
			if err := props.Set(f, values[f]); err != nil {
				r.lose("metadata", "a document property could not be kept")
			}
		}
	}
	for _, f := range slices.Sorted(maps.Keys(dates)) {
		if t, ok := parseTime(dates[f]); ok {
			if err := props.SetTime(f, t); err != nil {
				r.lose("metadata", "a document property could not be kept")
			}
		}
	}
	for _, u := range m.UserDefined {
		var v any = u.Value
		if u.Type == "boolean" {
			v = u.Value == "true"
		}
		if err := props.SetCustom(u.Name, v); err != nil {
			r.lose("metadata", "a document property could not be kept")
		}
	}
	return nil
}

func (r *reader) slideSize() (int64, int64) {
	w, h := int64(9144000), int64(6858000)
	if len(r.masters) == 0 {
		return w, h
	}
	if st, ok := r.s.set.FindMaster(odf.PageLayoutFamily, attr(r.masters[0].node, odf.NSStyle, "page-layout-name")); ok {
		p := st.Node.Child(odf.NSStyle, "page-layout-properties")
		x, y := emu(attr(p, odf.NSFO, "page-width")), emu(attr(p, odf.NSFO, "page-height"))
		if x > 0 && y > 0 {
			w, h = max(914400, min(x, 51206400)), max(914400, min(y, 51206400))
		}
	}
	return w, h
}

func (r *reader) writeMain(main *opc.Part, shows markup.Node) error {
	var b strings.Builder
	b.WriteString("<p:sldMasterIdLst>")
	for i, m := range r.masters {
		id, err := r.relate(main, "slideMaster", m.part)
		if err != nil {
			return err
		}
		b.WriteString(`<p:sldMasterId id="` + itoa(1<<31+2*int64(i)) + `" r:id="` + id + `"/>`)
	}
	b.WriteString("</p:sldMasterIdLst>")
	ids := map[string]string{}
	if len(r.slides) > 0 {
		b.WriteString("<p:sldIdLst>")
		for i, s := range r.slides {
			id, err := r.relate(main, "slide", s.part)
			if err != nil {
				return err
			}
			ids[s.name] = id
			b.WriteString(`<p:sldId id="` + itoa(256+int64(i)) + `" r:id="` + id + `"/>`)
		}
		b.WriteString("</p:sldIdLst>")
	}
	w, h := r.slideSize()
	b.WriteString(`<p:sldSz cx="` + itoa(w) + `" cy="` + itoa(h) + `"/><p:notesSz cx="6858000" cy="9144000"/>`)
	var list strings.Builder
	n := 0
	for e := range shows.Elements() {
		if !e.Is(odf.NSPresentation, "show") {
			continue
		}
		list.WriteString(`<p:custShow name="` + escape(attr(e, odf.NSPresentation, "name")) + `" id="` + itoa(int64(n)) + `"><p:sldLst>`)
		n++
		for i, name := range strings.Split(attr(e, odf.NSPresentation, "pages"), ",") {
			if id := ids[name]; id != "" && i < maxSlides {
				list.WriteString(`<p:sld r:id="` + id + `"/>`)
			}
		}
		list.WriteString("</p:sldLst></p:custShow>")
		if n == 1000 {
			break
		}
	}
	if n > 0 {
		b.WriteString("<p:custShowLst>" + list.String() + "</p:custShowLst>")
	}
	main.SetData(part("presentation", "", b.String()))
	return nil
}

// theme returns the theme of a master. OpenDocument has none, and the shapes
// name their colors and fonts themselves.
func theme() []byte { return bytes.Clone(drawing.DefaultTheme()) }
