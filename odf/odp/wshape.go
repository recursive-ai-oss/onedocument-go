package odp

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"

	"recursiveai.org/go/onedocument/diag"
)

func (p place) colors() drawing.ColorContext { return p.res.Drawing().Colors(drawing.Color{}) }

// hex returns a colour as #rrggbb with its opacity in percent, "" for opaque.
func hex(c drawing.Color, ctx drawing.ColorContext) (string, string, bool) {
	v, ok := c.Resolve(ctx)
	if !ok {
		return "", "", false
	}
	opacity := ""
	if v.A != 255 {
		opacity = strconv.Itoa(int(math.Round(float64(v.A)*100/255))) + "%"
	}
	const digits = "0123456789abcdef"
	b := []byte{'#', digits[v.R>>4], digits[v.R&15], digits[v.G>>4], digits[v.G&15], digits[v.B>>4], digits[v.B&15]}
	return string(b), opacity, true
}

func attribute(name, value string) string {
	if value == "" {
		return ""
	}
	return " " + name + `="` + escape(value) + `"`
}

// fill returns the attributes of a fill; none says draw:fill="none" for a fill
// that is not set, which a shape needs because a program may otherwise paint
// its own.
func (w *writer) fill(f drawing.Fill, ctx drawing.ColorContext, picture *opc.Part, none bool) string {
	solid := func(c drawing.Color) string {
		v, opacity, ok := hex(c, ctx)
		if !ok {
			return ""
		}
		return ` draw:fill="solid" draw:fill-color="` + v + `"` + attribute("draw:opacity", opacity)
	}
	switch f.Kind {
	case drawing.SolidFill:
		return solid(f.Color)
	case drawing.GradientFill:
		if g := f.Gradient; g != nil && len(g.Stops) > 0 {
			return w.gradient(g, ctx)
		}
	case drawing.PatternFill:
		w.lose("patterns", "a patterned fill becomes a plain one")
		if f.Pattern != nil {
			return solid(f.Pattern.Foreground)
		}
	case drawing.PictureFill:
		if picture != nil {
			if data, err := picture.Data(); err == nil {
				if name, err := w.picture(data); err == nil && name != "" {
					image := w.define("draw:fill-image", "Image", ` xlink:href="`+name+`" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad"/>`)
					repeat := "stretch"
					if f.Picture != nil && f.Picture.Tile != nil {
						repeat = "repeat"
					}
					return ` draw:fill="bitmap" draw:fill-image-name="` + image + `" style:repeat="` + repeat + `"`
				}
			}
		}
		w.lose("pictures", "a picture used as a fill is left out")
	case drawing.FillUnset:
		if !none {
			return ""
		}
	}
	if none || f.Kind == drawing.NoFill {
		return ` draw:fill="none"`
	}
	return ""
}

func (w *writer) gradient(g *drawing.Gradient, ctx drawing.ColorContext) string {
	first, opacity, ok1 := hex(g.Stops[0].Color, ctx)
	last, _, ok2 := hex(g.Stops[len(g.Stops)-1].Color, ctx)
	if !ok1 || !ok2 {
		return ""
	}
	style := "linear"
	if g.Path != "" {
		style = "radial"
		first, last = last, first
	} else if len(g.Stops) == 3 && g.Stops[0].Color.XML() == g.Stops[2].Color.XML() {
		style = "axial"
		if v, _, ok := hex(g.Stops[1].Color, ctx); ok {
			first, last = v, first
		}
	} else if len(g.Stops) > 2 {
		w.lose("gradient-stops", "a gradient keeps only its first and last colors")
	}
	angle := math.Mod(90-float64(g.Angle)/60000+720, 360)
	name := w.define("draw:gradient", "Gradient", ` draw:style="`+style+`" draw:start-color="`+first+`" draw:end-color="`+last+
		`" draw:angle="`+strconv.FormatFloat(angle, 'f', -1, 64)+`deg" draw:border="0%"/>`)
	return ` draw:fill="gradient" draw:fill-gradient-name="` + name + `"` + attribute("draw:opacity", opacity)
}

