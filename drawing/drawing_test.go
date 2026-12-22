package drawing_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

const ns = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
	`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
	`xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:x="urn:x"`

func parse(t testing.TB, xml string) markup.Node {
	t.Helper()
	d, err := markup.Parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return d.Root()
}

func defaultStyles(t testing.TB) drawing.ThemeStyles {
	t.Helper()
	d, err := markup.Parse(drawing.DefaultTheme())
	if err != nil {
		t.Fatal(err)
	}
	theme, err := drawing.ParseTheme(d)
	if err != nil {
		t.Fatal(err)
	}
	return theme.Styles()
}

func ExampleColor_Resolve() {
	colors := drawing.ThemeColors{}
	colors.Colors[drawing.Accent1] = drawing.SRGB(drawing.RGB{R: 0x4F, G: 0x81, B: 0xBD})
	c := drawing.ThemeColorRef("accent1").With(drawing.OpLumMod, 75000)
	got, _ := c.Resolve(drawing.ColorContext{Scheme: &colors})
	fmt.Printf("%02X%02X%02X\n", got.R, got.G, got.B)
	// Output: 376092
}

func ExampleWordShade() {
	// The example of ECMA-376 Part 1, 17.3.2.6, without its rounding.
	fmt.Println(drawing.WordShade(drawing.RGB{R: 0xC0, G: 0x50, B: 0x4D}, 0xBF).Hex())
	// Output: 953735
}

func ExampleSheetTint() {
	fmt.Println(drawing.SheetTint(drawing.RGB{}, 0.5).Hex())
	// Output: 808080
}

func ExampleTextStyles() {
	master := drawing.ListStyle{}
	master.Levels[1].DefaultRun.Size = drawing.Some(drawing.TextPoints(2000))
	master.Levels[1].MarginLeft = drawing.Some(drawing.EMU(457200))
	var shape drawing.ListStyle
	shape.Default.DefaultRun.Bold = drawing.Some(true)

	direct := drawing.ParagraphProperties{Level: drawing.Some(1)}
	paragraph := drawing.TextStyles{shape, master}.Paragraph(direct)
	run := drawing.RunProperties{Italic: drawing.Some(true)}.Inherit(paragraph.DefaultRun)
	fmt.Println(paragraph.MarginLeft.Value, run.Size.Value.Points(), run.Bold.Value, run.Italic.Value)
	// Output: 457200 20 true true
}

func ExampleTextBody() {
	d, _ := markup.Parse([]byte(`<p:txBody ` + ns + `><a:bodyPr/><a:p><a:r><a:t>Hello</a:t></a:r></a:p></p:txBody>`))
	body := drawing.TextBody{Node: d.Root()}
	p, _ := body.AddParagraph()
	_, _ = p.AddRun("world", drawing.RunProperties{Bold: drawing.Some(true)})
	fmt.Printf("%q\n", body.Text())
	// Output: "Hello\nworld"
}

func ExampleResolver_Shape() {
	d, _ := markup.Parse(drawing.DefaultTheme())
	theme, _ := drawing.ParseTheme(d)
	styles := theme.Styles()
	shape, _ := markup.Parse([]byte(`<p:sp ` + ns + `><p:spPr/><p:style><a:lnRef idx="2"><a:schemeClr val="accent2"/></a:lnRef>` +
		`<a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef></p:style></p:sp>`))
	const p = "http://schemas.openxmlformats.org/presentationml/2006/main"
	r := drawing.Resolver{Theme: &styles}
	s := r.Shape(drawing.ShapeSource{Properties: shape.Root().Child(p, "spPr"), Style: shape.Root().Child(p, "style")})
	fmt.Println(s.Fill.Color.XML())
	fmt.Println(s.Line.Width.Value, s.Line.Fill.Color.XML())
	// Output:
	// <a:srgbClr val="4472C4"/>
	// 12700 <a:srgbClr val="ED7D31"/>
}

// Values worked from ECMA-376 Part 1, 20.1.2.3: the examples of the clause and
// the linear-light tint and shade.
func TestColorTransforms(t *testing.T) {
	cases := []struct {
		xml, want string
		alpha     uint8
	}{
		{`<a:srgbClr val="00FF00"><a:tint val="50%"/></a:srgbClr>`, "BCFFBC", 255},
		{`<a:srgbClr val="00FF00"><a:shade val="50000"/></a:srgbClr>`, "00BC00", 255},
		{`<a:srgbClr val="FF0000"><a:comp/></a:srgbClr>`, "00FFFF", 255},
		{`<a:srgbClr val="FF0000"><a:lumMod val="50000"/></a:srgbClr>`, "800000", 255},
		{`<a:srgbClr val="FF0000"><a:hueOff val="7200000"/></a:srgbClr>`, "00FF00", 255},
		{`<a:srgbClr val="FF0000"><a:hueOff val="-7200000"/></a:srgbClr>`, "0000FF", 255},
		{`<a:srgbClr val="00FF00"><a:satMod val="50%"/></a:srgbClr>`, "40BF40", 255},
		{`<a:srgbClr val="FFFFFF"><a:gray/><a:alpha val="50000"/></a:srgbClr>`, "FFFFFF", 128},
		{`<a:srgbClr val="000000"><a:inv/></a:srgbClr>`, "FFFFFF", 255},
		{`<a:scrgbClr r="50000" g="0" b="100000"/>`, "BC00FF", 255},
		{`<a:hslClr hue="14400000" sat="100%" lum="25%"/>`, "000080", 255},
		{`<a:prstClr val="ltGray"/>`, "D3D3D3", 255},
		{`<a:sysClr val="window"/>`, "FFFFFF", 255},
		{`<a:sysClr val="window" lastClr="123456"/>`, "123456", 255},
		{`<a:schemeClr val="tx2"/>`, "44546A", 255},
		{`<a:schemeClr val="phClr"><a:alphaMod val="50000"/><a:alphaOff val="10000"/></a:schemeClr>`, "010203", 153},
	}
	styles := defaultStyles(t)
	ctx := drawing.ColorContext{Scheme: &styles.Colors, Placeholder: drawing.SRGB(drawing.RGB{R: 1, G: 2, B: 3})}
	for _, c := range cases {
		col := drawing.ParseColor(parse(t, `<x `+ns+`>`+c.xml+`</x>`).FirstElement())
		got, ok := col.Resolve(ctx)
		if hex := (drawing.RGB{R: got.R, G: got.G, B: got.B}).Hex(); !ok || hex != c.want || got.A != c.alpha {
			t.Errorf("%s = %s/%d, want %s/%d", c.xml, hex, got.A, c.want, c.alpha)
		}
		again := drawing.ParseColor(parse(t, `<x `+ns+`>`+col.XML()+`</x>`).FirstElement())
		if again.XML() != col.XML() {
			t.Errorf("%s written as %s then %s", c.xml, col.XML(), again.XML())
		}
	}
	for _, bad := range []drawing.Color{{}, drawing.ThemeColorRef("nope"), drawing.PresetColor("nope"),
		drawing.ThemeColorRef("phClr"), drawing.SystemColor("x", drawing.RGB{}).With(drawing.OpTint, 1)} {
		if bad.Kind() == drawing.ColorSystem {
			continue
		}
		if _, ok := bad.Resolve(drawing.ColorContext{Placeholder: drawing.ThemeColorRef("phClr")}); ok {
			t.Errorf("%s resolved", bad.XML())
		}
	}
}

func TestOfficeThemeColors(t *testing.T) {
	s := defaultStyles(t)
	m := drawing.ParseColorMap(parse(t, `<w:clrSchemeMapping xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" `+
		`w:bg1="dark1" w:t1="light1"/>`))
	for name, want := range map[string]string{"text1": "FFFFFF", "background1": "000000", "dark1": "000000",
		"accent2": "ED7D31", "hyperlink": "0563C1"} {
		if c, ok := s.Colors.WordThemeColor(name, m); !ok || c.Hex() != want {
			t.Errorf("%s = %s", name, c.Hex())
		}
	}
	for i, want := range []string{"FFFFFF", "000000", "E7E6E6", "44546A", "4472C4"} {
		if c, _ := s.Colors.SheetThemeColor(i); c.Hex() != want {
			t.Errorf("theme %d = %s, want %s", i, c.Hex(), want)
		}
	}
	over, ok := drawing.ColorMapOverride(parse(t, `<p:clrMapOvr `+ns+`><a:overrideClrMapping bg1="dk2"/></p:clrMapOvr>`))
	if !ok || over[drawing.Background1] != drawing.Dark2 || over[drawing.Text1] != drawing.Dark1 {
		t.Error("override", over)
	}
}

