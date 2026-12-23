package smartart

import (
	"errors"
	"math"
	"path"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// Stored returns the shapes of the drawing kept in the file ([MS-ODRAWXML]
// 2.3), nil when there is none. It fails with [diag.ErrFormat] when the
// drawing cannot be read. Whether it still matches the data model is not
// looked at; [Diagram.Shapes] does.
func (d *Diagram) Stored(options ...Option) ([]*Shape, error) {
	if d.parts.Drawing == nil {
		return nil, nil
	}
	c := newConfig(options)
	doc, err := markup.Parse(d.parts.Drawing)
	if err != nil {
		if errors.Is(err, diag.ErrLimit) {
			return nil, err
		}
		return nil, formatError("the drawing cannot be read")
	}
	root := doc.Root()
	if root.LocalName() != "drawing" || root.NamespaceURI() != nsDSP {
		return nil, formatError("the drawing part is not a diagram drawing")
	}
	r := &reader{out: []*Shape{}}
	for tree := range root.Elements() {
		if tree.LocalName() == "spTree" {
			if err := r.group(tree, mapping{sx: 1, sy: 1}, 0); err != nil {
				return nil, err
			}
		}
	}
	s := &setting{c: c, budget: maxText}
	if c.fonts != nil {
		s.setter = textset.NewSetter(c.fonts)
	}
	for _, sh := range r.out {
		sh.TextBox.X += c.x
		sh.TextBox.Y += c.y
		sh.move(c.x, c.y)
		if len(sh.Paragraphs) == 0 || s.setter == nil {
			continue
		}
		size := sh.FontSize
		if size <= 0 {
			size = defaultFontSize
		}
		lines, height, _ := s.set(sh, size, toPoints(sh.TextBox.Width), true, true)
		for _, l := range lines {
			l.Shift(sh.TextBox.X, sh.TextBox.Y+emu(float64((toPoints(sh.TextBox.Height)-height)/2)))
		}
		sh.Lines = lines
	}
	return r.out, nil
}

// mapping takes the coordinates of a group's members to the frame.
type mapping struct{ sx, sy, dx, dy float64 }

type reader struct{ out []*Shape }

func (r *reader) group(n markup.Node, m mapping, depth int) error {
	if depth > maxDepth {
		return limitError("the drawing nests too deep")
	}
	for c := range n.Elements() {
		switch c.LocalName() {
		case "sp":
			if len(r.out) >= maxItems {
				return limitError("the drawing has too many shapes")
			}
			r.out = append(r.out, readShape(c, m))
		case "grpSp":
			inner := m
			for pr := range c.Elements() {
				if pr.LocalName() != "grpSpPr" {
					continue
				}
				t, ok := drawing.ShapeProperties{Node: pr}.Transform()
				if ok && t.ChildExtent.Value.CX > 0 && t.ChildExtent.Value.CY > 0 {
					sx := float64(t.Extent.Value.CX) / float64(t.ChildExtent.Value.CX)
					sy := float64(t.Extent.Value.CY) / float64(t.ChildExtent.Value.CY)
					x := float64(t.Offset.Value.X) - float64(float64(t.ChildOffset.Value.X)*sx)
					y := float64(t.Offset.Value.Y) - float64(float64(t.ChildOffset.Value.Y)*sy)
					inner = mapping{float64(m.sx * sx), float64(m.sy * sy),
						float64(x*m.sx) + m.dx, float64(y*m.sy) + m.dy}
				}
			}
			if err := r.group(c, inner, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m mapping) box(t drawing.Transform) layout.Rect {
	at := func(v drawing.EMU, scale, offset float64) layout.Length {
		return emu((float64(float64(v)*scale) + offset) / 12700)
	}
	return layout.Rect{X: at(t.Offset.Value.X, m.sx, m.dx), Y: at(t.Offset.Value.Y, m.sy, m.dy),
		Width: at(t.Extent.Value.CX, m.sx, 0), Height: at(t.Extent.Value.CY, m.sy, 0)}
}

func readShape(n markup.Node, m mapping) *Shape {
	s := &Shape{ModelID: attr(n, "modelId")}
	var body, textBox markup.Node
	for c := range n.Elements() {
		switch c.LocalName() {
		case "spPr":
			pr := drawing.ShapeProperties{Node: c}
			if t, ok := pr.Transform(); ok {
				s.Box = m.box(t)
				s.Rotation = int32(int64(t.Rotation) % layout.FullTurn)
				s.FlipH, s.FlipV = t.FlipH, t.FlipV
			}
			if name, adjust, ok := pr.PresetGeometry(); ok {
				s.Geometry, s.Adjust = name, adjust
			} else {
				for g := range c.Elements() {
					if g.LocalName() == "custGeom" {
						s.Geometry = "custom"
					}
				}
			}
			s.properties(c)
		case "style":
			s.Style = drawing.ParseShapeStyle(c)
		case "txBody":
			body = c
		case "txXfrm":
			textBox = c
		}
	}
	s.TextBox = s.Box
	if t, ok := drawing.ParseTransform(textBox); ok {
		s.TextBox = m.box(t)
	}
	texted := false
	for p := range body.Elements() {
		if p.LocalName() != "p" {
			continue
		}
		para := readParagraph(p)
		for c := range p.Elements() {
			if c.LocalName() == "pPr" {
				para.Level = max(0, min(integer(attr(c, "lvl"), 0), 8))
			}
		}
		if strings.TrimSpace(para.Text) != "" {
			if !texted {
				if para.Properties.Size.Set {
					s.FontSize = float64(para.Properties.Size.Value) / 100
				}
				if f := para.Properties.Fill; f.Kind == drawing.SolidFill {
					s.TextColor = Color{f.Color.Name(), f.Color}
				}
			}
			texted = true
		}
		s.Paragraphs = append(s.Paragraphs, para)
	}
	if !texted {
		s.Paragraphs = nil
	} else if !s.TextColor.Color.IsSet() && s.Style.Font.Color.IsSet() {
		s.TextColor = Color{s.Style.Font.Color.Name(), s.Style.Font.Color}
	}
	return s
}

// StoreDrawing lays the diagram out in a frame of the given size and keeps the
// result as the file's drawing, for readers that do not lay diagrams out. A
// size that is zero or less is the one of the frame. The diagram must come
// from a package. Office shows a stored drawing as it is, so a viewer of the
// file then sees this package's layout and not Office's.
func (d *Diagram) StoreDrawing(width, height layout.Length, options ...Option) error {
	f := d.frame
	if f == nil || f.pkg == nil {
		return invalid("the diagram belongs to no package")
	}
	host := f.pkg.Part(f.Host)
	if host == nil || f.pkg.Part(f.DataPart) == nil {
		return invalid("the diagram's parts are gone")
	}
	// Positions are written as they are in the frame.
	options = append(options[:len(options):len(options)], WithOrigin(0, 0))
	shapes, err := d.Layout(width, height, options...)
	if err != nil {
		return err
	}
	rels, err := host.Relationships()
	if err != nil {
		return err
	}
	d.dirty = false
	if err := d.changing(); err != nil {
		return err
	}
	name := ""
	for i := 1; name == "" || f.pkg.Part(name) != nil; i++ {
		if i > maxItems {
			return limitError("no name is left for the drawing")
		}
		name = path.Join(path.Dir(f.DataPart), "drawing"+strconv.Itoa(i)+".xml")
	}
	data := writeDrawing(shapes)
	part, err := f.pkg.Add(name, typeDrawing, data)
	if err != nil {
		return err
	}
	rel := rels.Add(relDrawing, part)
	ext := `<a:ext xmlns:a="` + nsA + `" uri="` + nsDSP + `"><dsp:dataModelExt xmlns:dsp="` + nsDSP +
		`" relId="` + markup.Escape(rel.ID) + `" minVer="` + nsDGM + `"/></a:ext>`
	root := d.data.doc.Root()
	if list := dgm(root, "extLst"); !list.IsZero() {
		_, err = list.AppendXML(ext)
	} else {
		_, err = root.AppendXML(`<dgm:extLst xmlns:dgm="` + nsDGM + `">` + ext + `</dgm:extLst>`)
	}
	if err != nil {
		return err
	}
	d.parts.Drawing = data
	// The next edit drops it again.
	d.dirty = false
	return nil
}

func writeDrawing(shapes []*Shape) []byte {
	var b strings.Builder
	integer := func(v int64) string { return strconv.FormatInt(v, 10) }
	len9 := func(l layout.Length) string { return integer(int64(math.Round(float64(l) / 10))) }
	xfrm := func(tag string, r layout.Rect, attrs string) {
		b.WriteString("<" + tag + attrs + `><a:off x="` + len9(r.X) + `" y="` + len9(r.Y) + `"/><a:ext cx="` +
			len9(max(0, r.Width)) + `" cy="` + len9(max(0, r.Height)) + `"/></` + tag + ">")
	}
	fill := func(c Color) {
		if c.Color.IsSet() {
			b.WriteString("<a:solidFill>" + c.Color.XML() + "</a:solidFill>")
		} else {
			b.WriteString("<a:noFill/>")
		}
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<dsp:drawing xmlns:dgm="` + nsDGM + `" xmlns:dsp="` + nsDSP + `" xmlns:a="` + nsA + `">` +
		`<dsp:spTree><dsp:nvGrpSpPr><dsp:cNvPr id="0" name=""/><dsp:cNvGrpSpPr/></dsp:nvGrpSpPr><dsp:grpSpPr/>`)
	for i, s := range shapes {
		id := s.ModelID
		if _, err := strconv.ParseInt(id, 10, 32); err != nil && !(len(id) == 38 && id[0] == '{') {
			id = integer(int64(i + 1))
		}
		b.WriteString(`<dsp:sp modelId="` + markup.Escape(id) + `"><dsp:nvSpPr><dsp:cNvPr id="0" name=""/>` +
			`<dsp:cNvSpPr/></dsp:nvSpPr><dsp:spPr>`)
		var attrs string
		if s.Rotation != 0 {
			attrs = ` rot="` + integer(int64(s.Rotation)) + `"`
		}
		xfrm("a:xfrm", s.Box, attrs)
		switch {
		case len(s.Path) > 0 && s.Geometry == "custom":
			b.WriteString(`<a:custGeom><a:pathLst><a:path w="` + len9(max(0, s.Box.Width)) + `" h="` +
				len9(max(0, s.Box.Height)) + `" fill="none">`)
			for j, p := range s.Path {
				tag := "a:lnTo"
				if j == 0 {
					tag = "a:moveTo"
				}
				b.WriteString("<" + tag + `><a:pt x="` + len9(p.X-s.Box.X) + `" y="` + len9(p.Y-s.Box.Y) + `"/></` + tag + ">")
			}
			b.WriteString(`</a:path></a:pathLst></a:custGeom>`)
		case s.Geometry != "" && s.Geometry != "custom":
			if _, ok := drawing.LookupPreset(s.Geometry); !ok {
				b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
				break
			}
			b.WriteString(`<a:prstGeom prst="` + markup.Escape(s.Geometry) + `"><a:avLst>`)
			for _, g := range s.Adjust {
				b.WriteString(`<a:gd name="` + markup.Escape(g.Name) + `" fmla="` + markup.Escape(g.Formula) + `"/>`)
			}
			b.WriteString(`</a:avLst></a:prstGeom>`)
		default:
			b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
		}
		fill(s.Fill)
		var width string
		if s.LineWidth > 0 {
			width = ` w="` + len9(s.LineWidth) + `"`
		}
		b.WriteString("<a:ln" + width + ">")
		fill(s.Line)
		if s.HeadArrow {
			b.WriteString(`<a:headEnd type="arrow"/>`)
		}
		if s.TailArrow {
			b.WriteString(`<a:tailEnd type="arrow"/>`)
		}
		b.WriteString("</a:ln></dsp:spPr>")
		if len(s.Paragraphs) > 0 {
			b.WriteString(`<dsp:txBody><a:bodyPr wrap="square" anchor="ctr"/><a:lstStyle/>`)
			levels := false
			for _, p := range s.Paragraphs {
				levels = levels || p.Level > 0
			}
			for j := range s.Paragraphs {
				p := &s.Paragraphs[j]
				align := p.Align
				if align != "l" && align != "r" && align != "just" && align != "ctr" {
					align = "ctr"
					if levels {
						align = "l"
					}
				}
				b.WriteString(`<a:p><a:pPr lvl="` + integer(int64(p.Level)) + `" algn="` + align + `">`)
				if p.Level > 0 {
					b.WriteString(`<a:buChar char="` + "•" + `"/>`)
				} else {
					b.WriteString(`<a:buNone/>`)
				}
				b.WriteString(`</a:pPr>`)
				run := `sz="` + integer(int64(math.Round(float64(max(1, min(sizeAt(p, s.FontSize, levels), 4000))*100)))) + `"`
				if p.Properties.Bold.Value {
					run += ` b="1"`
				}
				if p.Properties.Italic.Value {
					run += ` i="1"`
				}
				inner := ""
				if s.TextColor.Color.IsSet() {
					inner = "<a:solidFill>" + s.TextColor.Color.XML() + "</a:solidFill>"
				}
				for k, line := range strings.Split(p.Text, "\n") {
					if k > 0 {
						b.WriteString(`<a:br/>`)
					}
					if line != "" {
						b.WriteString(`<a:r><a:rPr lang="en-US" ` + run + `>` + inner + `</a:rPr><a:t>` + markup.Escape(line) + `</a:t></a:r>`)
					}
				}
				if p.Text == "" {
					b.WriteString(`<a:endParaRPr lang="en-US" ` + run + `/>`)
				}
				b.WriteString(`</a:p>`)
			}
			b.WriteString(`</dsp:txBody>`)
			xfrm("dsp:txXfrm", s.TextBox, "")
		}
		b.WriteString(`</dsp:sp>`)
	}
	b.WriteString(`</dsp:spTree></dsp:drawing>`)
	return []byte(b.String())
}
