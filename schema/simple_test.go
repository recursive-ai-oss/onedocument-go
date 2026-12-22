package schema_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema"
	"recursiveai.org/go/onedocument/schema/chartml"
	"recursiveai.org/go/onedocument/schema/wml"
)

// A value outside its type reads as absent, keeps its text, and is not written.
func ExampleSimpleType() {
	d := parseString(`<w:jc xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" w:val="middle"/>`)
	jc := wml.Jc{Node: d.Root()}
	_, ok := jc.Val()
	text, _ := jc.Node.Attr(wml.NS, "val")
	fmt.Println(ok, text)
	fmt.Println(errors.Is(jc.SetVal("sideways"), diag.ErrInvalid))
	// Output:
	// false middle
	// true
}

// Strict documents take a chart percentage only with its sign.
func TestFacetsFollowConformance(t *testing.T) {
	for space, want := range map[string]string{
		"http://schemas.openxmlformats.org/drawingml/2006/chart": "75",
		"http://purl.oclc.org/ooxml/drawingml/chart":             "75%",
	} {
		d := parse(t, `<c:bubbleScale xmlns:c="`+space+`"/>`)
		v := chartml.BubbleScale{Node: d.Root()}
		if got, ok := v.Val(); ok || got.Value != 100 {
			t.Errorf("default = %v, %v", got, ok)
		}
		must(t, v.SetVal(schema.NumberOrPercent{Value: 75}))
		if got, _ := d.Root().Attr("", "val"); got != want {
			t.Errorf("%s: wrote %q, want %q", space, got, want)
		}
		if err := v.SetVal(schema.NumberOrPercent{Value: 301}); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("301: %v", err)
		}
	}
}

func parseString(s string) *markup.Document {
	d, err := markup.Parse([]byte(s))
	if err != nil {
		panic(err)
	}
	return d
}

func ExampleNumberOrToken() {
	v, _ := schema.ParseNumberOrToken("50%")
	w, _ := schema.ParseNumberOrToken("indefinite")
	fmt.Println(v.Number, w.Token)
	// Output: 50000 indefinite
}

func ExamplePercentElement() {
	d := parseString(`<w:pctPosHOffset xmlns:w="urn:example">50000</w:pctPosHOffset>`)
	v, _ := schema.PercentElement{Node: d.Root()}.Value()
	fmt.Println(v.Ratio())
	// Output: 0.5
}

func ExampleUintElement() {
	d := parseString(`<n>7</n>`)
	v, _ := schema.UintElement{Node: d.Root()}.Value()
	fmt.Println(v)
	// Output: 7
}

func ExampleMeasureElement() {
	d := parseString(`<n>1in</n>`)
	v, _ := schema.MeasureElement[schema.Twips]{Node: d.Root()}.Value()
	fmt.Println(v)
	// Output: 1440
}

// Run properties may stand in any order; an added one takes its listed place.
func TestPropertiesTakeListedOrder(t *testing.T) {
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	d := parse(t, `<w:rPr `+w+`><w:color/><w:rPrChange/></w:rPr>`)
	r := wml.RPr{Node: d.Root()}
	must(t, second(r.AddB()), second(r.AddSz()), second(r.AddRStyle()))
	check(t, d, `<w:rPr `+w+`><w:rStyle/><w:b/><w:color/><w:sz/><w:rPrChange/></w:rPr>`)
}
