package redact_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/redact"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The text of a text box of an .xls file is there to read, and to redact,
// after conversion.
func TestTextBoxOfXLS(t *testing.T) {
	wb := spreadsheet.New()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")
	err := wb.SheetAt(0).AddPicture(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.Picture{Data: png,
		ContentType: "image/png", Extension: "png", Width: 9525, Height: 9525})
	if err != nil {
		t.Fatal(err)
	}
	wb.Package().Part("/xl/drawings/drawing1.xml").SetData([]byte(`<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
		`<xdr:twoCellAnchor><xdr:from><xdr:col>1</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>1</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>3</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>4</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to>` +
		`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="Box"/><xdr:cNvSpPr txBox="1"/></xdr:nvSpPr><xdr:spPr/><xdr:txBody><a:bodyPr/>` +
		`<a:p><a:r><a:t>call Quillfeather today</a:t></a:r></a:p></xdr:txBody></xdr:sp><xdr:clientData/></xdr:twoCellAnchor></xdr:wsDr>`))
	var xls bytes.Buffer
	if _, err := biff.Write(&xls, wb); err != nil {
		t.Fatal(err)
	}
	back, _, err := biff.ReadBytes(xls.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if text, err := back.ExtractText(); err != nil || !strings.Contains(text, "Quillfeather") {
		t.Errorf("extracted %q, %v", text, err)
	}
	var xlsx bytes.Buffer
	if _, err := back.WriteTo(&xlsx); err != nil {
		t.Fatal(err)
	}
	out, _, err := redact.Redact(xlsx.Bytes(), redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := extract(out)
	if err != nil || strings.Contains(text, "Quillfeather") || !strings.Contains(text, "today") {
		t.Errorf("after redaction %q, %v", text, err)
	}
}

func extract(data []byte) (string, error) {
	wb, err := spreadsheet.OpenBytes(data)
	if err != nil {
		return "", err
	}
	return wb.ExtractText()
}
