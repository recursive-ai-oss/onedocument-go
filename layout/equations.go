package layout

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onefont"
)

// MathSource is the [Span.Source] of an equation in the layout of a document,
// and so the [Run.Source] of the glyph runs that draw it.
type MathSource struct {
	equation.Found
	// Owner is what holds the equation: the
	// document.Paragraph of a word-processing document.
	Owner any
	// Box is the equation as it is set on the line.
	Box *mathbox.Box

	options mathbox.Options
	// replaced are the fonts stood in for in Box.
	replaced []Substitution
}

// Equation is an equation on a line. Its glyphs are among the line's runs, its
// rules among the page's fills.
type Equation struct {
	// X and Width are the equation's place in the line.
	X, Width Length
	// Display reports one on a line of its own.
	Display bool
	// Source is the object's [Span.Source], a *MathSource for an equation that
	// the layout of a document set.
	Source any
	// Box holds what is drawn, from X and the line's baseline.
	Box *mathbox.Box
}

type mathFonts struct{ f *Fonts }

// mathRecorder notes the families an equation asked for and did not get.
type mathRecorder struct {
	mathFonts
	subs []Substitution
	// missed is a family with no stand-in by name, drawn with whatever has
	// the characters.
	missed string
}

func (m *mathRecorder) note(requested, actual string, kind SubstitutionKind) {
	if !slices.ContainsFunc(m.subs, func(s Substitution) bool { return s.Requested == requested }) {
		m.subs = append(m.subs, Substitution{requested, actual, kind})
	}
}

func (m *mathRecorder) Face(family string, bold, italic bool) (*onefont.Face, string) {
	face, used := m.mathFonts.Face(family, bold, italic)
	switch key := strings.ToLower(family); {
	case face == nil:
		m.missed = family
	case strings.EqualFold(used, family):
	case strings.EqualFold(metricCompatible[key], used):
		m.note(family, used, MetricCompatible)
	default:
		m.note(family, used, Approximate)
	}
	return face, used
}

func (m *mathRecorder) Covering(r rune, bold, italic bool) (*onefont.Face, string) {
	face, used := m.mathFonts.Covering(r, bold, italic)
	if face != nil && m.missed != "" {
		m.note(m.missed, used, Generic)
		m.missed = ""
	}
	return face, used
}

func (m mathFonts) Face(family string, bold, italic bool) (*onefont.Face, string) {
	e := m.f.find(family, bold, italic)
	if e == nil {
		key := strings.ToLower(family)
		for _, stand := range []map[string]string{metricCompatible, approximate} {
			if s, ok := stand[key]; ok && e == nil {
				e = m.f.find(s, bold, italic)
			}
		}
	}
	if e == nil {
		return nil, ""
	}
	return e.get(), e.family
}

func (m mathFonts) Covering(r rune, bold, italic bool) (*onefont.Face, string) {
	if e := m.f.covering(r, bold, italic); e != nil {
		return e.get(), e.family
	}
	return nil, ""
}

// MathFonts returns the set as package mathbox asks for fonts, to set an
// equation on its own.
func (f *Fonts) MathFonts() mathbox.Fonts { return mathFonts{f} }

// setMath is textset.SetMath.
func setMath(found equation.Found, o mathbox.Options, owner any) (*MathSource, error) {
	var recorder *mathRecorder
	if fonts, ok := o.Fonts.(mathFonts); ok {
		recorder = &mathRecorder{mathFonts: fonts}
		o.Fonts = recorder
	}
	box, err := mathbox.Layout(found.Equation, o)
	if err != nil {
		return nil, err
	}
	m := &MathSource{Found: found, Owner: owner, Box: box, options: o}
	if recorder != nil {
		m.replaced = recorder.subs
	}
	return m, nil
}

// span is textset.MathSpan.
func (m *MathSource) span(style *Style, start int) Span {
	return Span{Kind: ObjectSpan, Width: Length(m.Box.Width), Height: Length(m.Box.Ascent),
		Depth: Length(m.Box.Descent), Style: style, Source: m, Start: start}
}

func displayMath(sp *Span) *MathSource {
	if sp.Kind != ObjectSpan {
		return nil
	}
	if m, ok := sp.Source.(*MathSource); ok && m.Display {
		return m
	}
	return nil
}

// splitDisplayMath is textset.SplitDisplayMath.
func splitDisplayMath(spans []Span) []Span {
	if !slices.ContainsFunc(spans, func(s Span) bool { return displayMath(&s) != nil }) {
		return spans
	}
	out := make([]Span, 0, len(spans)+4)
	pending := false
	for i := range spans {
		sp := spans[i]
		math := displayMath(&sp) != nil
		if (pending || math && len(out) > 0 && out[len(out)-1].Kind != LineBreakSpan) && sp.Kind != LineBreakSpan {
			out = append(out, Span{Kind: LineBreakSpan, Style: sp.Style})
		}
		out = append(out, sp)
		pending = math
	}
	return out
}

// mathAt returns the display equation that starts the line at cluster at.
func (s *Shaped) mathAt(at int) *MathSource {
	if at >= len(s.clusters) || s.clusters[at].kind != kObject {
		return nil
	}
	if span := s.items[s.clusters[at].item].span; span >= 0 {
		return displayMath(&s.p.Spans[span])
	}
	return nil
}