func TestTheme(t *testing.T) {
	d, _ := markup.Parse(drawing.DefaultTheme())
	theme, err := drawing.ParseTheme(d)
	if err != nil {
		t.Fatal(err)
	}
	s := theme.Styles()
	if len(s.Format.Fills) != 3 || len(s.Format.Lines) != 3 || len(s.Format.Effects) != 3 || len(s.Format.Backgrounds) != 3 ||
		s.Fonts.Typeface("+mn-lt", "") != "Calibri" || s.Fonts.Typeface("Arial", "") != "Arial" {
		t.Fatalf("%+v", s)
	}
	if s.Format.Fill(1002).Kind != drawing.SolidFill || s.Format.Fill(0).Kind != drawing.NoFill || s.Format.Fill(7).Kind != drawing.NoFill {
		t.Error("fill indexes")
	}
	steps := []error{
		theme.SetColor(drawing.Accent1, drawing.SRGB(drawing.RGB{R: 1})),
		theme.SetColorSchemeName("Mine"),
		theme.SetFonts(true, drawing.TextFont{Typeface: "Aptos"}, drawing.TextFont{}, drawing.TextFont{}),
		theme.SetScriptFont(true, "Jpan", "Yu Gothic"),
		theme.SetFillStyle(2, drawing.Fill{Kind: drawing.NoFill}),
		theme.SetLineStyle(0, drawing.Line{Width: drawing.Some(drawing.EMU(1))}),
		theme.SetEffectStyle(1, drawing.Effects{SoftEdge: drawing.Some(drawing.EMU(5))}),
		theme.SetBackgroundStyle(0, drawing.Solid(drawing.PresetColor("red"))),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	s = theme.Styles()
	if c, _ := s.Colors.RGB(drawing.Accent1); c.Hex() != "010000" || s.Colors.Name != "Mine" ||
		s.Fonts.Typeface("+mj-ea", "Jpan") != "Yu Gothic" || s.Fonts.Major.Latin.Typeface != "Aptos" ||
		s.Format.Fills[2].Kind != drawing.NoFill || s.Format.Lines[0].Width.Value != 1 ||
		s.Format.Effects[1].SoftEdge.Value != 5 || s.Format.Backgrounds[0].Color.Name() != "red" {
		t.Errorf("%+v\n%s", s, d.Bytes())
	}
	override := parse(t, `<a:themeOverride `+ns+`><a:clrScheme name="o"><a:accent1><a:srgbClr val="020000"/></a:accent1></a:clrScheme></a:themeOverride>`)
	o, err := drawing.ParseTheme(override.Document())
	if err != nil {
		t.Fatal(err)
	}
	if merged := o.Override(s); merged.Colors.Name != "o" || merged.Fonts.Major.Latin.Typeface != "Aptos" {
		t.Error("override")
	}
}

// Editing through a view must leave what it does not model where it was.
func TestEditsKeepUnknownMarkup(t *testing.T) {
	const src = `<p:spPr ` + ns + ` x:own="1"><!--c--><a:xfrm rot="0" x:k="v"><a:off x="1" y="2"/><a:ext cx="3" cy="4"/></a:xfrm>` +
		`<a:prstGeom prst="rect"/><a:solidFill><a:srgbClr val="ff0000"><x:in/></a:srgbClr></a:solidFill><x:mid/><a:extLst><a:ext uri="u"/></a:extLst></p:spPr>`
	root := parse(t, src)
	props := drawing.ShapeProperties{Node: root}
	xf, _ := props.Transform()
	line, _ := props.Line()
	for _, err := range []error{props.SetTransform(xf), props.SetFill(props.Fill()), props.SetLine(line), props.SetEffects(props.Effects())} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := string(root.Document().Bytes()); got != src {
		t.Fatalf("writing back what was read changed the markup:\n%s", got)
	}
	xf.Offset.Value.X = 9
	for _, err := range []error{
		props.SetTransform(xf),
		props.SetLine(drawing.Line{Width: drawing.Some(drawing.EMU(12700)), Fill: drawing.Solid(drawing.ThemeColorRef("tx1"))}),
		props.SetFill(drawing.Fill{Kind: drawing.NoFill}),
		props.SetEffects(drawing.Effects{Set: true}),
		props.SetPresetGeometry("ellipse", nil),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := `x:own="1"><!--c--><a:xfrm rot="0" x:k="v"><a:off x="9" y="2"/><a:ext cx="3" cy="4"/></a:xfrm>` +
		`<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom><a:noFill/><a:ln w="12700"><a:solidFill><a:schemeClr val="tx1"/></a:solidFill></a:ln>` +
		`<a:effectLst/><x:mid/><a:extLst><a:ext uri="u"/></a:extLst></p:spPr>`
	if got := string(root.Document().Bytes()); !strings.Contains(got, want) {
		t.Errorf("got\n%s", got)
	}
}

func TestTextEdits(t *testing.T) {
	const src = `<p:txBody ` + ns + `><a:bodyPr wrap="none" x:k="1"><a:spAutoFit/></a:bodyPr><a:lstStyle/>` +
		`<a:p><a:pPr algn="ctr" x:k="2"><a:buFont typeface="Arial"/><a:buChar char="•"/></a:pPr>` +
		`<a:r><a:rPr lang="en-GB" sz="1800" b="true" dirty="0" x:k="3"><a:latin typeface="+mn-lt"/><a:hlinkClick r:id="rId1"><a:snd r:embed="rId2"/></a:hlinkClick></a:rPr><a:t>one</a:t></a:r>` +
		`<a:br/><a:fld id="{1}" type="slidenum"><a:t>2</a:t></a:fld><a:endParaRPr lang="en-GB"/></a:p></p:txBody>`
	root := parse(t, src)
	body := drawing.TextBody{Node: root}
	var p drawing.Paragraph
	for p = range body.Paragraphs() {
		break
	}
	var runs []drawing.TextRun
	for r := range p.Runs() {
		runs = append(runs, r)
	}
	if len(runs) != 3 || p.Text() != "one\v2" || runs[2].Kind() != drawing.FieldRun {
		t.Fatalf("%q", p.Text())
	}
	for _, err := range []error{body.SetBodyProperties(body.BodyProperties()), p.SetProperties(p.Properties()),
		runs[0].SetProperties(runs[0].Properties())} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := string(root.Document().Bytes()); got != src {
		t.Fatalf("writing back what was read changed the markup:\n%s", got)
	}
	rp := runs[0].Properties()
	rp.Size, rp.Fill = drawing.Some(drawing.TextPoints(2400)), drawing.Solid(drawing.PresetColor("red"))
	pp := p.Properties()
	pp.Bullet = drawing.Some(drawing.Bullet{Kind: drawing.BulletNumber, Numbers: "arabicPeriod"})
	pp.SpaceBefore = drawing.Some(drawing.Spacing{Points: 600, Exact: true})
	pp.DefaultRun.Italic = drawing.Some(true)
	bp := body.BodyProperties()
	bp.Anchor = drawing.Some("ctr")
	bp.Autofit = drawing.Some(drawing.Autofit{Kind: drawing.AutofitShrink, FontScale: 90000})
	for _, err := range []error{runs[0].SetProperties(rp), p.SetProperties(pp), body.SetBodyProperties(bp),
		runs[0].SetText(" a<b ")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.AddField("{2}", "datetime1", "now", drawing.RunProperties{}); err != nil {
		t.Fatal(err)
	}
	got := string(root.Document().Bytes())
	for _, want := range []string{
		`<a:bodyPr wrap="none" x:k="1" anchor="ctr"><a:normAutofit fontScale="90000"/></a:bodyPr>`,
		`<a:pPr algn="ctr" x:k="2"><a:spcBef><a:spcPts val="600"/></a:spcBef><a:buFont typeface="Arial"/><a:buAutoNum type="arabicPeriod"/><a:defRPr i="1"/></a:pPr>`,
		`<a:rPr lang="en-GB" sz="2400" b="true" dirty="0" x:k="3"><a:solidFill><a:prstClr val="red"/></a:solidFill><a:latin typeface="+mn-lt"/><a:hlinkClick r:id="rId1"><a:snd r:embed="rId2"/></a:hlinkClick></a:rPr><a:t> a&lt;b </a:t>`,
		`</a:fld><a:fld id="{2}" type="datetime1"><a:t>now</a:t></a:fld><a:endParaRPr lang="en-GB"/>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s\nin %s", want, got)
		}
	}
	r := drawing.Resolver{}
	styles := defaultStyles(t)
	r.Theme = &styles
	if got := r.Run(rp); got.Latin.Value.Typeface != "Calibri" || got.Fill.Color.XML() != `<a:srgbClr val="FF0000"/>` {
		t.Error("resolve", got.Latin.Value.Typeface, got.Fill.Color.XML())
	}
}

// A fragment inserted where the prefix is not declared carries the
// declaration.
func TestDeclaresNamespaces(t *testing.T) {
	root := parse(t, `<s:spPr xmlns:s="urn:sheet"/>`)
	props := drawing.ShapeProperties{Node: root}
	if err := props.SetFill(drawing.Fill{Kind: drawing.PictureFill, Picture: &drawing.BlipFill{Embed: "rId1"}}); err != nil {
		t.Fatal(err)
	}
	if f := props.Fill(); f.Kind != drawing.PictureFill || f.Picture.Embed != "rId1" {
		t.Errorf("%s", root.Document().Bytes())
	}
}

func TestStrictValues(t *testing.T) {
	root := parse(t, `<a:spPr xmlns:a="http://purl.oclc.org/ooxml/drawingml/main"><a:xfrm><a:off x="1in" y="2.5pt"/></a:xfrm></a:spPr>`)
	props := drawing.ShapeProperties{Node: root}
	xf, _ := props.Transform()
	if xf.Offset.Value != (drawing.Point{X: 914400, Y: 31750}) {
		t.Error(xf.Offset.Value)
	}
	if err := props.SetFill(drawing.Solid(drawing.PresetColor("red"))); err != nil {
		t.Fatal(err)
	}
	if props.Fill().Kind != drawing.SolidFill {
		t.Errorf("%s", root.Document().Bytes())
	}
}

func TestZeroViews(t *testing.T) {
	var s drawing.ShapeProperties
	var b drawing.TextBody
	var p drawing.Paragraph
	var r drawing.TextRun
	_, err := p.AddRun("x", drawing.RunProperties{})
	_, err2 := b.AddParagraph()
	for _, err := range []error{err, err2, s.SetFill(drawing.Fill{}), s.SetTransform(drawing.Transform{}),
		b.SetBodyProperties(drawing.BodyProperties{}), p.SetProperties(drawing.ParagraphProperties{}), r.SetText("x"),
		r.SetProperties(drawing.RunProperties{})} {
		if err == nil {
			t.Error("a view of nothing was edited")
		}
	}
}

func TestLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<x ` + ns + `><a:srgbClr val="000000">`)
	b.WriteString(strings.Repeat(`<a:tint val="1"/>`, 100))
	b.WriteString(`</a:srgbClr><a:gradFill><a:gsLst>` + strings.Repeat(`<a:gs pos="0"/>`, 1100) + `</a:gsLst></a:gradFill>`)
	b.WriteString(`<a:ln><a:custDash>` + strings.Repeat(`<a:ds d="1" sp="1"/>`, 1100) + `</a:custDash></a:ln>`)
	b.WriteString(`<a:pPr><a:tabLst>` + strings.Repeat(`<a:tab/>`, 1100) + `</a:tabLst></a:pPr></x>`)
	root := parse(t, b.String())
	for e := range root.Elements() {
		switch e.LocalName() {
		case "srgbClr":
			if n := len(drawing.ParseColor(e).Transforms()); n != 64 {
				t.Error("transforms", n)
			}
		case "gradFill":
			if n := len(drawing.ParseFill(e).Gradient.Stops); n != 1000 {
				t.Error("stops", n)
			}
		case "ln":
			if n := len(drawing.ParseLine(e).CustomDash); n != 1000 {
				t.Error("dashes", n)
			}
		case "pPr":
			if n := len(drawing.ParseParagraphProperties(e).Tabs); n != 1000 {
				t.Error("tabs", n)
			}
		}
	}
}

func TestListLimits(t *testing.T) {
	root := parse(t, `<a:theme `+ns+`><a:themeElements><a:fontScheme><a:majorFont>`+strings.Repeat(`<a:font/>`, 1100)+
		`</a:majorFont></a:fontScheme><a:fmtScheme><a:lnStyleLst>`+strings.Repeat(`<a:ln/>`, 1100)+
		`</a:lnStyleLst></a:fmtScheme></a:themeElements></a:theme>`)
	theme, err := drawing.ParseTheme(root.Document())
	if err != nil {
		t.Fatal(err)
	}
	s := theme.Styles()
	if len(s.Fonts.Major.Scripts) != 1000 || len(s.Format.Lines) != 1000 {
		t.Error(len(s.Fonts.Major.Scripts), len(s.Format.Lines))
	}
	shape := parse(t, `<a:spPr `+ns+`><a:prstGeom prst="x"><a:avLst>`+strings.Repeat(`<a:gd/>`, 5000)+`</a:avLst></a:prstGeom></a:spPr>`)
	if _, adjust, _ := (drawing.ShapeProperties{Node: shape}).PresetGeometry(); len(adjust) != 4096 {
		t.Error(len(adjust))
	}
}

func FuzzColorAndText(f *testing.F) {
	f.Add(`<a:schemeClr val="accent1"><a:lumMod val="75%"/><a:hueOff val="-99999999999"/></a:schemeClr>`)
	f.Add(`<a:hslClr hue="-1" sat="999999999" lum="-5"><a:gamma/><a:comp/></a:hslClr>`)
	f.Add(`<a:bodyPr lIns="1e300in" numCol="x"><a:normAutofit fontScale="NaN%"/></a:bodyPr>`)
	f.Add(`<a:p><a:pPr lvl="-5" algn="l"><a:buSzPct val="1"/><a:tabLst><a:tab pos="1pt"/></a:tabLst><a:defRPr sz="1" spc="2mm"><a:uFill><a:noFill/></a:uFill></a:defRPr></a:pPr><a:r><a:t>x</a:t></a:r></a:p>`)
	styles := defaultStyles(f)
	f.Fuzz(func(t *testing.T, inner string) {
		d, err := markup.Parse([]byte(`<x ` + ns + `>` + inner + `</x>`))
		if err != nil {
			return
		}
		r := drawing.Resolver{Theme: &styles}
		root := d.Root()
		body := drawing.TextBody{Node: root}
		_ = body.Text()
		for e := range root.Elements() {
			c := drawing.ParseColor(e)
			c.Resolve(r.Colors(c))
			fill := drawing.ParseFill(e).Resolve(r.Colors(c))
			_ = fill.XML()
			_ = drawing.ParseLine(e).XML()
			_ = drawing.ParseEffects(e).Resolve(r.Colors(c)).XML()
			drawing.ParseListStyle(e)
			p := drawing.Paragraph{Node: e}
			pp := drawing.TextStyles{body.ListStyle()}.Paragraph(p.Properties())
			r.Paragraph(pp)
			if p.Node.LocalName() == "p" {
				if err := p.SetProperties(pp); err != nil {
					t.Skip()
				}
				for run := range p.Runs() {
					_ = run.SetProperties(r.Run(run.Properties()))
				}
			}
			if e.LocalName() == "bodyPr" {
				_ = drawing.SetBodyProperties(e, drawing.ParseBodyProperties(e).Inherit(drawing.DefaultBodyProperties))
			}
		}
		if _, err := markup.Parse(d.Bytes()); err != nil {
			t.Fatalf("edits made the XML unreadable: %v\n%s", err, d.Bytes())
		}
	})
}
