package odp

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
	"recursiveai.org/go/onedocument/presentation"
)

type writer struct {
	p    *presentation.Presentation
	c    config
	out  *odf.Package
	loss diag.LossReport
	said map[string]bool

	auto, own stylePool       // the automatic styles of content.xml and styles.xml
	common    strings.Builder // office:styles
	named     map[string]string
	files     map[[32]byte]string
	charts    odfchart.Charts
	objects   int

	masters     strings.Builder
	masterNames map[*presentation.Layout]string
	names       map[string]bool
	footers     map[string]*masterFooters
	decls       strings.Builder
	declNames   map[string]string
	slideNames  map[*presentation.Slide]string
	chars       int
}

// stylePool holds automatic styles, each once.
type stylePool struct {
	prefix string
	b      strings.Builder
	names  map[string]string
}

// add returns the name of a style of a family with the given properties.
func (s *stylePool) add(family, parent, props string) string {
	key := family + "\x00" + parent + "\x00" + props
	if name, ok := s.names[key]; ok {
		return name
	}
	if s.names == nil {
		s.names = map[string]string{}
	}
	name := s.prefix + strconv.Itoa(len(s.names)+1)
	s.names[key] = name
	if family == "list" {
		s.b.WriteString(`<text:list-style style:name="` + name + `">` + props + "</text:list-style>")
		return name
	}
	s.b.WriteString(`<style:style style:name="` + name + `" style:family="` + family + `"`)
	if parent != "" {
		s.b.WriteString(` style:parent-style-name="` + escape(parent) + `"`)
	}
	s.b.WriteString(">" + props + "</style:style>")
	return name
}

func (w *writer) lose(code, message string) {
	if !w.said[code] {
		w.said[code] = true
		w.loss.Add("odp."+code, diag.Omitted, diag.Location{}, message)
	}
}

// element writes an empty element; an attribute without a value is left out.
func element(name string, attrs ...string) string {
	var b strings.Builder
	b.WriteString("<" + name)
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i+1] != "" {
			b.WriteString(" " + attrs[i] + `="` + escape(attrs[i+1]) + `"`)
		}
	}
	b.WriteString("/>")
	return b.String()
}

