// Package sheets lays out a workbook as it prints: one [layout.Canvas] for each
// printed page, with the text of every cell, fills, borders, gridlines,
// headings, headers and footers in their places.
//
// Laying out a file:
//
//	m, err := spreadsheet.OpenFile("book.xlsx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := sheets.Layout(m)
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(result.Pages))
//
// Comments print after their sheet or where they are shown, as its page setup
// says; a chart sheet is one page that its chart fills; a sheet that runs from
// right to left is mirrored.
//
// Each visible sheet starts a page. Its print areas, repeated titles,
// manual breaks, scale, page order, centring and paper are honoured (ECMA-376
// Part 1, 18.3.1). Cell text is aligned, indented, wrapped, turned, shrunk or
// spilled over empty neighbours as the cell's format says, and values are shown
// through their number formats; a value too wide for its column shows as #
// signs. A formula shows the value the file stores for it, and one without a
// stored value its calculated result, as
// [spreadsheet.Workbook.SetDisplayCalculation] says; the time of [WithTime], if
// given, is what volatile functions see.
//
// Table styles and conditional formats apply as [spreadsheet.Sheet.EffectiveFormats]
// says; rules about dates need [WithTime]. A data bar is a block whose Source is
// a [DataBar], and an icon an empty block whose Source is an [Icon], for a
// painter to draw.
//
// Pictures, charts and shapes lie over the cells, in the order of their
// drawing. Each has a block whose Source is an [Object] that says where it is
// and whose Clip is what of it the page shows.
//
// Layout uses the fonts given to [WithFonts], or else those of the system.
package sheets

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/sysfonts"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// DefaultMaxPages is the number of pages laid out without [WithMaxPages].
const DefaultMaxPages = 10_000

const (
	// maxCells bounds the cells of one workbook that are read for layout.
	maxCells = 1_000_000
	// maxRows bounds the rows that the pages of all sheets reach, added up, and
	// maxAreas the print areas of one sheet.
	maxRows  = 4_000_000
	maxAreas = 256
	// maxPlaced bounds the cells put on pages, repeated titles counted again.
	maxPlaced = 2_000_000
)

type config struct {
	fonts    *layout.Fonts
	maxPages int
	hidden   bool
	now      time.Time
	sheets   []string
	fileName string
	display  int // percent; 0 for 100
}

// Option configures [Layout].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithFonts sets the fonts to draw with. Without it, and with nil, they are
// those installed on the system, read once for the program, so that the layout
// depends on the machine. Layout fails on text that there is no font for.
func WithFonts(f *layout.Fonts) Option { return option(func(c *config) { c.fonts = f }) }

// WithMaxPages stops after n pages and notes that it did; zero or less means
// [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *config) { c.maxPages = n }) }

// WithHiddenSheets also prints the sheets that are hidden.
func WithHiddenSheets() Option { return option(func(c *config) { c.hidden = true }) }

// WithTime sets the date and time that the &D and &T codes of headers and
// footers print and that conditional formats about dates see. Without it the
// codes print nothing and such rules do not apply: layout never reads the clock.
func WithTime(t time.Time) Option { return option(func(c *config) { c.now = t }) }

// WithSheets lays out only the sheets with these names, hidden ones among them,
// in the order of the workbook. Layout fails with [diag.ErrInvalid] for a name
// the workbook has no sheet of. Without names it lays out all that print.
//
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func WithSheets(names ...string) Option { return option(func(c *config) { c.sheets = names }) }

// WithFileName sets what the &F code of headers and footers prints, and leaves
// &Z, the folder, empty. An empty name is that of the file the workbook was
// opened from.
func WithFileName(name string) Option { return option(func(c *config) { c.fileName = name }) }

// WithDisplayScale lays out as Excel does on a screen with this display
// scaling, in percent. Excel measures rows and columns in the pixels of the
// screen it runs on and prints them from there, so where a workbook breaks into
// pages depends on that setting. Without it, and with zero or less, the scaling
// is 100, or 96 pixels to the inch; other values are held between 100 and 500.
//
// At a scaling other than 100, a row whose height was not set by hand is fitted
// anew, as Excel does, and the height the file records for it is not used.
func WithDisplayScale(percent int) Option { return option(func(c *config) { c.display = percent }) }

