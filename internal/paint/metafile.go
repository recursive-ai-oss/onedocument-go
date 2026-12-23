package paint

import (
	"context"
	"image/color"
	"math"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/oneimage/metafile"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
)

// metafile plays an EMF or WMF picture into dst as vectors ([MS-EMF],
// [MS-WMF], [MS-EMFPLUS]).
func (p *Painter) metafile(data []byte, dst onerender.Rect) {
	var parse []metafile.Option
	if n := p.cfg.Metafiles.MaxRecords; n > 0 {
		parse = append(parse, metafile.WithLimits(metafile.Limits{MaxRecords: n}))
	}
	doc, err := metafile.ParseContext(p.ctx, data, parse...)
	if err != nil {
		p.Report(MetafileDamaged)
		return
	}
	info := doc.Info()
	from := info.PictureRectangle.Normalized()
	if !(from.Width() > 0) || !(from.Height() > 0) {
		from = info.DeviceBounds.Normalized()
	}
	if !(from.Width() > 0) || !(from.Height() > 0) || !(dst.W > 0) || !(dst.H > 0) {
		p.Report(MetafileDamaged)
		return
	}
	for _, d := range doc.Diagnostics() {
		if d.Severity != metafile.SeverityInfo {
			p.Report(MetafileDiagnostic)
		}
	}
	if needsPixels(doc) {
		if !p.cfg.Metafiles.NoRasterFallback {
			p.rasterised(doc, dst)
			return
		}
		p.Report(MetafileApproximated)
	}
	play := &player{p: p, transform: oneimage.TranslationMatrix(0, 0)}
	// base takes device units to the page. oneimage composes from the left.
	play.base = oneimage.TranslationMatrix(-from.Left, -from.Top).
		Scale(dst.W/from.Width(), dst.H/from.Height()).Translate(dst.X, dst.Y)
	p.clipped(rectPath(dst.X, dst.Y, dst.W, dst.H), onerender.FillNonZero, func() {
		for _, c := range doc.Commands() {
			if p.ctx.Err() != nil || len(p.list.Items()) > maxMetafileItems {
				return
			}
			play.command(c)
		}
	})
}

const maxMetafileItems = 500_000

// needsPixels reports a metafile that vectors cannot express: its result
// depends on the pixels under what it draws, or it clips to a union or an
// exclusive or of shapes.
func needsPixels(doc *metafile.Document) bool {
	mixes := func(m metafile.MixMode) bool { return m != 0 && m != metafile.MixCopyPen && m != metafile.MixNop }
	for _, c := range doc.Commands() {
		switch c := c.(type) {
		case metafile.Clip:
			if c.Mode == metafile.ClipUnion || c.Mode == metafile.ClipXor {
				return true
			}
		case metafile.FillPath:
			if mixes(c.Mix) {
				return true
			}
		case metafile.StrokePath:
			if mixes(c.Mix) {
				return true
			}
		case metafile.Blit:
			if c.Kind != metafile.BlitRaster || c.Mask != nil {
				if c.Mask != nil {
					return true
				}
				continue
			}
			switch c.Rop {
			// SRCCOPY, PATCOPY, BLACKNESS, WHITENESS
			case 0x00cc0020, 0x00f00021, 0x00000042, 0x00ff0062:
			default:
				return true
			}
		}
	}
	return false
}

func (p *Painter) rasterised(doc *metafile.Document, dst onerender.Rect) {
	p.Report(MetafileRasterised)
	// Twice the size in CSS pixels keeps it sharp at 192 to the inch.
	k := 2.0
	if area := float64(dst.W * dst.H); area*k*k > 16<<20 {
		k = math.Sqrt((16 << 20) / area)
	}
	side := p.cfg.Metafiles.MaxRasterSide
	if side <= 0 {
		side = 4096
	}
	if long := float64(max(dst.W, dst.H)); long*k > float64(side) {
		k = float64(side) / long
	}
	// The small addition keeps a side that is bounded at the bound.
	w, h := max(1, int(float64(float64(dst.W)*k)+1e-6)), max(1, int(float64(float64(dst.H)*k)+1e-6))
	if w > p.budget/h {
		return
	}
	pix, err := doc.RenderContext(p.ctx, metafile.WithRenderSize(w, h))
	if err != nil {
		p.Report(MetafileDamaged)
		return
	}
	p.budget -= w * h
	var out []byte
	b := pix.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(pix.At(x, y)).(color.NRGBA)
			out = append(out, c.R, c.G, c.B, c.A)
		}
	}
	h2 := p.addPixels(Pixels{b.Dx(), b.Dy(), out})
	p.list.DrawImage(p.next(), onerender.ImageData{Image: h2}, dst)
}

