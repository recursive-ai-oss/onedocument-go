package onedocument

import (
	"context"
	"io"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docbin"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/html/htmlsheet"
	"recursiveai.org/go/onedocument/html/htmlslides"
	"recursiveai.org/go/onedocument/markdown/mddoc"
	"recursiveai.org/go/onedocument/markdown/mdsheet"
	"recursiveai.org/go/onedocument/markdown/mdslides"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/pptbin"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
	"recursiveai.org/go/onedocument/xml2003/sheetml"
	"recursiveai.org/go/onedocument/xml2003/wordml"
)

// codec is how one format is read and written; either may be missing.
type codec struct {
	// open reads the input into f.model.
	open func(ctx context.Context, f *File, r io.ReaderAt, size int64) error
	// save writes the model of f in this format. A model that the format
	// cannot hold is an error matching diag.ErrUnsupported.
	save func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error)
}

// codecs is what this package can read and write.
var codecs = map[format.Format]codec{
	format.DOCX: wordCodec(format.DOCX), format.DOCM: wordCodec(format.DOCM),
	format.DOTX: wordCodec(format.DOTX), format.DOTM: wordCodec(format.DOTM),
	format.FlatDOCX: wordCodec(format.FlatDOCX),

	format.DOC: {open: openDOC},
	format.RTF: {open: openRTF, save: saveRTF},
	format.ODT: textCodec(format.ODT), format.OTT: textCodec(format.OTT),
	format.FODT: textCodec(format.FODT),

	format.ODS: odsCodec(format.ODS), format.OTS: odsCodec(format.OTS),
	format.FODS: odsCodec(format.FODS),

	format.ODP: odpCodec(format.ODP), format.OTP: odpCodec(format.OTP),
	format.FODP: odpCodec(format.FODP),

	format.XLSX: sheetCodec(format.XLSX), format.XLSM: sheetCodec(format.XLSM),
	format.XLTX: sheetCodec(format.XLTX), format.XLTM: sheetCodec(format.XLTM),
	format.XLAM: sheetCodec(format.XLAM), format.FlatXLSX: sheetCodec(format.FlatXLSX),
	format.XLS: {open: openXLS, save: saveXLS}, format.XLSLegacy: {open: openXLS},
	format.XLSB: {open: openXLSB, save: saveXLSB},

	format.PPTX: slideCodec(format.PPTX), format.PPTM: slideCodec(format.PPTM),
	format.POTX: slideCodec(format.POTX), format.POTM: slideCodec(format.POTM),
	format.PPSX: slideCodec(format.PPSX), format.PPSM: slideCodec(format.PPSM),
	format.PPAM: slideCodec(format.PPAM), format.FlatPPTX: slideCodec(format.FlatPPTX),

	format.PPT: {open: openPPT},

	format.WordML2003: {open: openWordML2003}, format.SpreadsheetML2003: {open: openSpreadsheetML2003},

	format.CSV: delimitedCodec(','), format.TSV: delimitedCodec('\t'),
	format.HTML:     {open: openHTML, save: saveHTML},
	format.Markdown: {open: openMarkdown, save: saveMarkdown},

	format.Text: {save: saveText},
}

// CanOpen reports whether [Open] reads files of the format.
func CanOpen(f format.Format) bool { return codecs[f].open != nil }

// CanSave reports whether files of the format can be written, from a file of a
// kind the format holds.
func CanSave(f format.Format) bool { return codecs[f].save != nil }

func wordCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			d, err := document.Open(r, size, document.WithLimits(f.lim))
			if err == nil {
				f.model = d
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			d := f.Document()
			if d == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return savePackage(ctx, w, to, d.Format(), d.Package().Flat(), d.SetFormat,
				func(ctx context.Context, w io.Writer) (int64, error) { return d.WriteToContext(ctx, w) },
				func(w io.Writer) (int64, error) { return d.WriteZipTo(w) },
				func(w io.Writer) (int64, error) { return d.WriteFlatTo(w) })
		},
	}
}

func openDOC(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	opts := []docbin.Option{docbin.WithLimits(f.lim)}
	if f.password != "" {
		opts = append(opts, docbin.WithPassword(f.password))
	}
	d, losses, err := docbin.ReadContext(ctx, r, size, opts...)
	if err == nil {
		f.model, f.losses = d, losses
	}
	return err
}

func openXLS(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	opts := []biff.Option{biff.WithLimits(f.lim)}
	if f.password != "" {
		opts = append(opts, biff.WithPassword(f.password))
	}
	wb, losses, err := biff.ReadContext(ctx, r, size, opts...)
	if err == nil {
		f.model, f.losses = wb, losses
	}
	return err
}

func openPPT(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	opts := []pptbin.Option{pptbin.WithLimits(f.lim)}
	if f.password != "" {
		opts = append(opts, pptbin.WithPassword(f.password))
	}
	p, losses, err := pptbin.ReadContext(ctx, r, size, opts...)
	if err == nil {
		f.model, f.losses = p, losses
	}
	return err
}

