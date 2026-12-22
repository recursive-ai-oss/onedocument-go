package drawing

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// LineEnd is the decoration at one end of a line.
type LineEnd struct {
	Type          Opt[string] // "none", "triangle", "stealth", "diamond", "oval", "arrow"
	Width, Length Opt[string] // "sm", "med", "lg"
}

// DashStop is one dash of a custom dash pattern and the space after it, in
// percent of the line width.
type DashStop struct{ Dash, Space Percentage }

// Line is an outline, a:ln. Every field may be unset, to be inherited from a
// theme style or another shape.
type Line struct {
	Width    Opt[EMU]
	Cap      Opt[string] // "flat", "rnd", "sq"
	Compound Opt[string] // "sng", "dbl", "thickThin", "thinThick", "tri"
	Align    Opt[string] // "ctr", "in"
	Fill     Fill
	// Dash is the preset dash, such as "solid" or "dashDot"; CustomDash holds
	// a:custDash. At most one of the two is set.
	Dash       Opt[string]
	CustomDash []DashStop
	Join       Opt[string] // "round", "bevel", "miter"
	MiterLimit Opt[Percentage]
	Head, Tail LineEnd
}

// DefaultLineWidth is the width of a line that gives none: three quarters of a
// point, as PowerPoint and Word draw it.
const DefaultLineWidth EMU = 9525

const maxDashStops = 1000

func lineEnd(n markup.Node) LineEnd {
	return LineEnd{str(n, "type"), str(n, "w"), str(n, "len")}
}

// ParseLine reads a:ln, or an element of the same content such as a:uLn. The
// zero node gives the zero Line.
func ParseLine(n markup.Node) Line {
	l := Line{
		Width: emuAttr(n, "w"), Cap: str(n, "cap"), Compound: str(n, "cmpd"), Align: str(n, "algn"),
		Fill: fillIn(n),
		Head: lineEnd(dml(n, "headEnd")), Tail: lineEnd(dml(n, "tailEnd")),
	}
	if d := dml(n, "prstDash"); !d.IsZero() {
		l.Dash = Some(attr(d, "val"))
	}
	for d := range dml(n, "custDash").Elements() {
		if dmlName(d) == "ds" && len(l.CustomDash) < maxDashStops {
			l.CustomDash = append(l.CustomDash, DashStop{pctAttr(d, "d").Value, pctAttr(d, "sp").Value})
		}
	}
	for _, join := range []string{"round", "bevel", "miter"} {
		if j := dml(n, join); !j.IsZero() {
			l.Join, l.MiterLimit = Some(join), pctAttr(j, "lim")
			break
		}
	}
	return l
}

// Inherit returns l with its unset properties taken from base.
func (l Line) Inherit(base Line) Line {
	inherit(&l.Width, base.Width)
	inherit(&l.Cap, base.Cap)
	inherit(&l.Compound, base.Compound)
	inherit(&l.Align, base.Align)
	if l.Fill.Kind == FillUnset {
		l.Fill = base.Fill
	}
	if !l.Dash.Set && l.CustomDash == nil {
		l.Dash, l.CustomDash = base.Dash, base.CustomDash
	}
	if !l.Join.Set {
		l.Join, l.MiterLimit = base.Join, base.MiterLimit
	}
	inherit(&l.Head.Type, base.Head.Type)
	inherit(&l.Head.Width, base.Head.Width)
	inherit(&l.Head.Length, base.Head.Length)
	inherit(&l.Tail.Type, base.Tail.Type)
	inherit(&l.Tail.Width, base.Tail.Width)
	inherit(&l.Tail.Length, base.Tail.Length)
	return l
}

// Resolve returns the line with every colour made absolute.
func (l Line) Resolve(ctx ColorContext) Line {
	l.Fill = l.Fill.Resolve(ctx)
	l.CustomDash = slices.Clone(l.CustomDash)
	return l
}

func (l Line) isZero() bool {
	return !l.Width.Set && !l.Cap.Set && !l.Compound.Set && !l.Align.Set && l.Fill.Kind == FillUnset &&
		!l.Dash.Set && l.CustomDash == nil && !l.Join.Set && l.Head == (LineEnd{}) && l.Tail == (LineEnd{})
}

func (w *xw) line(name string, l Line) {
	w.start(name, "w", optItoa(l.Width), "cap", l.Cap.Value, "cmpd", l.Compound.Value, "algn", l.Align.Value)
	l.Fill.write(w)
	if l.Dash.Set {
		w.leaf("prstDash", "val", l.Dash.Value)
	} else if len(l.CustomDash) > 0 {
		w.start("custDash")
		for _, d := range l.CustomDash {
			w.leaf("ds", "d", itoa(d.Dash), "sp", itoa(d.Space))
		}
		w.end()
	}
	switch l.Join.Value {
	case "round", "bevel":
		w.leaf(l.Join.Value)
	case "miter":
		w.leaf("miter", "lim", optItoa(l.MiterLimit))
	}
	for _, e := range []struct {
		name string
		end  LineEnd
	}{{"headEnd", l.Head}, {"tailEnd", l.Tail}} {
		if e.end != (LineEnd{}) {
			w.leaf(e.name, "type", e.end.Type.Value, "w", e.end.Width.Value, "len", e.end.Length.Value)
		}
	}
	w.end()
}

// XML returns the line as an a:ln element.
func (l Line) XML() string {
	var w xw
	w.line("ln", l)
	return w.String()
}
