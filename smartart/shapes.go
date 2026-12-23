package smartart

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
)

// Shape is one shape of a diagram, placed in the diagram's frame.
type Shape struct {
	// ModelID is the data model point the shape shows or stands for.
	ModelID string
	// Name is the name of the layout node, "" for a stored shape.
	Name string
	// Geometry is a preset shape name, "custom", or "" for text alone. Text
	// whose geometry the definition hides is in a "rect" without fill or line.
	Geometry string
	Adjust   []drawing.Guide
	// Path is the course of a bent or slanted connector, before Rotation.
	Path []Point
	// HeadArrow and TailArrow are arrowheads at the start and end of a line.
	HeadArrow, TailArrow bool
	// Box is where the shape is before it turns about its centre.
	Box layout.Rect
	// Rotation is clockwise, in 60000ths of a degree.
	Rotation     int32
	FlipH, FlipV bool
	Fill, Line   Color
	// LineWidth is zero when nothing states it.
	LineWidth layout.Length
	TextColor Color
	// Style holds the line, fill, effect and font references of the quick
	// style.
	Style      drawing.ShapeStyle
	Paragraphs []Paragraph
	// FontSize is the size of the text in points, zero without text.
	FontSize float64
	// TextBox is the room for the text, and Lines the text set in it.
	TextBox layout.Rect
	Lines   []*layout.Line
}

// Point is a position in a frame.
type Point struct{ X, Y layout.Length }

// Paragraph is one paragraph of the text of a shape.
type Paragraph struct {
	// Level is 0 for the node's own text and counts down the tree for the
	// text of nodes under it, which is bulleted.
	Level int
	Text  string
	// Properties are those written on the first run.
	Properties drawing.RunProperties
	// Align is "l", "ctr", "r" or "just"; "" when not stated.
	Align string
	// The typeface each run names, "" for the theme's, to measure the runs
	// apart when no fonts are given.
	faces []face
}

type face struct {
	runes int
	latin string
}

// Text returns the text of the shape, paragraphs joined by a line feed.
func (s *Shape) Text() string {
	lines := make([]string, len(s.Paragraphs))
	for i, p := range s.Paragraphs {
		lines[i] = p.Text
	}
	return strings.Join(lines, "\n")
}

// Source says where the shapes of a [Result] come from.
type Source uint8

const (
	// NoSource: there is nothing to paint.
	NoSource Source = iota
	// StoredDrawing is the drawing kept in the file.
	StoredDrawing
	// LaidOut is the layout definition run over the data.
	LaidOut
)

func (s Source) String() string {
	switch s {
	case StoredDrawing:
		return "stored"
	case LaidOut:
		return "laid out"
	}
	return "none"
}

// Reason says why the stored drawing was not simply used.
type Reason string

const (
	// Missing: the file holds no drawing.
	Missing Reason = "missing"
	// Stale: a text of the data model is in no shape of the drawing.
	Stale Reason = "stale"
	// Forced: [Always] was asked for.
	Forced Reason = "forced"
	// NotAllowed: [Never] was asked for and there is no drawing.
	NotAllowed Reason = "regeneration-off"
)

// Regeneration says when [Diagram.Shapes] runs the layout.
type Regeneration uint8

const (
	// WhenMissingOrStale uses the stored drawing while it shows the data.
	WhenMissingOrStale Regeneration = iota
	// Always runs the layout.
	Always
	// Never uses the stored drawing only.
	Never
)

// Result is what painting a diagram would show.
type Result struct {
	Source Source
	// Reason is "" when the stored drawing is used and is up to date.
	Reason Reason
	// Shapes are in the order to paint them.
	Shapes []*Shape
	// Substitutions are the families of the text of the shapes that the fonts
	// of [WithFonts] did not have, sorted by the name asked for.
	Substitutions []layout.Substitution
}

// Blocks returns the shapes as blocks of a [layout.Canvas], two for a shape
// with text: one whose Source is the *Shape, to be painted with its geometry,
// and one with its lines.
func (r *Result) Blocks() []*layout.Block {
	var out []*layout.Block
	for _, s := range r.Shapes {
		out = append(out, &layout.Block{Source: s})
		if len(s.Lines) > 0 {
			out = append(out, &layout.Block{Source: s, Lines: s.Lines})
		}
	}
	return out
}

