package spreadsheet

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/textops"
)

// DisplayText returns the value as Excel shows it in a column of the default
// width: numbers and dates through the cell's number format, booleans as TRUE
// or FALSE, errors as their code. A formula shows the value stored with it.
func (c Cell) DisplayText() string {
	switch v := c.Value(); v.Type {
	case Number:
		s, _ := c.format().FormatNumber(v.Number, numfmt.Options{DateSystem: c.s.wb.dates})
		return s
	case String:
		s, _ := c.format().FormatText(v.Text, numfmt.Options{DateSystem: c.s.wb.dates})
		return s
	case Bool:
		if v.Bool {
			return "TRUE"
		}
		return "FALSE"
	case Error:
		return v.Text
	}
	return ""
}

// FormattedText is [Cell.DisplayText] under the options of a caller: the room
// General has in a column of another width, the width past which a number
// shows as # characters, or a locale. The date system is the workbook's. When
// the result's status is not [numfmt.OK] the value cannot be shown and the text
// is a run of # characters. Booleans and errors read as in DisplayText.
func (c Cell) FormattedText(o numfmt.Options) (string, numfmt.Result) {
	v := c.Value()
	switch v.Type {
	case Number:
		o.DateSystem = c.s.wb.dates
		return c.format().FormatNumber(v.Number, o)
	case String:
		o.DateSystem = c.s.wb.dates
		return c.format().FormatText(v.Text, o)
	}
	return c.DisplayText(), numfmt.Result{}
}

// String returns [Cell.DisplayText].
func (c Cell) String() string { return c.DisplayText() }

// ExtractText returns the text of the workbook; see [Workbook.WriteText].
func (w *Workbook) ExtractText(opts ...textops.ExtractOption) (string, error) {
	var b strings.Builder
	err := w.WriteText(&b, opts...)
	return b.String(), err
}

// WriteText writes the strings of the worksheets, in tab order: a line for
// each row that holds any, the cells separated by tabs, and then a line for
// each paragraph of the sheet's text boxes and shapes. Numbers, booleans and
// errors are not text and are left out; a sheet or drawing that cannot be read
// is skipped and listed by [Workbook.Defects]. The text a formula without a
// stored value gives is written; see [Workbook.SetDisplayCalculation].
func (w *Workbook) WriteText(out io.Writer, opts ...textops.ExtractOption) error {
	return w.WriteTextContext(context.Background(), out, opts...)
}

// WriteTextContext is [Workbook.WriteText], abandoned between rows when ctx
// is done, with the context's error. out is not closed. No extraction option
// applies to a workbook's cells. Cells that together hold more text than half
// of MaxPartSize give a [diag.LimitError], and nothing is written.
func (w *Workbook) WriteTextContext(ctx context.Context, out io.Writer, _ ...textops.ExtractOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var names []string
	for _, s := range w.sheets {
		if s.kind == Worksheet {
			names = append(names, s.name)
		}
	}
	w, _, err := w.shown(ctx, names, time.Time{})
	if err != nil {
		return err
	}
	if err := w.textFits(w.sheets); err != nil {
		return err
	}
	b := bufio.NewWriter(out)
	for _, s := range w.sheets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.kind != Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			w.defect("xlsx.sheet-unreadable", diag.Dropped, "", err.Error())
			continue
		}
		for i := range s.data.rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			r := &s.data.rows[i]
			any := false
			for j := range r.cells {
				x := &r.cells[j]
				if x.kind != kShared && x.kind != kStr && x.kind != kInline {
					continue
				}
				text := Cell{s: s, ref: Ref{int(r.num), int(x.col)}}.str(x).text
				if text == "" {
					continue
				}
				if any {
					b.WriteByte('\t')
				}
				any = true
				b.WriteString(text)
			}
			if any {
				b.WriteByte('\n')
			}
		}
		s.writeShapeText(b)
	}
	return b.Flush()
}

// textFits refuses sheets whose cells together hold more text than half of
// MaxPartSize. A string is stored once however many cells show it, so a small
// file can describe gigabytes of output.
func (w *Workbook) textFits(sheets []*Sheet) error {
	left := w.lim.WithDefaults().MaxPartSize / 2
	for _, s := range sheets {
		if s.kind != Worksheet || s.Load() != nil {
			continue // the caller says what is wrong with it
		}
		for i := range s.data.rows {
			r := &s.data.rows[i]
			for j := range r.cells {
				x := &r.cells[j]
				if x.kind != kShared && x.kind != kStr && x.kind != kInline {
					continue
				}
				if left -= int64(len(Cell{s: s, ref: Ref{int(r.num), int(x.col)}}.str(x).text)); left < 0 {
					return &diag.LimitError{Limit: "MaxPartSize", Max: w.lim.WithDefaults().MaxPartSize}
				}
			}
		}
	}
	return nil
}

// NormalizedText lists the text cells of the worksheets in tab and row order,
// each as a paragraph in a table. The offset is that of the cell's start tag, or
// zero for a cell that was not read from the part. Empty cells are left out.
func (w *Workbook) NormalizedText(ctx context.Context) ([]textops.Paragraph, error) {
	var out []textops.Paragraph
	for _, s := range w.sheets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.kind != Worksheet {
			continue
		}
		if err := s.Load(); err != nil {
			w.defect("xlsx.sheet-unreadable", diag.Dropped, "", err.Error())
			continue
		}
		offsets, err := cellOffsets(s.part)
		if err != nil {
			return nil, err
		}
		for i := range s.data.rows {
			r := &s.data.rows[i]
			for j := range r.cells {
				x := &r.cells[j]
				if x.kind != kShared && x.kind != kStr && x.kind != kInline {
					continue
				}
				ref := Ref{int(r.num), int(x.col)}
				if text := (Cell{s: s, ref: ref}).str(x).text; text != "" {
					out = append(out, textops.Paragraph{Text: text, Part: s.part.Name(), Offset: offsets[ref.String()], InTable: true})
				}
			}
		}
	}
	return out, nil
}

// cellOffsets finds where the cells of a stored sheet part start.
func cellOffsets(p *opc.Part) (map[string]int64, error) {
	data, err := p.Data()
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	r := markup.NewReader(bytes.NewReader(data))
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if ev == markup.StartElement && r.Is(nsMain, "c") {
			if ref, ok := r.Attr("", "r"); ok {
				out[string(ref)] = r.Offset()
			}
		}
	}
}

// writeShapeText writes a line for each paragraph with text of the shapes drawn
// on the sheet.
func (s *Sheet) writeShapeText(out *bufio.Writer) {
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			s.wb.defect("xlsx.drawing-unreadable", diag.Dropped, part.Name(), err.Error())
			continue
		}
		// Of alternative content only what a consumer reads counts.
		for anchor := range drawing.SheetAnchors(x.root()) {
			for n := range anchor.Descendants() {
				if n.LocalName() != "p" || n.Parent().LocalName() != "txBody" {
					continue
				}
				var line strings.Builder
				for run := range n.Elements() {
					switch run.LocalName() {
					case "r", "fld":
						for t := range run.Elements() {
							if t.LocalName() == "t" {
								line.WriteString(t.Text())
							}
						}
					case "br":
						line.WriteByte('\n')
					}
				}
				if line.Len() > 0 {
					out.WriteString(line.String())
					out.WriteByte('\n')
				}
			}
		}
	}
}