var markers = map[string]struct{ name, path, box string }{
	"triangle": {"Arrow", "M10 0l-10 30h20z", "0 0 20 30"},
	"stealth":  {"Stealth_20_Arrow", "M10 0l-10 30 10-10 10 10z", "0 0 20 30"},
	"diamond":  {"Diamond", "M10 0l10 10-10 10-10-10z", "0 0 20 20"},
	"oval":     {"Circle", "M10 0c5.5 0 10 4.5 10 10s-4.5 10-10 10-10-4.5-10-10 4.5-10 10-10z", "0 0 20 20"},
	"arrow":    {"Line_20_Arrow", "M10 0l-10 28 3 2 7-20 7 20 3-2z", "0 0 20 30"},
}

// line returns the attributes of an outline.
func (w *writer) line(l drawing.Line, ctx drawing.ColorContext) string {
	l = l.Resolve(ctx)
	if l.Fill.Kind == drawing.NoFill || l.Fill.Kind == drawing.FillUnset {
		return ` draw:stroke="none"`
	}
	color := l.Fill.Color
	if l.Fill.Kind == drawing.GradientFill && l.Fill.Gradient != nil && len(l.Fill.Gradient.Stops) > 0 {
		w.lose("gradient-lines", "a graded line becomes a plain one")
		color = l.Fill.Gradient.Stops[0].Color
	}
	v, opacity, ok := hex(color, ctx)
	if !ok {
		v = "#000000"
	}
	width := l.Width.Or(9525)
	out := ` svg:stroke-width="` + cm(width) + `" svg:stroke-color="` + v + `"` + attribute("svg:stroke-opacity", opacity)
	if dash := l.Dash.Or("solid"); dash != "solid" || len(l.CustomDash) > 0 {
		length, dots := "400%", ""
		switch dash {
		case "dot", "sysDot":
			length = "100%"
		case "dashDot", "lgDashDot", "sysDashDot", "sysDashDotDot", "lgDashDotDot":
			dots = ` draw:dots2="1" draw:dots2-length="100%"`
		}
		name := w.define("draw:stroke-dash", "Dash", ` draw:style="rect" draw:dots1="1" draw:dots1-length="`+length+`"`+dots+` draw:distance="300%"/>`)
		out = ` draw:stroke="dash" draw:stroke-dash="` + name + `"` + out
	} else {
		out = ` draw:stroke="solid"` + out
	}
	for _, end := range [...]struct {
		attr string
		kind drawing.Opt[string]
	}{{"start", l.Head.Type}, {"end", l.Tail.Type}} {
		m, ok := markers[end.kind.Or("none")]
		if !ok {
			continue
		}
		if _, done := w.named["marker"+m.name]; !done {
			w.named["marker"+m.name] = m.name
			w.common.WriteString(`<draw:marker draw:name="` + m.name + `" svg:viewBox="` + m.box + `" svg:d="` + m.path + `"/>`)
		}
		out += " draw:marker-" + end.attr + `="` + m.name + `" draw:marker-` + end.attr + `-width="` + cm(max(width*3, 76200)) + `"`
	}
	return out
}

func (w *writer) shadow(e drawing.Effects, ctx drawing.ColorContext) string {
	if e.Glow != nil || e.InnerShadow != nil || e.PresetShadow != nil || e.Reflection != nil || e.Blur != nil ||
		e.SoftEdge.Set || e.Graph != nil || e.FillOverlay != nil {
		w.lose("effects", "effects other than a shadow are left out")
	}
	s := e.OuterShadow
	if s == nil {
		return ""
	}
	v, opacity, ok := hex(s.Color, ctx)
	if !ok {
		v = "#808080"
	}
	sin, cos := math.Sincos(float64(s.Direction) / 60000 * math.Pi / 180)
	return ` draw:shadow="visible" draw:shadow-offset-x="` + cm(drawing.EMU(math.Round(float64(s.Distance)*cos))) +
		`" draw:shadow-offset-y="` + cm(drawing.EMU(math.Round(float64(s.Distance)*sin))) + `" draw:shadow-color="` + v + `"` +
		attribute("draw:shadow-opacity", opacity) + ` loext:shadow-blur="` + cm(s.Blur) + `"`
}

