// Package render paints laid-out documents: pages of shapes, pictures, text and
// charts as display lists of recursiveai.org/go/onerender, and from those as
// images.
//
// Each kind of document has its own package, so that a program links only what
// it uses: render/pages paints Word documents, render/slides presentations and
// render/sheets workbooks. All return a [Document], which writes PDF, SVG and
// pictures.
//
// Text is drawn with the fonts given to [WithFonts] and, unless
// [WithoutEmbeddedFonts], those a Word document embeds. Nothing is fetched:
// a linked picture is left out. Effects are drawn as vectors with the filters
// of the display list. The same input, options and fonts give the same bytes.
//
// [Painter] is the layer underneath, for a program that places things itself.
package render