func openWordML2003(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	d, losses, err := wordml.ReadContext(ctx, r, size, wordml.WithLimits(f.lim))
	if err == nil {
		f.model, f.losses = d, losses
	}
	return err
}

func openSpreadsheetML2003(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	wb, losses, err := sheetml.ReadContext(ctx, r, size, sheetml.WithLimits(f.lim))
	if err == nil {
		f.model, f.losses = wb, losses
	}
	return err
}

func openRTF(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	data := make([]byte, size)
	if n, err := r.ReadAt(data, 0); n < len(data) {
		return err
	}
	read, err := rtfdoc.ParseContext(ctx, data, rtfdoc.WithLimits(f.lim))
	if err != nil {
		return err
	}
	f.model, f.rtf, f.losses = read.Document, read, read.Loss
	f.defects = append(f.defects, read.Defects...)
	return nil
}

func saveRTF(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	if f.rtf != nil {
		return f.rtf.WriteContext(ctx, w)
	}
	d := f.Document()
	if d == nil {
		return nil, unsupported(format.RTF, "written from a "+f.Kind().String()+" file")
	}
	return rtfdoc.WriteContext(ctx, w, d)
}

// textCodec reads and writes an OpenDocument text format.
func textCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			p, err := odf.Open(r, size, odf.WithLimits(f.lim), odf.WithPassword(f.password))
			if err != nil {
				return err
			}
			d, losses, err := odt.ConvertContext(ctx, p, odt.WithLimits(f.lim))
			if err == nil {
				f.model, f.losses = d, losses
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			d := f.Document()
			if d == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return odt.WriteContext(ctx, w, d, odt.WithFormat(to), odt.WithLimits(f.lim))
		},
	}
}

// odsCodec reads and writes an OpenDocument spreadsheet format.
func odsCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			p, err := odf.Open(r, size, odf.WithLimits(f.lim), odf.WithPassword(f.password))
			if err != nil {
				return err
			}
			wb, losses, err := ods.ConvertContext(ctx, p, ods.WithLimits(f.lim))
			if err == nil {
				f.model, f.losses = wb, losses
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			wb := f.Workbook()
			if wb == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return ods.WriteContext(ctx, w, wb, ods.WithFormat(to), ods.WithLimits(f.lim))
		},
	}
}

// odpCodec reads and writes an OpenDocument presentation format.
func odpCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			p, err := odf.Open(r, size, odf.WithLimits(f.lim), odf.WithPassword(f.password))
			if err != nil {
				return err
			}
			deck, losses, err := odp.ConvertContext(ctx, p, odp.WithLimits(f.lim))
			if err == nil {
				f.model, f.losses = deck, losses
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			deck := f.Presentation()
			if deck == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return odp.WriteContext(ctx, w, deck, odp.WithFormat(to), odp.WithLimits(f.lim))
		},
	}
}

func openXLSB(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	wb, losses, err := xlsb.ReadContext(ctx, r, size, xlsb.WithLimits(f.lim))
	if err == nil {
		f.model, f.losses = wb, losses
	}
	return err
}

func saveXLSB(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	wb := f.Workbook()
	if wb == nil {
		return nil, unsupported(format.XLSB, "written from a "+f.Kind().String()+" file")
	}
	return xlsb.WriteContext(ctx, w, wb, xlsb.WithLimits(f.lim))
}

func saveXLS(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	wb := f.Workbook()
	if wb == nil {
		return nil, unsupported(format.XLS, "written from a "+f.Kind().String()+" file")
	}
	return biff.WriteContext(ctx, w, wb, biff.WithLimits(f.lim))
}

func sheetCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			wb, err := spreadsheet.Open(r, size, spreadsheet.WithLimits(f.lim))
			if err == nil {
				f.model = wb
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			wb := f.Workbook()
			if wb == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return savePackage(ctx, w, to, wb.Format(), wb.Package().Flat(), wb.SetFormat,
				func(ctx context.Context, w io.Writer) (int64, error) { return wb.WriteToContext(ctx, w) },
				func(w io.Writer) (int64, error) { return wb.WriteZipTo(w) },
				func(w io.Writer) (int64, error) { return wb.WriteFlatTo(w) })
		},
	}
}

func slideCodec(to format.Format) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			p, err := presentation.Open(r, size, presentation.WithLimits(f.lim))
			if err == nil {
				f.model = p
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			p := f.Presentation()
			if p == nil {
				return nil, unsupported(to, "written from a "+f.Kind().String()+" file")
			}
			return savePackage(ctx, w, to, p.Format(), p.Package().Flat(), p.SetFormat,
				func(ctx context.Context, w io.Writer) (int64, error) { return p.WriteToContext(ctx, w) },
				func(w io.Writer) (int64, error) { return p.WriteZipTo(w) },
				func(w io.Writer) (int64, error) { return p.WriteFlatTo(w) })
		},
	}
}