type clip struct {
	path onerender.Path
	rule onerender.FillRule
}

type playerState struct {
	transform oneimage.Matrix3x2
	clips     []clip
}

type player struct {
	p         *Painter
	base      oneimage.Matrix3x2
	transform oneimage.Matrix3x2
	clips     []clip
	saved     []playerState
}

const (
	maxClips = 32
	maxSaved = 256
)

// logical takes logical coordinates to the page.
func (m *player) logical() oneimage.Matrix3x2 { return m.transform.Mul(m.base) }

// outline is the path of an outline under a map.
func (m *player) outline(o metafile.Outline, to oneimage.Matrix3x2) onerender.Path {
	var b path
	pts := o.Points()
	at := func(i int) (float64, float64) {
		v := to.Apply(pts[i])
		return v.X, v.Y
	}
	i := 0
	for _, v := range o.Verbs() {
		need := map[metafile.Verb]int{metafile.MoveTo: 1, metafile.LineTo: 1, metafile.CubicTo: 3}[v]
		if i+need > len(pts) || len(b.Verbs) == 0 && v != metafile.MoveTo {
			break
		}
		switch v {
		case metafile.MoveTo:
			b.move(at(i))
		case metafile.LineTo:
			b.line(at(i))
		case metafile.CubicTo:
			x1, y1 := at(i)
			x2, y2 := at(i + 1)
			x, y := at(i + 2)
			b.cubic(x1, y1, x2, y2, x, y)
		case metafile.Close:
			b.close()
		}
		i += need
	}
	return b.Path
}

// draw runs paint inside the clips in force.
func (m *player) draw(paint func()) {
	for _, c := range m.clips {
		m.p.list.PushClipPath(m.p.next(), c.path, c.rule)
	}
	paint()
	for range m.clips {
		m.p.list.PopClip()
	}
}

// paint gives the colour of a metafile paint, and for a linear gradient the
// gradient. What cannot be drawn is reported.
func (m *player) paint(paint metafile.Paint) (onerender.Paint, bool) {
	switch v := paint.(type) {
	case metafile.SolidPaint:
		return solid(v.Color), v.Color.A != 0
	case metafile.HatchPaint:
		m.p.Report(MetafileDiagnostic)
		return solid(v.Foreground), true
	case metafile.PatternPaint:
		m.p.Report(MetafileDiagnostic)
		return solid(v.Foreground), true
	case metafile.LinearGradientPaint:
		to := v.Transform.Mul(m.logical())
		if v.Transform == (oneimage.Matrix3x2{}) {
			to = m.logical()
		}
		a, b := to.Apply(v.Start), to.Apply(v.End)
		var stops []onerender.GradientStop
		for _, s := range v.Stops {
			stops = append(stops, onerender.GradientStop{Offset: float64(s.Position), Color: rgba(color.NRGBAModel.Convert(s.Color).(color.NRGBA))})
		}
		if len(stops) == 0 {
			return onerender.Paint{}, false
		}
		return m.p.gradientPaint(onerender.Gradient{Kind: onerender.PaintLinear, From: [2]float64{a.X, a.Y}, To: [2]float64{b.X, b.Y}}, stops)
	case metafile.PathGradientPaint:
		m.p.Report(MetafileDiagnostic)
		return solid(v.CenterColor), true
	case nil:
		return onerender.Paint{}, false
	}
	if paint.PaintType() != "null" {
		m.p.Report(MetafileDiagnostic)
	}
	return onerender.Paint{}, false
}

func scaleOf(m oneimage.Matrix3x2) float64 {
	return math.Sqrt(math.Abs(float64(m[0]*m[3]) - float64(m[1]*m[2])))
}