// mathMargins are those of the document for a display equation.
func mathMargins(m *MathSource) (left, right Length) {
	if set := m.options.Settings; set.DisplayDefaults {
		return Length(set.LeftMargin) * twip, Length(set.RightMargin) * twip
	}
	return 0, 0
}

// fitMath returns s, or where the line at cluster at starts with a display
// equation that is wider than its room, a copy with the equation broken.
func (s *Shaped) fitMath(at int, width Length) *Shaped {
	m := s.mathAt(at)
	if m == nil {
		return s
	}
	left, right := mathMargins(m)
	room := width - s.p.IndentStart - s.p.IndentEnd - left - right
	if room <= 0 || Length(m.Box.Width) <= room && m.Box.Lines <= 1 {
		return s
	}
	o := m.options
	o.Width = mathbox.Length(room)
	box, err := mathbox.Layout(m.Equation, o)
	if err != nil {
		return s
	}
	fitted := *m
	fitted.Box = box
	c := *s
	c.clusters, c.items, c.p.Spans = slices.Clone(s.clusters), slices.Clone(s.items), slices.Clone(s.p.Spans)
	it := &c.items[c.clusters[at].item]
	it.width, it.asc, it.desc = Length(box.Width), Length(box.Ascent), Length(box.Descent)
	it.height = it.asc
	c.clusters[at].adv = it.width
	c.p.Spans[it.span].Source = &fitted
	return &c
}

// mathShift is how far from start a display equation used wide is moved so that
// it stands as the equation or the document asks (ECMA-376 Part 1, 22.1.2.51).
func (s *Shaped) mathShift(m *MathSource, width, start, used Length) Length {
	left, right := mathMargins(m)
	free := width - s.p.IndentStart - s.p.IndentEnd - left - right - used
	jc := m.Justification
	if jc == "" {
		jc = m.options.Settings.Justification
	}
	var offset Length
	switch jc {
	case "left":
	case "right":
		offset = free
	default:
		offset = free / 2
	}
	x := s.p.IndentStart + left + max(0, offset)
	if s.p.RightToLeft {
		// The caller mirrors the start of a right-to-left line.
		return width - x - used - start
	}
	return x - start
}

// maxMathRuns bounds the runs one equation is drawn with.
const maxMathRuns = 1 << 14

// expandMath turns the object runs of equations into the glyph runs that draw
// them.
func (s *Shaped) expandMath(l *Line) {
	isMath := func(r Run) bool {
		_, ok := r.Source.(*MathSource)
		return ok && r.Kind == ObjectRun
	}
	if !slices.ContainsFunc(l.Runs, isMath) {
		return
	}
	var runs []Run
	for _, r := range l.Runs {
		if !isMath(r) {
			runs = append(runs, r)
			continue
		}
		m := r.Source.(*MathSource)
		l.Equations = append(l.Equations, Equation{X: r.X, Width: r.Width, Display: m.Display, Source: m, Box: m.Box})
		first := len(runs)
		var text strings.Builder
		flush := func() {
			if len(runs) > first {
				runs[len(runs)-1].Text = text.String()
			}
			text.Reset()
		}
		styles := map[string]*Style{}
		for _, g := range m.Box.Glyphs {
			x, raise := r.X+Length(g.X), -Length(g.Y)
			var last *Run
			if n := len(runs); n > first {
				last = &runs[n-1]
			}
			if last == nil || last.Face != g.Face || last.Size != Length(g.Size) || last.Raise != raise ||
				last.Style.Color != g.Color || x < last.X {
				if len(runs)-first >= maxMathRuns {
					break
				}
				flush()
				st := styles[g.Color]
				if st == nil {
					st = &Style{Color: g.Color}
					styles[g.Color] = st
				}
				runs = append(runs, Run{Kind: TextRun, X: x, Style: st, Face: g.Face, Family: g.Family, Size: Length(g.Size),
					Raise: raise, Source: m, Start: r.Start, End: r.End})
				last = &runs[len(runs)-1]
				if !slices.Contains(l.Fonts, g.Family) {
					l.Fonts = append(l.Fonts, g.Family)
				}
			}
			last.Glyphs = append(last.Glyphs, Glyph{ID: g.ID, X: x - last.X, Advance: Length(g.Advance)})
			last.Width = max(last.Width, x-last.X+Length(g.Advance))
			text.WriteString(g.Text)
		}
		flush()
	}
	l.Runs = runs
}

// paintMath adds the rules and strokes of a line's equations to what is painted
// with it.
func paintMath(l *Line, add func(x, y, w, h Length, color string)) {
	l.Strokes = nil
	for i := range l.Equations {
		e := &l.Equations[i]
		color := func(c string) string {
			if c == "" {
				return "000000"
			}
			return c
		}
		for _, r := range e.Box.Rules {
			add(e.X+Length(r.X), l.Baseline+Length(r.Y), Length(r.Width), Length(r.Height), color(r.Color))
		}
		for _, s := range e.Box.Strokes {
			l.Strokes = append(l.Strokes, Stroke{X1: e.X + Length(s.X1), Y1: l.Baseline + Length(s.Y1), X2: e.X + Length(s.X2),
				Y2: l.Baseline + Length(s.Y2), Width: Length(s.Thickness), Color: color(s.Color)})
		}
	}
}
