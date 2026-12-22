package smartart

import (
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Color is a colour of a shape: the value written for it, such as "FF0000" or
// "accent2", and the colour with its transforms, which the host's theme turns
// into what shows. The zero Color is no colour.
type Color struct {
	Value string
	Color drawing.Color
}

func readColor(n markup.Node) Color {
	c := drawing.ParseColor(n)
	if !c.IsSet() {
		return Color{}
	}
	v := attr(n, "val")
	if v == "" {
		v = attr(n, "lastClr")
	}
	return Color{Value: v, Color: c}
}

// colorElement is the colour element among the children of n.
func colorElement(n markup.Node) Color {
	for c := range n.Elements() {
		if got := readColor(c); got.Color.IsSet() {
			return got
		}
	}
	return Color{}
}

type colorList struct {
	method string
	colors []Color
}

// pick is the colour of the i-th of n shapes with one label (21.4.4). Between
// the ends of a span the standard gives no blend: the nearest colour is taken.
func (l colorList) pick(i, n int) Color {
	k := len(l.colors)
	if k == 0 {
		return Color{}
	}
	if l.method == "repeat" || l.method == "cycle" {
		return l.colors[i%k]
	}
	if n < 2 {
		return l.colors[0]
	}
	return l.colors[(2*i*(k-1)+n-1)/(2*(n-1))]
}

type colorLabel struct{ fill, line, text colorList }

type styling struct {
	colors map[string]colorLabel
	styles map[string]drawing.ShapeStyle
}

const maxColors = 256

// readStyling reads the colour transform and the quick style. A part that
// cannot be read leaves shapes without what it says.
func readStyling(colors, style []byte) styling {
	s := styling{map[string]colorLabel{}, map[string]drawing.ShapeStyle{}}
	if doc, err := markup.Parse(colors); err == nil {
		for lbl := range doc.Root().Elements() {
			if lbl.LocalName() != "styleLbl" {
				continue
			}
			read := func(name string) colorList {
				n := dgm(lbl, name)
				l := colorList{method: attr(n, "meth")}
				for c := range n.Elements() {
					if got := readColor(c); got.Color.IsSet() && len(l.colors) < maxColors {
						l.colors = append(l.colors, got)
					}
				}
				return l
			}
			s.colors[attr(lbl, "name")] = colorLabel{read("fillClrLst"), read("linClrLst"), read("txFillClrLst")}
		}
	}
	if doc, err := markup.Parse(style); err == nil {
		for lbl := range doc.Root().Elements() {
			if lbl.LocalName() == "styleLbl" {
				s.styles[attr(lbl, "name")] = drawing.ParseShapeStyle(dgm(lbl, "style"))
			}
		}
	}
	return s
}

// properties applies what a spPr writes to the colours of a shape.
func (s *Shape) properties(spPr markup.Node) {
	for c := range spPr.Elements() {
		switch c.LocalName() {
		case "noFill":
			s.Fill = Color{}
		case "solidFill":
			s.Fill = colorElement(c)
		case "gradFill":
			for g := range c.Elements() {
				if g.LocalName() == "gsLst" {
					s.Fill = colorElement(g.FirstElement())
				}
			}
		case "ln":
			if w := integer(attr(c, "w"), -1); w >= 0 {
				s.LineWidth = emu(float64(w) / 12700)
			}
			for f := range c.Elements() {
				switch f.LocalName() {
				case "noFill":
					s.Line = Color{}
				case "solidFill":
					s.Line = colorElement(f)
				}
			}
		}
	}
}