func (m *player) command(c metafile.Command) {
	switch c := c.(type) {
	case metafile.Save:
		if len(m.saved) < maxSaved {
			m.saved = append(m.saved, playerState{m.transform, m.clips})
		}
	case metafile.Restore:
		if n := len(m.saved); n > 0 {
			m.transform, m.clips = m.saved[n-1].transform, m.saved[n-1].clips
			m.saved = m.saved[:n-1]
		}
	case metafile.SetTransform:
		m.transform = c.Transform
	case metafile.Clip:
		m.clip(c)
	case metafile.OffsetClip:
		v := m.base.Apply(c.Delta)
		o := m.base.Apply(oneimage.Vec2{})
		moved := make([]clip, len(m.clips))
		for i, k := range m.clips {
			coords := append([]float64(nil), k.path.Coords...)
			for j := 0; j+1 < len(coords); j += 2 {
				coords[j] += v.X - o.X
				coords[j+1] += v.Y - o.Y
			}
			moved[i] = clip{onerender.Path{Verbs: k.path.Verbs, Coords: coords}, k.rule}
		}
		m.clips = moved
	case metafile.Clear:
		m.draw(func() {
			m.p.list.FillRect(m.p.next(), onerender.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6}, solid(c.Color))
		})
	case metafile.FillPath:
		if c.Mix == metafile.MixNop {
			return
		}
		m.draw(func() {
			if paint, ok := m.paint(c.Paint); ok {
				m.p.fillPath(m.outline(c.Path, m.logical()), fillRule(c.Rule), paint)
			}
		})
	case metafile.StrokePath:
		if c.Mix != metafile.MixNop {
			m.stroke(c)
		}
	case metafile.GradientFill:
		m.draw(func() { m.gradientFill(c) })
	case metafile.Blit:
		m.draw(func() { m.blit(c) })
	case metafile.DrawImage:
		if b := c.Bitmap; b != nil && len(b.Pixels) == 4*b.Width*b.Height {
			m.draw(func() {
				m.image(b.Width, b.Height, b.Pixels, c.Source, c.DestTopLeft, c.DestTopRight, c.DestBottomLeft, c.Opacity)
			})
		}
	case metafile.DrawText:
		m.draw(func() { m.text(c) })
	case metafile.DrawString:
		m.draw(func() { m.string(c) })
	case metafile.DrawGlyphs:
		m.draw(func() { m.glyphs(c) })
	}
}

func fillRule(r metafile.FillRule) onerender.FillRule {
	if r == metafile.EvenOdd {
		return onerender.FillEvenOdd
	}
	return onerender.FillNonZero
}

func (m *player) clip(c metafile.Clip) {
	// Clip paths are in device units.
	k := clip{m.outline(c.Path, m.base), fillRule(c.Rule)}
	switch c.Mode {
	case metafile.ClipReset:
		m.clips = nil
		return
	case metafile.ClipReplace:
		m.clips = []clip{k}
		return
	case metafile.ClipExclude:
		var b path
		b.rect(-1e6, -1e6, 2e6, 2e6)
		b.append(k.path)
		k = clip{b.Path, onerender.FillEvenOdd}
	case metafile.ClipIntersect:
	case metafile.ClipUnion, metafile.ClipXor:
		// Only without the raster fallback: the new shape replaces the clip.
		m.clips = []clip{k}
		return
	default:
		m.p.Report(MetafileDiagnostic)
		return
	}
	if len(m.clips) < maxClips {
		m.clips = append(m.clips[:len(m.clips):len(m.clips)], k)
	}
}

