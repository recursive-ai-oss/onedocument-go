package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/raster"

	"recursiveai.org/go/onedocument/diag"
)

// SVGText says how the text of an SVG file is written.
type SVGText uint8

// The ways to write text.
const (
	// SVGAuto writes text as text where a viewer shows it glyph for glyph,
	// which keeps it searchable, and as outlines otherwise: ligatures, marks
	// and right-to-left scripts.
	SVGAuto SVGText = iota
	// SVGTextAlways writes all text as text.
	SVGTextAlways
	// SVGOutlines writes all text as the outlines of its glyphs. A font that
	// forbids embedding is written as text.
	SVGOutlines
)

// SVGOptions say how an SVG file is written. The zero value is a tagged file
// on white paper whose width and height are those of the page at 96 pixels to
// the inch.
type SVGOptions struct {
	// DPI scales the width and height of the file, not what is in it; 0
	// means 96, and it may be 1 to [MaxDPI].
	DPI  float64
	Text SVGText
	// Untagged leaves out roles and descriptions.
	Untagged bool
	// Transparent leaves the paper out.
	Transparent bool
}

// maxSVGBytes bounds one SVG file.
const maxSVGBytes = 256 << 20

// WriteSVG writes page i, counted from 0, as an SVG 1.1 file. Pictures are
// inside it, links are as far as [Painter.Link] allows, and fonts are named, not
// embedded. The same document and options give the same bytes. It fails with
// [diag.ErrInvalid] for a page that does not exist or an option out of range
// and with [diag.ErrLimit] for a file over 256 MiB.
func (d *Document) WriteSVG(w io.Writer, i int, o SVGOptions) error {
	return d.WriteSVGContext(context.Background(), w, i, o)
}

// WriteSVGContext is [Document.WriteSVG], stopping with the context's error
// when the context ends.
func (d *Document) WriteSVGContext(ctx context.Context, w io.Writer, i int, o SVGOptions) error {
	if i < 0 || i >= len(d.Pages) {
		return diag.NewError(diag.ErrInvalid, "render.page", diag.Location{}, "there is no such page")
	}
	if !(o.DPI == 0 || o.DPI >= 1 && o.DPI <= MaxDPI) {
		return invalid("the resolution is not between 1 and 2400")
	}
	if o.Text > SVGOutlines {
		return invalid("there is no such way to write text")
	}
	if o.DPI == 0 {
		o.DPI = 96
	}
	page := d.Pages[i]
	s := &svgWriter{d: d, o: o, l: page.List, ids: map[onerender.ImageHandle]string{}}
	width, height := px(page.Width), px(page.Height)
	items := page.List.Items()
	for k := range items {
		if k&255 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		s.item(k, &items[k])
		if s.body.Len()+s.defs.Len() > maxSVGBytes {
			return diag.NewError(diag.ErrLimit, "render.svg-size", diag.Location{}, "the SVG file would be too large")
		}
	}
	var out bytes.Buffer
	out.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="` + number(width*o.DPI/96) +
		`" height="` + number(height*o.DPI/96) + `" viewBox="0 0 ` + number(width) + " " + number(height) + `"`)
	if d.Language != "" {
		out.WriteString(` xml:lang="` + escapeXML(d.Language) + `"`)
	}
	out.WriteString(">")
	if d.Title != "" && !o.Untagged {
		out.WriteString("<title>" + escapeXML(d.Title) + "</title>")
	}
	if s.defs.Len() > 0 {
		out.WriteString("<defs>")
		out.Write(s.defs.Bytes())
		out.WriteString("</defs>")
	}
	if !o.Transparent {
		out.WriteString(`<rect width="` + number(width) + `" height="` + number(height) + `" fill="#FFFFFF"/>`)
	}
	out.Write(s.body.Bytes())
	out.WriteString("</svg>\n")
	_, err := w.Write(out.Bytes())
	return err
}

type svgWriter struct {
	d          *Document
	o          SVGOptions
	l          *onerender.DisplayList
	body, defs bytes.Buffer
	ids        map[onerender.ImageHandle]string // data URIs of pictures
	n          int
	open       []string // what closes each open element
	// masks holds what was being written while the layers of a mask are.
	masks []*svgMask
}

type svgMask struct {
	id      string
	outside bytes.Buffer
	applied bool
	saved   bool
}

