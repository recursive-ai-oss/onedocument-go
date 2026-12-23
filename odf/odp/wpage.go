package odp

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/presentation"
)

func isLimit(err error) bool { return errors.Is(err, diag.ErrLimit) }

// masterName makes a name of a master page from that of a layout.
func (w *writer) masterName(l *presentation.Layout) string {
	name := "Default"
	if l != nil && l.Name() != "" {
		name = l.Name()
	}
	if len(name) > 200 {
		name = name[:200]
	}
	name = strings.ToValidUTF8(name, "")
	base := odf.EncodeName(name)
	out := base
	for i := 2; w.names[out]; i++ {
		out = base + "_" + strconv.Itoa(i)
	}
	w.names[out] = true
	return out
}

// masterFooters are the boxes of the footers of a master page.
type masterFooters struct {
	box   map[string]presentation.Rect
	style map[string]string
}

// place is where a shape is written: its resolution, and the style pool and
// master page of the file it goes into.
type place struct {
	res    *presentation.Resolution
	pool   *stylePool
	master string
	on     presentation.Surface
	// The shapes connectors name, and what their ids start with.
	joined map[uint32]bool
	prefix string
}

func (w *writer) page(out *strings.Builder, s *presentation.Slide, layout *presentation.Layout) error {
	master := w.masterNames[layout]
	name := w.slideNames[s]
	var drawingPage strings.Builder
	var shapes, notes, comments strings.Builder
	var decls []string
	if s.Load() == nil {
		res := s.Resolve()
		at := place{res: res, pool: &w.auto, master: master, on: s, joined: joinedShapes(s.Node()), prefix: name + "-"}
		// A slide without a background of its own has that of its master page.
		if !s.Node().Child(nsP, "cSld").Child(nsP, "bg").IsZero() {
			bg, _ := res.Background()
			drawingPage.WriteString(w.fill(bg, at.colors(), res.BackgroundPicture(), false))
		}
		if !s.ShowsMasterShapes() {
			drawingPage.WriteString(` presentation:background-objects-visible="false"`)
		}
		if s.Hidden() {
			drawingPage.WriteString(` presentation:visibility="hidden"`)
		}
		drawingPage.WriteString(w.transition(s))
		if s.HasAnimations() {
			w.lose("animations", "animations are left out")
		}
		footers := w.footers[master]
		if footers == nil {
			footers = &masterFooters{box: map[string]presentation.Rect{}, style: map[string]string{}}
			w.footers[master] = footers
		}
		shown := map[string]bool{}
		for sh := range s.Shapes() {
			if ph, ok := sh.Placeholder(); ok {
				kind := string(ph.Type)
				if kind == "ftr" || kind == "dt" || kind == "sldNum" || kind == "hdr" {
					if kind == "hdr" {
						w.lose("headers", "the header of a slide is left out")
						continue
					}
					decls = append(decls, w.footer(&drawingPage, footers, at, sh, kind, shown)...)
					continue
				}
			}
			if err := w.shape(&shapes, at, sh, 0); err != nil {
				return err
			}
		}
		if n := s.Notes(); n != nil {
			if err := w.notes(&notes, n, master); err != nil {
				return err
			}
		}
		w.comments(&comments, s)
	}
	out.WriteString(`<draw:page draw:name="` + escape(name) + `" draw:master-page-name="` + escape(master) + `"`)
	if drawingPage.Len() > 0 {
		out.WriteString(` draw:style-name="` + w.auto.add("drawing-page", "", "<style:drawing-page-properties"+drawingPage.String()+"/>") + `"`)
	}
	out.WriteString(strings.Join(decls, "") + ">" + shapes.String() + comments.String() + notes.String() + "</draw:page>")
	return nil
}