// Option changes how shapes are made.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

type config struct {
	fonts        *layout.Fonts
	scheme       drawing.FontScheme
	colors       func(drawing.Color) string
	regeneration Regeneration
	x, y         layout.Length
	// replaced collects the fonts stood in for, when set.
	replaced *[]layout.Substitution
}

// WithFonts sets the fonts to measure and set text with. Without any, text is
// measured with the widths of a typical sans-serif face and no Lines are set.
func WithFonts(f *layout.Fonts) Option { return option(func(c *config) { c.fonts = f }) }

// replacedInto collects the fonts stood in for while the text is set.
func replacedInto(into *[]layout.Substitution) Option {
	return option(func(c *config) { c.replaced = into })
}

// WithFontScheme sets the theme fonts of the host, which text without a font
// of its own uses. Without it that is Calibri.
func WithFontScheme(s drawing.FontScheme) Option { return option(func(c *config) { c.scheme = s }) }

// WithColors sets how a colour becomes the RRGGBB that set text is painted
// with, using the host's theme. Without it only colours written as RGB are.
func WithColors(resolve func(drawing.Color) string) Option {
	return option(func(c *config) { c.colors = resolve })
}

// WithRegeneration sets when [Diagram.Shapes] runs the layout.
func WithRegeneration(r Regeneration) Option {
	return option(func(c *config) { c.regeneration = r })
}

// WithOrigin puts the frame's top left corner at a place of a page; without it
// positions are those in the frame.
func WithOrigin(x, y layout.Length) Option { return option(func(c *config) { c.x, c.y = x, y }) }

func newConfig(options []Option) *config {
	c := &config{}
	for _, o := range options {
		o.apply(c)
	}
	if c.colors == nil {
		c.colors = func(color drawing.Color) string {
			if color.Kind() != drawing.ColorRGB {
				return ""
			}
			v, ok := color.Resolve(drawing.ColorContext{})
			if !ok {
				return ""
			}
			return drawing.RGB{R: v.R, G: v.G, B: v.B}.Hex()
		}
	}
	return c
}

// emu turns points into a length, bounded well beyond any page.
func emu(points float64) layout.Length {
	const most = 1e6
	if !(points > -most && points < most) {
		return 0
	}
	return layout.Length(math.Round(float64(points * float64(layout.Point))))
}

func toPoints(l layout.Length) float64 { return float64(l) / float64(layout.Point) }

const maxFrame = 100_000 * layout.Point

// frame is the size to use: the one given, or else the one the file states.
func (d *Diagram) frameSize(width, height layout.Length) (layout.Length, layout.Length, error) {
	if d.frame != nil {
		if width <= 0 {
			width = layout.Length(min(int64(d.frame.Width), int64(maxFrame)/10)) * 10
		}
		if height <= 0 {
			height = layout.Length(min(int64(d.frame.Height), int64(maxFrame)/10)) * 10
		}
	}
	if width <= 0 || height <= 0 || width > maxFrame || height > maxFrame {
		return 0, 0, diag.NewError(diag.ErrInvalid, "smartart.frame-size", diag.Location{}, "the frame has no usable size")
	}
	return width, height, nil
}

// Layout runs the layout definition over the data model in a frame of the
// given size; a size that is zero or less is the one of the frame in the file.
// The stored drawing is not looked at. It fails with [diag.ErrFormat] without
// a readable definition and with [diag.ErrLimit] for a diagram too large.
func (d *Diagram) Layout(width, height layout.Length, options ...Option) ([]*Shape, error) {
	return d.LayoutContext(context.Background(), width, height, options...)
}