// cm writes a length in EMU exactly enough that it reads back the same.
func cm(v drawing.EMU) string {
	s := strconv.FormatFloat(float64(v)/360000, 'f', 6, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + "cm"
}

const extraSpaces = ` xmlns:smil="urn:oasis:names:tc:opendocument:xmlns:smil-compatible:1.0"` +
	` xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"` +
	` xmlns:officeooo="` + nsOfficeOOO + `"` +
	` xmlns:script="urn:oasis:names:tc:opendocument:xmlns:script:1.0"` + ` xmlns:dom="http://www.w3.org/2001/xml-events"`

// namespaces are the declarations of the roots this package writes.
func namespaces() string {
	declared := odf.Declarations()
	for _, d := range strings.Fields(extraSpaces) {
		name, _, _ := strings.Cut(d, "=")
		if !strings.Contains(declared, name+"=") {
			declared += " " + d
		}
	}
	return declared
}

func export(p *presentation.Presentation, c config) (*odf.Package, *diag.LossReport, error) {
	media := odf.MediaPresentation
	switch c.format {
	case format.Unknown, format.ODP:
	case format.OTP:
		media = odf.MediaPresentationTemplate
	case format.FODP:
		if c.password != "" {
			return nil, nil, diag.NewError(diag.ErrInvalid, "odp.flat-password", diag.Location{},
				"a flat document cannot be encrypted")
		}
	default:
		return nil, nil, diag.NewError(diag.ErrInvalid, "odp.format", diag.Location{},
			"not an OpenDocument presentation format: "+c.format.String())
	}
	out, err := odf.New(media, odf.WithLimits(c.lim))
	if err != nil {
		return nil, nil, err
	}
	w := &writer{p: p, c: c, out: out, said: map[string]bool{}, auto: stylePool{prefix: "a"}, own: stylePool{prefix: "m"},
		named: map[string]string{}, files: map[[32]byte]string{}, masterNames: map[*presentation.Layout]string{},
		names: map[string]bool{}, declNames: map[string]string{}, slideNames: map[*presentation.Slide]string{},
		footers: map[string]*masterFooters{}}

	var slides []*presentation.Slide
	for s := range p.Slides() {
		// A damaged slide is written empty; one over a limit refuses the file.
		if err := s.Load(); err != nil {
			if isLimit(err) {
				return nil, nil, err
			}
			w.lose("damaged-slides", "a slide that cannot be read is written empty")
		}
		slides = append(slides, s)
		w.slideNames[s] = "page" + strconv.Itoa(len(slides))
	}
	var pages strings.Builder
	layouts := []*presentation.Layout{}
	for _, s := range slides {
		var layout *presentation.Layout
		if s.Load() == nil {
			layout = s.Layout()
		}
		if _, ok := w.masterNames[layout]; !ok {
			w.masterNames[layout] = w.masterName(layout)
			layouts = append(layouts, layout)
		}
		if err := w.page(&pages, s, layout); err != nil {
			return nil, nil, err
		}
	}
	if len(layouts) == 0 {
		var first *presentation.Layout
	find:
		for m := range p.Masters() {
			for l := range m.Layouts() {
				first = l
				break find
			}
		}
		w.masterNames[first] = w.masterName(first)
		layouts = append(layouts, first)
	}
	for _, l := range layouts {
		if err := w.master(l); err != nil {
			return nil, nil, err
		}
	}
	w.sections()

	var shows strings.Builder
	for _, show := range p.CustomShows() {
		var names []string
		for _, s := range show.Slides {
			names = append(names, w.slideNames[s])
		}
		if len(names) > 0 {
			shows.WriteString(element("presentation:show", "presentation:name", show.Name, "presentation:pages", strings.Join(names, ",")))
		}
	}
	settings := ""
	if shows.Len() > 0 {
		settings = "<presentation:settings>" + shows.String() + "</presentation:settings>"
	}

	size := p.SlideSize()
	orientation := "landscape"
	if size.CY > size.CX {
		orientation = "portrait"
	}
	layout := `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="` + cm(size.CX) +
		`" fo:page-height="` + cm(size.CY) + `" fo:margin="0cm" style:print-orientation="` + orientation + `"/></style:page-layout>`
	root := func(kind, inner string) []byte {
		return []byte(xmlHeader + "<office:" + kind + namespaces() + ` office:version="1.3">` + inner + "</office:" + kind + ">")
	}
	content := "<office:automatic-styles>" + w.auto.b.String() + "</office:automatic-styles><office:body><office:presentation>" +
		w.decls.String() + pages.String() + settings + "</office:presentation></office:body>"
	styles := "<office:styles>" + w.common.String() + "</office:styles><office:automatic-styles>" + layout + w.own.b.String() +
		"</office:automatic-styles><office:master-styles>" + w.masters.String() + "</office:master-styles>"
	if err := out.Set(odf.ContentPart, "text/xml", root("document-content", content)); err != nil {
		return nil, nil, err
	}
	if err := out.Set(odf.StylesPart, "text/xml", root("document-styles", styles)); err != nil {
		return nil, nil, err
	}
	if err := w.metadata(); err != nil {
		return nil, nil, err
	}
	if c.password != "" {
		if err := out.SetPassword(c.password, c.encryption...); err != nil {
			return nil, nil, err
		}
	}
	return out, &w.loss, nil
}

func (w *writer) sections() {
	for range w.p.Sections() {
		w.lose("sections", "the grouping of slides into sections is left out")
		return
	}
}

func (w *writer) metadata() error {
	props, err := w.p.Properties()
	if err != nil {
		w.lose("metadata", "the document properties cannot be read")
		return nil
	}
	get := func(f docprops.Field) string {
		v, _ := props.Get(f)
		return v
	}
	m := odf.Metadata{
		Title: get(docprops.Title), Subject: get(docprops.Subject), Description: get(docprops.Description),
		InitialCreator: get(docprops.Creator), Creator: get(docprops.LastModifiedBy), Language: get(docprops.Language),
	}
	for _, k := range strings.FieldsFunc(get(docprops.Keywords), func(r rune) bool { return r == ',' || r == ';' }) {
		if k = strings.TrimSpace(k); k != "" {
			m.Keywords = append(m.Keywords, k)
		}
	}
	date := func(f docprops.Field) string {
		if t, ok := props.Time(f); ok {
			return t.UTC().Format("2006-01-02T15:04:05Z")
		}
		return ""
	}
	m.Created, m.Modified = date(docprops.Created), date(docprops.Modified)
	for _, name := range slices.Collect(props.CustomNames()) {
		value, ok := props.Custom(name)
		if !ok {
			continue
		}
		u := odf.UserProperty{Name: name}
		switch v := value.(type) {
		case bool:
			u.Type, u.Value = "boolean", strconv.FormatBool(v)
		case time.Time:
			u.Type, u.Value = "date", v.UTC().Format("2006-01-02T15:04:05Z")
		case string:
			u.Value = v
		default:
			u.Type, u.Value = "float", fmt.Sprint(v)
		}
		m.UserDefined = append(m.UserDefined, u)
	}
	return w.out.SetMetadata(m)
}

// picture stores the data of a picture and returns its name in the package.
func (w *writer) picture(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	if name, ok := w.files[sum]; ok {
		return name, nil
	}
	ext, contentType := pictureType(data)
	if ext == "" {
		w.lose("pictures", "a picture of an unknown format is left out")
		return "", nil
	}
	name := "Pictures/image" + strconv.Itoa(len(w.files)+1) + "." + ext
	if err := w.out.Set(name, contentType, data); err != nil {
		return "", err
	}
	w.files[sum] = name
	return name, nil
}

// define adds a named style of office:styles, such as a gradient, once, and
// returns its name. body is the element without its name.
func (w *writer) define(kind, prefix, rest string) string {
	if name, ok := w.named[kind+rest]; ok {
		return name
	}
	name := prefix + strconv.Itoa(len(w.named)+1)
	w.named[kind+rest] = name
	w.common.WriteString("<" + kind + ` draw:name="` + name + `"` + rest)
	return name
}