// footer records a footer, date or number placeholder of a slide: the text as
// a declaration of the document, the box on the master page (Part 3, 10.9). It
// returns the attribute of the page that uses the declaration.
func (w *writer) footer(page *strings.Builder, m *masterFooters, at place, sh *presentation.Shape, kind string, shown map[string]bool) []string {
	if shown[kind] {
		return nil
	}
	shown[kind] = true
	switch kind {
	case "ftr":
		page.WriteString(` presentation:display-footer="true"`)
	case "dt":
		page.WriteString(` presentation:display-date-time="true"`)
	case "sldNum":
		page.WriteString(` presentation:display-page-number="true"`)
	}
	if b, ok := sh.SlideBounds(); ok {
		if _, done := m.box[kind]; !done {
			m.box[kind] = b
		}
	}
	text, field := "", ""
	if t, ok := at.res.Text(sh); ok {
		for _, p := range t.Paragraphs {
			for _, r := range p.Runs {
				text += r.Text
				if field == "" {
					field = r.Field
				}
			}
		}
		if len(t.Paragraphs) > 0 && len(t.Paragraphs[0].Runs) > 0 && m.style[kind] == "" {
			m.style[kind] = w.own.add("paragraph", "", w.textProps(t.Paragraphs[0].Runs[0].Properties, at.colors()))
		}
	}
	var element_, use, source string
	switch kind {
	case "ftr":
		element_, use = "footer-decl", "use-footer-name"
	case "dt":
		element_, use, source = "date-time-decl", "use-date-time-name", "fixed"
		if strings.HasPrefix(field, "datetime") {
			source = "current-date"
		}
	default:
		return nil
	}
	key := element_ + "\x00" + source + "\x00" + text
	name, ok := w.declNames[key]
	if !ok {
		name = kind + strconv.Itoa(len(w.declNames)+1)
		w.declNames[key] = name
		attr := ""
		if source != "" {
			attr = ` presentation:source="` + source + `"`
		}
		w.decls.WriteString("<presentation:" + element_ + ` presentation:name="` + name + `"` + attr + ">" + escape(text) +
			"</presentation:" + element_ + ">")
	}
	return []string{" presentation:" + use + `="` + name + `"`}
}

var footerClasses = [...][2]string{{"dt", "date-time"}, {"ftr", "footer"}, {"sldNum", "page-number"}}

// master writes the master page of a layout: the background and drawings of
// the layout and of its master, the boxes and styles of titles and outlines,
// and the footers.
func (w *writer) master(l *presentation.Layout) error {
	name := w.masterNames[l]
	display := "Default"
	var shapes, background strings.Builder
	boxes := map[string]presentation.Rect{}
	footers := w.footers[name]
	if footers == nil {
		footers = &masterFooters{box: map[string]presentation.Rect{}, style: map[string]string{}}
	}
	textStyles := map[string][9]string{}
	if l != nil && l.Load() == nil {
		if l.Name() != "" {
			display = l.Name()
		}
		res := l.Resolve()
		at := place{res: res, pool: &w.own, master: name, on: l}
		bg, _ := res.Background()
		background.WriteString(w.fill(bg, at.colors(), res.BackgroundPicture(), false))
		m := l.Master()
		if m != nil && m.Load() == nil && l.ShowsMasterShapes() {
			mat := place{res: m.Resolve(), pool: &w.own, master: name, on: m}
			for sh := range m.Shapes() {
				if _, ok := sh.Placeholder(); !ok {
					if err := w.shape(&shapes, mat, sh, 0); err != nil {
						return err
					}
				}
			}
		}
		for sh := range l.Shapes() {
			ph, ok := sh.Placeholder()
			if !ok {
				if err := w.shape(&shapes, at, sh, 0); err != nil {
					return err
				}
				continue
			}
			kind := string(ph.Type)
			class := map[string]string{"title": "title", "ctrTitle": "title", "body": "outline", "obj": "outline", "subTitle": "subtitle"}[kind]
			b, ok := sh.SlideBounds()
			if t := res.Shape(sh).Transform; t.Offset.Set && t.Extent.Set {
				b, ok = presentation.Rect{X: t.Offset.Value.X, Y: t.Offset.Value.Y, Width: t.Extent.Value.CX, Height: t.Extent.Value.CY}, true
			}
			if !ok {
				continue
			}
			if class == "" {
				if _, done := footers.box[kind]; !done {
					footers.box[kind] = b
				}
				continue
			}
			if _, done := boxes[class]; done {
				continue
			}
			boxes[class] = b
			styles := res.TextStyles(sh)
			var levels [9]string
			for i := range levels {
				props := styles.Paragraph(drawing.ParagraphProperties{Level: drawing.Some(i)})
				d := res.Drawing()
				props = d.Paragraph(props)
				levels[i] = w.paragraphProps(props, false) + w.textProps(d.Run(props.DefaultRun), at.colors())
			}
			textStyles[class] = levels
		}
	}

	// LibreOffice finds the styles of a master page by their names.
	graphic := `<style:graphic-properties draw:fill="none" draw:stroke="none"/>`
	style := func(suffix, parent, props string) {
		w.common.WriteString(`<style:style style:name="` + escape(name) + "-" + suffix + `" style:family="presentation"`)
		if parent != "" {
			w.common.WriteString(` style:parent-style-name="` + escape(name) + "-" + parent + `"`)
		}
		w.common.WriteString(">" + props + "</style:style>")
	}
	style("title", "", graphic+textStyles["title"][0])
	for i := range 9 {
		parent := ""
		if i > 0 {
			parent = "outline" + strconv.Itoa(i)
		}
		props := textStyles["outline"][i]
		if i == 0 {
			props = graphic + props
		}
		style("outline"+strconv.Itoa(i+1), parent, props)
	}
	style("subtitle", "", graphic+textStyles["subtitle"][0])
	style("notes", "", graphic)
	style("backgroundobjects", "", graphic)

	for _, c := range [...][2]string{{"title", "title"}, {"outline", "outline1"}} {
		if b, ok := boxes[c[0]]; ok {
			shapes.WriteString(`<draw:frame presentation:style-name="` + escape(name) + "-" + c[1] + `" presentation:class="` + c[0] +
				`" presentation:placeholder="true"` + position(b) + "><draw:text-box/></draw:frame>")
		}
	}
	size := w.p.SlideSize()
	for i, f := range footerClasses {
		kind, class := f[0], f[1]
		b, ok := footers.box[kind]
		if !ok || b.Width <= 0 || b.Height <= 0 {
			box := footerBox(i, int64(size.CX), int64(size.CY))
			b = presentation.Rect{X: drawing.EMU(box.x), Y: drawing.EMU(box.y), Width: drawing.EMU(box.cx), Height: drawing.EMU(box.cy)}
		}
		inner := map[string]string{"dt": "<presentation:date-time/>", "ftr": "<presentation:footer/>",
			"sldNum": "<text:page-number>1</text:page-number>"}[kind]
		p := "<text:p>"
		if s := footers.style[kind]; s != "" {
			p = `<text:p text:style-name="` + s + `">`
		}
		shapes.WriteString(`<draw:frame presentation:class="` + class + `"` + position(b) + "><draw:text-box>" + p + inner +
			"</text:p></draw:text-box></draw:frame>")
	}

	w.masters.WriteString(`<style:master-page style:name="` + escape(name) + `" style:page-layout-name="pm1"`)
	if display != name {
		w.masters.WriteString(` style:display-name="` + escape(display) + `"`)
	}
	if background.Len() > 0 {
		w.masters.WriteString(` draw:style-name="` + w.own.add("drawing-page", "", "<style:drawing-page-properties"+background.String()+"/>") + `"`)
	}
	w.masters.WriteString(">" + shapes.String() + "</style:master-page>")
	return nil
}