// savePackage writes a model as the Office Open XML format to, which is one of
// its kind, and leaves the model in the format it had.
func savePackage(ctx context.Context, w io.Writer, to, was format.Format, flat bool,
	set func(format.Format) error,
	write func(context.Context, io.Writer) (int64, error),
	zip, xml func(io.Writer) (int64, error)) (report *diag.LossReport, err error) {
	if to.IsFlat() {
		_, err = xml(w)
		return nil, err
	}
	if to != was {
		if err := set(to); err != nil {
			return nil, err
		}
		defer func() {
			if e := set(was); err == nil {
				err = e
			}
		}()
	}
	if flat {
		_, err = zip(w)
	} else {
		_, err = write(ctx, w)
	}
	return nil, err
}

func delimitedCodec(delimiter rune) codec {
	return codec{
		open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
			opts := []csv.Option{csv.WithLimits(f.lim)}
			if delimiter == '\t' {
				opts = append(opts, csv.WithDelimiter(delimiter))
			}
			// The delimiter found here is the one the file is saved with.
			f.delimiter = csv.NewReader(io.NewSectionReader(r, 0, size), opts...).Delimiter()
			wb, losses, err := csv.ReadContext(ctx, r, size, opts...)
			if err == nil {
				f.model, f.losses = wb, losses
			}
			return err
		},
		save: func(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
			wb := f.Workbook()
			if wb == nil {
				return nil, unsupported(format.CSV, "written from a "+f.Kind().String()+" file")
			}
			use := delimiter
			if delimiter == ',' && f.format == format.CSV && f.delimiter != 0 {
				use = f.delimiter
			}
			return csv.WriteContext(ctx, w, wb, csv.WithDelimiter(use), csv.WithLimits(f.lim))
		},
	}
}

func saveText(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	report := &diag.LossReport{}
	report.Add("text.formatting", diag.Omitted, diag.Location{}, "only the text is written")
	if err := f.model.WriteTextContext(ctx, w); err != nil {
		return report, err
	}
	unwritten(f, report)
	return report, nil
}

// unwritten reports what the text of a workbook or presentation does not hold.
// The text of a document holds its comments, headers and notes.
func unwritten(f *File, report *diag.LossReport) {
	lose := func(name, message string) { report.Add("text."+name, diag.Omitted, diag.Location{}, message) }
	if p := f.Presentation(); p != nil {
		for s := range p.Slides() {
			if len(s.Comments()) > 0 {
				lose("comments", "comments are not written")
			}
		}
	}
	w := f.Workbook()
	if w == nil {
		return
	}
	for s := range w.Sheets() {
		// A sheet that cannot be read is among the defects of the workbook.
		if s.Kind() != spreadsheet.Worksheet || s.Load() != nil {
			continue
		}
		if len(s.Comments()) > 0 {
			lose("comments", "comments are not written")
		}
		if p := s.PageSetup(); p.Header+p.Footer+p.FirstHeader+p.FirstFooter+p.EvenHeader+p.EvenFooter != "" {
			lose("headers-footers", "page headers and footers are not written")
		}
		if charts, err := s.Charts(); err == nil && len(charts) > 0 {
			lose("charts", "the text of charts is not written")
		}
	}
}

// readAll is the whole input, for the formats that are read from memory.
func readAll(r io.ReaderAt, size, limit int64) ([]byte, error) {
	if limit = (diag.Limits{MaxPartSize: limit}).WithDefaults().MaxPartSize; size > limit {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: limit}
	}
	data := make([]byte, size)
	if n, err := r.ReadAt(data, 0); n < len(data) {
		return nil, err
	}
	return data, nil
}

func openHTML(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	data, err := readAll(r, size, f.lim.MaxPartSize)
	if err != nil {
		return err
	}
	d, losses, err := htmldoc.ReadBytesContext(ctx, data, htmldoc.WithLimits(f.lim))
	if err != nil {
		return err
	}
	f.model, f.losses = d, losses
	return nil
}

func saveHTML(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	switch m := f.model.(type) {
	case *document.Document:
		return htmldoc.WriteContext(ctx, w, m)
	case *spreadsheet.Workbook:
		return htmlsheet.WriteContext(ctx, w, m)
	case *presentation.Presentation:
		return htmlslides.WriteContext(ctx, w, m)
	}
	return nil, unsupported(format.HTML, "written from a "+f.Kind().String()+" file")
}

func openMarkdown(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
	data, err := readAll(r, size, f.lim.MaxPartSize)
	if err != nil {
		return err
	}
	d, losses, err := mddoc.ReadBytesContext(ctx, data, mddoc.WithLimits(f.lim))
	if err != nil {
		return err
	}
	f.model, f.losses = d, losses
	return nil
}

func saveMarkdown(ctx context.Context, f *File, w io.Writer) (*diag.LossReport, error) {
	switch m := f.model.(type) {
	case *document.Document:
		return mddoc.WriteContext(ctx, w, m)
	case *spreadsheet.Workbook:
		return mdsheet.WriteContext(ctx, w, m)
	case *presentation.Presentation:
		return mdslides.WriteContext(ctx, w, m)
	}
	return nil, unsupported(format.Markdown, "written from a "+f.Kind().String()+" file")
}