// LayoutContext is [Diagram.Layout], stopping with the context's error when
// the context ends.
func (d *Diagram) LayoutContext(ctx context.Context, width, height layout.Length, options ...Option) ([]*Shape, error) {
	c := newConfig(options)
	width, height, err := d.frameSize(width, height)
	if err != nil {
		return nil, err
	}
	if d.parts.Layout == nil {
		return nil, formatError("the diagram has no layout definition")
	}
	def, err := parseDefinition(d.parts.Layout)
	if err != nil {
		return nil, err
	}
	frame := rect{w: toPoints(width), h: toPoints(height)}
	// A second pass gives the nodes that may grow the height their text asked
	// for in the first.
	var grown map[string]float64
	for {
		x := &expander{ctx: ctx, def: def, data: d.data, grown: grown, frame: frame.h}
		root, err := x.run()
		if err != nil {
			return nil, err
		}
		if err := x.place(root, frame); err != nil {
			return nil, err
		}
		if err := x.connect(root); err != nil {
			return nil, err
		}
		shapes, err := x.shapes(root, readStyling(d.parts.Colors, d.parts.Style), c)
		if err != nil || grown != nil || len(x.needs) == 0 {
			return shapes, err
		}
		grown = x.needs
	}
}

type drawn struct {
	it    *item
	shape *Shape
	order int
	// text is the node whose box and constraints the text follows.
	text *item
}

// shapes turns the arranged tree into shapes with their styles and text.
func (x *expander) shapes(root *item, style styling, c *config) ([]*Shape, error) {
	var all []drawn
	var walk func(*item) error
	walk = func(it *item) error {
		if err := x.spend(1); err != nil {
			return err
		}
		if s := x.shape(it); s != nil {
			order := len(all)
			if it.shape != nil {
				order += it.shape.zOrder
				// Lines sent far to the back lie there the last one first, as
				// Office stores a tree's.
				if it.connector() && it.shape.zOrder <= -999 {
					order = it.shape.zOrder - len(all)
				}
			}
			all = append(all, drawn{it, s, order, it})
		}
		for _, k := range it.kids {
			if err := walk(k); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	all, err := x.join(all)
	if err != nil {
		return nil, err
	}
	x.colour(all, style, c)
	if err := x.typeset(all, c); err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b drawn) int { return a.order - b.order })
	out := make([]*Shape, len(all))
	for i, d := range all {
		out[i] = d.shape
	}
	return out, nil
}

// join gives the text of a node with hidden geometry to the shape that shows
// the same points beside it, as Office stores them: one shape whose text has
// its own place.
func (x *expander) join(all []drawn) ([]drawn, error) {
	visible := map[*item][]int{} // by parent
	for i, d := range all {
		if d.it.parent != nil && d.shape.Geometry != "" && len(d.it.of) > 0 {
			visible[d.it.parent] = append(visible[d.it.parent], i)
		}
	}
	gone := map[int]bool{}
	taken := map[int]bool{}
	for i, d := range all {
		if d.it.shape == nil || !d.it.shape.hide || len(d.shape.Paragraphs) == 0 || d.it.parent == nil {
			continue
		}
		if err := x.spend(len(visible[d.it.parent]) + len(d.it.of)); err != nil {
			return nil, err
		}
		for _, j := range visible[d.it.parent] {
			if !taken[j] && slices.Equal(all[j].it.of, d.it.of) {
				// A shape that only shows the node takes the text's
				// place from the hidden one; a text node keeps its own.
				if all[j].it.alg != "tx" {
					all[j].shape.Paragraphs, all[j].text = d.shape.Paragraphs, d.it
				}
				taken[j], gone[i] = true, true
				break
			}
		}
	}
	out := all[:0]
	for i, d := range all {
		if !gone[i] {
			out = append(out, d)
		}
	}
	return out, nil
}