func position(b presentation.Rect) string {
	return ` svg:x="` + cm(b.X) + `" svg:y="` + cm(b.Y) + `" svg:width="` + cm(b.Width) + `" svg:height="` + cm(b.Height) + `"`
}

// turned is the position of a box turned clockwise about its center.
func turned(b presentation.Rect, rotation drawing.Angle) string {
	if rotation%21600000 == 0 {
		return position(b)
	}
	// ODF turns anticlockwise about the origin and then moves.
	a := -float64(rotation) / 60000 * math.Pi / 180
	sin, cos := math.Sincos(a)
	w, h := float64(b.Width)/2, float64(b.Height)/2
	x := float64(b.X) + w - (float64(w*cos) + float64(h*sin))
	y := float64(b.Y) + h - (float64(h*cos) - float64(w*sin))
	return ` svg:width="` + cm(b.Width) + `" svg:height="` + cm(b.Height) + `" draw:transform="rotate (` +
		strconv.FormatFloat(a, 'f', 13, 64) + ") translate (" + cm(drawing.EMU(math.Round(x))) + " " + cm(drawing.EMU(math.Round(y))) + `)"`
}

func (w *writer) notes(out *strings.Builder, n *presentation.Notes, master string) error {
	if n.Load() != nil {
		return nil
	}
	size := w.p.NotesSize()
	if size.CX <= 0 || size.CY <= 0 {
		size = drawing.Size{CX: 6858000, CY: 9144000}
	}
	res := n.Resolve()
	if sh := w.notesShape(n); sh != nil {
		t, ok := res.Text(sh)
		if !ok {
			return nil
		}
		text, err := w.text(place{res: res, pool: &w.auto, master: master, on: n}, sh, t)
		if err != nil {
			return err
		}
		// LibreOffice shows the notes of a frame that names a presentation
		// style.
		style := w.auto.add("presentation", master+"-notes", `<style:graphic-properties draw:fill="none" draw:stroke="none"/>`)
		box := presentation.Rect{X: size.CX / 10, Y: size.CY / 2, Width: size.CX * 8 / 10, Height: size.CY * 4 / 10}
		out.WriteString("<presentation:notes><draw:page-thumbnail" + position(presentation.Rect{X: size.CX / 10, Y: size.CY / 10,
			Width: size.CX * 8 / 10, Height: size.CY * 35 / 100}) + ` presentation:class="page"/><draw:frame presentation:style-name="` +
			style + `" presentation:class="notes"` + position(box) + "><draw:text-box>" + text + "</draw:text-box></draw:frame></presentation:notes>")
	}
	return nil
}