// Result is a laid-out workbook. It is not changed after it is returned.
type Result struct {
	// Pages has one canvas for each printed page, in order. Its Source is a
	// *[Page].
	Pages []*layout.Canvas
	// Notes are the codes, sorted, of what layout left out or approximated.
	Notes []string
	// Substitutions are the families that were not found, sorted by the name
	// asked for.
	Substitutions []layout.Substitution
}

// Page is the Source of a canvas: what of the workbook it prints.
type Page struct {
	Sheet *spreadsheet.Sheet
	// Number is the page number as headers print it.
	Number int
	// Cells is the range of the sheet on the page, without repeated titles.
	Cells spreadsheet.Range
}

// Cell is the Source of the blocks of a cell: one for its fill, one for its
// text and one for its borders, as it has them.
type Cell struct {
	Sheet *spreadsheet.Sheet
	Ref   spreadsheet.Ref
}

// Layout lays out the sheets of w as they print. The workbook is not changed,
// and must not be while Layout runs. It fails with [diag.ErrUnsupported] when
// there is text and no font to draw it with, and with [diag.ErrLimit] for a
// workbook with more cells to print than layout will place, or whose cells
// together hold more text than half of MaxPartSize.
func Layout(w *spreadsheet.Workbook, options ...Option) (*Result, error) {
	return LayoutContext(context.Background(), w, options...)
}

// LayoutContext is [Layout], stopping with the context's error when the context
// ends.
func LayoutContext(ctx context.Context, w *spreadsheet.Workbook, options ...Option) (*Result, error) {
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
	if w == nil {
		return nil, errors.New("sheets: nil workbook")
	}
	// Pages show the results of formulas that have no stored value. What they
	// name as their source is still the caller's workbook.
	given := w
	var printed []string
	for s := range w.Sheets() {
		if len(c.sheets) > 0 && slices.ContainsFunc(c.sheets, func(n string) bool { return w.Sheet(n) == s }) ||
			len(c.sheets) == 0 && (s.Visibility() == spreadsheet.Visible || c.hidden) {
			printed = append(printed, s.Name())
		}
	}
	shown, blank, err := bridge.Shown(ctx, w, printed, c.now)
	if err != nil {
		return nil, err
	}
	w = shown.(*spreadsheet.Workbook)
	if err := bridge.TextFits(w); err != nil {
		return nil, err
	}
	b := newBuilder(ctx, w, c)
	if blank > 0 {
		b.note("layout.formulas-not-calculated")
	}

	// Every sheet is paginated before any page is drawn, as headers may say how
	// many pages there are.
	var plans []*plan
	total := 0
	chosen := map[*spreadsheet.Sheet]bool{}
	for _, name := range c.sheets {
		s := w.Sheet(name)
		if s == nil {
			return nil, diag.NewError(diag.ErrInvalid, "layout.sheet", diag.Location{}, "the workbook has no sheet of a name asked for")
		}
		chosen[s] = true
	}
	for s := range w.Sheets() {
		if len(c.sheets) > 0 {
			if !chosen[s] {
				continue
			}
		} else if s.Visibility() != spreadsheet.Visible && !c.hidden {
			b.note("layout.hidden-sheets")
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var p *plan
		var err error
		switch s.Kind() {
		case spreadsheet.Worksheet:
			if err = s.Load(); err == nil {
				p, err = b.plan(s, c.maxPages-total)
			}
		case spreadsheet.ChartSheet:
			p, err = b.chartPlan(s, c.maxPages-total)
		default:
			b.note("layout.non-worksheet")
			continue
		}
		if err != nil {
			return nil, err
		}
		p.src = given.Sheet(s.Name())
		total += len(p.tiles) + len(p.remarks)
		plans = append(plans, p)
	}

	res := &Result{}
	number := 1
	for _, p := range plans {
		if p.setup.useFirstNumber {
			number = p.setup.firstNumber
		}
		for i, t := range p.tiles {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			page, err := b.draw(p, t, i == 0, number, total)
			if err != nil {
				return nil, err
			}
			res.Pages = append(res.Pages, page)
			number++
		}
		for i, blocks := range p.remarks {
			page, err := b.remarkPage(p, blocks, i == 0 && len(p.tiles) == 0, number, total)
			if err != nil {
				return nil, err
			}
			res.Pages = append(res.Pages, page)
			number++
		}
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

func limitError(msg string) error {
	return diag.NewError(diag.ErrLimit, "layout.sheet-size", diag.Location{}, msg)
}
