package odfchart

import (
	"bytes"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/opc"
)

const (
	ctChart = "application/vnd.openxmlformats-officedocument.drawingml.chart+xml"
	nsMain  = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
)

// Add puts the chart into a package as the part of the name. With a workbook
// name, the table of the chart is embedded as a workbook under that name, so
// that the data can be edited where the chart is shown.
func (c *Chart) Add(pkg *opc.Package, name, workbook string) (*opc.Part, error) {
	data := c.XML
	if workbook != "" {
		data = bytes.Replace(data, []byte("</c:chartSpace>"),
			[]byte(`<c:externalData r:id="rId1"><c:autoUpdate val="0"/></c:externalData></c:chartSpace>`), 1)
	}
	part, err := pkg.Add(name, ctChart, data)
	if err != nil || workbook == "" {
		return part, err
	}
	book, err := c.workbook()
	if err != nil {
		return nil, err
	}
	embedded, err := pkg.Add(workbook, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", book)
	if err != nil {
		return nil, err
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Set(opc.Relationship{ID: "rId1", Type: nsR + "/package", Target: relativeTarget(name, embedded.Name())})
	return part, nil
}

// relativeTarget names a part in a sibling folder of the folder of from.
func relativeTarget(from, to string) string {
	segments := strings.Split(strings.TrimPrefix(to, "/"), "/")
	if len(segments) > 1 && strings.Count(from, "/") == strings.Count(to, "/") {
		return "../" + strings.Join(segments[len(segments)-2:], "/")
	}
	return to
}

// workbook is a workbook of one sheet, Sheet1, holding the table.
func (c *Chart) workbook() ([]byte, error) {
	const head = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	var sheet strings.Builder
	sheet.WriteString(head + `<worksheet xmlns="` + nsMain + `"><sheetData>`)
	for i, row := range c.Table {
		sheet.WriteString(`<row r="` + strconv.Itoa(i+1) + `">`)
		for j, cell := range row {
			at := columnName(j+1) + strconv.Itoa(i+1)
			switch {
			case cell.IsNumber:
				sheet.WriteString(`<c r="` + at + `"><v>` + num(cell.Number) + `</v></c>`)
			case cell.Text != "":
				sheet.WriteString(`<c r="` + at + `" t="inlineStr"><is><t xml:space="preserve">` + escape(cell.Text) + `</t></is></c>`)
			}
		}
		sheet.WriteString("</row>")
	}
	sheet.WriteString("</sheetData></worksheet>")
	pkg := opc.New()
	main, err := pkg.Add("/xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml",
		[]byte(head+`<workbook xmlns="`+nsMain+`" xmlns:r="`+nsR+`"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`))
	if err != nil {
		return nil, err
	}
	if _, err := pkg.Add("/xl/worksheets/sheet1.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml",
		[]byte(sheet.String())); err != nil {
		return nil, err
	}
	pkg.Relationships().Add(nsR+"/officeDocument", main)
	rels, err := main.Relationships()
	if err != nil {
		return nil, err
	}
	rels.Set(opc.Relationship{ID: "rId1", Type: nsR + "/worksheet", Target: "worksheets/sheet1.xml"})
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