func (m *player) stroke(c metafile.StrokePath) {
	pen := c.Pen
	to := m.logical()
	scale := scaleOf(to)
	width := pen.Width * scale
	if pen.IsCosmetic || !(width > 0) {
		// One pixel of the device.
		width = scaleOf(m.base)
	}
	width = min(max(width, 0.1), 3000)
	line := drawing.Line{Cap: drawing.Some("flat")}
	switch pen.Cap {
	case metafile.CapRound:
		line.Cap = drawing.Some("rnd")
	case metafile.CapSquare:
		line.Cap = drawing.Some("sq")
	}
	switch pen.Join {
	case metafile.JoinBevel:
		line.Join = drawing.Some("bevel")
	case metafile.JoinMiter:
		line.Join = drawing.Some("miter")
		line.MiterLimit = drawing.Some(drawing.Percentage(max(1, min(pen.MiterLimit, 100)) * float64(drawing.Percent100)))
	}
	var dashes []float64
	for _, d := range pen.Dashes[:min(len(pen.Dashes), 32)] {
		dashes = append(dashes, d*scale)
	}
	for i := 0; i+1 < len(dashes); i += 2 {
		line.CustomDash = append(line.CustomDash, drawing.DashStop{
			Dash:  drawing.Percentage(dashes[i] / width * float64(drawing.Percent100)),
			Space: drawing.Percentage(dashes[i+1] / width * float64(drawing.Percent100)),
		})
	}
	paint, ok := onerender.Paint{}, false
	if pen.Paint != nil {
		paint, ok = m.paint(pen.Paint)
	} else if pen.Color.A != 0 {
		paint, ok = solid(pen.Color), true
	}
	if !ok {
		return
	}
	edge := strokeOutline(polylines(m.outline(c.Path, to)), line, width)
	m.draw(func() { m.p.fillPath(edge, onerender.FillNonZero, paint) })
}

func (m *player) gradientFill(c metafile.GradientFill) {
	to := m.logical()
	vertex := func(i int) (oneimage.Vec2, color.NRGBA, bool) {
		if i < 0 || i >= len(c.Vertices) {
			return oneimage.Vec2{}, color.NRGBA{}, false
		}
		return to.Apply(c.Vertices[i].Position), c.Vertices[i].Color, true
	}
	size := 2
	if c.Mode == metafile.GradientTriangle {
		size = 3
	}
	for i := 0; i+size <= len(c.Indices) && i < 3000; i += size {
		a, ca, ok1 := vertex(c.Indices[i])
		b, cb, ok2 := vertex(c.Indices[i+1])
		if !ok1 || !ok2 {
			continue
		}
		if size == 3 {
			// A triangle takes the mean of its corners.
			v, cc, ok := vertex(c.Indices[i+2])
			if !ok {
				continue
			}
			mean := func(x, y, z uint8) uint8 { return uint8((int(x) + int(y) + int(z)) / 3) }
			var q path
			q.move(a.X, a.Y)
			q.line(b.X, b.Y)
			q.line(v.X, v.Y)
			q.close()
			m.p.fillPath(q.Path, onerender.FillNonZero, solid(color.NRGBA{mean(ca.R, cb.R, cc.R), mean(ca.G, cb.G, cc.G), mean(ca.B, cb.B, cc.B), 255}))
			continue
		}
		end := oneimage.Vec2{X: b.X, Y: a.Y}
		if c.Mode == metafile.GradientVertical {
			end = oneimage.Vec2{X: a.X, Y: b.Y}
		}
		ca.A, cb.A = 255, 255
		if paint, ok := m.p.gradientPaint(onerender.Gradient{Kind: onerender.PaintLinear, From: [2]float64{a.X, a.Y}, To: [2]float64{end.X, end.Y}},
			[]onerender.GradientStop{{Offset: 0, Color: rgba(ca)}, {Offset: 1, Color: rgba(cb)}}); ok {
			m.p.fillPath(rectPath(min(a.X, b.X), min(a.Y, b.Y), math.Abs(b.X-a.X), math.Abs(b.Y-a.Y)), onerender.FillNonZero, paint)
		}
	}
}

func (m *player) blit(c metafile.Blit) {
	if c.Bitmap == nil {
		paint, ok := m.paint(c.Paint)
		switch c.Rop {
		case 0x00000042:
			paint, ok = solid(color.NRGBA{A: 255}), true
		case 0x00ff0062:
			paint, ok = solid(color.NRGBA{255, 255, 255, 255}), true
		}
		if !ok {
			return
		}
		to := m.logical()
		a, b, d := to.Apply(c.DestTopLeft), to.Apply(c.DestTopRight), to.Apply(c.DestBottomLeft)
		var q path
		q.move(a.X, a.Y)
		q.line(b.X, b.Y)
		q.line(b.X+d.X-a.X, b.Y+d.Y-a.Y)
		q.line(d.X, d.Y)
		q.close()
		m.p.fillPath(q.Path, onerender.FillNonZero, paint)
		return
	}
	dib := c.Bitmap
	if dib.Width <= 0 || dib.Height <= 0 || dib.Width > maxPicturePixels/dib.Height || dib.Width*dib.Height > m.p.budget {
		return
	}
	pix := dib.NRGBA(c.Kind == metafile.BlitAlphaBlend && c.UsePerPixelAlpha)
	if len(pix) != 4*dib.Width*dib.Height {
		m.p.Report(MetafileDiagnostic)
		return
	}
	opacity := 1.0
	switch c.Kind {
	case metafile.BlitAlphaBlend:
		opacity = float64(c.ConstantAlpha) / 255
	case metafile.BlitTransparentColor:
		for i := 0; i < len(pix); i += 4 {
			if pix[i] == c.TransparentColor.R && pix[i+1] == c.TransparentColor.G && pix[i+2] == c.TransparentColor.B {
				pix[i+3] = 0
			}
		}
	}
	m.image(dib.Width, dib.Height, pix, c.Source, c.DestTopLeft, c.DestTopRight, c.DestBottomLeft, opacity)
}