func (s *svgWriter) id() string {
	s.n++
	return "i" + strconv.Itoa(s.n)
}

func (s *svgWriter) push(start, end string) {
	s.body.WriteString(start)
	s.open = append(s.open, end)
}

func (s *svgWriter) pop() {
	if n := len(s.open); n > 0 {
		s.body.WriteString(s.open[n-1])
		s.open = s.open[:n-1]
	}
}

// startContent ends the layers of a mask that has just been described, when
// something else follows them.
func (s *svgWriter) startContent() {
	if n := len(s.masks); n > 0 && !s.masks[n-1].applied {
		m := s.masks[n-1]
		m.applied = true
		s.defs.WriteString(`<mask id="` + m.id + `" maskUnits="userSpaceOnUse" x="-100000" y="-100000" width="200000" height="200000" style="mask-type:alpha">`)
		s.defs.Write(s.body.Bytes())
		s.defs.WriteString("</mask>")
		s.body.Reset()
		s.body.Write(m.outside.Bytes())
		s.body.WriteString(`<g mask="url(#` + m.id + `)">`)
	}
}

func (s *svgWriter) item(k int, it *onerender.Item) {
	if it.Kind != onerender.ItemPushMaskLayer && it.Kind != onerender.ItemPopMaskLayer {
		// Inside a layer the body holds the layer itself.
		if n := len(s.masks); n > 0 && !s.masks[n-1].applied && !s.inLayer(k) {
			s.startContent()
		}
	}
	switch it.Kind {
	case onerender.ItemFillRect, onerender.ItemFillRoundedRect:
		s.body.WriteString(`<rect x="` + number(it.Rect.X) + `" y="` + number(it.Rect.Y) + `" width="` + number(it.Rect.W) +
			`" height="` + number(it.Rect.H) + `"` + s.fill(it.Paint) + "/>")
	case onerender.ItemFillPath:
		rule := ""
		if it.Rule == onerender.FillEvenOdd {
			rule = ` fill-rule="evenodd"`
		}
		s.body.WriteString(`<path d="` + pathData(s.l.PathOf(k)) + `"` + rule + s.fill(it.Paint) + "/>")
	case onerender.ItemImage:
		s.image(k, it.Rect)
	case onerender.ItemGlyphRun:
		s.text(k)
	case onerender.ItemPushTransform:
		m := it.Matrix
		values := make([]string, len(m))
		for i, v := range m {
			values[i] = number(v)
		}
		s.push(`<g transform="matrix(`+strings.Join(values, " ")+`)">`, "</g>")
	case onerender.ItemPushClipRect, onerender.ItemPushClipRRect, onerender.ItemPushClipPath:
		id := s.id()
		s.defs.WriteString(`<clipPath id="` + id + `" clipPathUnits="userSpaceOnUse">`)
		if it.Kind == onerender.ItemPushClipPath {
			rule := ""
			if it.Rule == onerender.FillEvenOdd {
				rule = ` clip-rule="evenodd"`
			}
			s.defs.WriteString(`<path d="` + pathData(s.l.PathOf(k)) + `"` + rule + "/>")
		} else {
			s.defs.WriteString(`<rect x="` + number(it.Rect.X) + `" y="` + number(it.Rect.Y) + `" width="` + number(it.Rect.W) +
				`" height="` + number(it.Rect.H) + `"/>`)
		}
		s.defs.WriteString("</clipPath>")
		s.push(`<g clip-path="url(#`+id+`)">`, "</g>")
	case onerender.ItemPushGroup:
		s.push(`<g opacity="`+number(it.Opacity)+`">`, "</g>")
	case onerender.ItemPushFilter:
		id := s.id()
		s.defs.WriteString(`<filter id="` + id + `" x="-100%" y="-100%" width="300%" height="300%" color-interpolation-filters="sRGB">`)
		for _, op := range s.l.FilterOf(k) {
			if op.Kind == onerender.FilterBlur {
				s.defs.WriteString(`<feGaussianBlur stdDeviation="` + number(op.A) + `"/>`)
			}
		}
		s.defs.WriteString("</filter>")
		s.push(`<g filter="url(#`+id+`)">`, "</g>")
	case onerender.ItemPushMask:
		s.masks = append(s.masks, &svgMask{id: s.id()})
	case onerender.ItemPushMaskLayer:
		if n := len(s.masks); n > 0 {
			if m := s.masks[n-1]; !m.saved {
				m.saved = true
				m.outside.Write(s.body.Bytes())
				s.body.Reset()
			}
		}
	case onerender.ItemPopMaskLayer:
	case onerender.ItemPopMask:
		if n := len(s.masks); n > 0 {
			s.masks = s.masks[:n-1]
			s.body.WriteString("</g>")
		}
	case onerender.ItemBeginTag:
		s.tag(s.l.TagOf(k))
	case onerender.ItemPopClip, onerender.ItemPopTransform, onerender.ItemPopGroup, onerender.ItemPopFilter, onerender.ItemEndTag:
		s.pop()
	}
}

