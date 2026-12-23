package biff

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const testDrawing = `<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`

func anchorXML(row int, object string) string {
	at := func(name string, col, row int) string {
		return "<xdr:" + name + "><xdr:col>" + strconv.Itoa(col) + "</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>" +
			strconv.Itoa(row) + "</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:" + name + ">"
	}
	return "<xdr:twoCellAnchor>" + at("from", 1, row) + at("to", 3, row+3) + object + "<xdr:clientData/></xdr:twoCellAnchor>"
}

func spXML(name, attrs, preset, extra, body string) string {
	return `<xdr:sp` + attrs + `><xdr:nvSpPr><xdr:cNvPr id="9" name="` + name + `">` + extra +
		`</xdr:cNvPr><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="100" cy="50"/></a:xfrm><a:prstGeom prst="` + preset +
		`"><a:avLst/></a:prstGeom><a:solidFill><a:srgbClr val="FF8000"/></a:solidFill><a:ln w="25400"><a:solidFill><a:schemeClr val="accent1"/></a:solidFill><a:prstDash val="dash"/></a:ln></xdr:spPr>` +
		body + `</xdr:sp>`
}

const richBody = `<xdr:txBody><a:bodyPr wrap="none" lIns="1000" vert="vert270" anchor="ctr"/><a:lstStyle/><a:p><a:pPr algn="r"/><a:r><a:rPr sz="1400" b="1"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill><a:latin typeface="Arial"/></a:rPr><a:t>Bold &amp; red</a:t></a:r><a:r><a:rPr sz="900" i="1" u="sng"/><a:t> 😀 italic</a:t></a:r></a:p><a:p><a:pPr algn="r"/><a:r><a:t>second</a:t></a:r></a:p></xdr:txBody>`