// image maps the source rectangle of a bitmap onto the parallelogram of three
// corners.
func (m *player) image(w, h int, pix []byte, src metafile.Rect, tl, tr, bl metafile.Point, opacity float64) {
	src = src.Normalized()
	if !(src.Width() > 0) || !(src.Height() > 0) || w > m.p.budget/h {
		return
	}
	m.p.budget -= w * h
	to := m.logical()
	a, b, c := to.Apply(tl), to.Apply(tr), to.Apply(bl)
	sw, sh := src.Width(), src.Height()
	mat := matrix{(b.X - a.X) / sw, (b.Y - a.Y) / sw, (c.X - a.X) / sh, (c.Y - a.Y) / sh, a.X, a.Y}
	img := m.p.addPixels(Pixels{w, h, pix})
	if !(opacity > 0) || opacity > 1 {
		opacity = 1
	}
	m.p.within(mat, func() {
		m.p.translucent(color.NRGBA{A: uint8(opacity * 255)}, func(color.NRGBA) {
			m.p.list.DrawImage(m.p.next(), onerender.ImageData{Image: img, Src: onerender.Rect{X: src.Left, Y: src.Top, W: sw, H: sh}},
				onerender.Rect{W: sw, H: sh})
		})
	})
}

// font is the style of a metafile font at the size it has on the page, and
// false when there is no font to draw with.
func (m *player) font(f metafile.FontSpec) (*layout.Style, bool) {
	to := m.logical()
	size := math.Abs(f.Height) * math.Hypot(to[2], to[3])
	// A positive height is that of the cell, about 1.15 ems.
	if f.Height > 0 {
		size /= 1.15
	}
	if !(size > 0) {
		size = 12 * scaleOf(m.base)
	}
	// size is in CSS pixels.
	style := &layout.Style{Font: strings.TrimPrefix(f.FaceName, "@"), Size: layout.Pt(min(size, 4000) * 0.75),
		Bold: f.Weight >= 600, Italic: f.Italic}
	s, err := m.p.setter.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "x", Style: style}}})
	if err != nil {
		m.p.Report(MetafileFont)
		return nil, false
	}
	// The paragraph mark asks for a font of its own, which does not count.
	for _, sub := range s.Substitutions() {
		if strings.EqualFold(sub.Requested, style.Font) {
			m.p.Report(MetafileFont)
		}
	}
	return style, true
}

func lineWidthOf(l *layout.Line) float64 {
	if len(l.Runs) == 0 {
		return 0
	}
	last := l.Runs[len(l.Runs)-1]
	return Px(last.X + last.Width - l.Runs[0].X)
}

// put paints a shaped line with its baseline start at x, y.
func (m *player) put(l *layout.Line, x, y float64, c color.NRGBA) {
	for i := range l.Runs {
		m.p.run(&l.Runs[i], x+Px(l.Runs[i].X-l.Runs[0].X), y, c)
	}
}

const maxText = 4096

