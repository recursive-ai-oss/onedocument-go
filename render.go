package onedocument

import (
	"context"
	"fmt"
	"io"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/pagesink"
	"recursiveai.org/go/onedocument/internal/sysfonts"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/pages"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/render/slides"
)

// Word documents, workbooks and presentations can also be written as PDF, SVG,
// PNG, JPEG, TIFF and WebP: [Convert]("deck.pptx", "deck.pdf"). A PDF or TIFF
// file holds every page; the other formats hold one, the first unless
// [WithPages] names another, and naming several is refused.
func init() {
	for _, to := range []format.Format{format.PDF, format.SVG, format.PNG, format.JPEG, format.TIFF, format.WebP} {
		codecs[to] = codec{save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			return f.renderTo(ctx, w, to)
		}}
	}
}

// painting is how pages are painted when a file is written as pages.
type painting struct {
	set     bool
	fonts   *layout.Fonts
	options []render.Option
	pages   string
	pdf     render.PDFOptions
	svg     render.SVGOptions
	image   render.ImageOptions
}

func paintOption(f func(*painting)) Option {
	return option(func(c *config) {
		c.paint.set = true
		f(&c.paint)
	})
}

// WithFonts sets the fonts that pages are painted with. Without it they are
// the fonts installed on the machine, so that what is painted depends on the
// machine.
func WithFonts(fonts *layout.Fonts) Option {
	return paintOption(func(p *painting) { p.fonts = fonts })
}

// WithRenderOptions adds options of painting, such as [render.WithHidden] or
// [render.WithOutput]. To paint a Word document with its fields computed, pass
// [render.WithUpdatedFields], with [render.WithTime] for the date fields.
func WithRenderOptions(options ...render.Option) Option {
	return paintOption(func(p *painting) { p.options = append(p.options, options...) })
}

// WithPages chooses the pages written, as [render.Result.Select] reads them:
// "1-3,5". Without it they are all.
func WithPages(pages string) Option { return paintOption(func(p *painting) { p.pages = pages }) }

// WithPDFOptions says how a PDF file is written.
func WithPDFOptions(o render.PDFOptions) Option {
	return paintOption(func(p *painting) { p.pdf = o })
}

// WithSVGOptions says how an SVG file is written.
func WithSVGOptions(o render.SVGOptions) Option {
	return paintOption(func(p *painting) { p.svg = o })
}

// WithImageOptions says how a picture is drawn. Its Format is not read: the
// format written decides.
func WithImageOptions(o render.ImageOptions) Option {
	return paintOption(func(p *painting) { p.image = o })
}

// Paint lays out and paints the pages of the file: the pages of a Word
// document, the printed pages of a workbook or the slides of a presentation.
// [WithFonts] and [WithRenderOptions] apply, over those the file was opened
// with when options are given.
func (f *File) Paint(ctx context.Context, opts ...Option) (*render.Result, error) {
	p := f.paint
	if c := newConfig(opts); c.paint.set {
		p = c.paint
	}
	fonts := p.fonts
	if fonts == nil {
		var err error
		if fonts, err = sysfonts.Get(); err != nil {
			return nil, err
		}
	}
	options := []render.Option{render.WithFonts(fonts), render.WithLimits(f.lim)}
	// A workbook knows the file it came from; a document is told.
	if f.path != "" && f.Document() != nil {
		options = append(options, render.WithFileName(f.path))
	}
	options = append(options, p.options...)
	if d := f.Document(); d != nil {
		return pages.PaintContext(ctx, d, options...)
	}
	if w := f.Workbook(); w != nil {
		return sheets.PaintContext(ctx, w, options...)
	}
	if s := f.Presentation(); s != nil {
		return slides.PaintContext(ctx, s, options...)
	}
	return nil, diag.NewError(diag.ErrUnsupported, "unsupported.format", diag.Location{}, "the file has no pages to paint")
}

