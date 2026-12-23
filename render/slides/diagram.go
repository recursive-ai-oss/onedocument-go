package slides

import (
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	slidelayout "recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/smartart"
)

// startDiagram keeps the frame of the shapes that layout put after it, and
// reports a diagram that it could not read.
func (b *builder) startDiagram(obj *slidelayout.Object, next []*layout.Block) {
	b.diagram = obj
	b.p.ReportDiagram(obj.Shape.Node(), obj.Diagram)
	if len(next) > 0 {
		if _, ok := next[0].Source.(*smartart.Shape); ok {
			return
		}
	}
	b.p.Report(paint.ContentSkipped)
}

// diagramShape paints a shape of a SmartArt diagram, or its text.
func (b *builder) diagramShape(s *smartart.Shape, block *layout.Block) {
	alt := ""
	if b.diagram != nil {
		alt = b.alternative(b.diagram.Shape)
	}
	if len(block.Lines) == 0 {
		paint := func() { b.p.Diagram(s, b.res.Drawing()) }
		if alt == "" {
			paint()
			return
		}
		b.p.Tag(onerender.TagData{Role: onerender.TagFigure, Alt: alt}, b.diagram, paint)
		return
	}
	if b.diagram == nil || !b.own(b.diagram.Shape) {
		b.p.DiagramText(block.Lines)
		return
	}
	b.p.Tag(onerender.TagData{Role: onerender.TagP}, s, func() { b.p.DiagramText(block.Lines) })
}
