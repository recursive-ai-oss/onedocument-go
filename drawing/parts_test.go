package drawing_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

func errorsAs(err error, target **diag.LimitError) bool { return errors.As(err, target) }

const tableStyle = `<a:tblStyleLst ` + ns + ` def="{1}"><a:tblStyle styleId="{1}" styleName="Test">` +
	`<a:wholeTbl><a:tcTxStyle><a:fontRef idx="minor"/><a:schemeClr val="dk1"/></a:tcTxStyle><a:tcStyle><a:tcBdr>` +
	`<a:left><a:ln w="1"/></a:left><a:right><a:ln w="2"/></a:right><a:top><a:ln w="3"/></a:top><a:bottom><a:ln w="4"/></a:bottom>` +
	`<a:insideH><a:ln w="5"/></a:insideH><a:insideV><a:ln w="6"/></a:insideV></a:tcBdr>` +
	`<a:fill><a:solidFill><a:srgbClr val="111111"/></a:solidFill></a:fill></a:tcStyle></a:wholeTbl>` +
	`<a:band1H><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="222222"/></a:solidFill></a:fill></a:tcStyle></a:band1H>` +
	`<a:firstCol><a:tcTxStyle b="on"/><a:tcStyle/></a:firstCol>` +
	`<a:firstRow><a:tcTxStyle b="on" i="off"><a:srgbClr val="FFFFFF"/></a:tcTxStyle><a:tcStyle><a:tcBdr><a:bottom><a:lnRef idx="2"><a:schemeClr val="accent2"/></a:lnRef></a:bottom></a:tcBdr>` +
	`<a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef></a:tcStyle></a:firstRow>` +
	`<a:nwCell><a:tcStyle><a:fill><a:solidFill><a:srgbClr val="333333"/></a:solidFill></a:fill></a:tcStyle></a:nwCell>` +
	`</a:tblStyle></a:tblStyleLst>`

func ExampleResolver_TableCell() {
	list, _ := markup.Parse([]byte(tableStyle))
	style, _ := drawing.TableStyleList{Node: list.Root()}.Lookup("{1}")
	props := drawing.TableProperties{FirstRow: true, BandedRows: true}
	var r drawing.Resolver
	for row := range 3 {
		cell := r.TableCell(style, props, row, 0, 3, 2)
		fmt.Printf("%d %q\n", row, cell.Fill.Color.XML())
	}
	// Output:
	// 0 ""
	// 1 "<a:srgbClr val=\"222222\"/>"
	// 2 "<a:srgbClr val=\"111111\"/>"
}

