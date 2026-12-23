package render

import (
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/internal/sysfonts"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/smartart"
)

// Option configures painting.
type Option interface{ apply(*paint.Config) }

type option func(*paint.Config)

func (o option) apply(c *paint.Config) { o(c) }

// newConfig applies options to the defaults: the fonts of the system, the
// default limits, [DefaultMaxPages] and nothing hidden.
func newConfig(options []Option) (paint.Config, error) {
	var c paint.Config
	for _, o := range options {
		o.apply(&c)
	}
	if c.Fonts == nil {
		fonts, err := sysfonts.Get()
		if err != nil {
			return c, err
		}
		c.Fonts = fonts
	}
	if c.MaxPages <= 0 {
		c.MaxPages = DefaultMaxPages
	}
	return c, nil
}

// WithoutEmbeddedFonts leaves the fonts a Word document or a presentation
// embeds unused.
// Without it each serves its own family before the fonts of [WithFonts], unless
// its embedding rights forbid that, which painting reports as
// [EmbeddedFontRefused].
func WithoutEmbeddedFonts() Option { return option(func(c *paint.Config) { c.NoEmbeddedFonts = true }) }

// WithAutofit sets how the text of slides is fitted to its shapes; without it
// that is [layout.AutofitStored], which uses what the file records and nothing
// else, as PowerPoint does when it exports. Give [layout.AutofitStoredFirst]
// for slides whose text has grown since it was last fitted, such as slides
// filled from a template.
func WithAutofit(mode layout.Autofit) Option {
	return option(func(c *paint.Config) { c.Autofit, c.AutofitSet = mode, true })
}

// WithTime sets the date and time of the date fields of slides, of the &D and
// &T codes of the headers of sheets, of conditional formats about dates and of
// the DATE and TIME fields of a Word document whose fields are updated (see
// [WithUpdatedFields]). Without it, and with a zero time, date fields show the
// text the file stores, the codes print nothing and such formats do not apply:
// painting never reads the clock.
func WithTime(t time.Time) Option { return option(func(c *paint.Config) { c.Time = t }) }

// WithDiagrams sets when SmartArt diagrams are laid out again rather than
// painted from their stored drawing; without it that is
// [smartart.WhenMissingOrStale]. [Result.Diagrams] says what was done.
func WithDiagrams(r smartart.Regeneration) Option {
	return option(func(c *paint.Config) { c.Diagrams = r })
}

// WithSheets paints only the sheets of a workbook with these names, hidden ones
// among them, in the order of the workbook. Painting fails with
// [diag.ErrInvalid] for a name it has no sheet of. Without names it paints all
// that print.
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func WithSheets(names ...string) Option { return option(func(c *paint.Config) { c.Sheets = names }) }

// WithFileName sets what the &F code of the headers of sheets prints, and
// leaves &Z, the folder, empty. An empty name is that of the file the workbook
// was opened from. It is also what FILENAME fields of a Word document show
// where fields are updated: with \p the name as given.
func WithFileName(name string) Option { return option(func(c *paint.Config) { c.FileName = name }) }

// WithoutDrawings leaves the pictures, shapes, charts and diagrams that lie on
// sheets out.
func WithoutDrawings() Option { return option(func(c *paint.Config) { c.NoDrawings = true }) }

// WithObjectPlaceholders draws a thin outline where each object of a sheet is,
// also one that is not painted.
func WithObjectPlaceholders() Option {
	return option(func(c *paint.Config) { c.ObjectPlaceholders = true })
}

// WithObjectPainter calls draw for each object on each page of a sheet, after
// the object is painted, or in its place with [WithoutDrawings]. It runs on
// the goroutine that paints.
func WithObjectPainter(draw func(SheetObject)) Option {
	return option(func(c *paint.Config) {
		c.ObjectPainter = nil
		if draw != nil {
			c.ObjectPainter = func(o paint.SheetObject) { draw(SheetObject(o)) }
		}
	})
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
func WithMetafiles(o MetafileOptions) Option {
	return option(func(c *paint.Config) { c.Metafiles = paint.MetafileOptions(o) })
}

// WithFonts sets the fonts to draw with. Without it, and with nil, they are
// those installed on the system, read once for the program, so that what is
// painted depends on the machine. Painting fails on text that there is no font
// for.
func WithFonts(f *layout.Fonts) Option { return option(func(c *paint.Config) { c.Fonts = f }) }

// WithLimits sets the limits for what painting reads from the file.
func WithLimits(l diag.Limits) Option { return option(func(c *paint.Config) { c.Limits = l }) }

// WithDisplayScale prints a workbook as Excel does on a screen with this
// display scaling, in percent, as in the layout/sheets package. Zero or less
// means 100. Documents and slides do not depend on it.
func WithDisplayScale(percent int) Option {
	return option(func(c *paint.Config) { c.DisplayScale = percent })
}

// WithMaxPages stops after n pages; zero or less means [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *paint.Config) { c.MaxPages = n }) }

// WithHidden also paints the slides that are hidden from the show, and the
// hidden sheets of a workbook.
func WithHidden() Option { return option(func(c *paint.Config) { c.Hidden = true }) }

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
	return option(func(c *paint.Config) {
		c.Outputs = make([]paint.Output, len(outputs))
		for i, o := range outputs {
			c.Outputs[i] = paint.Output(o)
		}
	})
}

// WithHandoutsPerPage sets the number of slides on a handout page: 1, 2, 3, 4,
// 6 or 9. Without it there are 6.
func WithHandoutsPerPage(n int) Option { return option(func(c *paint.Config) { c.PerPage = n }) }

// WithUpdatedFields computes the fields of a Word document rather than showing
// the results it stores. Page numbers, cross-references and sequence numbers
// are computed without it. The document is not changed.
func WithUpdatedFields() Option { return option(func(c *paint.Config) { c.UpdateFields = true }) }

// WithLocalLinks keeps file addresses and network paths (\\host\share) as
// links, which are otherwise left as text. It is for documents from a source
// that is trusted: opening such a link can run a program or hand the reader's
// credentials to the host. Script and data addresses are never kept.
func WithLocalLinks() Option { return option(func(c *paint.Config) { c.LocalLinks = true }) }