func (x *expander) shape(it *item) *Shape {
	geometry, hidden := "", false
	var adjust []drawing.Guide
	rot := it.rot
	if it.shape != nil {
		geometry, hidden = it.shape.geometry, it.shape.hide
		rot += it.shape.rot
	}
	if it.cust != nil {
		rot += it.cust.angle
	}
	if geometry == "conn" {
		geometry = ""
	}
	if it.connector() {
		geometry = it.geometry
	}
	var paragraphs []Paragraph
	base := -1
	for _, p := range it.of {
		if base < 0 || p.depth < base {
			base = p.depth
		}
	}
	texted := false
	for _, p := range it.of {
		if p.typ == "doc" {
			continue
		}
		for _, n := range p.pt.paragraphs() {
			if x.steps > maxSteps {
				break
			}
			para := readParagraph(n)
			x.steps += 1 + len(para.Text)/64
			para.Level = min(p.depth-base, 8)
			texted = texted || strings.TrimSpace(para.Text) != ""
			paragraphs = append(paragraphs, para)
		}
	}
	// A composite without a shape only names what its parts show.
	if !texted || it.alg == "composite" && geometry == "" {
		paragraphs, texted = nil, false
	}
	if hidden && !texted || geometry == "" && !texted || !it.placed {
		return nil
	}
	if it.connector() && it.box.w <= 0 && it.box.h <= 0 {
		return nil
	}
	if hidden {
		geometry = ""
	}
	if it.shape != nil && len(it.shape.adjust) > 0 && !it.connector() {
		adjust = adjustments(geometry, it.shape.adjust)
	}
	if len(it.adjust) > 0 {
		adjust = it.adjust
	}
	rot = math.Mod(rot, 360)
	if rot < 0 {
		rot += 360
	}
	box := it.box
	if !it.connector() && it.shape != nil {
		// A shape its definition turns by a quarter fills its place once turned:
		// the box before the turn has the sides the other way round.
		if turn := math.Mod(math.Abs(it.shape.rot), 180); math.Abs(turn-90) < 1 {
			box = rect{box.cx() - float64(box.h/2), box.cy() - float64(box.w/2), box.h, box.w}
		}
	}
	s := &Shape{
		Name: it.name, Geometry: geometry, Adjust: adjust, Paragraphs: paragraphs,
		HeadArrow: it.head, TailArrow: it.tail,
		Box:      layout.Rect{X: emu(box.x), Y: emu(box.y), Width: emu(box.w), Height: emu(box.h)},
		Rotation: int32(math.Round(float64(rot * 60000))),
	}
	if it.pt.typ != "doc" {
		s.ModelID = it.pt.id
	}
	for _, p := range it.path {
		s.Path = append(s.Path, Point{emu(p[0]), emu(p[1])})
	}
	return s
}

// adjustments names the values a shape element gives by index.
func adjustments(preset string, values map[int]float64) []drawing.Guide {
	names, ok := drawing.AdjustNames(preset)
	if !ok {
		return nil
	}
	var out []drawing.Guide
	for i, name := range names {
		if v, ok := values[i+1]; ok {
			// Angles are written in degrees, other values as fractions.
			scale := 100000.0
			if math.Abs(v) > 10 {
				scale = 60000
			}
			out = append(out, drawing.Guide{Name: name, Formula: "val " + formatInt(math.Round(float64(v*scale)))})
		}
	}
	return out
}

func (x *expander) colour(all []drawn, style styling, c *config) {
	label := func(d drawn) string {
		switch {
		case d.it.styleLbl != "":
			return d.it.styleLbl
		case d.it.connector() && (d.shape.Geometry == "line" || d.shape.Geometry == "custom"):
			return "parChTrans1D1"
		case d.it.connector():
			return "sibTrans2D1"
		}
		return "node1"
	}
	// The index of a shape is that of its point among those with its label.
	type key struct {
		label string
		pt    *dnode
	}
	index, count := map[key]int{}, map[string]int{}
	for _, d := range all {
		k := key{label(d), d.it.pt}
		if _, ok := index[k]; !ok {
			index[k] = count[k.label]
			count[k.label]++
		}
	}
	// What the user formatted is kept on presentation points (21.4.3.4).
	type formatted struct{ assoc, name string }
	user := map[formatted]*point{}
	for _, p := range x.data.order {
		if p.typ != "pres" || dgm(p.node, "spPr").FirstElement().IsZero() {
			continue
		}
		pr := dgm(p.node, "prSet")
		user[formatted{attr(pr, "presAssocID"), attr(pr, "presName")}] = p
	}
	for _, d := range all {
		name := label(d)
		i, n := index[key{name, d.it.pt}], count[name]
		s := d.shape
		s.Style = style.styles[name]
		colors := style.colors[name]
		line := s.Geometry == "line" || s.Geometry == "custom"
		if s.Geometry != "" && !line {
			s.Fill = colors.fill.pick(i, n)
		}
		if s.Geometry != "" {
			s.Line = colors.line.pick(i, n)
		}
		if len(s.Paragraphs) > 0 {
			s.TextColor = colors.text.pick(i, n)
			if !s.TextColor.Color.IsSet() && s.Style.Font.Color.IsSet() {
				s.TextColor = Color{s.Style.Font.Color.Name(), s.Style.Font.Color}
			}
		}
		if p, ok := user[formatted{d.it.pt.id, d.it.name}]; ok {
			s.properties(dgm(p.node, "spPr"))
		}
		// Text whose geometry is hidden, and that no other shape took, is in
		// a rectangle that is not painted, as Office stores it.
		if d.it.shape != nil && d.it.shape.hide && s.Geometry == "" && len(s.Paragraphs) > 0 {
			s.Geometry, s.Fill, s.Line = "rect", Color{}, Color{}
			s.Style = drawing.ShapeStyle{Font: s.Style.Font}
		}
	}
}

