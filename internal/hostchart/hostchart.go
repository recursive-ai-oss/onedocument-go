// Package hostchart does what documents and presentations share in holding
// charts: the chart part with the workbook embedded beside it.
package hostchart

import (
	"bytes"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/charthook"
	"recursiveai.org/go/onedocument/opc"
)

const (
	ctChart    = "application/vnd.openxmlformats-officedocument.drawingml.chart+xml"
	ctWorkbook = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	relPackage = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/package"
	strictPkg  = "http://purl.oclc.org/ooxml/officeDocument/relationships/package"
)

// free is the first name stem plus a number plus ext that no part has.
func free(pkg *opc.Package, stem, ext string) string {
	for i := 1; ; i++ {
		if name := stem + strconv.Itoa(i) + ext; pkg.Part(name) == nil {
			return name
		}
	}
}

// Add puts a new chart and its workbook into the package, under dir, the
// folder of the main part ending in a slash.
func Add(pkg *opc.Package, dir string, spec chart.Spec) (*opc.Part, error) {
	var opts []chart.Option
	relType := relPackage
	if pkg.Strict() {
		opts, relType = append(opts, chart.AsStrict()), strictPkg
	}
	marshal := charthook.Embedded.(func(chart.Spec, ...chart.Option) ([]byte, []byte, error))
	data, workbook, err := marshal(spec, opts...)
	if err != nil {
		return nil, err
	}
	part, err := pkg.Add(free(pkg, dir+"charts/chart", ".xml"), ctChart, data)
	if err != nil {
		return nil, err
	}
	book, err := pkg.Add(free(pkg, dir+"embeddings/Microsoft_Excel_Worksheet", ".xlsx"), ctWorkbook, workbook)
	if err != nil {
		return nil, err
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	// The part names its workbook rId1.
	rels.Set(opc.Relationship{ID: "rId1", Type: relType, Target: "../embeddings/" + book.Name()[strings.LastIndexByte(book.Name(), '/')+1:]})
	return part, nil
}

// Read reads a chart part.
func Read(part *opc.Part, lim diag.Limits) (*chart.Chart, error) {
	data, err := part.Data()
	if err != nil {
		return nil, err
	}
	return chart.Read(data, chart.WithLimits(lim))
}

// workbook is the embedded workbook of a chart part, nil for none that can be
// written to.
func workbook(part *opc.Part) (*opc.Part, []byte, error) {
	rels, err := part.Relationships()
	if err != nil {
		return nil, nil, err
	}
	for rel := range rels.All() {
		if !strings.HasSuffix(rel.Type, "/package") {
			continue
		}
		if book := rels.Part(rel); book != nil {
			data, err := book.Data()
			if err != nil {
				return nil, nil, err
			}
			if bytes.HasPrefix(data, []byte("PK")) {
				return book, data, nil
			}
		}
	}
	return nil, nil, nil
}

// Edit runs f on an editor of the chart and, when it and every method of the
// editor succeed, writes back the part and the workbook.
func Edit(part *opc.Part, lim diag.Limits, f func(*chart.Editor) error) error {
	data, err := part.Data()
	if err != nil {
		return err
	}
	book, content, err := workbook(part)
	if err != nil {
		return err
	}
	opts := []chart.Option{chart.WithLimits(lim)}
	if book != nil {
		opts = append(opts, chart.WithWorkbook(content))
	}
	e, err := chart.Edit(data, opts...)
	if err != nil {
		return err
	}
	if err := f(e); err != nil {
		return err
	}
	if err := e.Err(); err != nil {
		return err
	}
	if !e.Changed() {
		return nil
	}
	changed, err := e.Workbook()
	if err != nil {
		return err
	}
	if changed != nil {
		book.SetData(changed)
	}
	part.SetData(e.Bytes())
	return nil
}

// Sweep removes those of the loose parts, and of what they lead to, that no
// relationship from the package reaches any more.
func Sweep(pkg *opc.Package, loose ...*opc.Part) {
	reach := func(queue []*opc.Part) map[*opc.Part]bool {
		seen := map[*opc.Part]bool{}
		for len(queue) > 0 {
			p := queue[0]
			queue = queue[1:]
			if p == nil || seen[p] {
				continue
			}
			seen[p] = true
			if rels, err := p.Relationships(); err == nil {
				for rel := range rels.All() {
					queue = append(queue, rels.Part(rel))
				}
			}
		}
		return seen
	}
	var roots []*opc.Part
	for rel := range pkg.Relationships().All() {
		roots = append(roots, pkg.Relationships().Part(rel))
	}
	candidates, keep := reach(loose), reach(roots)
	var doomed []string
	for p := range pkg.Parts() {
		if candidates[p] && !keep[p] {
			doomed = append(doomed, p.Name())
		}
	}
	for _, name := range doomed {
		pkg.Remove(name)
	}
}
