package template

import (
	"bytes"
	"errors"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/opc"
)

// A chart of a word-processing document plots a workbook embedded beside it
// (ECMA-376 Part 1, 21.2.2.63, externalData), which the application opens to
// edit the data. Tags typed into that workbook are filled like those of any
// workbook, and the series of the chart follow the rows the data makes.
type wordChart struct {
	chart, book string // part names
	// The embedded workbook with a copy of the chart beside its sheets, so
	// that the references of the series move with the rows they plot.
	fill *Template
}

const (
	ctChartPart = "application/vnd.openxmlformats-officedocument.drawingml.chart+xml"
	// The name of the copy. It only has to be free in the workbook.
	chartCopy = "/xl/charts/filledchart.xml"
)

// newWordChart returns the chart of a part when its workbook holds tags, and
// nil when the chart is to be left as it is, also when its workbook cannot be
// read.
func (t *Template) newWordChart(chart *opc.Part) (*wordChart, error) {
	rels, err := chart.Relationships()
	if err != nil || chart.ContentType() != ctChartPart {
		return nil, nil
	}
	for rel := range rels.ByType(relDoc + "package") {
		book := rels.Part(rel)
		if book == nil {
			continue
		}
		data, err := withChart(t, book, chart)
		if err != nil {
			return nil, unlessLimit(err)
		}
		sub := &Template{cfg: t.cfg, registry: t.registry}
		// The workbook stays a workbook whatever the document becomes.
		sub.cfg.output = format.Unknown
		binder, err := newSheetBinder(sub, data)
		if err != nil || len(binder.sheets) == 0 {
			return nil, unlessLimit(err)
		}
		if _, err := sub.parse(binder); err != nil {
			return nil, err
		}
		t.defects = append(t.defects, sub.defects...)
		return &wordChart{chart: chart.Name(), book: book.Name(), fill: sub}, nil
	}
	return nil, nil
}

// unlessLimit drops the reason a workbook is not filled, except a limit.
func unlessLimit(err error) error {
	if errors.Is(err, diag.ErrLimit) {
		return err
	}
	return nil
}

func withChart(t *Template, book, chart *opc.Part) ([]byte, error) {
	data, err := book.Data()
	if err != nil {
		return nil, err
	}
	pkg, err := opc.OpenBytes(data, opc.WithLimits(t.cfg.lim.File))
	if err != nil {
		return nil, err
	}
	defer pkg.Close()
	xml, err := chart.Data()
	if err != nil {
		return nil, err
	}
	if _, err := pkg.Add(chartCopy, ctChartPart, slices.Clone(xml)); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	_, err = pkg.WriteTo(&buf)
	return buf.Bytes(), err
}

// render fills the workbook and puts it, and the chart that now plots it,
// into the document.
func (c *wordChart) render(r *run, document *opc.Package) error {
	var buf bytes.Buffer
	outer := r.t
	r.t = c.fill
	err := c.fill.bind.render(r, &buf)
	r.t = outer
	if err != nil || r.stopped() {
		return err
	}
	pkg, err := opc.OpenBytes(buf.Bytes(), opc.WithLimits(r.t.cfg.lim.File))
	if err != nil {
		return err
	}
	defer pkg.Close()
	filled := pkg.Part(chartCopy)
	chart, book := document.Part(c.chart), document.Part(c.book)
	if filled == nil || chart == nil || book == nil {
		return diag.NewError(diag.ErrFormat, "template.chart", diag.Location{Part: c.chart}, "the chart was lost while its workbook was filled")
	}
	xml, err := filled.Data()
	if err != nil {
		return err
	}
	chart.SetData(slices.Clone(xml))
	pkg.Remove(chartCopy)
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		return err
	}
	book.SetData(out.Bytes())
	return nil
}