// notesShape returns the shape that holds the speaker notes: the body
// placeholder or, on a notes page without one, the first shape with text that
// is not a placeholder. OpenDocument holds no other text on a notes page.
func (w *writer) notesShape(n *presentation.Notes) *presentation.Shape {
	var body, plain *presentation.Shape
	others := false
	for sh := range n.Shapes() {
		ph, held := sh.Placeholder()
		switch {
		case held && ph.Type == presentation.PlaceholderBody && body == nil:
			body = sh
		case !held && sh.Text() != "" && plain == nil:
			plain = sh
		case !held && sh.Text() != "":
			others = true
		}
	}
	if others || body != nil && plain != nil {
		w.lose("notes-shapes", "text on a notes page outside the notes themselves is left out")
	}
	if body != nil {
		return body
	}
	return plain
}

func (w *writer) comments(out *strings.Builder, s *presentation.Slide) {
	one := func(c presentation.Comment) {
		x, y := drawing.EMU(max(0, min(c.X, 1<<30))*914400/576), drawing.EMU(max(0, min(c.Y, 1<<30))*914400/576)
		out.WriteString(`<officeooo:annotation svg:x="` + cm(x) + `" svg:y="` + cm(y) + `">`)
		if c.Author != "" {
			out.WriteString("<dc:creator>" + escape(c.Author) + "</dc:creator>")
		}
		if !c.Time.IsZero() {
			out.WriteString("<dc:date>" + c.Time.Format("2006-01-02T15:04:05") + "</dc:date>")
		}
		for _, line := range strings.Split(c.Text, "\n") {
			out.WriteString("<text:p>" + plainText(line) + "</text:p>")
		}
		out.WriteString("</officeooo:annotation>")
	}
	for _, c := range s.Comments() {
		one(c)
		for _, r := range c.Replies {
			w.lose("comment-replies", "replies to comments become comments of their own")
			one(r)
		}
	}
}

// Transitions of PresentationML by the smil:type and subtype that name them.
var smil = map[string][2]string{
	"fade": {"fade", "crossfade"}, "push": {"pushWipe", "fromRight"}, "wipe": {"barWipe", "leftToRight"},
	"cover": {"slideWipe", "fromRight"}, "split": {"barnDoorWipe", "vertical"}, "dissolve": {"dissolve", ""},
	"randomBar": {"randomBarWipe", "vertical"}, "wheel": {"pinWheelWipe", "oneBlade"},
	"checker": {"checkerBoardWipe", "across"}, "blinds": {"blindsWipe", "vertical"},
}

// transition returns the drawing-page attributes of the transition of a slide.
func (w *writer) transition(s *presentation.Slide) string {
	if !s.HasTransition() {
		return ""
	}
	t := s.Node().Child(nsP, "transition")
	if t.IsZero() {
		w.lose("transitions", "a transition is left out")
		return ""
	}
	out := ""
	switch speed, _ := t.Attr("", "spd"); speed {
	case "slow":
		out = ` presentation:transition-speed="slow"`
	case "med":
		out = ` presentation:transition-speed="medium"`
	}
	for e := range t.Elements() {
		if e.LocalName() == "sndAc" {
			w.lose("transition-sounds", "the sound of a transition is left out")
			continue
		}
		kind, ok := smil[e.LocalName()]
		if !ok || e.NamespaceURI() != nsP {
			w.lose("transitions", "a transition is left out")
			return ""
		}
		out += ` smil:type="` + kind[0] + `"`
		if kind[1] != "" {
			out += ` smil:subtype="` + kind[1] + `"`
		}
	}
	return out
}
