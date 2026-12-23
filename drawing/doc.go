// Package drawing holds DrawingML, the drawing language shared by word
// processing, spreadsheet and presentation documents: themes, colours, shape
// properties and text.
//
// Most programs meet these types through a document, sheet or slide. On their
// own, for example, the preset shapes:
//
//	fmt.Println(len(drawing.PresetNames()))
//
// It offers two kinds of value. Views, such as [ShapeProperties], [TextBody]
// and [Theme], wrap a [markup.Node] and edit it in place, keeping whatever
// they do not understand. Values, such as [Color], [Fill] and
// [RunProperties], are small copies of what the markup says, which can be
// merged with what they inherit and resolved against a theme. Treat values as
// immutable; an edit is made by handing a value back to a view.
//
// A property that the markup does not write is left unset: an [Opt] that is
// not set, a [Color] of kind [ColorUnset], a [Fill] of kind [FillUnset]. That
// is what lets inheritance work. Reading never fails on a single bad
// attribute; the attribute counts as absent.
//
// [Geometry] turns a preset or custom shape into paths at a size. [TableStyle]
// formats the cells of a presentation's tables, and [DocumentDrawing] and
// [SheetAnchor] place objects in documents and on sheets.
//
// Nothing here paints.
package drawing
