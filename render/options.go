package render

import (
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

// Config is what the options say. The packages that paint a kind of document
// read it with [NewConfig].
type Config struct {
	// Fonts draw all text.
	Fonts *layout.Fonts
	// Limits bound what is read from the file while painting.
	Limits diag.Limits
	// MaxPages stops painting after that many pages.
	MaxPages int
	// Hidden also paints hidden slides and sheets.
	Hidden bool
	// LocalLinks keeps links to files and network paths.
	LocalLinks bool
	// Outputs are what a presentation prints, in order; none means its
	// slides.
	Outputs []Output
	// PerPage is the number of slides on a handout page.
	PerPage int
	// UpdateFields computes the fields of a Word document.
	UpdateFields bool
	// NoEmbeddedFonts leaves the fonts a document or presentation embeds
	// unused.
	NoEmbeddedFonts bool
	// Autofit is how the text of slides is fitted to its shapes.
	Autofit layout.Autofit
	// Time is the date and time that date fields show, in a Word document
	// where fields are updated; zero leaves them as they are.
	Time time.Time
	// Diagrams says when SmartArt diagrams are laid out again.
	Diagrams smartart.Regeneration
	// Sheets names the sheets to paint; none means all that print.
	Sheets []string
	// FileName is what &F prints on a sheet, and what a FILENAME field of a
	// Word document shows where fields are updated; empty is the name of the
	// file the workbook was opened from, and the text the field stores.
	FileName string
	// NoDrawings leaves the drawing objects of sheets out.
	NoDrawings bool
	// ObjectPlaceholders outlines where each object of a sheet is.
	ObjectPlaceholders bool
	// ObjectPainter is called for each object of a sheet.
	ObjectPainter func(SheetObject)
	// Metafiles says how EMF and WMF pictures are drawn.
	Metafiles MetafileOptions
}

// Option configures painting.
type Option interface{ apply(*Config) }

type option func(*Config)

func (o option) apply(c *Config) { o(c) }

// NewConfig applies options to the defaults: an empty font set, the default
// limits, [DefaultMaxPages] and nothing hidden.
func NewConfig(options ...Option) Config {
	var c Config
	for _, o := range options {
		o.apply(&c)
	}
	if c.Fonts == nil {
		c.Fonts = layout.NewFonts()
	}
	if c.MaxPages <= 0 {
		c.MaxPages = DefaultMaxPages
	}
	return c
}

// WithoutEmbeddedFonts leaves the fonts a Word document or a presentation
// embeds unused.
// Without it each serves its own family before the fonts of [WithFonts], unless
// its embedding rights forbid that, which painting reports as
// [EmbeddedFontRefused].
func WithoutEmbeddedFonts() Option { return option(func(c *Config) { c.NoEmbeddedFonts = true }) }

// WithAutofit sets how the text of slides is fitted to its shapes; without it
// that is [layout.AutofitStoredFirst].
func WithAutofit(mode layout.Autofit) Option { return option(func(c *Config) { c.Autofit = mode }) }

// WithTime sets the date and time of the date fields of slides, of the &D and
// &T codes of the headers of sheets, of conditional formats about dates and of
// the DATE and TIME fields of a Word document whose fields are updated (see
// [WithUpdatedFields]). Without it, and with a zero time, date fields show the
// text the file stores, the codes print nothing and such formats do not apply:
// painting never reads the clock.
func WithTime(t time.Time) Option { return option(func(c *Config) { c.Time = t }) }

// WithDiagrams sets when SmartArt diagrams are laid out again rather than
// painted from their stored drawing; without it that is
// [smartart.WhenMissingOrStale]. [Document.Diagrams] says what was done.
func WithDiagrams(r smartart.Regeneration) Option {
	return option(func(c *Config) { c.Diagrams = r })
}

// WithSheets paints only the sheets of a workbook with these names, hidden ones
// among them, in the order of the workbook. Painting fails with
// [diag.ErrInvalid] for a name it has no sheet of. Without names it paints all
// that print.
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func WithSheets(names ...string) Option { return option(func(c *Config) { c.Sheets = names }) }

// WithFileName sets what the &F code of the headers of sheets prints, and
// leaves &Z, the folder, empty. An empty name is that of the file the workbook
// was opened from. It is also what FILENAME fields of a Word document show
// where fields are updated: with \p the name as given.
func WithFileName(name string) Option { return option(func(c *Config) { c.FileName = name }) }

// WithoutDrawings leaves the pictures, shapes, charts and diagrams that lie on
// sheets out.
func WithoutDrawings() Option { return option(func(c *Config) { c.NoDrawings = true }) }

// WithObjectPlaceholders draws a thin outline where each object of a sheet is,
// also one that is not painted.
func WithObjectPlaceholders() Option { return option(func(c *Config) { c.ObjectPlaceholders = true }) }

// WithObjectPainter calls paint for each object on each page of a sheet, after
// the object is painted, or in its place with [WithoutDrawings]. It runs on
// the goroutine that paints.
func WithObjectPainter(paint func(SheetObject)) Option {
	return option(func(c *Config) { c.ObjectPainter = paint })
}

// MetafileOptions bound and steer the drawing of EMF and WMF pictures. The
// zero value is the default.
type MetafileOptions struct {
	// MaxRecords is the most records a metafile may have; one with more is
	// damaged. Zero or less means 4 million.
	MaxRecords int
	// NoRasterFallback draws as vectors also a metafile that needs what
	// vectors cannot express, such as a raster operation or a union of clip
	// regions, which is otherwise drawn whole as a bitmap: an operation then
	// copies and a union replaces the clip ([MetafileApproximated]).
	NoRasterFallback bool
	// MaxRasterSide bounds the longer side of that bitmap, in pixels. Zero or
	// less means 4096.
	MaxRasterSide int
}

// WithMetafiles sets how EMF and WMF pictures are drawn.
func WithMetafiles(o MetafileOptions) Option { return option(func(c *Config) { c.Metafiles = o }) }

// WithFonts sets the fonts to draw with. Painting fails on text without one.
func WithFonts(f *layout.Fonts) Option { return option(func(c *Config) { c.Fonts = f }) }

// WithLimits sets the limits for what painting reads from the file.
func WithLimits(l diag.Limits) Option { return option(func(c *Config) { c.Limits = l }) }

// WithMaxPages stops after n pages; zero or less means [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *Config) { c.MaxPages = n }) }

// WithHidden also paints the slides that are hidden from the show, and the
// hidden sheets of a workbook.
func WithHidden() Option { return option(func(c *Config) { c.Hidden = true }) }

// Output is something a presentation prints.
type Output uint8

// The outputs.
const (
	// Slides is one page for each slide, at the size of the slide.
	Slides Output = iota
	// NotesPages is one page for each slide with its speaker notes below it.
	NotesPages
	// Handouts are pages of several slides each.
	Handouts
)

// WithOutput chooses what a presentation prints; several outputs follow one
// another.
func WithOutput(outputs ...Output) Option {
	return option(func(c *Config) { c.Outputs = outputs })
}

// WithHandoutsPerPage sets the number of slides on a handout page: 1, 2, 3, 4,
// 6 or 9. Without it there are 6.
func WithHandoutsPerPage(n int) Option { return option(func(c *Config) { c.PerPage = n }) }

// WithUpdatedFields computes the fields of a Word document rather than showing
// the results it stores. Page numbers, cross-references and sequence numbers
// are computed without it. The document is not changed.
func WithUpdatedFields() Option { return option(func(c *Config) { c.UpdateFields = true }) }

// WithLocalLinks keeps file addresses and network paths (\\host\share) as
// links, which are otherwise left as text. It is for documents from a source
// that is trusted: opening such a link can run a program or hand the reader's
// credentials to the host. Script and data addresses are never kept.
func WithLocalLinks() Option { return option(func(c *Config) { c.LocalLinks = true }) }
