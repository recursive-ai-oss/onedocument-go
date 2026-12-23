// Package paint is the painting engine under package render: it places lines,
// shapes, pictures, charts and diagrams on the pages of a [Book], which render
// wraps as its Result. The packages that paint a kind of document drive it.
//
// It does not import render, which imports it. What it needs from render it
// gets through the variables [NewConfig], [NewPDF] and [Wrap], which render
// sets when it is loaded.
package paint

import (
	"context"
	"io"
	"time"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/smartart"
)

// NewConfig applies a []render.Option to the defaults.
var NewConfig func(options any) (Config, error)

// NewPDF starts a PDF file of the pages of a book, as a render.PDFOptions
// says.
var NewPDF func(ctx context.Context, b *Book, options any) (PDF, error)

// Wrap returns a book as a *render.Result.
var Wrap func(*Book) any

// PDF is a PDF file being written page by page.
type PDF interface {
	AddPage(i int, page *Page) error
	Finish(w io.Writer) error
}

// Book is what painting gives. Its fields are those of render.Result.
type Book struct {
	Pages           []*Page
	Conditions      []Condition
	Title, Language string
	Report          Report
	Diagrams        []DiagramReport
	Substitutions   []layout.Substitution
	Notes           []string
	// Images are the pixels behind the pictures of the pages, by handle less
	// one.
	Images []Pixels
	// LocalLinks keeps links to files and network paths.
	LocalLinks bool
}

// Page is one painted page.
type Page struct {
	Width, Height layout.Length
	List          *onerender.DisplayList
	Headings      []Heading
	Anchors       []Anchor
}

// Heading is an entry of the outline, at Y pixels from the top of its page.
type Heading struct {
	Level int
	Title string
	Y     float64
}

// Anchor is a place that links lead to.
type Anchor struct {
	Name string
	Y    float64
}

// Pixels is a picture as straight RGBA.
type Pixels struct {
	W, H int
	RGBA []byte
}

// Report is render.Report.
type Report struct {
	PageCount              int
	SlidePages, NotesPages int
	HiddenSkipped          int
}

// Condition is render.Condition, which says what each means.
type Condition string

// The conditions.
const (
	MetafileDamaged      Condition = "metafile-damaged"
	MetafileDiagnostic   Condition = "metafile-diagnostic"
	MetafileRasterised   Condition = "metafile-rasterised"
	MetafileApproximated Condition = "metafile-approximated"
	MetafileFont         Condition = "metafile-font"
	PictureDamaged       Condition = "picture-damaged"
	PictureMissing       Condition = "picture-missing"
	ContentSkipped       Condition = "content-skipped"
	EmbeddedFontRefused  Condition = "embedded-font-refused"
)

// Output is render.Output.
type Output uint8

// The outputs.
const (
	Slides Output = iota
	NotesPages
	Handouts
)

// SheetObject is render.SheetObject.
type SheetObject struct {
	Sheet  string
	Page   int
	Anchor markup.Node
	Box    layout.Rect
	List   *onerender.DisplayList
	NewID  func() onerender.ItemID
}

// MetafileOptions is render.MetafileOptions.
type MetafileOptions struct {
	MaxRecords       int
	NoRasterFallback bool
	MaxRasterSide    int
}

// Config is what the options of package render say.
type Config struct {
	Fonts           *layout.Fonts
	Limits          diag.Limits
	MaxPages        int
	Hidden          bool
	LocalLinks      bool
	Outputs         []Output
	PerPage         int
	UpdateFields    bool
	DisplayScale    int
	NoEmbeddedFonts bool
	Autofit         layout.Autofit
	// AutofitSet says that the caller chose Autofit.
	AutofitSet         bool
	Time               time.Time
	Diagrams           smartart.Regeneration
	Sheets             []string
	FileName           string
	NoDrawings         bool
	ObjectPlaceholders bool
	ObjectPainter      func(SheetObject)
	Metafiles          MetafileOptions
}
