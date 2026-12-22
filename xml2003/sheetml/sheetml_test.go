package sheetml_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/sheetml"
)

func file(styles, sheets string) []byte {
	return []byte(`<?xml version="1.0"?><Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet"` +
		` xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet" xmlns:x="urn:schemas-microsoft-com:office:excel">` +
		`<Styles>` + styles + `</Styles>` + sheets + `</Workbook>`)
}

func table(rows string) string {
	return `<Worksheet ss:Name="S"><Table>` + rows + `</Table></Worksheet>`
}

func TestRowsNamedByAFewBytesAreBounded(t *testing.T) {
	data := file("", table(`<Row ss:Span="2000000000" ss:Height="20"/>`))
	if _, _, err := sheetml.ReadBytes(data, sheetml.WithLimits(diag.Limits{MaxCells: 1000})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxCells: %v", err)
	}
	// Without formatting the rows are not written at all.
	if _, _, err := sheetml.ReadBytes(file("", table(`<Row ss:Span="2000000000"/>`)),
		sheetml.WithLimits(diag.Limits{MaxCells: 1})); err != nil {
		t.Error(err)
	}
}

func TestStyleLoopEnds(t *testing.T) {
	styles := `<Style ss:ID="a" ss:Parent="b"/><Style ss:ID="b" ss:Parent="a"><Font ss:Bold="1"/></Style>`
	w, _, err := sheetml.ReadBytes(file(styles, table(`<Row><Cell ss:StyleID="a"/></Row>`)))
	if err != nil {
		t.Fatal(err)
	}
	if !w.SheetAt(0).Cell("A1").Style().Font.Bold {
		t.Error("the chain is not followed")
	}
}

func TestLinksThatRunCodeAreDropped(t *testing.T) {
	w, loss, err := sheetml.ReadBytes(file("", table(`<Row><Cell ss:HRef="javascript:alert(1)"/>`+
		`<Cell ss:HRef="http://example.com/a b#S!A1"/></Row>`)))
	if err != nil {
		t.Fatal(err)
	}
	links := w.SheetAt(0).Hyperlinks()
	if len(links) != 1 || links[0].URL != "http://example.com/a%20b" || links[0].Location != "S!A1" {
		t.Errorf("links %+v", links)
	}
	if got := loss.Losses(); len(got) != 1 || got[0].Code != "links" {
		t.Errorf("losses %v", got)
	}
}

func TestFormattedCommentsKeepTheirRuns(t *testing.T) {
	w, loss, err := sheetml.ReadBytes(file("", table(`<Row><Cell><Comment ss:Author="A">`+
		`<ss:Data xmlns="http://www.w3.org/TR/REC-html40"><B>Bold</B> plain</ss:Data></Comment></Cell></Row>`)))
	if err != nil {
		t.Fatal(err)
	}
	if got := w.SheetAt(0).Comments(); len(got) != 1 || got[0].Text != "Bold plain" || !loss.Lossless() {
		t.Errorf("comments %+v", got)
	}
	var b bytes.Buffer
	if _, err := w.Package().WriteFlatTo(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "<b/>") {
		t.Error("the bold run is lost")
	}
}

func TestArrayRangeGetsEveryCell(t *testing.T) {
	w, _, err := sheetml.ReadBytes(file("", table(`<Row><Cell ss:Formula="={1,2}" ss:ArrayRange="RC:R[1]C[1]"/></Row>`)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for c := range w.SheetAt(0).Cells() {
		got = append(got, c.Address())
	}
	if want := []string{"A1", "B1", "A2", "B2"}; !slices.Equal(got, want) {
		t.Errorf("cells %v", got)
	}
}

func FuzzReadBytes(f *testing.F) {
	f.Add(file(`<Style ss:ID="Default"><Interior ss:Color="red" ss:Pattern="Solid"/></Style>`,
		table(`<Row ss:Span="9"><Cell ss:MergeAcross="3" ss:MergeDown="3" ss:HRef="#a"><Data ss:Type="String">x<B>y</B></Data>`+
			`<Comment><Data>c</Data></Comment></Cell></Row>`)))
	f.Add(file("", table(`<Row><Cell ss:Formula="=SUM(R1C1:R[2]C)" ss:ArrayRange="RC:R[9]C[9]"/></Row>`)+
		`<Worksheet ss:Name="S"><Names><NamedRange ss:Name="Print_Area" ss:RefersTo="=S!R1"/></Names>`+
		`<x:ConditionalFormatting><x:Range>R1C1</x:Range><x:Condition><x:Value1>RC&gt;1</x:Value1></x:Condition></x:ConditionalFormatting>`+
		`<x:AutoFilter x:Range="R1C1:R2C2"/></Worksheet>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := diag.Limits{MaxPartSize: 1 << 16, MaxCells: 1 << 14}
		w, _, err := sheetml.ReadBytes(data, sheetml.WithLimits(lim))
		if err != nil {
			return
		}
		// What was converted can be read again.
		var b bytes.Buffer
		if _, err := w.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		again, err := spreadsheet.OpenBytes(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		for s := range again.Sheets() {
			if err := s.Load(); err != nil {
				t.Fatal(err)
			}
		}
	})
}
