// Package slides lays out the slides of a presentation: where every shape,
// line of text, table cell and filled rectangle goes, one [layout.Canvas] for
// each slide that is shown.
//
// Laying out a file:
//
//	m, err := presentation.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := slides.Layout(m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(result.Pages))
//
// Text is set the way DrawingML describes it (ECMA-376 Part 1, clause 21):
// insets, anchoring, columns, bullets and numbers, tab stops, vertical and
// turned text, and autofit (see [WithAutofit]), with the formatting each
// paragraph inherits from its layout, master and theme. The outlines of
// shapes, pictures and charts are not laid out into the canvas; each shape has
// a block whose Source is an [Object] that says where it is and what it
// looks like. A SmartArt diagram adds the blocks of its shapes after its
// frame's, two for one with text, with a *[smartart.Shape] as their Source.
//
// Slides are laid out with the fonts given to [WithFonts], or else those of
// the system.
package slides

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/embedfonts/slidefonts"
	"recursiveai.org/go/onedocument/internal/slidecache"
	"recursiveai.org/go/onedocument/internal/sysfonts"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/smartart"
)

// The slides of one layout draw together at most blocksPerPage shapes, table
// cells and the like for each page [WithMaxPages] allows, counted as no fewer
// than 1,000 pages: 500,000 by default. A master's shapes are drawn on every
// slide, so a small file can ask for millions.
const blocksPerPage = 50

// DefaultMaxPages is the number of slides laid out without [WithMaxPages].
const DefaultMaxPages = 10_000

type config struct {
	fonts    *layout.Fonts
	maxPages int
	hidden   bool
	autofit  layout.Autofit
	now      time.Time
	diagrams smartart.Regeneration
	noEmbed  bool
}

// Option configures [Layout].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithFonts sets the fonts to draw with. Layout fails on text without a font.
func WithFonts(f *layout.Fonts) Option { return option(func(c *config) { c.fonts = f }) }

// WithoutEmbeddedFonts leaves the fonts the presentation embeds unused.
// Without it each serves its own family before the fonts of [WithFonts], unless
// its embedding rights forbid that, which is noted as
// "layout.embedded-font-restricted".
func WithoutEmbeddedFonts() Option { return option(func(c *config) { c.noEmbed = true }) }

// WithMaxPages stops after n slides and notes that it did; zero or less means
// [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *config) { c.maxPages = n }) }

// WithHiddenSlides also lays out the slides that are hidden from the show.
func WithHiddenSlides() Option { return option(func(c *config) { c.hidden = true }) }

// WithAutofit sets how text is fitted to its shape; without it that is
// [layout.AutofitStored], which uses what the file records and nothing else.
// Give [layout.AutofitStoredFirst] for slides whose text has grown since it was
// last fitted, such as slides filled from a template.
func WithAutofit(mode layout.Autofit) Option { return option(func(c *config) { c.autofit = mode }) }

// WithTime sets the date and time that date fields show, in the English form
// their type names (ECMA-376 Part 1, 21.1.2.2.4). Without it they show the
// text the file stores: layout never reads the clock.
func WithTime(t time.Time) Option { return option(func(c *config) { c.now = t }) }

// WithDiagrams sets when SmartArt diagrams are laid out again; without it that
// is [smartart.WhenMissingOrStale].
func WithDiagrams(r smartart.Regeneration) Option {
	return option(func(c *config) { c.diagrams = r })
}

// Result is a laid-out presentation. It is not changed after it is returned.
type Result struct {
	// Pages has one canvas for each slide laid out, in order. Its Source is the
	// *presentation.Slide.
	Pages []*layout.Canvas
	// Notes are the codes, sorted, of what layout left out or approximated.
	Notes []string
	// Substitutions are the families that were not found, sorted by the name
	// asked for.
	Substitutions []layout.Substitution
}

// Layout lays out the slides of p. The presentation is not changed, and must
// not be while Layout runs. It fails with [diag.ErrUnsupported] when there is
// text and no font to draw it with, and with [diag.ErrLimit] when the slides
// together draw more than 50 shapes, table cells and the like for each page
// that [WithMaxPages] allows, or 50,000 if that is more.
func Layout(p *presentation.Presentation, options ...Option) (*Result, error) {
	return LayoutContext(context.Background(), p, options...)
}

// LayoutContext is [Layout], stopping with the context's error when the context
// ends.
func LayoutContext(ctx context.Context, p *presentation.Presentation, options ...Option) (*Result, error) {
	c := config{}
	for _, o := range options {
		o.apply(&c)
	}
	if c.fonts == nil {
		fonts, err := sysfonts.Get()
		if err != nil {
			return nil, err
		}
		c.fonts = fonts
	}
	if c.maxPages <= 0 {
		c.maxPages = DefaultMaxPages
	}
	if p == nil {
		return nil, errors.New("slides: nil presentation")
	}
	refused := false
	if !c.noEmbed {
		c.fonts, refused = slidefonts.Prefer(p, c.fonts)
	}
	b := &builder{
		ctx: ctx, p: p, fonts: c.fonts, setter: textset.NewSetter(c.fonts), config: c,
		notes: map[string]bool{}, subs: map[string]layout.Substitution{},
		resolved: slidecache.From(ctx, p),
	}
	if refused {
		b.note("layout.embedded-font-restricted")
	}
	res := &Result{}
	size := p.SlideSize()
	index, drawn := 0, 0
	for s := range p.Slides() {
		number := b.firstNumber() + index
		index++
		if s.Hidden() && !c.hidden {
			continue
		}
		if len(res.Pages) >= c.maxPages {
			b.note("layout.page-limit")
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := s.Load(); err != nil {
			return nil, err
		}
		page := &layout.Canvas{Width: emu(size.CX), Height: emu(size.CY), Source: s}
		if err := b.slide(page, s, number); err != nil {
			return nil, err
		}
		if drawn += len(page.Blocks); drawn/blocksPerPage >= max(c.maxPages, 1000) {
			return nil, diag.NewError(diag.ErrLimit, "layout.too-many-shapes", diag.Location{},
				"the slides together draw too many shapes")
		}
		res.Pages = append(res.Pages, page)
	}
	for n := range b.notes {
		res.Notes = append(res.Notes, n)
	}
	slices.Sort(res.Notes)
	for _, s := range b.subs {
		res.Substitutions = append(res.Substitutions, s)
	}
	sort.Slice(res.Substitutions, func(i, j int) bool { return res.Substitutions[i].Requested < res.Substitutions[j].Requested })
	return res, nil
}

// limitError reports a slide that asks for more than layout will do.
func limitError(msg string) error {
	return diag.NewError(diag.ErrLimit, "layout.table-size", diag.Location{}, msg)
}
