package mathbox

import (
	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/equation"
)

func first(s string) rune {
	if s == "" {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// ruled adds a rule to a box.
func (l *layouter) ruled(b *box, x, y, w, h Length) {
	b.rules = append(b.rules, Rule{X: x, Y: y, Width: w, Height: h, Color: l.o.Color})
}

func (l *layouter) object(it equation.Item, st style, depth int) atom {
	p := it.Properties()
	out := atom{size: l.size(st, l.o.Size), color: l.o.Color}
	e := it.Arg("e")
	switch it.Kind() {
	case equation.Fraction:
		out.b = l.fraction(it, p, st, depth)
	case equation.Superscript, equation.Subscript, equation.SubSuperscript:
		base := l.arg(e, st, depth)
		var sub, sup *box
		if it.Kind() != equation.Superscript {
			sub = l.arg(it.Arg("sub"), st.script().cramp(), depth)
		}
		if it.Kind() != equation.Subscript {
			sup = l.arg(it.Arg("sup"), st.script(), depth)
		}
		out.b = l.scripts(base, sub, sup, st, p.AlignScripts)
	case equation.PreScript:
		out.b = l.prescripts(l.arg(e, st, depth), l.arg(it.Arg("sub"), st.script().cramp(), depth),
			l.arg(it.Arg("sup"), st.script(), depth), st)
	case equation.Radical:
		out.b = l.radical(it, p, st, depth)
	case equation.Nary:
		out.class, out.b = classOp, l.nary(it, p, st, depth)
	case equation.Delimiter:
		out.b = l.delimiter(it, p, st, depth)
	case equation.Accent:
		out.b = l.accent(l.arg(e, st.cramp(), depth), p, st)
	case equation.Bar:
		top := p.Position.Or("bot") == "top"
		inner := st
		if top {
			inner = st.cramp()
		}
		out.b = l.bar(l.arg(e, inner, depth), top, st)
	case equation.BorderBox:
		out.b = l.borderBox(l.arg(e, st, depth), p, st)
	case equation.Box:
		inner := l.arg(e, st, depth)
		if p.OperatorEmulator {
			out.class = classRel
		}
		if p.Differential {
			out.class = classOp
		}
		out.b = inner
	case equation.Phantom:
		out.b = phantom(l.arg(e, st, depth), p)
	case equation.GroupChar:
		out.b = l.groupChar(l.arg(e, st, depth), p, st)
	case equation.LowerLimit:
		base := l.arg(e, st, depth)
		out.b = l.limits(base, l.arg(it.Arg("lim"), st.script().cramp(), depth), nil, st, 0)
	case equation.UpperLimit:
		base := l.arg(e, st, depth)
		out.b = l.limits(base, nil, l.arg(it.Arg("lim"), st.script(), depth), st, 0)
	case equation.Function:
		name := l.arg(it.Arg("fName"), st, depth)
		arg := l.arg(e, st, depth)
		b := &box{}
		l.put(b, name, 0, 0)
		b.w = name.w
		if arg.w > 0 && name.w > 0 {
			b.w += Length(mulDiv(int64(out.size), mu[1], 18))
		}
		l.put(b, arg, b.w, 0)
		b.w += arg.w
		out.class, out.b = classOp, b
	case equation.Matrix:
		out.b = l.matrix(it, p, st, depth)
	case equation.EquationArray:
		out.b = l.array(it, p, st, depth)
	default:
		out.b = &box{}
	}
	return out
}

func (l *layouter) fraction(it equation.Item, p equation.Properties, st style, depth int) *box {
	// Display style keeps the terms at full size unless the document asks for
	// small fractions; elsewhere they step down ([MS-OI29500], m:smallFrac).
	var inner style
	switch {
	case p.FractionType == "lin":
		inner = st
	case st.display && !l.s.SmallFractions:
		inner = st
	case st.display:
		inner = style{level: st.level, cramped: st.cramped}
	default:
		inner = st.script()
	}
	num := l.arg(it.Arg("num"), inner, depth)
	den := l.arg(it.Arg("den"), inner.cramp(), depth)
	out := &box{}
	size := l.size(st, l.o.Size)
	axis := l.k(st, mathtable.AxisHeight)
	pick := func(display, other mathtable.Constant) Length {
		if st.display {
			return l.k(st, display)
		}
		return l.k(st, other)
	}
	switch p.FractionType {
	case "lin":
		slash := l.char('/', size, l.o.Color)
		for _, b := range []*box{num, slash, den} {
			l.put(out, b, out.w, 0)
			out.w += b.w
		}
	case "skw":
		half := l.k(st, mathtable.SkewedFractionVerticalGap) / 2
		up := -(axis + half) - num.desc
		down := -(axis - half) + den.asc
		slash := l.stretch('/', num.asc+num.desc+den.asc+den.desc, size, l.o.Color, true, false)
		l.put(out, num, 0, up)
		l.put(out, slash, num.w, (slash.asc-slash.desc)/2-axis)
		l.put(out, den, num.w+slash.w, down)
		out.w = num.w + slash.w + den.w
	default:
		out.w = max(num.w, den.w)
		var up, down Length
		if p.FractionType == "noBar" {
			up = pick(mathtable.StackTopDisplayStyleShiftUp, mathtable.StackTopShiftUp)
			down = pick(mathtable.StackBottomDisplayStyleShiftDown, mathtable.StackBottomShiftDown)
			gap := (up - num.desc) - (den.asc - down)
			if lack := pick(mathtable.StackDisplayStyleGapMin, mathtable.StackGapMin) - gap; lack > 0 {
				up += (lack + 1) / 2
				down += lack / 2
			}
		} else {
			t := l.k(st, mathtable.FractionRuleThickness)
			top := axis + t/2
			up = max(pick(mathtable.FractionNumeratorDisplayStyleShiftUp, mathtable.FractionNumeratorShiftUp),
				top+pick(mathtable.FractionNumDisplayStyleGapMin, mathtable.FractionNumeratorGapMin)+num.desc)
			down = max(pick(mathtable.FractionDenominatorDisplayStyleShiftDown, mathtable.FractionDenominatorShiftDown),
				-(top-t)+pick(mathtable.FractionDenomDisplayStyleGapMin, mathtable.FractionDenominatorGapMin)+den.asc)
			l.ruled(out, 0, -top, out.w, t)
			out.asc = top
		}
		l.put(out, num, (out.w-num.w)/2, -up)
		l.put(out, den, (out.w-den.w)/2, down)
	}
	return out
}

// shifts places the scripts of a base: how far the superscript goes up and the
// subscript down.
func (l *layouter) shifts(base, sub, sup *box, st style) (up, down Length) {
	boxed := !base.single
	if sup != nil {
		up = l.k(st, mathtable.SuperscriptShiftUp)
		if st.cramped {
			up = l.k(st, mathtable.SuperscriptShiftUpCramped)
		}
		if boxed {
			up = max(up, base.asc-l.k(st, mathtable.SuperscriptBaselineDropMax))
		}
		up = max(up, l.k(st, mathtable.SuperscriptBottomMin)+sup.desc)
	}
	if sub != nil {
		down = l.k(st, mathtable.SubscriptShiftDown)
		if boxed {
			down = max(down, base.desc+l.k(st, mathtable.SubscriptBaselineDropMin))
		}
		if sup == nil {
			down = max(down, sub.asc-l.k(st, mathtable.SubscriptTopMax))
		}
	}
	if sub != nil && sup != nil {
		if lack := l.k(st, mathtable.SubSuperscriptGapMin) - ((up - sup.desc) - (sub.asc - down)); lack > 0 {
			rise := min(lack, max(0, l.k(st, mathtable.SuperscriptBottomMaxWithSubscript)-(up-sup.desc)))
			up += rise
			down += lack - rise
		}
	}
	return up, down
}

// scripts puts a subscript and a superscript, either of which may be nil, after
// a base.
func (l *layouter) scripts(base, sub, sup *box, st style, aligned bool) *box {
	up, down := l.shifts(base, sub, sup, st)
	out := &box{}
	l.put(out, base, 0, 0)
	var w Length
	if sup != nil {
		x := base.ic
		if aligned && sub != nil {
			x = 0
		}
		l.put(out, sup, base.w+x, -up)
		w = x + sup.w
	}
	if sub != nil {
		l.put(out, sub, base.w, down)
		w = max(w, sub.w)
	}
	out.w = base.w + w + l.k(st, mathtable.SpaceAfterScript)
	return out
}

func (l *layouter) prescripts(base, sub, sup *box, st style) *box {
	up, down := l.shifts(base, sub, sup, st)
	w := max(sub.w, sup.w)
	out := &box{}
	l.put(out, sup, w-sup.w, -up)
	l.put(out, sub, w-sub.w, down)
	w += l.k(st, mathtable.SpaceAfterScript)
	l.put(out, base, w, 0)
	out.w = w + base.w
	return out
}

func (l *layouter) radical(it equation.Item, p equation.Properties, st style, depth int) *box {
	e := l.arg(it.Arg("e"), st.cramp(), depth)
	gap := l.k(st, mathtable.RadicalVerticalGap)
	if st.display {
		gap = l.k(st, mathtable.RadicalDisplayStyleVerticalGap)
	}
	t := l.k(st, mathtable.RadicalRuleThickness)
	need := e.asc + e.desc + gap + t
	sign := l.stretch('√', need, l.size(st, l.o.Size), l.o.Color, true, false)
	height := sign.asc + sign.desc
	if height > need {
		gap += (height - need) / 2
	}
	top := -(e.asc + gap + t)
	dy := top + sign.asc
	out := &box{}
	var x Length
	if !p.HideDegree {
		if deg := l.arg(it.Arg("deg"), style{level: 2, cramped: st.cramped}, depth); deg.w > 0 {
			before := l.k(st, mathtable.RadicalKernBeforeDegree)
			x = max(0, before+deg.w+l.k(st, mathtable.RadicalKernAfterDegree))
			raise := Length(mulDiv(int64(height), int64(max(0, min(l.consts[mathtable.RadicalDegreeBottomRaisePercent], 100))), 100))
			l.put(out, deg, before, dy+sign.desc-raise-deg.desc)
		}
	}
	l.put(out, sign, x, dy)
	l.ruled(out, x+sign.w, top, e.w, t)
	l.put(out, e, x+sign.w, 0)
	out.asc = max(out.asc, -top+l.k(st, mathtable.RadicalExtraAscender))
	out.w = x + sign.w + e.w
	return out
}

// centre is how far down a tall sign goes for its middle to be on the axis.
func (l *layouter) centre(b *box, st style) Length {
	return (b.asc-b.desc)/2 - l.k(st, mathtable.AxisHeight)
}

// limits sets a lower and an upper limit, either of which may be nil, centred
// under and over a base. lean is the italics correction of the operator, which
// moves the two apart.
func (l *layouter) limits(base, lower, upper *box, st style, lean Length) *box {
	w := base.w
	if lower != nil {
		w = max(w, lower.w)
	}
	if upper != nil {
		w = max(w, upper.w)
	}
	out := &box{w: w}
	l.put(out, base, (w-base.w)/2, 0)
	if upper != nil {
		rise := base.asc + max(l.k(st, mathtable.UpperLimitGapMin)+upper.desc, l.k(st, mathtable.UpperLimitBaselineRiseMin))
		l.put(out, upper, (w-upper.w)/2+lean/2, -rise)
	}
	if lower != nil {
		drop := base.desc + max(l.k(st, mathtable.LowerLimitGapMin)+lower.asc, l.k(st, mathtable.LowerLimitBaselineDropMin))
		l.put(out, lower, (w-lower.w)/2-lean/2, drop)
	}
	return out
}

func (l *layouter) nary(it equation.Item, p equation.Properties, st style, depth int) *box {
	e := l.arg(it.Arg("e"), st, depth)
	ch := first(p.Char.Or("∫"))
	size := l.size(st, l.o.Size)
	op := &box{}
	if ch != 0 {
		var target Length
		if st.display {
			target = l.k(st, mathtable.DisplayOperatorMinHeight)
		}
		if p.Grow {
			target = max(target, e.asc+e.desc)
		}
		sign := l.stretch(ch, target, size, l.o.Color, true, false)
		dy := l.centre(sign, st)
		l.put(op, sign, 0, dy)
		op.w, op.ic = sign.w, sign.ic
		op.asc, op.desc = sign.asc-dy, sign.desc+dy
	}
	location := p.LimitLocation
	if location == "" {
		switch {
		case !st.display:
			location = "subSup"
		case equation.IsIntegral(ch):
			location = l.s.IntegralLimits
		default:
			location = l.s.NaryLimits
		}
	}
	var sub, sup *box
	if !p.HideSubscript {
		if b := l.arg(it.Arg("sub"), st.script().cramp(), depth); b.w > 0 {
			sub = b
		}
	}
	if !p.HideSuperscript {
		if b := l.arg(it.Arg("sup"), st.script(), depth); b.w > 0 {
			sup = b
		}
	}
	switch {
	case sub == nil && sup == nil:
	case location == "undOvr":
		op = l.limits(op, sub, sup, st, op.ic)
	default:
		op = l.scripts(op, sub, sup, st, false)
	}
	out := &box{}
	l.put(out, op, 0, 0)
	out.w = op.w
	if e.w > 0 {
		if out.w > 0 {
			out.w += Length(mulDiv(int64(size), mu[1], 18))
		}
		l.put(out, e, out.w, 0)
		out.w += e.w
	}
	return out
}

// delimiter sets the brackets around arguments (ECMA-376 Part 1, 22.1.2.24).
func (l *layouter) delimiter(it equation.Item, p equation.Properties, st style, depth int) *box {
	var parts []*box
	var asc, desc Length
	for _, a := range it.Elements() {
		b := l.arg(a, st, depth)
		parts = append(parts, b)
		asc, desc = max(asc, b.asc), max(desc, b.desc)
	}
	axis := l.k(st, mathtable.AxisHeight)
	match := p.Shape == "match"
	var target Length
	if p.Grow {
		target = 2 * max(asc-axis, desc+axis)
		if match {
			target = asc + desc
		}
	}
	out := &box{}
	add := func(c string) {
		r := first(c)
		if r == 0 {
			return
		}
		size := l.size(st, l.o.Size)
		sign := l.stretch(r, target, size, l.o.Color, true, false)
		var dy Length
		plain := len(sign.glyphs) == 1 && sign.glyphs[0].ID == l.face.GlyphIndex(r)
		switch {
		case !p.Grow || plain && sign.asc >= asc && sign.desc >= desc:
		case match:
			dy = (sign.asc-sign.desc)/2 - (asc-desc)/2
		default:
			dy = l.centre(sign, st)
		}
		l.put(out, sign, out.w, dy)
		out.w += sign.w
	}
	add(p.BeginChar.Or("("))
	for i, b := range parts {
		if i > 0 {
			add(p.SeparatorChar.Or("|"))
		}
		l.put(out, b, out.w, 0)
		out.w += b.w
	}
	add(p.EndChar.Or(")"))
	return out
}

func (l *layouter) accent(e *box, p equation.Properties, st style) *box {
	ch := combining(first(p.Char.Or("\u0302")))
	if ch == 0 {
		return e
	}
	size := l.size(st, l.o.Size)
	mark := l.stretch(ch, e.w, size, l.o.Color, false, true)
	// Where the two are held over each other: what the table says, else the
	// middle.
	at := (e.w + e.ic) / 2
	if e.single && l.table != nil && len(e.glyphs) == 1 && e.glyphs[0].Face == l.face {
		if v, ok := l.table.TopAccentAttachment(e.id); ok {
			at = l.scaled(int64(v), e.glyphs[0].Size)
		}
	}
	own := mark.w / 2
	if len(mark.glyphs) == 1 {
		g := mark.glyphs[0]
		r, _, _ := g.Face.GlyphBounds(g.ID)
		own = Length(mulDiv((units(r.MinX)+units(r.MaxX))/2, int64(size), int64(max(16, g.Face.UnitsPerEm()))))
		if l.table != nil && g.Face == l.face {
			if v, ok := l.table.TopAccentAttachment(g.ID); ok {
				own = l.scaled(int64(v), size)
			}
		}
	}
	out := &box{w: e.w}
	l.put(out, e, 0, 0)
	l.put(out, mark, at-own, -max(0, e.asc-l.k(st, mathtable.AccentBaseHeight)))
	return out
}

func (l *layouter) bar(e *box, top bool, st style) *box {
	out := &box{w: e.w}
	l.put(out, e, 0, 0)
	if top {
		t := l.k(st, mathtable.OverbarRuleThickness)
		y := -(e.asc + l.k(st, mathtable.OverbarVerticalGap) + t)
		l.ruled(out, 0, y, e.w, t)
		out.asc = -y + l.k(st, mathtable.OverbarExtraAscender)
	} else {
		t := l.k(st, mathtable.UnderbarRuleThickness)
		y := e.desc + l.k(st, mathtable.UnderbarVerticalGap)
		l.ruled(out, 0, y, e.w, t)
		out.desc = y + t + l.k(st, mathtable.UnderbarExtraDescender)
	}
	return out
}

func (l *layouter) borderBox(e *box, p equation.Properties, st style) *box {
	t := l.k(st, mathtable.FractionRuleThickness)
	pad := l.size(st, l.o.Size)/5 + t
	w, asc, desc := e.w+2*pad, e.asc+pad, e.desc+pad
	out := &box{w: w, asc: asc, desc: desc}
	l.put(out, e, pad, 0)
	if !p.HideTop {
		l.ruled(out, 0, -asc, w, t)
	}
	if !p.HideBottom {
		l.ruled(out, 0, desc-t, w, t)
	}
	if !p.HideLeft {
		l.ruled(out, 0, -asc, t, asc+desc)
	}
	if !p.HideRight {
		l.ruled(out, w-t, -asc, t, asc+desc)
	}
	if p.StrikeHorizontal {
		l.ruled(out, 0, (desc-asc)/2-t/2, w, t)
	}
	if p.StrikeVertical {
		l.ruled(out, w/2-t/2, -asc, t, asc+desc)
	}
	if p.StrikeBottomLeftToTopRight {
		out.strokes = append(out.strokes, Stroke{0, desc, w, -asc, t, l.o.Color})
	}
	if p.StrikeTopLeftToBottomRight {
		out.strokes = append(out.strokes, Stroke{0, -asc, w, desc, t, l.o.Color})
	}
	return out
}

// phantom keeps the room of a box, or some of it, with or without what it
// draws (ECMA-376 Part 1, 22.1.2.81).
func phantom(e *box, p equation.Properties) *box {
	out := *e
	out.single = false
	if !p.Show {
		out.glyphs, out.rules, out.strokes = nil, nil, nil
	}
	if p.ZeroWidth {
		out.w = 0
	}
	if p.ZeroAscent {
		out.asc = 0
	}
	if p.ZeroDescent {
		out.desc = 0
	}
	return &out
}

func (l *layouter) groupChar(e *box, p equation.Properties, st style) *box {
	ch := first(p.Char.Or("⏟"))
	if ch == 0 {
		return e
	}
	top := p.Position.Or("bot") == "top"
	mark := l.stretch(ch, e.w, l.size(st, l.o.Size), l.o.Color, false, false)
	var y Length
	if top {
		y = -max(l.k(st, mathtable.StretchStackTopShiftUp), e.asc+l.k(st, mathtable.StretchStackGapAboveMin)+mark.desc)
	} else {
		y = max(l.k(st, mathtable.StretchStackBottomShiftDown), e.desc+l.k(st, mathtable.StretchStackGapBelowMin)+mark.asc)
	}
	// The base is on the baseline unless the character is asked to be.
	var base Length
	if vj := p.VerticalJustification.Value; top && vj == "top" || !top && vj == "bot" {
		base, y = -y, 0
	}
	w := max(e.w, mark.w)
	out := &box{w: w, asc: -1 << 40, desc: -1 << 40}
	l.put(out, e, (w-e.w)/2, base)
	l.put(out, mark, (w-mark.w)/2, y)
	return out
}
