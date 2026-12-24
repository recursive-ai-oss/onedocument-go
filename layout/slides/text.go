package slides

import (
	"context"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/dmltext"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
)

type builder struct {
	// groups are those around the shape being placed, outermost first.
	groups []*presentation.Shape
	ctx    context.Context
	p      *presentation.Presentation
	fonts  *layout.Fonts
	config config
	setter textset.Setter
	notes  map[string]bool
	subs   map[string]layout.Substitution

	// What the slides inherit, read once.
	resolved *presentation.ResolveCache

	// Those of the slide being laid out.
	res     *presentation.Resolution
	current *presentation.Slide
	number  int
	colors  drawing.ColorContext
}

func (b *builder) note(code string) { b.notes[code] = true }

const nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"

// dml is the text core for the slide being laid out.
func (b *builder) dml() *dmltext.Setter {
	return &dmltext.Setter{Ctx: b.ctx, Fonts: b.fonts, Shaper: b.setter, Colors: b.colors, Note: b.note,
		Substituted: func(s layout.Substitution) {
			if _, ok := b.subs[s.Requested]; !ok {
				b.subs[s.Requested] = s
			}
		},
		Value: func(run *dmltext.Run) string {
			switch {
			case run.Field == "slidenum":
				return strconv.Itoa(b.number)
			case strings.HasPrefix(run.Field, "datetime") && !b.config.now.IsZero():
				return dateText(run.Field, b.config.now)
			}
			return run.Text
		}}
}

// dmlText is the text of a shape as the text core takes it.
func dmlText(t presentation.Text) dmltext.Text {
	out := dmltext.Text{Body: t.Body, Paragraphs: make([]dmltext.Paragraph, len(t.Paragraphs))}
	for i, p := range t.Paragraphs {
		runs := make([]dmltext.Run, len(p.Runs))
		for j, r := range p.Runs {
			runs[j] = dmltext.Run(r)
		}
		out.Paragraphs[i] = dmltext.Paragraph{Node: p.Node, Properties: p.Properties, Runs: runs, End: p.End}
	}
	return out
}

func (b *builder) body(text presentation.Text, area layout.Rect, block *layout.Block) ([]*layout.Line, []layout.Fill, error) {
	return b.dml().Body(dmlText(text), area, block)
}

func (b *builder) flow(text presentation.Text, width, height layout.Length) ([]*layout.Line, layout.Length, error) {
	return b.dml().Flow(dmlText(text), width, height)
}

func (b *builder) hex(c drawing.Color) string { return b.dml().Hex(c) }

func (b *builder) fillColor(f drawing.Fill) string { return b.dml().FillColor(f) }
