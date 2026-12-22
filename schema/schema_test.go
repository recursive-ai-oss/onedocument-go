package schema_test

import (
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema"
	"recursiveai.org/go/onedocument/schema/dml"
	"recursiveai.org/go/onedocument/schema/sml"
	"recursiveai.org/go/onedocument/schema/wml"
)

const (
	w       = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	wStrict = `xmlns:w="http://purl.oclc.org/ooxml/wordprocessingml/main"`
	a       = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	aStrict = `xmlns:a="http://purl.oclc.org/ooxml/drawingml/main"`
)

func parse(t *testing.T, s string) *markup.Document {
	t.Helper()
	d, err := markup.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func check(t *testing.T, d *markup.Document, want string) {
	t.Helper()
	if got := string(d.Bytes()); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestInsertInSchemaOrder(t *testing.T) {
	d := parse(t, `<w:p `+w+` xmlns:u="urn:u"><u:mark/><w:r><w:t>a</w:t></w:r><!--c--></w:p>`)
	p := wml.P{Node: d.Root()}
	must(t, second(p.EnsurePPr()), second(p.AddR()), second(p.EnsurePPr()))
	check(t, d, `<w:p `+w+` xmlns:u="urn:u"><u:mark/><w:pPr/><w:r><w:t>a</w:t></w:r><!--c--><w:r/></w:p>`)

	// Properties of a fixed sequence go between those already there, ahead of
	// the extension list and past what the schema does not name.
	d = parse(t, `<w:pPr `+w+` xmlns:u="urn:u"><w:keepNext/><u:x/><w:jc w:val="end"/><w:rPr/></w:pPr>`)
	pr := wml.PPr{Node: d.Root()}
	must(t, second(pr.EnsureSpacing()), second(pr.EnsurePStyle()))
	check(t, d, `<w:pPr `+w+` xmlns:u="urn:u"><w:pStyle/><w:keepNext/><u:x/><w:spacing/><w:jc w:val="end"/><w:rPr/></w:pPr>`)
}

func TestInsertAroundAlternateContent(t *testing.T) {
	const mc = `<mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><mc:Choice Requires="w"><w:jc/></mc:Choice></mc:AlternateContent>`
	d := parse(t, `<w:pPr `+w+`>`+mc+`</w:pPr>`)
	pr := wml.PPr{Node: d.Root()}
	must(t, second(pr.EnsureSpacing()), second(pr.EnsureRPr()))
	check(t, d, `<w:pPr `+w+`><w:spacing/>`+mc+`<w:rPr/></w:pPr>`)
}

func TestOneAlternativeOfAChoice(t *testing.T) {
	const src = `<a:spPr ` + a + `><a:solidFill/></a:spPr>`
	d := parse(t, src)
	sp := dml.ShapeProperties{Node: d.Root()}
	if _, err := sp.EnsureGradFill(); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a second fill: %v", err)
	}
	check(t, d, src)
	must(t, second(sp.EnsureSolidFill()), second(sp.EnsureLn()), second(sp.EnsureXfrm()))
	check(t, d, `<a:spPr `+a+`><a:xfrm/><a:solidFill/><a:ln/></a:spPr>`)
}

func TestStrictInput(t *testing.T) {
	d := parse(t, `<w:p `+wStrict+`><w:pPr><w:jc w:val="start"/></w:pPr></w:p>`)
	p := wml.P{Node: d.Root()}
	if v, ok := p.PPr().Jc().Val(); !ok || v != wml.JcValueStart {
		t.Errorf("Jc = %q, %v", v, ok)
	}
	must(t, second(p.AddR()), p.SetRsidR("00AB12CD"))
	check(t, d, `<w:p `+wStrict+` w:rsidR="00AB12CD"><w:pPr><w:jc w:val="start"/></w:pPr><w:r/></w:p>`)

	// A namespace not yet declared is declared in its Strict form.
	d = parse(t, `<w:drawing `+wStrict+`/>`)
	must(t, second(wml.Drawing{Node: d.Root()}.AddInline()))
	check(t, d, `<w:drawing `+wStrict+`><wp:inline xmlns:wp="http://purl.oclc.org/ooxml/drawingml/wordprocessingDrawing"/></w:drawing>`)
}

func TestPercentages(t *testing.T) {
	for _, test := range []struct{ ns, written, out string }{
		{a, "50000", "62500"},
		{aStrict, "50%", "62.5%"},
	} {
		d := parse(t, `<a:alpha `+test.ns+` val="`+test.written+`"/>`)
		v := dml.PositiveFixedPercentage{Node: d.Root()}
		if got, ok := v.Val(); !ok || got != 50000 || got.Ratio() != 0.5 {
			t.Errorf("%s = %d, %v", test.written, got, ok)
		}
		must(t, v.SetVal(62500))
		check(t, d, `<a:alpha `+test.ns+` val="`+test.out+`"/>`)
	}
}

func TestMeasuresAndValues(t *testing.T) {
	for in, want := range map[string]schema.Twips{"1440": 1440, "1in": 1440, "2.54cm": 1440, "25.4mm": 1440, "6pc": 1440, "-72pt": -1440} {
		if got, ok := schema.ParseMeasure[schema.Twips](in); !ok || got != want {
			t.Errorf("%s = %d, %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "1.5", "in", "1e400in", "NaNpt", "1px"} {
		if got, ok := schema.ParseMeasure[schema.Twips](bad); ok {
			t.Errorf("%q = %d", bad, got)
		}
	}
	for _, bad := range []string{"0x1p3", "1_000", "Inf", "infinity"} {
		if got, ok := schema.ParseFloat(bad); ok {
			t.Errorf("%q = %g", bad, got)
		}
	}
	d := parse(t, `<w:sz `+w+` w:val="12pt"/>`)
	if v, ok := (wml.HpsMeasure{Node: d.Root()}).Val(); !ok || v != 24 {
		t.Errorf("sz = %d, %v", v, ok)
	}
}

func TestDefaultsAndLists(t *testing.T) {
	d := parse(t, `<row xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" spans="1:3 5:6"/>`)
	row := sml.Row{Node: d.Root()}
	if v, ok := row.Hidden(); v || ok {
		t.Errorf("hidden = %v, %v", v, ok)
	}
	if v, _ := row.Spans(); !slices.Equal(v, []string{"1:3", "5:6"}) {
		t.Errorf("spans = %q", v)
	}
	must(t, row.SetHidden(true), row.SetR(7))
	c, err := row.AddC()
	must(t, err, c.SetT(sml.CellTypeS))
	v, err := c.EnsureV()
	must(t, err, v.SetValue(" x "))
	check(t, d, `<row xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" spans="1:3 5:6" hidden="1" r="7"><c t="s"><v xml:space="preserve"> x </v></c></row>`)
}

// A qualified attribute on an element of the default namespace needs a prefix.
func TestAttributeNeedsPrefix(t *testing.T) {
	d := parse(t, `<p xmlns="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`)
	must(t, wml.P{Node: d.Root()}.SetRsidR("00000001"))
	check(t, d, `<p xmlns="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" w:rsidR="00000001"/>`)
}

func TestZeroViews(t *testing.T) {
	var p wml.P
	if _, ok := p.PPr().Jc().Val(); ok {
		t.Error("a value from nothing")
	}
	for range p.EachR() {
		t.Error("a run from nothing")
	}
	if _, err := p.EnsurePPr(); err == nil {
		t.Error("EnsurePPr on the zero view succeeded")
	}
	if err := p.SetRsidR("1"); err == nil {
		t.Error("SetRsidR on the zero view succeeded")
	}
}

func TestSchemaAsData(t *testing.T) {
	typ := wml.Schema().Root(markup.Name{Space: "http://purl.oclc.org/ooxml/wordprocessingml/main", Local: "document"})
	if typ == nil || typ.View != "Document" {
		t.Fatalf("root = %v", typ)
	}
	body := typ.Child(wml.NS, "body")
	if body == nil {
		t.Fatal("no body")
	}
	got := wml.Schema().Type(markup.Name{Space: body.TypeSpace, Local: body.TypeName})
	if got == nil || got.Child(wml.NS, "p") == nil || got.Child(wml.NS, "sectPr").Rank <= got.Child(wml.NS, "p").Rank {
		t.Errorf("body type = %+v", got)
	}
	jc := wml.Schema().Type(markup.Name{Space: wml.NS, Local: "CT_Jc"})
	if at := jc.Attribute(wml.NS, "val"); at == nil || at.Type != "w:ST_Jc" || !at.Required {
		t.Errorf("jc val = %+v", at)
	}
}