// body returns the graphic attributes of how text sits in its box.
func body(b drawing.BodyProperties) string {
	out := ` fo:padding-left="` + cm(b.InsetLeft.Or(91440)) + `" fo:padding-top="` + cm(b.InsetTop.Or(45720)) +
		`" fo:padding-right="` + cm(b.InsetRight.Or(91440)) + `" fo:padding-bottom="` + cm(b.InsetBottom.Or(45720)) + `"`
	out += ` draw:textarea-vertical-align="` + map[string]string{"ctr": "middle", "b": "bottom", "t": "top"}[b.Anchor.Or("t")] + `"`
	if b.Wrap.Or("square") == "none" {
		out += ` fo:wrap-option="no-wrap"`
	} else {
		out += ` fo:wrap-option="wrap"`
	}
	grow, shrink := "false", "false"
	switch b.Autofit.Value.Kind {
	case drawing.AutofitShape:
		if b.Autofit.Set {
			grow = "true"
		}
	case drawing.AutofitShrink:
		if b.Autofit.Set {
			shrink = "true"
		}
	}
	return out + ` draw:auto-grow-height="` + grow + `" draw:auto-grow-width="false" style:shrink-to-fit="` + shrink + `"`
}

// transform is where a shape is, on the slide.
func transform(at place, sh *presentation.Shape, a drawing.Shape) (presentation.Rect, drawing.Angle, bool) {
	t := a.Transform
	var b presentation.Rect
	ok := false
	if a.HasTransform && t.Offset.Set && t.Extent.Set {
		b, ok = presentation.Rect{X: t.Offset.Value.X, Y: t.Offset.Value.Y, Width: t.Extent.Value.CX, Height: t.Extent.Value.CY}, true
	}
	// A member of a group is written where it lands on the slide.
	if p := sh.Node().Parent(); p.Is(nsP, "grpSp") {
		if r, found := sh.SlideBounds(); found {
			b, ok = r, true
		}
	}
	return b, t.Rotation, ok
}