// shapesWorkbook holds one shape of each kind the writer tells apart.
func shapesWorkbook(t testing.TB, anchors string) *spreadsheet.Workbook {
	t.Helper()
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(1)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")
	if err := s.AddPicture(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.Picture{Data: png,
		ContentType: "image/png", Extension: "png", Width: 9525, Height: 9525}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := wb.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	wb, err := spreadsheet.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	part := wb.Package().Part("/xl/drawings/drawing1.xml")
	rels, err := part.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Set(opc.Relationship{ID: "rIdWeb", Type: nsRel + "/hyperlink", Target: "https://example.com/a?b=1#c", External: true})
	part.SetData([]byte(testDrawing + anchors + "</xdr:wsDr>"))
	return wb
}

func drawingXML(t testing.TB, wb *spreadsheet.Workbook) string {
	t.Helper()
	p := wb.Package().Part("/xl/drawings/drawing1.xml")
	if p == nil {
		return ""
	}
	data, err := p.Data()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// lostAt lists the losses as "code@cell".
func lostAt(r *diag.LossReport) string {
	var out []string
	for _, l := range r.Losses() {
		for _, at := range l.Locations {
			out = append(out, l.Code+"@"+at.Cell)
		}
	}
	return strings.Join(out, " ")
}

func testShapes() string {
	group := `<xdr:grpSp><xdr:nvGrpSpPr><xdr:cNvPr id="20" name="Both"/><xdr:cNvGrpSpPr/></xdr:nvGrpSpPr><xdr:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="200" cy="100"/><a:chOff x="0" y="0"/><a:chExt cx="200" cy="100"/></a:xfrm></xdr:grpSpPr>` +
		spXML("Inner", "", "ellipse", "", `<xdr:txBody><a:bodyPr/><a:p><a:r><a:t>in a group</a:t></a:r></a:p></xdr:txBody>`) +
		`<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="22" name="Dot"/><xdr:cNvPicPr/></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="rId1"/></xdr:blipFill><xdr:spPr><a:xfrm><a:off x="100" y="0"/><a:ext cx="100" cy="100"/></a:xfrm></xdr:spPr></xdr:pic></xdr:grpSp>`
	return anchorXML(1, spXML("Note box", "", "rect", `<a:hlinkClick r:id="rIdWeb"/>`, richBody)) +
		anchorXML(5, spXML("Linked", ` textlink="$A$1" macro="Module1.Run"`, "roundRect", "", `<xdr:txBody><a:bodyPr/><a:p><a:r><a:t>1</a:t></a:r></a:p></xdr:txBody>`)) +
		anchorXML(9, group) +
		anchorXML(13, spXML("Plain", "", "star5", "", "")) +
		anchorXML(17, spXML("Line", "", "line", "", ""))
}

func TestShapesKept(t *testing.T) {
	wb := shapesWorkbook(t, testShapes())
	var out bytes.Buffer
	loss, err := Write(&out, wb)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lostAt(loss), "xls.shape-macro@B6 xls.shape@B18"; got != want {
		t.Errorf("writing loses %q, want %q", got, want)
	}
	for turn := range 2 {
		back, loss, err := ReadBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if !loss.Lossless() {
			t.Errorf("turn %d: reading loses %v", turn, loss.Losses())
		}
		got := drawingXML(t, back)
		for _, want := range []string{
			`name="Note box"><a:hlinkClick r:id="rIdLink1"/>`,
			`<a:prstGeom prst="rect">`, `<a:prstGeom prst="roundRect">`, `<a:prstGeom prst="ellipse">`, `<a:prstGeom prst="star5">`,
			`<a:srgbClr val="FF8000">`, `<a:ln w="25400">`, `<a:prstDash val="dash">`,
			`vert="vert270" wrap="none" lIns="1000" rtlCol="0" anchor="ctr"`, `<a:pPr algn="r">`,
			`sz="1400" b="1"`, `<a:latin typeface="Arial"/>`, `<a:srgbClr val="FF0000">`, `>Bold &amp; red</a:t>`,
			`sz="900" b="0" i="1" u="sng"`, `> 😀 italic</a:t>`, `>second</a:t>`,
			`textlink="$A$1"`, `<xdr:grpSp>`, `>in a group</a:t>`, `<a:chExt cx="200" cy="100">`, `name="Dot"`,
		} {
			if !strings.Contains(got, want) && !strings.Contains(got, strings.Replace(want, `">`, `"/>`, 1)) {
				t.Errorf("turn %d: the drawing has no %s\n%s", turn, want, got)
			}
		}
		if strings.Contains(got, "macro") {
			t.Error("a macro is carried over")
		}
		rels, err := back.Package().Part("/xl/drawings/drawing1.xml").Relationships()
		if err != nil {
			t.Fatal(err)
		}
		if rel, ok := rels.ByID("rIdLink1"); !ok || rel.Target != "https://example.com/a?b=1#c" || !rel.External {
			t.Errorf("turn %d: link %+v", turn, rel)
		}
		text, err := back.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Bold & red", "in a group", "second"} {
			if !strings.Contains(text, want) {
				t.Errorf("turn %d: extracted text lacks %q: %q", turn, want, text)
			}
		}
		out.Reset()
		if _, err := Write(&out, back); err != nil {
			t.Fatal(err)
		}
	}
}

// Excel writes what does not fit into the MsoDrawing records into records
// that continue the TxO record of the shape before.
func TestShapesPastOneRecord(t *testing.T) {
	var anchors strings.Builder
	for i := range 150 {
		anchors.WriteString(anchorXML(i*4, spXML("b", "", "rect", "",
			`<xdr:txBody><a:bodyPr/><a:p><a:r><a:t>box `+strconv.Itoa(i)+`</a:t></a:r></a:p></xdr:txBody>`)))
	}
	var out bytes.Buffer
	if _, err := Write(&out, shapesWorkbook(t, anchors.String())); err != nil {
		t.Fatal(err)
	}
	// Turn every MsoDrawing record but the first into a Continue record.
	data := out.Bytes()
	seen := 0
	for i := 0; i+8 <= len(data); i++ {
		if le.Uint16(data[i:]) == recDrawing && le.Uint16(data[i+4:])&0xF == 0xF && le.Uint16(data[i+6:]) == officeart.SpContainer {
			if seen++; seen > 1 {
				le.PutUint16(data[i:], recContinue)
			}
		}
	}
	if seen < 100 {
		t.Fatalf("%d drawing records found", seen)
	}
	back, loss, err := ReadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := drawingXML(t, back); strings.Count(got, "<xdr:sp>") != 150 || !strings.Contains(got, ">box 149<") {
		t.Errorf("%d shapes, losses %v", strings.Count(got, "<xdr:sp>"), loss.Losses())
	}
}

// art is a record of a drawing.
func artOf(version, instance, typ int, parts ...[]byte) []byte {
	return officeArt(version, instance, typ, data(anys(parts)...))
}

// anys are the parts as data takes them.
func anys(parts [][]byte) []any {
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out
}

// shapeRecords are the drawing and Obj records of one shape at row 4, column B.
func shapeRecords(typ, objectType int, more ...[]byte) []Record {
	anchor := artOf(0, 0, officeart.ClientAnchor, data(0, 1, 0, 3, 0, 3, 0, 5, 0))
	sp := artOf(0xF, 0, officeart.SpContainer, artOf(2, typ, officeart.FSP, data(uint32(1025), uint32(0xA00))), anchor,
		artOf(0, 0, officeart.ClientData))
	obj := data(0x15, 0x12, objectType, 1, 0x6011, make([]byte, 12), data(anys(more)...), 0, 0)
	patriarch := artOf(0xF, 0, officeart.SpContainer, artOf(2, 0, officeart.FSP, data(uint32(1024), uint32(5))))
	drawing := artOf(0xF, 0, officeart.DgContainer, artOf(0xF, 0, officeart.SpgrContainer, patriarch, sp))
	return []Record{{recDrawing, drawing}, {recObj, obj}}
}

func TestShapesLost(t *testing.T) {
	for _, c := range []struct {
		name    string
		records []Record
		want    string
		kept    bool
	}{
		{"line", shapeRecords(shapeLine, 1), "xls.shape@B4", false},
		{"word art", shapeRecords(136, 0x1E), "xls.shape@B4", false},
		{"check box", shapeRecords(201, 0x0B), "xls.shape@B4", false},
		{"list", shapeRecords(201, objectList), "xls.shape@B4", false},
		{"macro", shapeRecords(shapeRectangle, 2, data(0x04, 6, 0, 0, 0)), "xls.shape-macro@B4", true},
	} {
		w, loss, err := ReadBytes(workbook8(t, nil, c.records...))
		if err != nil {
			t.Fatal(c.name, err)
		}
		if got := lostAt(loss); got != c.want {
			t.Errorf("%s: lost %q, want %q", c.name, got, c.want)
		}
		if got := drawingXML(t, w); (got != "") != c.kept || strings.Contains(got, "macro") {
			t.Errorf("%s: drawing %q", c.name, got)
		}
	}
}

func TestShapeGroupsTooDeep(t *testing.T) {
	place := artOf(0, 0, officeart.ChildAnchor, make([]byte, 16))
	shape := func(typ, id, flags int, anchor []byte) []byte {
		return artOf(0xF, 0, officeart.SpContainer, artOf(1, 0, officeart.FSPGR, make([]byte, 16)),
			artOf(2, typ, officeart.FSP, data(uint32(id), uint32(flags))), anchor)
	}
	inner := shape(shapeRectangle, 2, 0xA02, place)
	for range 999 {
		inner = artOf(0xF, 0, officeart.SpgrContainer, shape(0, 1, 0x201, place), inner)
	}
	// The outermost group is anchored to cells.
	anchor := artOf(0, 0, officeart.ClientAnchor, data(0, 1, 0, 3, 0, 3, 0, 5, 0))
	inner = artOf(0xF, 0, officeart.SpgrContainer, shape(0, 4, 0x201, anchor), inner)
	top := artOf(0xF, 0, officeart.DgContainer, artOf(0xF, 0, officeart.SpgrContainer, shape(0, 3, 5, nil), inner))
	var records []Record
	for len(top) > 0 {
		n := min(len(top), 8000)
		typ := uint16(recContinue)
		if len(records) == 0 {
			typ = recDrawing
		}
		records = append(records, Record{typ, top[:n]})
		top = top[n:]
	}
	_, loss, err := ReadBytes(workbook8(t, nil, records...))
	if err != nil {
		t.Fatal(err)
	}
	if got := lostAt(loss); got != "xls.shape@B4" {
		t.Errorf("lost %q, %v", got, loss.Losses())
	}
}

func FuzzShapes(f *testing.F) {
	f.Add([]byte(testShapes()))
	f.Fuzz(func(t *testing.T, anchors []byte) {
		wb := spreadsheet.New()
		part, err := wb.Package().Add("/xl/drawings/drawing1.xml", ctDrawing, []byte(testDrawing+string(anchors)+"</xdr:wsDr>"))
		if err != nil {
			return
		}
		sheet := wb.Package().Part("/xl/worksheets/sheet1.xml")
		rels, err := sheet.Relationships()
		if err != nil {
			t.Fatal(err)
		}
		rels.Set(opc.Relationship{ID: "rIdD", Type: nsRel + "/drawing", Target: "../drawings/" + part.Name()[len("/xl/drawings/"):]})
		sheet.SetData([]byte(`<worksheet xmlns="` + nsSheet + `" xmlns:r="` + nsRel + `"><sheetData/><drawing r:id="rIdD"/></worksheet>`))
		var out bytes.Buffer
		if _, err := Write(&out, wb); err != nil {
			return
		}
		if _, _, err := ReadBytes(out.Bytes()); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzShapeRecords reads any bytes as the drawing of a sheet and its text.
func FuzzShapeRecords(f *testing.F) {
	var out bytes.Buffer
	if _, err := Write(&out, shapesWorkbook(f, testShapes())); err != nil {
		f.Fatal(err)
	}
	for _, r := range [][]Record{shapeRecords(shapeRectangle, 2), shapeRecords(202, objectText)} {
		f.Add(r[0].Data, r[1].Data, data(0x212, 0, 0, 0, 0, 1, 16, 0, 0), data(byte(0), "a"), make([]byte, 16))
	}
	f.Fuzz(func(t *testing.T, drawing, obj, txo, text, more []byte) {
		records := []Record{{recDrawing, drawing}, {recObj, obj}, {recContinue, more}, {recTxO, txo}, {recContinue, text}, {recContinue, more}}
		var all []byte
		for _, r := range records {
			var err error
			if all, err = AppendRecord(all, r); err != nil {
				return
			}
		}
		w, _, err := ReadBytes(workbook8(t, nil, records...), WithLimits(diag.Limits{MaxPartSize: 1 << 20}))
		if err != nil {
			return
		}
		drawingXML(t, w)
	})
}