func TestTableStyle(t *testing.T) {
	list := drawing.TableStyleList{Node: parse(t, tableStyle)}
	style, ok := list.Lookup("{1}")
	if _, missing := list.Lookup("{2}"); !ok || missing || list.Default() != "{1}" || style.Name != "Test" {
		t.Fatal(style)
	}
	styles := defaultStyles(t)
	r := drawing.Resolver{Theme: &styles}
	all := drawing.TableProperties{FirstRow: true, FirstColumn: true, BandedRows: true}
	nw := r.TableCell(style, all, 0, 0, 4, 3)
	text := nw.Text.Default.DefaultRun
	if nw.Fill.Color.XML() != `<a:srgbClr val="333333"/>` || nw.Left.Width.Value != 1 || nw.Right.Width.Value != 6 ||
		nw.Top.Width.Value != 3 || nw.Bottom.Width.Value != 12700 || nw.Bottom.Fill.Color.XML() != `<a:srgbClr val="ED7D31"/>` ||
		!text.Bold.Value || text.Italic.Value || !text.Italic.Set || text.Latin.Value.Typeface != "Calibri" ||
		text.Fill.Color.XML() != `<a:srgbClr val="FFFFFF"/>` {
		t.Errorf("nw = %+v %+v", nw, text)
	}
	inner := r.TableCell(style, all, 2, 1, 4, 3)
	if inner.Left.Width.Value != 6 || inner.Top.Width.Value != 5 || inner.Bottom.Width.Value != 5 ||
		inner.Fill.Color.XML() != `<a:srgbClr val="111111"/>` || inner.Text.Default.DefaultRun.Bold.Set {
		t.Errorf("inner = %+v", inner)
	}
	last := r.TableCell(style, all, 3, 2, 4, 3)
	if last.Right.Width.Value != 2 || last.Bottom.Width.Value != 4 || last.Fill.Color.XML() != `<a:srgbClr val="222222"/>` {
		t.Errorf("last = %+v", last)
	}
	direct := parse(t, `<a:tcPr `+ns+`><a:lnL w="99"/><a:noFill/></a:tcPr>`)
	if got := inner.Override(direct, r.Colors(drawing.Color{})); got.Left.Width.Value != 99 || got.Fill.Kind != drawing.NoFill || got.Top.Width.Value != 5 {
		t.Errorf("override = %+v", got)
	}

	tbl := parse(t, `<a:tblPr `+ns+` firstRow="1" bandRow="1" x:k="1"><a:tableStyleId>{1}</a:tableStyleId></a:tblPr>`)
	props := drawing.ParseTableProperties(tbl)
	if !props.FirstRow || !props.BandedRows || props.LastRow || props.StyleID != "{1}" {
		t.Fatal(props)
	}
	before := string(tbl.Document().Bytes())
	if err := drawing.SetTableProperties(tbl, props); err != nil || string(tbl.Document().Bytes()) != before {
		t.Fatal(err, "unchanged properties rewrote the element")
	}
	props.LastRow, props.StyleID = true, "{2}"
	if err := drawing.SetTableProperties(tbl, props); err != nil {
		t.Fatal(err)
	}
	if got := string(tbl.Document().Bytes()); !strings.Contains(got, `x:k="1" lastRow="1"><a:tableStyleId>{2}</a:tableStyleId></a:tblPr>`) {
		t.Error(got)
	}
}

const blip = `<p:blipFill ` + ns + ` dpi="0"><a:blip r:embed="rId2" cstate="print"><a:alphaModFix amt="40000"/>` +
	`<a:alphaMod><a:cont/></a:alphaMod><a:duotone><a:prstClr val="black"/><a:schemeClr val="accent1"/></a:duotone>` +
	`<a:clrChange><a:clrFrom><a:srgbClr val="FFFFFF"/></a:clrFrom><a:clrTo><a:srgbClr val="FFFFFF"><a:alpha val="0"/></a:srgbClr></a:clrTo></a:clrChange>` +
	`<a:lum bright="10000"/><a:extLst><a:ext uri="u"/></a:extLst></a:blip><a:srcRect l="10"/><a:stretch><a:fillRect/></a:stretch></p:blipFill>`

func TestPictureEffects(t *testing.T) {
	root := parse(t, blip)
	f := drawing.ParseFill(root)
	b := *f.Picture
	var kinds []string
	for _, e := range b.Effects {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, " "); got != "alphaModFix duotone clrChange lum" || b.Effects[0].Amount != 40000 ||
		b.Effects[1].Color2.Name() != "accent1" || !b.Effects[2].UseAlpha || b.Effects[3].Brightness != 10000 {
		t.Fatal(got, b.Effects)
	}
	before := string(root.Document().Bytes())
	if err := drawing.SetBlipFill(root, b); err != nil || string(root.Document().Bytes()) != before {
		t.Fatal(err, "unchanged picture rewritten", string(root.Document().Bytes()))
	}
	// A new crop and picture keep the effects.
	b.Source.Value.Left, b.Embed, b.Effects = 20, "rId3", nil
	if err := drawing.SetBlipFill(root, b); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(before, `r:embed="rId2"`, `r:embed="rId3"`, 1), `l="10"`, `l="20"`, 1)
	if got := string(root.Document().Bytes()); got != want {
		t.Fatalf("got %s", got)
	}
	// New effects replace the modelled ones; an empty list removes them.
	b.Effects = []drawing.BlipEffect{{Kind: "grayscl"}, {Kind: "biLevel", Amount: 50000}}
	if err := drawing.SetBlipFill(root, b); err != nil {
		t.Fatal(err)
	}
	if got := string(root.Document().Bytes()); !strings.Contains(got, `<a:alphaMod><a:cont/></a:alphaMod><a:grayscl/><a:biLevel thresh="50000"/><a:extLst>`) {
		t.Error(got)
	}
	b.Effects = []drawing.BlipEffect{}
	if err := drawing.SetBlipFill(root, b); err != nil {
		t.Fatal(err)
	}
	if got := drawing.ParseFill(root).Picture.Effects; len(got) != 0 {
		t.Error(got)
	}
}

