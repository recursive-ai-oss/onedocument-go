package render

import (
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/smartart"
)

// DiagramReport says how one SmartArt diagram on a painted page was made.
type DiagramReport struct {
	// Page is the first page it is on, counted from 0 among those painted, before
	// [Document.Select].
	Page int
	// Name is the name of the frame that holds the diagram, "" when it has none.
	Name string
	// Source is where the shapes come from; [smartart.NoSource] is a diagram
	// that is not painted.
	Source smartart.Source
	// Reason is why the stored drawing was not used, or is out of date.
	Reason smartart.Reason
	// Shapes is the number of shapes.
	Shapes int
}

// maxDiagramReports bounds the reports of one document.
const maxDiagramReports = 10_000

// ReportDiagram records how the diagram of a frame was made, on the page added
// last. A frame painted again, on another page, is not recorded again. A nil
// result is one that could not be read.
func (p *Painter) ReportDiagram(frame markup.Node, result *smartart.Result) {
	if len(p.doc.Diagrams) >= maxDiagramReports || p.reported[frame] {
		return
	}
	p.reported[frame] = true
	r := DiagramReport{Page: max(0, len(p.doc.Pages)-1), Name: frameName(frame)}
	if result != nil {
		r.Source, r.Reason, r.Shapes = result.Source, result.Reason, len(result.Shapes)
	}
	p.doc.Diagrams = append(p.doc.Diagrams, r)
}

// frameName looks up from n for the non-visual properties that name a drawing
// object: cNvPr under an nv… element, or wp:docPr.
func frameName(n markup.Node) string {
	for range 5 {
		if n.IsZero() {
			break
		}
		for c := range n.Elements() {
			switch local := c.LocalName(); {
			case local == "docPr":
				v, _ := c.Attr("", "name")
				return v
			case len(local) > 2 && local[:2] == "nv":
				for p := range c.Elements() {
					if p.LocalName() == "cNvPr" {
						v, _ := p.Attr("", "name")
						return v
					}
				}
			}
		}
		n = n.Parent()
	}
	return ""
}