func (f *File) renderTo(ctx context.Context, w io.Writer, to format.Format) (*diag.LossReport, error) {
	// A PDF file of every page is written as the pages are painted.
	var stream *pagesink.PDF
	if to == format.PDF && f.paint.pages == "" {
		stream = &pagesink.PDF{W: w, Options: f.paint.pdf}
		ctx = pagesink.WithPDF(ctx, stream)
	}
	painted, err := f.Paint(ctx)
	if err != nil {
		return nil, err
	}
	chosen, err := painted.Select(f.paint.pages)
	if err != nil {
		return nil, err
	}
	report := &diag.LossReport{}
	for _, c := range painted.Conditions {
		report.Add(to.String()+"."+string(c), diag.Approximated, diag.Location{}, "painting reported "+string(c))
	}
	if len(painted.Substitutions) > 0 {
		report.Add(to.String()+".font-substituted", diag.Approximated, diag.Location{}, replacedFonts(painted.Substitutions))
	}
	for _, note := range painted.Notes {
		if l, ok := noteLosses[note]; ok {
			report.Add(to.String()+l.code, l.kind, diag.Location{}, l.message)
		}
	}
	f.unpainted(to.String(), painted, report)
	if to != format.PDF && to != format.TIFF && f.paint.pages != "" && len(chosen.Pages) > 1 {
		return nil, invalid("a file of this format holds one page, and several are asked for")
	}
	image := f.paint.image
	switch to {
	case format.PDF:
		if stream != nil && stream.Done {
			return report, nil
		}
		return report, chosen.WritePDFContext(ctx, w, f.paint.pdf)
	case format.SVG:
		return report, chosen.WriteSVGContext(ctx, w, 0, f.paint.svg)
	case format.TIFF:
		return report, chosen.WriteTIFFContext(ctx, w, image)
	case format.JPEG:
		image.Format = format.JPEG
	case format.WebP:
		image.Format = format.WebP
	default:
		image.Format = format.PNG
	}
	return report, chosen.WriteImageContext(ctx, w, 0, image)
}

// noteLosses are the notes of a layout that say something of the file is left
// out of the pages, or shown otherwise.
var noteLosses = map[string]struct {
	code    string
	kind    diag.LossKind
	message string
}{
	"layout.text-box-overflow":    {".text-box-overflow", diag.Omitted, "text that does not fit its text box is left out"},
	"layout.text-box-depth":       {".text-box-depth", diag.Omitted, "the text of text boxes nested too deeply is left out"},
	"layout.nested-box-in-line":   {".text-box-in-line", diag.Approximated, "a floating text box inside a text box or note is set in the line"},
	"layout.shape-text-cut":       {".shape-text-cut", diag.Omitted, "text that does not fit its shape is left out"},
	"layout.shape-text-limit":     {".shape-text-limit", diag.Omitted, "the text of some shapes is left out"},
	"layout.text-ellipsis":        {".text-ellipsis", diag.Omitted, "text that does not fit is cut short"},
	"layout.picture-bullet":       {".picture-bullets", diag.Approximated, "a picture used as a bullet is not drawn"},
	"layout.drawing-skipped":      {".drawings", diag.Omitted, "some drawings are not drawn"},
	"layout.math-skipped":         {".equations", diag.Omitted, "some equations are not drawn"},
	"layout.note-truncated":       {".notes-cut", diag.Omitted, "a footnote or endnote is cut short"},
	"layout.table-truncated":      {".table-cut", diag.Omitted, "the further rows of a very large table are left out"},
	"layout.table-depth":          {".table-depth", diag.Omitted, "tables nested too deeply are left out"},
	"layout.page-limit":           {".page-limit", diag.Omitted, "the pages past the limit are left out"},
	"layout.hidden-text":          {".hidden-text", diag.Omitted, "hidden text is not printed"},
	"layout.hidden-sheets":        {".hidden-sheets", diag.Omitted, "hidden sheets are not printed"},
	"layout.hidden-cells":         {".hidden", diag.Omitted, "hidden rows and columns are not printed"},
	"layout.print-area":           {".print-area", diag.Omitted, "cells outside the print area are not printed"},
	"layout.comments-not-printed": {".comments", diag.Omitted, "the page setup does not print comments"},
}

// unpainted reports what the file holds that no page shows, whatever its
// layout: comments, speaker notes and hidden slides.
func (f *File) unpainted(to string, painted *render.Result, report *diag.LossReport) {
	comments := false
	if d := f.Document(); d != nil {
		comments = len(d.Comments()) > 0
	}
	if p := f.Presentation(); p != nil {
		if painted.Report.HiddenSkipped > 0 {
			report.Add(to+".hidden-slides", diag.Omitted, diag.Location{}, "hidden slides are not printed")
		}
		for s := range p.Slides() {
			comments = comments || len(s.Comments()) > 0
			if painted.Report.NotesPages == 0 && strings.TrimSpace(s.NotesText()) != "" {
				report.Add(to+".speaker-notes", diag.Omitted, diag.Location{}, "speaker notes are not printed")
			}
		}
	}
	if comments {
		report.Add(to+".comments", diag.Omitted, diag.Location{}, "comments are not printed")
	}
}

// replacedFonts names the fonts that were not there and those that stood in.
func replacedFonts(subs []layout.Substitution) string {
	const most = 20
	var b strings.Builder
	b.WriteString("fonts were replaced:")
	for i, s := range subs {
		if i == most {
			fmt.Fprintf(&b, " and %d more", len(subs)-most)
			break
		}
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, " %q drawn with %q", s.Requested, s.Actual)
	}
	return b.String()
}