// inLayer reports whether item k lies inside a layer of a mask.
func (s *svgWriter) inLayer(k int) bool {
	items := s.l.Items()
	for p := items[k].Parent; p >= 0; p = items[p].Parent {
		switch items[p].Kind {
		case onerender.ItemPushMaskLayer:
			return true
		case onerender.ItemPushMask:
			return false
		}
	}
	return false
}

func (s *svgWriter) tag(t *onerender.TagData) {
	if t == nil {
		s.push("", "")
		return
	}
	if link, ok := link(t.Link, s.d.localLinks); ok && t.Role == onerender.TagLink {
		s.push(`<a href="`+escapeXML(link)+`">`, "</a>")
		return
	}
	if s.o.Untagged {
		s.push("", "")
		return
	}
	var attrs, title string
	switch level := strings.TrimPrefix(t.Element, "h"); {
	case t.Role == onerender.TagFigure:
		attrs = ` role="img"`
		if t.Alt != "" {
			attrs += ` aria-label="` + escapeXML(t.Alt) + `"`
			title = "<title>" + escapeXML(t.Alt) + "</title>"
		}
	case len(level) == 1 && level >= "1" && level <= "9":
		attrs = ` role="heading" aria-level="` + level + `"`
	case t.Role == onerender.TagTable:
		attrs = ` role="table"`
	case t.Role == onerender.TagTR:
		attrs = ` role="row"`
	case t.Role == onerender.TagTD || t.Role == onerender.TagTH:
		attrs = ` role="cell"`
	case t.Role == onerender.TagL:
		attrs = ` role="list"`
	case t.Role == onerender.TagLI:
		attrs = ` role="listitem"`
	}
	if t.Lang != "" {
		attrs += ` xml:lang="` + escapeXML(t.Lang) + `"`
	}
	if attrs == "" {
		s.push("", "")
		return
	}
	s.push("<g"+attrs+">"+title, "</g>")
}

// fill is the fill attributes of a paint.
func (s *svgWriter) fill(p onerender.Paint) string {
	if p.Kind == onerender.PaintSolid {
		return colorAttrs("fill", "fill-opacity", p.Color)
	}
	g, stops := s.l.GradientOf(p.Gradient)
	if g == nil || len(stops) == 0 {
		return ` fill="none"`
	}
	id := s.id()
	element := "linearGradient"
	if g.Kind == onerender.PaintRadial {
		element = "radialGradient"
		radius := math.Hypot(g.To[0]-g.From[0], g.To[1]-g.From[1])
		s.defs.WriteString(`<radialGradient id="` + id + `" gradientUnits="userSpaceOnUse" cx="` + number(g.From[0]) +
			`" cy="` + number(g.From[1]) + `" r="` + number(radius) + `"`)
	} else {
		s.defs.WriteString(`<linearGradient id="` + id + `" gradientUnits="userSpaceOnUse" x1="` + number(g.From[0]) +
			`" y1="` + number(g.From[1]) + `" x2="` + number(g.To[0]) + `" y2="` + number(g.To[1]) + `"`)
	}
	if g.Repeating {
		s.defs.WriteString(` spreadMethod="repeat"`)
	}
	s.defs.WriteString(">")
	for _, stop := range stops {
		s.defs.WriteString(`<stop offset="` + number(stop.Offset) + `"` + colorAttrs("stop-color", "stop-opacity", stop.Color) + "/>")
	}
	s.defs.WriteString("</" + element + ">")
	return ` fill="url(#` + id + `)"`
}

