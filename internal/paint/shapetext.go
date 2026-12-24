package paint

import (
	"slices"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/dmlmath"
	"recursiveai.org/go/onedocument/internal/dmltext"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// The bounds of the text of one shape: its paragraphs and runs together, the
// bytes of its text and its equations.
const (
	maxTextRuns  = 10_000
	maxShapeText = 1 << 17
	maxEquations = 1000
)

// shapeText paints the text of an a:txBody or xdr:txBody of a shape that stands
// in box, turned and flipped as placed says (ECMA-376 Part 1, 21.1).
func (p *Painter) shapeText(o *Objects, body markup.Node, box layout.Rect, look drawing.Shape, placed Shape) {
	r := o.Drawing
	if r == nil {
		r = &drawing.Resolver{}
	}
	text, empty := p.textOf(r, drawing.TextBody{Node: body}, look.Font)
	if empty {
		return
	}
	// Text of a sheet printed smaller or larger is set at its own size and
	// scaled with the sheet.
	scale := 1.0
	place := box
	if o.Scale > 0 && o.Scale != 100 {
		scale = float64(o.Scale) / 100
		box.Width = box.Width * 100 / layout.Length(o.Scale)
		box.Height = box.Height * 100 / layout.Length(o.Scale)
	}
	props := text.Body
	cx, cy := box.X+box.Width/2, box.Y+box.Height/2
	swapped := func(r layout.Rect) layout.Rect {
		x, y := r.X+r.Width/2, r.Y+r.Height/2
		return layout.Rect{X: x - r.Height/2, Y: y - r.Width/2, Width: r.Height, Height: r.Width}
	}
	// Text turns with its shape, and is upside down in one flipped from top to
	// bottom; upright text stays level in the shape as it looks (ECMA-376
	// Part 1, 21.1.2.1.1).
	turn := int64(props.Rotation.Value)
	frame := box
	if props.Upright.Value {
		if a := (int64(placed.Rotation)%(layout.FullTurn/2) + layout.FullTurn/2) % (layout.FullTurn / 2); a >= layout.FullTurn/8 && a < layout.FullTurn*3/8 {
			frame = swapped(box)
		}
	} else {
		turn += int64(placed.Rotation)
		if placed.FlipV {
			turn += layout.FullTurn / 2
		}
	}
	area := dmltext.Inset(dmltext.Area(look.Geometry, frame), props)
	area.Width = max(area.Width, layout.Point)

	block := &layout.Block{}
	setter := &dmltext.Setter{Ctx: p.ctx, Fonts: p.cfg.Fonts, Shaper: p.setter, Colors: r.Colors(drawing.Color{}),
		Note: p.note, Substituted: func(s layout.Substitution) { p.substituted([]layout.Substitution{s}) }}
	var err error
	if block.Lines, block.Fills, err = setter.Body(text, area, block); err != nil {
		// Without a font there is no text to draw.
		if p.err == nil && p.ctx.Err() == nil {
			p.err = err
		}
		return
	}
	if t := int32(turn % layout.FullTurn); t != 0 {
		block.Turns = append(block.Turns, layout.Turn{Angle: t, X: cx, Y: cy})
	}
	// Text reaches past its shape unless the body says it is cut.
	across, down := props.HorizontalOverflow.Value == "clip", props.VerticalOverflow.Value != "overflow"
	if props.VerticalOverflow.Value == "ellipsis" {
		p.note("layout.text-ellipsis")
	}
	if across || down {
		const far = 5000 * 72 * layout.Point
		clip := layout.Rect{X: area.X - far, Y: area.Y - far, Width: area.Width + 2*far, Height: area.Height + 2*far}
		if across {
			clip.X, clip.Width = area.X, area.Width
		}
		if down {
			clip.Y, clip.Height = area.Y, max(0, area.Height)
		}
		if dmltext.Turned(props) && !dmltext.Stacked(props.Vertical.Value) {
			clip = swapped(clip)
			// The level box is that of the area turned about its centre.
			dx, dy := area.X+area.Width/2-clip.X-clip.Width/2, area.Y+area.Height/2-clip.Y-clip.Height/2
			if across && down {
				clip.X, clip.Y = clip.X+dx, clip.Y+dy
			}
		}
		block.Clip = &clip
	}
	if block.Clip == nil && o.TextArea != nil && cut(block, scale, place, *o.TextArea) {
		p.note("layout.shape-text-cut")
	}
	paint := func() {
		p.Tag(onerender.TagData{Role: onerender.TagP}, nil, func() { p.Block(block) })
	}
	if scale != 1 {
		level := paint
		x, y := Px(place.X), Px(place.Y)
		paint = func() { p.within(mul(translate(x, y), scaling(scale, scale), translate(-x, -y)), level) }
	}
	p.clippedTo(o.TextArea, paint)
}

// cut reports text of a shape that shows on no page: past the area it may reach
// into and outside its own box, which other pages show the rest of.
func cut(block *layout.Block, scale float64, box, area layout.Rect) bool {
	inside := func(r layout.Rect, x, y layout.Length) bool {
		return x >= r.X-layout.Point && x <= r.X+r.Width+layout.Point && y >= r.Y-layout.Point && y <= r.Y+r.Height+layout.Point
	}
	for _, l := range block.Lines {
		if len(l.Words) == 0 {
			continue
		}
		for _, c := range [...][2]layout.Length{{l.X, l.Top}, {l.Right, l.Top}, {l.X, l.Top + l.Height}, {l.Right, l.Top + l.Height}} {
			x, y := block.Place(c[0], c[1])
			if scale != 1 {
				x = box.X + layout.Length(float64(float64(x-box.X)*scale))
				y = box.Y + layout.Length(float64(float64(y-box.Y)*scale))
			}
			if !inside(area, x, y) && !inside(box, x, y) {
				return true
			}
		}
	}
	return false
}

// clippedTo runs paint inside r, or as it is without r.
func (p *Painter) clippedTo(r *layout.Rect, paint func()) {
	if r == nil {
		paint()
		return
	}
	p.Clip(*r, paint)
}

// note records the code of something that is not painted as the file says.
func (p *Painter) note(code string) {
	if !slices.Contains(p.doc.Notes, code) {
		p.doc.Notes = append(p.doc.Notes, code)
	}
}

// textOf reads a text body with what it inherits: its list style, the font
// reference of the shape's style and the defaults of a sheet. It reports
// whether there is nothing to show.
func (p *Painter) textOf(r *drawing.Resolver, body drawing.TextBody, font drawing.FontReference) (dmltext.Text, bool) {
	defaults := drawing.ListStyle{Default: drawing.ParagraphProperties{DefaultRun: drawing.RunProperties{
		Size:          drawing.Set(drawing.TextPoints(1100)),
		Latin:         drawing.Set(drawing.TextFont{Typeface: "+mn-lt"}),
		EastAsian:     drawing.Set(drawing.TextFont{Typeface: "+mn-ea"}),
		ComplexScript: drawing.Set(drawing.TextFont{Typeface: "+mn-cs"}),
		Fill:          drawing.Solid(drawing.ThemeColorRef("tx1")),
	}}}
	styles := drawing.TextStyles{body.ListStyle(), font.TextStyle(), defaults}
	// A theme font that no theme names is left to the default.
	run := func(rp drawing.RunProperties) drawing.RunProperties {
		rp = r.Run(rp)
		for i, f := range []*drawing.Opt[drawing.TextFont]{&rp.Latin, &rp.EastAsian, &rp.ComplexScript} {
			if v := f.Value.Typeface; v == "" || v[0] == '+' {
				f.Value.Typeface = ""
				if i == 0 {
					*f = drawing.Set(drawing.TextFont{Typeface: "Calibri"})
				}
			}
		}
		return rp
	}
	out := dmltext.Text{Body: body.BodyProperties().Inherit(drawing.DefaultBodyProperties)}
	empty, count, size, equations := true, 0, 0, 0
	for para := range body.Paragraphs() {
		math := dmlmath.Read(para.Node)
		equations += len(math.After)
		for _, found := range math.Before {
			equations += len(found)
		}
		if count++; count > maxTextRuns || equations > maxEquations {
			p.note("layout.shape-text-limit")
			break
		}
		empty = empty && math.Empty()
		inherited := styles.Paragraph(para.Properties())
		next := dmltext.Paragraph{Node: para.Node, Properties: r.Paragraph(inherited),
			End: run(para.EndProperties().Inherit(inherited.DefaultRun))}
		for t := range para.Runs() {
			value := t.Text()
			if count++; count > maxTextRuns || size+len(value) > maxShapeText {
				p.note("layout.shape-text-limit")
				break
			}
			size += len(value)
			empty = empty && value == ""
			_, field := t.Field()
			next.Runs = append(next.Runs, dmltext.Run{Node: t.Node, Kind: t.Kind(), Text: value, Field: field,
				Properties: run(t.Properties().Inherit(inherited.DefaultRun))})
		}
		out.Paragraphs = append(out.Paragraphs, next)
	}
	return out, empty
}