func (w *writer) shape(out *strings.Builder, at place, sh *presentation.Shape, depth int) error {
	if depth > maxDepth {
		return tooDeep()
	}
	if err := w.c.stop.Step(); err != nil {
		return err
	}
	if w.chars += 256; w.chars > maxChars {
		return limits.Exceeded("MaxParts", maxChars/256, diag.Location{})
	}
	if sh.Hidden() {
		w.lose("hidden-shapes", "a hidden shape is left out")
		return nil
	}
	switch sh.Kind() {
	case presentation.KindGroup:
		var members strings.Builder
		for c := range sh.Shapes() {
			if err := w.shape(&members, at, c, depth+1); err != nil {
				return err
			}
		}
		if t, ok := sh.Properties().Transform(); ok && t.Rotation != 0 {
			w.lose("group-rotation", "the rotation of a group is left out")
		}
		if members.Len() > 0 {
			out.WriteString(`<draw:g` + attribute("draw:name", sh.Name()) + ">" + titles(sh) + members.String() + "</draw:g>")
		}
		return nil
	case presentation.KindTable:
		return w.table(out, at, sh)
	case presentation.KindChart:
		return w.chart(out, at, sh)
	case presentation.KindDiagram, presentation.KindGraphicFrame, presentation.KindContentPart,
		presentation.KindOLEObject:
		w.lose("objects", "a chart, diagram or embedded object is left out")
		return nil
	}

	a := at.res.Shape(sh)
	ctx := at.colors()
	box, rotation, ok := transform(at, sh, a)
	if !ok {
		w.lose("positions", "a shape without a place is put at the top left")
		box = presentation.Rect{Width: 914400, Height: 914400}
	}
	ph, isPH := sh.Placeholder()
	picture := at.res.FillPicture(sh)
	graphic := w.fill(a.Fill, ctx, picture, true) + w.line(a.Line, ctx) + w.shadow(a.Effects, ctx)

	var text string
	var props drawing.BodyProperties
	if t, has := at.res.Text(sh); has {
		var err error
		if text, err = w.text(at, sh, t); err != nil {
			return err
		}
		props = t.Body
		if t.Body.Vertical.Or("horz") != "horz" {
			w.lose("vertical-text", "text that runs vertically is written across")
		}
		if t.Body.Columns.Or(1) > 1 {
			w.lose("columns", "text in columns is written as one")
		}
		graphic += body(props)
	}
	click := w.click(at, sh)

	// style names the graphic style, or for a placeholder the presentation
	// style over that of its master page.
	style := func() string {
		g := "<style:graphic-properties" + graphic + "/>"
		if isPH && !strings.HasPrefix(at.master, "\x00") && at.pool == &w.auto {
			parent := map[string]string{"title": "title", "ctrTitle": "title", "body": "outline1", "obj": "outline1",
				"subTitle": "subtitle"}[string(ph.Type)]
			if parent != "" {
				return ` presentation:style-name="` + at.pool.add("presentation", at.master+"-"+parent, g) + `"`
			}
		}
		return ` draw:style-name="` + at.pool.add("graphic", "", g) + `"`
	}
	class := ""
	if isPH && at.pool == &w.auto {
		class = map[string]string{"title": "title", "ctrTitle": "title", "body": "outline", "obj": "outline",
			"subTitle": "subtitle", "pic": "graphic"}[string(ph.Type)]
	}
	head := attribute("draw:name", sh.Name()) + at.identity(sh)

	if sh.Kind() == presentation.KindPicture {
		return w.pictureShape(out, sh, head+style()+attribute("presentation:class", class), box, rotation, a.Transform, click)
	}

	preset, _ := a.Geometry.Attr("", "prst")
	custom := a.Geometry.LocalName() == "custGeom"
	if sh.Kind() == presentation.KindConnector || preset == "line" {
		w.connector(out, at, sh, head+style(), preset, box, rotation, a.Transform, click+text)
		return nil
	}
	textBox := false
	if nv := sh.Node().Child(nsP, "nvSpPr").Child(nsP, "cNvSpPr"); !nv.IsZero() {
		v, _ := nv.Attr("", "txBox")
		textBox = v == "1" || v == "true"
	}
	if (textBox || class != "" || preset == "") && !custom && (preset == "" || preset == "rect") {
		if class != "" {
			head += attribute("presentation:class", class)
			if !strings.Contains(text, "</text:span>") && !strings.Contains(text, "<text:s") {
				head += ` presentation:placeholder="true"`
				text = ""
			}
		}
		out.WriteString("<draw:frame" + head + style() + turned(box, rotation) + "><draw:text-box>" + text + "</draw:text-box>" +
			click + titles(sh) + "</draw:frame>")
		return nil
	}

	geometry := w.geometry(a, box)
	mirror := ""
	if a.Transform.FlipH {
		mirror += ` draw:mirror-horizontal="true"`
	}
	if a.Transform.FlipV {
		mirror += ` draw:mirror-vertical="true"`
	}
	geometry = strings.Replace(geometry, "<draw:enhanced-geometry", "<draw:enhanced-geometry"+mirror, 1)
	out.WriteString("<draw:custom-shape" + head + attribute("presentation:class", class) + style() + turned(box, rotation) + ">" +
		titles(sh) + click + text + geometry + "</draw:custom-shape>")
	return nil
}

func titles(sh *presentation.Shape) string {
	description, title := sh.AltText()
	out := ""
	if title != "" {
		out += "<svg:title>" + escape(title) + "</svg:title>"
	}
	if description != "" {
		out += "<svg:desc>" + escape(description) + "</svg:desc>"
	}
	return out
}

// click writes what a click on a shape does.
func (w *writer) click(at place, sh *presentation.Shape) string {
	l, ok := sh.Link()
	if !ok {
		return ""
	}
	action, href := "", ""
	_, jump, _ := strings.Cut(l.Action, "jump=")
	switch {
	case l.Slide != nil:
		action, href = "show", "#"+w.slideNames[l.Slide]
	case jump != "":
		action = map[string]string{"nextslide": "next-page", "previousslide": "previous-page", "firstslide": "first-page",
			"lastslide": "last-page"}[jump]
	case l.URL != "" && safeScheme(l.URL):
		action, href = "document", l.URL
	}
	if action == "" {
		w.lose("actions", "what a click on a shape does is left out")
		return ""
	}
	x := ""
	if href != "" {
		x = ` xlink:type="simple" xlink:href="` + escape(href) + `"`
	}
	return `<office:event-listeners><presentation:event-listener script:event-name="dom:click" presentation:action="` + action + `"` +
		x + "/></office:event-listeners>"
}

