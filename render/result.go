package render

import (
	"context"
	"errors"
	"image"
	"io"
	"math"
	"slices"

	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/raster"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

// DefaultDPI is the resolution of an image when none is asked for.
const DefaultDPI = 144

// DefaultMaxPages is the number of pages painted without [WithMaxPages].
const DefaultMaxPages = 10_000

// Condition is something painting had to report about what it was given.
type Condition string

// The conditions.
const (
	// MetafileDamaged is an EMF or WMF picture that cannot be read and is left
	// out.
	MetafileDamaged Condition = Condition(paint.MetafileDamaged)
	// MetafileDiagnostic is a record of a metafile that was skipped or could
	// not be honoured.
	MetafileDiagnostic Condition = Condition(paint.MetafileDiagnostic)
	// MetafileRasterised is a metafile that needs a raster operation and was
	// drawn as a bitmap.
	MetafileRasterised Condition = Condition(paint.MetafileRasterised)
	// MetafileApproximated is a metafile that needs what vectors cannot
	// express and was drawn as vectors all the same, as
	// [MetafileOptions.NoRasterFallback] asks.
	MetafileApproximated Condition = Condition(paint.MetafileApproximated)
	// MetafileFont is a font a metafile names that is not in the set.
	MetafileFont Condition = Condition(paint.MetafileFont)
	// PictureDamaged is a picture that cannot be decoded and is left out.
	PictureDamaged Condition = Condition(paint.PictureDamaged)
	// PictureMissing is a picture that is only linked, or whose part is not in
	// the file.
	PictureMissing Condition = Condition(paint.PictureMissing)
	// ContentSkipped is an object of a kind that is not painted.
	ContentSkipped Condition = Condition(paint.ContentSkipped)
	// EmbeddedFontRefused is a font of the document whose embedding rights
	// keep it from being used.
	EmbeddedFontRefused Condition = Condition(paint.EmbeddedFontRefused)
)

// Dropped reports a condition under which something was left out. Under the
// others it was drawn, but not quite as the file has it.
func (c Condition) Dropped() bool {
	switch c {
	case MetafileDamaged, MetafileDiagnostic, PictureDamaged, PictureMissing, ContentSkipped:
		return true
	}
	return false
}

// Page is one painted page: a page of a Word document or a slide.
type Page struct {
	// Width and Height are the size of the page.
	Width, Height layout.Length
	// List holds what is on the page, in CSS pixels (96 to the inch) from its
	// top left corner. Pictures in it are those of the [Result], see [Result.ImagePixels].
	List *onerender.DisplayList

	headings []paint.Heading
	anchors  []paint.Anchor
}

// Result is what painting gives. It is not changed after it is returned and
// may be used by several goroutines.
type Result struct {
	Pages []*Page
	// Conditions are what painting reported, sorted and without repeats.
	Conditions []Condition
	// Title and Language (a BCP 47 tag) are those the file states, "" when it
	// states none.
	Title, Language string
	// Report counts what was painted.
	Report Report
	// Diagrams says how each SmartArt diagram that was painted was made, once
	// for each frame, in
	// the order of painting.
	Diagrams []DiagramReport
	// Substitutions are the families the layout of the pages did not find,
	// sorted by the name asked for, and Notes the codes, sorted, of what it
	// left out or approximated, such as "layout.valign-both". Both are of all
	// pages painted.
	Substitutions []layout.Substitution
	Notes         []string

	// book holds the pixels of the pictures.
	book *paint.Book
}

// DiagramReport says how one SmartArt diagram on a painted page was made.
type DiagramReport struct {
	// Page is the first page it is on, counted from 0 among those painted, before
	// [Result.Select].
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

// Report counts the pages of a painting.
type Report struct {
	// PageCount is the number of pages painted, before [Result.Select].
	PageCount int
	// SlidePages and NotesPages are the pages of a presentation that show a
	// slide, and a slide with its notes.
	SlidePages, NotesPages int
	// HiddenSkipped is the number of hidden slides left out.
	HiddenSkipped int
}

// ImagePixels returns the pixels behind a picture of a page list. It makes a
// Result a pixel source of onerender's raster and pdf packages, or of any
// other program that draws a [Page.List].
func (d *Result) ImagePixels(h onerender.ImageHandle) (width, height int, rgba []byte, ok bool) {
	if d.book == nil || h < 1 || int(h) > len(d.book.Images) {
		return 0, 0, nil, false
	}
	p := d.book.Images[h-1]
	return p.W, p.H, p.RGBA, true
}

// Has reports whether painting reported c.
func (d *Result) Has(c Condition) bool { return slices.Contains(d.Conditions, c) }

// Size returns the size in pixels of the image of page i at dpi pixels to the
// inch, each side rounded to the nearest pixel; zero or less means
// [DefaultDPI]. It returns 0, 0 for a page that does not exist.
func (d *Result) Size(i int, dpi float64) (width, height int) {
	if i < 0 || i >= len(d.Pages) {
		return 0, 0
	}
	if !(dpi > 0) {
		dpi = DefaultDPI
	}
	side := func(l layout.Length) int {
		v := math.Round(float64(l.Points()*dpi) / 72)
		return int(max(1, min(v, math.MaxInt32)))
	}
	return side(d.Pages[i].Width), side(d.Pages[i].Height)
}

// Image draws page i, counted from 0, on white paper at dpi pixels to the
// inch; zero or less means [DefaultDPI]. It fails with [diag.ErrLimit] when
// the image would have more than 64 Mi pixels or a side over 16384, and with
// [diag.ErrInvalid] for a page that does not exist.
func (d *Result) Image(i int, dpi float64) (*image.NRGBA, error) {
	return d.ImageContext(context.Background(), i, dpi)
}

// ImageContext is [Result.Image], stopping with the context's error when the
// context ends.
func (d *Result) ImageContext(ctx context.Context, i int, dpi float64) (*image.NRGBA, error) {
	if i < 0 || i >= len(d.Pages) {
		return nil, diag.NewError(diag.ErrInvalid, "render.page", diag.Location{}, "there is no such page")
	}
	if !(dpi > 0) {
		dpi = DefaultDPI
	}
	w, h := d.Size(i, dpi)
	if w > raster.MaxDimension || h > raster.MaxDimension || w > raster.MaxPixels/h {
		return nil, diag.NewError(diag.ErrLimit, "render.image-size", diag.Location{}, "the image of the page would be too large")
	}
	img, err := raster.RenderContext(ctx, d.Pages[i].List, w, h, raster.Options{DevicePixelRatio: dpi / 96, Images: d})
	if errors.Is(err, raster.ErrLimit) {
		return nil, diag.NewError(diag.ErrLimit, "render.image-size", diag.Location{}, err.Error())
	}
	return img, err
}

// WritePNG writes page i as a PNG file, drawn as [Result.Image] does.
func (d *Result) WritePNG(w io.Writer, i int, dpi float64) error {
	img, err := d.Image(i, dpi)
	if err != nil {
		return err
	}
	return raster.EncodePNG(w, img)
}
