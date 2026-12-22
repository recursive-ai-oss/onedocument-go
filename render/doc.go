// Package render paints laid-out documents: pages of shapes, pictures, text and
// charts as display lists of recursiveai.org/go/onerender, and from those as
// images.
//
// Each kind of document has its own package, so that a program links only what
// it uses: render/pages paints Word documents and render/slides presentations.
// Both return a [Document].
//
// Text is drawn with the fonts given to [WithFonts] only. Nothing is fetched:
// a linked picture is left out. Effects are drawn as vectors with the filters
// of the display list. The same input, options and fonts give the same pixels.
//
// [Painter] is the layer underneath, for a program that places things itself.
package render