func (w *writer) pictureShape(out *strings.Builder, sh *presentation.Shape, head string, box presentation.Rect,
	rotation drawing.Angle, t drawing.Transform, click string) error {
	var name string
	if part := sh.Picture(); part != nil {
		data, err := part.Data()
		if err != nil {
			return err
		}
		if name, err = w.picture(data); err != nil {
			return err
		}
	}
	if name == "" {
		if sh.LinkedPicture() != "" {
			w.lose("linked-pictures", "a linked picture is left out")
		} else {
			w.lose("pictures", "a picture that is missing is left out")
		}
		return nil
	}
	if b := drawing.ParseFill(sh.Node().Child(nsP, "blipFill")).Picture; b != nil && b.Source.Value != (drawing.RelativeRect{}) {
		w.lose("cropping", "a cropped picture is shown whole")
	}
	if t.FlipH || t.FlipV {
		w.lose("flipped-pictures", "a mirrored picture is shown as it is")
	}
	out.WriteString("<draw:frame" + head + turned(box, rotation) + `><draw:image xlink:href="` + name +
		`" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad"/>` + click + titles(sh) + "</draw:frame>")
	return nil
}

// connector writes a line, or a connector between shapes.
func (w *writer) connector(out *strings.Builder, at place, sh *presentation.Shape, head, preset string, box presentation.Rect,
	rotation drawing.Angle, t drawing.Transform, inner string) {
	x1, y1, x2, y2 := float64(box.X), float64(box.Y), float64(box.X+box.Width), float64(box.Y+box.Height)
	if t.FlipH {
		x1, x2 = x2, x1
	}
	if t.FlipV {
		y1, y2 = y2, y1
	}
	if rotation != 0 {
		sin, cos := math.Sincos(float64(rotation) / 60000 * math.Pi / 180)
		cx, cy := float64(box.X)+float64(box.Width)/2, float64(box.Y)+float64(box.Height)/2
		turn := func(x, y float64) (float64, float64) {
			dx, dy := x-cx, y-cy
			return cx + float64(dx*cos) - float64(dy*sin), cy + float64(dx*sin) + float64(dy*cos)
		}
		x1, y1 = turn(x1, y1)
		x2, y2 = turn(x2, y2)
	}
	length := func(v float64) string { return cm(drawing.EMU(math.Round(v))) }
	ends := ` svg:x1="` + length(x1) + `" svg:y1="` + length(y1) + `" svg:x2="` + length(x2) + `" svg:y2="` + length(y2) + `"`
	element := "draw:line"
	start, end := sh.Connections()
	if start.Shape != 0 || end.Shape != 0 || preset != "line" && preset != "straightConnector1" {
		element = "draw:connector"
		kind := "standard"
		switch {
		case strings.HasPrefix(preset, "curved"):
			kind = "curve"
		case preset == "straightConnector1" || preset == "line":
			kind = "line"
		}
		ends += ` draw:type="` + kind + `"`
		// The schema asks a connector for a view box, here its extent in
		// hundredths of a millimetre; the route is left to the reader.
		extent := func(a, b float64) string { return strconv.FormatInt(max(1, int64(math.Round(math.Abs(b-a)/360))), 10) }
		ends += ` svg:viewBox="0 0 ` + extent(x1, x2) + " " + extent(y1, y2) + `"`
		for _, c := range [...]struct {
			name string
			to   presentation.Connection
		}{{"start", start}, {"end", end}} {
			if c.to.Shape == 0 {
				continue
			}
			site := int(c.to.Site)
			if site == 1 || site == 3 {
				site = 4 - site
			}
			ends += " draw:" + c.name + `-shape="` + at.id(c.to.Shape) + `" draw:` + c.name +
				`-glue-point="` + strconv.Itoa(site) + `"`
		}
	}
	out.WriteString("<" + element + head + ends + ">" + titles(sh) + inner + "</" + element + ">")
}