func TestSetFillKeepsPictureEffects(t *testing.T) {
	root := parse(t, `<a:spPr `+ns+`><a:blipFill><a:blip r:embed="rId1"><a:grayscl/></a:blip></a:blipFill><a:ln/></a:spPr>`)
	props := drawing.ShapeProperties{Node: root}
	err := props.SetFill(drawing.Fill{Kind: drawing.PictureFill, Picture: &drawing.BlipFill{Embed: "rId9", Stretch: drawing.Set(drawing.RelativeRect{})}})
	if err != nil {
		t.Fatal(err)
	}
	want := `<a:blipFill><a:blip r:embed="rId9"><a:grayscl/></a:blip><a:stretch><a:fillRect/></a:stretch></a:blipFill><a:ln/>`
	if got := string(root.Document().Bytes()); !strings.Contains(got, want) {
		t.Error(got)
	}
	// The same effects are written with a picture that is new to the shape.
	fill := props.Fill()
	other := parse(t, `<a:spPr `+ns+`/>`)
	if err := (drawing.ShapeProperties{Node: other}).SetFill(fill); err != nil {
		t.Fatal(err)
	}
	if got := (drawing.ShapeProperties{Node: other}).Fill(); got.XML() != fill.XML() || len(got.Picture.Effects) != 1 {
		t.Error(got.XML())
	}
}

func TestThreeDAndEffectGraph(t *testing.T) {
	const src = `<a:spPr ` + ns + `><a:effectDag name="g"><a:cont type="tree"><a:outerShdw dist="5"><a:schemeClr val="accent1"/></a:outerShdw>` +
		`</a:cont><a:blend blend="over"><a:cont/></a:blend></a:effectDag>` +
		`<a:scene3d><a:camera prst="orthographicFront"><a:rot lat="1" lon="2" rev="3"/></a:camera><a:lightRig rig="threePt" dir="t"/></a:scene3d>` +
		`<a:sp3d extrusionH="10"><a:bevelT/><a:contourClr><a:srgbClr val="010101"/></a:contourClr></a:sp3d></a:spPr>`
	root := parse(t, src)
	props := drawing.ShapeProperties{Node: root}
	e := props.Effects()
	scene, _ := props.Scene3D()
	sp, _ := props.Shape3D()
	if e.Graph == nil || len(e.Graph.Children) != 2 || e.Graph.Attr("name") != "g" || scene.CameraRotation.Value.Revolution != 3 ||
		sp.TopBevel.Value.Width != 76200 || sp.ContourColor.Name() != "" || !sp.ContourColor.IsSet() {
		t.Fatalf("%+v %+v %+v", e.Graph, scene, sp)
	}
	for _, err := range []error{props.SetEffects(e), props.SetScene3D(drawing.Set(scene)), props.SetShape3D(drawing.Set(sp))} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := string(root.Document().Bytes()); got != src {
		t.Fatalf("rewritten: %s", got)
	}
	other := drawing.ShapeProperties{Node: parse(t, `<a:spPr `+ns+`/>`)}
	for _, err := range []error{other.SetShape3D(drawing.Set(sp)), other.SetEffects(e), other.SetScene3D(drawing.Set(scene))} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := string(other.Node.Document().Bytes()); got[strings.Index(got, "<a:effectDag"):] != src[strings.Index(src, "<a:effectDag"):] {
		t.Errorf("written anew: %s", got)
	}
	styles := defaultStyles(t)
	r := drawing.Resolver{Theme: &styles}
	s := r.Shape(drawing.ShapeSource{Properties: root})
	if !s.Scene.Set || !s.ThreeD.Set || s.Effects.Graph.Children[0].Children[0].Children[0].Color.XML() != `<a:srgbClr val="4472C4"/>` {
		t.Errorf("%+v", s.Effects.Graph)
	}
	overlay := drawing.Effects{Set: true, FillOverlay: &drawing.FillOverlay{Blend: "mult", Fill: drawing.Solid(drawing.PresetColor("red"))}}
	if err := other.SetEffects(overlay); err != nil {
		t.Fatal(err)
	}
	if got := other.Effects(); got.Graph != nil || got.FillOverlay == nil || got.FillOverlay.Blend != "mult" {
		t.Error(got)
	}
	deep := parse(t, `<a:effectDag `+ns+`>`+strings.Repeat(`<a:cont>`, 50)+strings.Repeat(`</a:cont>`, 50)+strings.Repeat(`<a:blur/>`, 5000)+`</a:effectDag>`)
	depth, total := 0, 0
	var walk func(n drawing.EffectNode, d int)
	walk = func(n drawing.EffectNode, d int) {
		depth, total = max(depth, d), total+1
		for _, c := range n.Children {
			walk(c, d+1)
		}
	}
	walk(*drawing.ParseEffects(deep).Graph, 0)
	if depth != 32 || total != 4097 {
		t.Error(depth, total)
	}
}