func colorAttrs(name, opacity string, c onerender.Color) string {
	const digits = "0123456789ABCDEF"
	hex := []byte{'#'}
	for _, v := range []float32{c.R, c.G, c.B} {
		n := int(math.Round(float64(max(0, min(v, 1))) * 255))
		hex = append(hex, digits[n>>4], digits[n&15])
	}
	out := " " + name + `="` + string(hex) + `"`
	if c.A < 1 {
		out += " " + opacity + `="` + number(float64(max(0, c.A))) + `"`
	}
	return out
}

func (s *svgWriter) picture(h onerender.ImageHandle) (uri string, w, ht int, ok bool) {
	w, ht, rgba, ok := s.d.ImagePixels(h)
	if !ok || w <= 0 || ht <= 0 || len(rgba) < 4*w*ht {
		return "", 0, 0, false
	}
	if uri = s.ids[h]; uri == "" {
		var b bytes.Buffer
		// The pixels of a display list are not premultiplied.
		if err := raster.EncodePNG(&b, &image.NRGBA{Pix: rgba, Stride: 4 * w, Rect: image.Rect(0, 0, w, ht)}); err != nil {
			return "", 0, 0, false
		}
		uri = "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
		s.ids[h] = uri
	}
	return uri, w, ht, true
}

func (s *svgWriter) image(k int, dst onerender.Rect) {
	data := s.l.ImageOf(k)
	if data == nil {
		return
	}
	uri, w, h, ok := s.picture(data.Image)
	if !ok {
		return
	}
	style := ""
	if data.Sampling == onerender.SamplePixelated {
		style = ` style="image-rendering:pixelated"`
	}
	place := func(x, y float64) string {
		return ` x="` + number(x) + `" y="` + number(y) + `" width="` + number(dst.W) + `" height="` + number(dst.H) + `"`
	}
	picture := func(x, y float64) string {
		src := data.Src
		if src.W > 0 && src.H > 0 && (src.X != 0 || src.Y != 0 || src.W != float64(w) || src.H != float64(h)) {
			return "<svg" + place(x, y) + ` viewBox="` + number(src.X) + " " + number(src.Y) + " " + number(src.W) + " " + number(src.H) +
				`" preserveAspectRatio="none"><image width="` + strconv.Itoa(w) + `" height="` + strconv.Itoa(h) + `"` +
				style + ` href="` + uri + `"/></svg>`
		}
		return "<image" + place(x, y) + ` preserveAspectRatio="none"` + style + ` href="` + uri + `"/>`
	}
	if !data.Tiled {
		s.body.WriteString(picture(dst.X, dst.Y))
		return
	}
	id := s.id()
	s.defs.WriteString(`<pattern id="` + id + `" patternUnits="userSpaceOnUse"` + place(dst.X, dst.Y) + ">" + picture(0, 0) + "</pattern>")
	a := data.TileArea
	s.body.WriteString(`<rect x="` + number(a.X) + `" y="` + number(a.Y) + `" width="` + number(a.W) + `" height="` + number(a.H) +
		`" fill="url(#` + id + `)"/>`)
}

// restricted reports whether the OS/2 table of the font forbids embedding,
// which outlines in a file would do.
func restricted(f *onefont.Face) bool {
	t := f.Table(onefont.MakeTag("OS/2"))
	return len(t) >= 10 && binary.BigEndian.Uint16(t[8:])&0x000F == 0x0002
}

