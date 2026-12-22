package document

import "recursiveai.org/go/onedocument/drawing"

// DrawingResolver resolves the colours and styles of the document's shapes
// against its theme and colour scheme mapping. A document without a theme has
// empty schemes. The result belongs to the caller.
func (d *Document) DrawingResolver() *drawing.Resolver {
	th := d.colors()
	styles, mapping := th.styles, th.mapping
	return &drawing.Resolver{Theme: &styles, Map: &mapping}
}