// nodeTexts are the lines of the data model that a drawing should show.
func (d *Diagram) nodeTexts() []string {
	var out []string
	for queue := []*dnode{d.data.root}; len(queue) > 0; {
		n := queue[0]
		queue = append(queue[1:], n.kids...)
		if n.typ == "doc" {
			continue
		}
		for _, p := range n.pt.paragraphs() {
			for line := range strings.SplitSeq(paragraphText(p), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					out = append(out, line)
				}
			}
		}
	}
	return out
}

func (d *Diagram) stale(shapes []*Shape) bool {
	shown := map[string]bool{}
	for _, s := range shapes {
		for _, p := range s.Paragraphs {
			for line := range strings.SplitSeq(p.Text, "\n") {
				shown[strings.TrimSpace(line)] = true
			}
		}
	}
	return slices.ContainsFunc(d.nodeTexts(), func(t string) bool { return !shown[t] })
}

// Shapes returns what painting the diagram would show: the stored drawing, or
// the layout run in a frame of the given size when there is no drawing or it
// is out of date; [WithRegeneration] changes that. A size that is zero or less
// is the one of the frame in the file. When the layout cannot be read, an out
// of date drawing is used rather than nothing.
func (d *Diagram) Shapes(width, height layout.Length, options ...Option) (*Result, error) {
	return d.ShapesContext(context.Background(), width, height, options...)
}

// ShapesContext is [Diagram.Shapes], stopping with the context's error when
// the context ends.
func (d *Diagram) ShapesContext(ctx context.Context, width, height layout.Length, options ...Option) (*Result, error) {
	c := newConfig(options)
	var stored []*Shape
	var storedFonts, laidFonts []layout.Substitution
	if c.regeneration != Always {
		var err error
		if stored, err = d.Stored(append(slices.Clip(options), replacedInto(&storedFonts))...); err != nil && !errors.Is(err, diag.ErrFormat) {
			return nil, err
		}
	}
	result := &Result{}
	switch {
	case c.regeneration == Never:
		if stored == nil {
			result.Reason = NotAllowed
			return result, nil
		}
		result.Source, result.Shapes, result.Substitutions = StoredDrawing, stored, storedFonts
		return result, nil
	case c.regeneration == Always:
		result.Reason = Forced
	case stored == nil:
		result.Reason = Missing
	case d.stale(stored):
		result.Reason = Stale
	default:
		result.Source, result.Shapes, result.Substitutions = StoredDrawing, stored, storedFonts
		return result, nil
	}
	shapes, err := d.LayoutContext(ctx, width, height, append(slices.Clip(options), replacedInto(&laidFonts))...)
	switch {
	case err == nil:
		result.Source, result.Shapes, result.Substitutions = LaidOut, shapes, laidFonts
	case ctx.Err() != nil:
		return nil, err
	case stored != nil:
		result.Source, result.Shapes, result.Substitutions = StoredDrawing, stored, storedFonts
	}
	return result, nil
}