func (s *svgWriter) text(k int) {
	run := s.l.RunOf(k)
	if run == nil || run.Face == nil || run.Face.Face == nil {
		return
	}
	ids, xs, ys, clusters := s.l.GlyphsOf(k)
	if len(ids) == 0 || run.Color.A <= 0 {
		return
	}
	face := run.Face.Face
	// A viewer shows the text as we shaped it only when each character has
	// its own glyph, in order.
	plain := !run.RTL && utf8.RuneCountInString(run.Text) == len(ids)
	at := 0
	for i := 0; plain && i < len(ids); i++ {
		r, size := utf8.DecodeRuneInString(run.Text[at:])
		plain = r <= 0xFFFF && (len(clusters) != len(ids) || int(clusters[i]) == at) && face.GlyphIndex(r) == onefont.GlyphID(ids[i])
		at += size
	}
	outlines := s.o.Text == SVGOutlines || s.o.Text == SVGAuto && !plain
	if outlines && !restricted(face) {
		s.outlines(run, ids, xs, ys)
		return
	}
	family := strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0x80 && r != utf8.RuneError {
			return r
		}
		return -1
	}, face.Family())
	s.body.WriteString(`<text xml:space="preserve" font-family="'` + escapeXML(family) + `'" font-size="` + number(run.Size) + `"`)
	if head := face.Table(onefont.MakeTag("head")); len(head) >= 46 {
		if head[45]&1 != 0 {
			s.body.WriteString(` font-weight="bold"`)
		}
		if head[45]&2 != 0 {
			s.body.WriteString(` font-style="italic"`)
		}
	}
	s.body.WriteString(colorAttrs("fill", "fill-opacity", run.Color))
	y := run.Origin[1]
	if len(ys) > 0 {
		y += ys[0]
	}
	if utf8.RuneCountInString(run.Text) == len(ids) && !run.RTL {
		s.body.WriteString(` x="`)
		for i, x := range xs {
			if i > 0 {
				s.body.WriteByte(' ')
			}
			s.body.WriteString(number(run.Origin[0] + x))
		}
		s.body.WriteString(`"`)
	} else {
		// Glyphs that are not characters: the viewer sets the text from
		// where the run starts.
		start := math.Inf(1)
		for _, x := range xs {
			start = min(start, x)
		}
		s.body.WriteString(` x="` + number(run.Origin[0]+start) + `"`)
	}
	s.body.WriteString(` y="` + number(y) + `">` + escapeXML(run.Text) + "</text>")
}

// glyphSink writes the outline of one glyph into path data.
type glyphSink struct {
	b           *strings.Builder
	x, y, scale float64
}

func (g glyphSink) write(command byte, points ...float32) {
	g.b.WriteByte(command)
	for i := 0; i+1 < len(points); i += 2 {
		if i > 0 {
			g.b.WriteByte(' ')
		}
		g.b.WriteString(number(g.x + float64(float64(points[i])*g.scale)))
		g.b.WriteByte(' ')
		g.b.WriteString(number(g.y - float64(float64(points[i+1])*g.scale)))
	}
}

func (g glyphSink) MoveTo(x, y float32)              { g.write('M', x, y) }
func (g glyphSink) LineTo(x, y float32)              { g.write('L', x, y) }
func (g glyphSink) QuadTo(cx, cy, x, y float32)      { g.write('Q', cx, cy, x, y) }
func (g glyphSink) CubicTo(a, b, c, d, x, y float32) { g.write('C', a, b, c, d, x, y) }
func (g glyphSink) Close()                           { g.b.WriteByte('Z') }

func (s *svgWriter) outlines(run *onerender.RunData, ids []uint16, xs, ys []float64) {
	face := run.Face.Face
	var d strings.Builder
	for i, id := range ids {
		if id == 0 {
			continue
		}
		sink := glyphSink{b: &d, x: run.Origin[0] + xs[i], y: run.Origin[1], scale: run.Size / float64(max(1, face.UnitsPerEm()))}
		if len(ys) > i {
			sink.y += ys[i]
		}
		if d.Len() > maxSVGBytes || face.Outline(onefont.GlyphID(id), sink) != nil {
			continue
		}
	}
	if d.Len() == 0 {
		return
	}
	label := ""
	if !s.o.Untagged && run.Text != "" {
		label = ` aria-label="` + escapeXML(run.Text) + `"`
	}
	s.body.WriteString(`<path d="` + d.String() + `"` + colorAttrs("fill", "fill-opacity", run.Color) + label + "/>")
}

func pathData(p onerender.Path) string {
	var b strings.Builder
	at := 0
	for _, v := range p.Verbs {
		command, n := byte('Z'), 0
		switch v {
		case onerender.VerbMove:
			command, n = 'M', 2
		case onerender.VerbLine:
			command, n = 'L', 2
		case onerender.VerbQuad:
			command, n = 'Q', 4
		case onerender.VerbCubic:
			command, n = 'C', 6
		}
		if at+n > len(p.Coords) {
			break
		}
		b.WriteByte(command)
		for i := range n {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(number(p.Coords[at+i]))
		}
		at += n
	}
	return b.String()
}

// number writes a number with at most three decimals; what is not finite is 0.
func number(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', 3, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

// escapeXML is the one place text of a file is written into XML: markup is
// escaped and characters XML does not allow are replaced.
func escapeXML(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&#39;")
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteString("&#" + strconv.Itoa(int(r)) + ";")
		case r < 0x20 || r == 0xFFFE || r == 0xFFFF:
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