func (m *player) text(c metafile.DrawText) {
	to := m.logical()
	if r := c.OpaqueRectangle; r != nil {
		a, b := to.Apply(oneimage.Vec2{X: r.Left, Y: r.Top}), to.Apply(oneimage.Vec2{X: r.Right, Y: r.Bottom})
		m.p.fillPath(rectPath(min(a.X, b.X), min(a.Y, b.Y), math.Abs(b.X-a.X), math.Abs(b.Y-a.Y)), onerender.FillNonZero, solid(c.OpaqueColor))
	}
	if c.Text == "" || len(c.Text) > maxText {
		return
	}
	style, ok := m.font(c.Font)
	if !ok {
		return
	}
	text := c.Text
	if c.IsGlyphIndices {
		// Glyph numbers of a font that may not be the one drawn with.
		m.p.Report(MetafileDiagnostic)
		return
	}
	line := m.p.shape(text, style)
	if line == nil || len(line.Runs) == 0 {
		return
	}
	// Advances, when the file has them, place every character.
	runes := []rune(text)
	scale := math.Hypot(to[0], to[1])
	width := lineWidthOf(line)
	placed := len(c.Advances) == len(runes)
	if placed {
		width = 0
		for _, a := range c.Advances {
			width += a * scale
		}
	}
	origin := to.Apply(c.Origin)
	var dx float64
	switch c.Horizontal {
	case metafile.TextCenter:
		dx = -width / 2
	case metafile.TextRight:
		dx = -width
	}
	ascent := Px(line.Baseline - line.Top)
	descent := Px(line.Height) - ascent
	var dy float64
	switch c.Vertical {
	case metafile.TextTop:
		dy = ascent
	case metafile.TextBottom:
		dy = -descent
	}
	// The escapement is in tenths of a degree, against the clock.
	turn := turning(int32(-(c.Font.Escapement % 3600) * 6000))
	m.p.within(mul(translate(origin.X, origin.Y), turn), func() {
		if c.Background != nil {
			m.p.fillPath(rectPath(dx, dy-ascent, width, ascent+descent), onerender.FillNonZero, solid(*c.Background))
		}
		if !placed {
			m.put(line, dx, dy, c.Color)
			return
		}
		x := dx
		for i, r := range runes {
			if one := m.p.shape(string(r), style); one != nil {
				m.put(one, x, dy, c.Color)
			}
			x += c.Advances[i] * scale
		}
	})
}

// string draws an EMF+ string in its rectangle, one line.
func (m *player) string(c metafile.DrawString) {
	solidPaint, ok := c.Paint.(metafile.SolidPaint)
	if !ok || c.Text == "" || len(c.Text) > maxText {
		return
	}
	style, ok := m.font(c.Font)
	if !ok {
		return
	}
	line := m.p.shape(c.Text, style)
	if line == nil {
		return
	}
	to := m.logical()
	a, b := to.Apply(oneimage.Vec2{X: c.Layout.Left, Y: c.Layout.Top}), to.Apply(oneimage.Vec2{X: c.Layout.Right, Y: c.Layout.Bottom})
	x, y := a.X, a.Y
	switch c.Format.Alignment {
	case 1:
		x = (a.X + b.X - lineWidthOf(line)) / 2
	case 2:
		x = b.X - lineWidthOf(line)
	}
	switch c.Format.LineAlignment {
	case 1:
		y = (a.Y + b.Y - Px(line.Height)) / 2
	case 2:
		y = b.Y - Px(line.Height)
	}
	m.put(line, x, y+Px(line.Baseline-line.Top), solidPaint.Color)
}

// glyphs draws EMF+ driver strings, which place each character.
func (m *player) glyphs(c metafile.DrawGlyphs) {
	solidPaint, ok := c.Paint.(metafile.SolidPaint)
	runes := []rune(c.Text)
	if !ok || c.IsGlyphIndices || len(runes) == 0 || len(runes) > maxText {
		m.p.Report(MetafileDiagnostic)
		return
	}
	style, ok := m.font(c.Font)
	if !ok {
		return
	}
	to := m.logical()
	for i, r := range runes {
		if i >= len(c.Positions) {
			break
		}
		if one := m.p.shape(string(r), style); one != nil {
			v := to.Apply(c.Positions[i])
			m.put(one, v.X, v.Y, solidPaint.Color)
		}
	}
}

// Metafile paints one EMF or WMF picture on a page of the given size, which the
// picture fills.
func Metafile(ctx context.Context, c Config, data []byte, width, height layout.Length) (*Book, error) {
	p := NewPainter(ctx, c)
	p.AddPage(width, height)
	p.metafile(data, pxRect(layout.Rect{Width: width, Height: height}))
	return p.Finish()
}