// geometry writes the outline of a shape as an enhanced geometry. A program
// draws from the path, so it is written out beside the preset's name.
func (w *writer) geometry(a drawing.Shape, box presentation.Rect) string {
	rectangle := `<draw:enhanced-geometry svg:viewBox="0 0 21600 21600" draw:type="rectangle" draw:enhanced-path="M 0 0 L 21600 0 21600 21600 0 21600 Z N"/>`
	if a.Geometry.IsZero() {
		return rectangle
	}
	g, adjust, err := drawing.GeometryOf(a.Geometry, w.c.lim)
	if err != nil || g == nil {
		w.lose("shapes", "an outline that cannot be worked out becomes a rectangle")
		return rectangle
	}
	// The view box counts in hundredths of a millimetre.
	outline := g.Evaluate(max(box.Width, 1), max(box.Height, 1), adjust)
	unit := func(v float64) string { return strconv.FormatInt(int64(math.Round(v/360)), 10) }
	var path strings.Builder
	for _, p := range outline.Paths {
		last := byte(0)
		command := func(c byte, points ...drawing.PointF) {
			if c != last || c == 'Z' {
				path.WriteString(" " + string(c))
				last = c
			}
			for _, pt := range points {
				path.WriteString(" " + unit(pt.X) + " " + unit(pt.Y))
			}
		}
		if p.Fill == "none" {
			path.WriteString(" F")
		}
		if !p.Stroke {
			path.WriteString(" S")
		}
		for _, s := range p.Segments {
			switch s.Op {
			case drawing.MoveTo:
				last = 0
				command('M', s.Points[0])
			case drawing.LineTo:
				command('L', s.Points[0])
			case drawing.QuadTo:
				command('Q', s.Points[0], s.Points[1])
			case drawing.CubicTo:
				command('C', s.Points[0], s.Points[1], s.Points[2])
			case drawing.ClosePath:
				command('Z')
			}
		}
		path.WriteString(" N")
		if path.Len() > 1<<16 {
			w.lose("shapes", "an outline that is too long becomes a rectangle")
			return rectangle
		}
	}
	kind, modifiers := "non-primitive", ""
	if preset, ok := a.Geometry.Attr("", "prst"); ok {
		kind = "ooxml-" + preset
		given := map[string]string{}
		for _, v := range adjust {
			given[v.Name] = v.Formula
		}
		// The modifiers are the adjust values of the preset in order.
		if defaults, ok := drawing.LookupPreset(preset); ok {
			var values []string
			for _, d := range defaults.Adjustments() {
				formula := d.Formula
				if v, ok := given[d.Name]; ok {
					formula = v
				}
				value, ok := strings.CutPrefix(formula, "val ")
				if _, err := strconv.ParseInt(value, 10, 64); !ok || err != nil {
					values = nil
					break
				}
				values = append(values, value)
			}
			modifiers = strings.Join(values, " ")
		}
	}
	return `<draw:enhanced-geometry svg:viewBox="0 0 ` + unit(float64(max(box.Width, 1))) + " " + unit(float64(max(box.Height, 1))) +
		`" draw:type="` + escape(kind) + `"` + attribute("draw:modifiers", modifiers) + ` draw:enhanced-path="` +
		strings.TrimSpace(path.String()) + `"/>`
}

// id is how a connector names a shape of the slide.
func (p place) id(shape uint32) string {
	return p.prefix + strconv.FormatUint(uint64(shape), 10)
}

// identity gives a shape that a connector names its ids.
func (p place) identity(sh *presentation.Shape) string {
	if !p.joined[sh.ID()] {
		return ""
	}
	id := p.id(sh.ID())
	return ` xml:id="` + id + `" draw:id="` + id + `"`
}

// joinedShapes are the shapes that connectors are attached to.
func joinedShapes(n markup.Node) map[uint32]bool {
	out := map[uint32]bool{}
	for d := range n.Descendants() {
		if d.Is(nsA, "stCxn") || d.Is(nsA, "endCxn") {
			v, _ := d.Attr("", "id")
			if id, err := strconv.ParseUint(v, 10, 32); err == nil {
				out[uint32(id)] = true
			}
		}
	}
	return out
}