func TestThemeEffectStyleAndObjectDefaults(t *testing.T) {
	d, _ := markup.Parse(drawing.DefaultTheme())
	theme, _ := drawing.ParseTheme(d)
	if _, ok := theme.ObjectDefault(drawing.ShapeDefault); ok {
		t.Fatal("the default theme has none")
	}
	line, err := theme.AddObjectDefault(drawing.LineDefault)
	if err != nil {
		t.Fatal(err)
	}
	if err := line.Properties.SetLine(drawing.Line{Width: drawing.Set(drawing.EMU(7))}); err != nil {
		t.Fatal(err)
	}
	if _, err := theme.AddObjectDefault(drawing.ShapeDefault); err != nil {
		t.Fatal(err)
	}
	got, ok := theme.ObjectDefault(drawing.LineDefault)
	ln, _ := got.Properties.Line()
	if !ok || ln.Width.Value != 7 || got.Body.IsZero() {
		t.Fatal(string(d.Bytes()))
	}
	if s := string(d.Bytes()); !strings.Contains(s, `</a:themeElements><a:objectDefaults><a:spDef><a:spPr/><a:bodyPr/><a:lstStyle/></a:spDef><a:lnDef>`) {
		t.Error(s)
	}
}

func TestAnchors(t *testing.T) {
	const word = `<wp:anchor xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` + ns + ` ` +
		`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" distT="0" distB="0" distL="114300" distR="114300" simplePos="0" relativeHeight="251659264" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1">` +
		`<wp:simplePos x="0" y="0"/><wp:positionH relativeFrom="column"><wp:posOffset>100</wp:posOffset></wp:positionH>` +
		`<mc:AlternateContent><mc:Choice Requires="x"><wp:positionV relativeFrom="page"><x:pct/></wp:positionV></mc:Choice><mc:Fallback><wp:positionV relativeFrom="paragraph"><wp:align>top</wp:align></wp:positionV></mc:Fallback></mc:AlternateContent>` +
		`<wp:extent cx="5" cy="6"/><wp:effectExtent l="1" t="0" r="0" b="0"/><wp:wrapSquare wrapText="bothSides"/><wp:docPr id="1" name="Picture 1" descr="a"/>` +
		`<a:graphic><a:graphicData uri="urn:u"/></a:graphic></wp:anchor>`
	root := parse(t, word)
	d, ok := drawing.ParseDocumentDrawing(root)
	if !ok || d.Inline || d.Extent != (drawing.Size{CX: 5, CY: 6}) || d.Horizontal.Offset != 100 || d.Vertical.Align != "top" ||
		d.Wrap.Kind != "square" || d.Properties.Description != "a" || !d.LayoutInCell {
		t.Fatalf("%+v", d)
	}
	if v, _ := drawing.Graphic(root).Attr("", "uri"); v != "urn:u" {
		t.Error(v)
	}
	before := string(root.Document().Bytes())
	if err := drawing.SetDocumentDrawing(root, d); err != nil || string(root.Document().Bytes()) != before {
		t.Fatal(err, "unchanged anchor rewritten")
	}
	d.Vertical = drawing.DocumentPosition{RelativeFrom: "margin", Offset: 9}
	d.Wrap = drawing.DocumentWrap{Kind: "tight", Distances: drawing.Margins{Left: 1, Top: 2}}
	d.Extent.CX, d.BehindText, d.Properties.Name = 50, true, "New"
	if err := drawing.SetDocumentDrawing(root, d); err != nil {
		t.Fatal(err)
	}
	got, _ := drawing.ParseDocumentDrawing(root)
	if got.Vertical != d.Vertical || got.Wrap.Kind != "tight" || len(got.Wrap.Polygon) != 5 || got.Extent.CX != 50 ||
		!got.BehindText || got.Properties.Name != "New" || strings.Contains(string(root.Document().Bytes()), "AlternateContent") {
		t.Errorf("%+v\n%s", got, root.Document().Bytes())
	}
	if got.Wrap.Distances != (drawing.Margins{Left: 1}) {
		t.Error("a tight wrap has side distances only", got.Wrap.Distances)
	}
	d.Wrap = drawing.DocumentWrap{Kind: "topAndBottom", Text: "left", Distances: drawing.Margins{Left: 1, Top: 2}}
	if err := drawing.SetDocumentDrawing(root, d); err != nil || !strings.Contains(string(root.Document().Bytes()), `<wp:wrapTopAndBottom distT="2"/>`) {
		t.Error(err, string(root.Document().Bytes()))
	}

	const sheet = `<xdr:twoCellAnchor xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" editAs="oneCell">` +
		`<xdr:from><xdr:col>1</xdr:col><xdr:colOff>2</xdr:colOff><xdr:row>3</xdr:row><xdr:rowOff>4</xdr:rowOff></xdr:from>` +
		`<xdr:to><xdr:col>5</xdr:col><xdr:colOff>6</xdr:colOff><xdr:row>7</xdr:row><xdr:rowOff>8</xdr:rowOff></xdr:to><xdr:pic/><xdr:clientData/></xdr:twoCellAnchor>`
	root = parse(t, sheet)
	a, ok := drawing.ParseSheetAnchor(root)
	if !ok || a.From != (drawing.CellMarker{Column: 1, Row: 3, ColumnOffset: 2, RowOffset: 4}) || a.To.Row != 7 ||
		a.EditAs != "oneCell" || !a.PrintsWithSheet || drawing.SheetObject(root).LocalName() != "pic" {
		t.Fatalf("%+v", a)
	}
	a.To.Row, a.PrintsWithSheet = 9, false
	if err := drawing.SetSheetAnchor(root, a); err != nil {
		t.Fatal(err)
	}
	if got, _ := drawing.ParseSheetAnchor(root); got != a {
		t.Errorf("%+v\n%s", got, root.Document().Bytes())
	}
	a.Kind = drawing.OneCellAnchor
	if drawing.SetSheetAnchor(root, a) == nil {
		t.Error("kind changed")
	}
}

// Values of the DrawingML colour rules against Office's accent palette.
func TestPaletteColors(t *testing.T) {
	accent := drawing.SRGB(drawing.RGB{R: 0x44, G: 0x72, B: 0xC4})
	for want, c := range map[string]drawing.Color{
		"2F5597": accent.With(drawing.OpLumMod, 75000),
		"B4C7E7": accent.With(drawing.OpLumMod, 40000).With(drawing.OpLumOff, 60000),
		"6495ED": drawing.PresetColor("cornflowerBlue"),
	} {
		got, _ := c.Resolve(drawing.ColorContext{})
		hex := (drawing.RGB{R: got.R, G: got.G, B: got.B}).Hex()
		if hex != want {
			t.Errorf("%s = %s, want %s", c.XML(), hex, want)
		}
	}
}
