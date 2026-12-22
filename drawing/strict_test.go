package drawing_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

func ExampleStrictPercentages() {
	fmt.Println(drawing.StrictPercentages(`<a:gs pos="2500"><a:srgbClr val="100000"><a:alpha val="50000"/><a:hueOff val="60000"/></a:srgbClr></a:gs>`))
	// Output: <a:gs pos="2.5%"><a:srgbClr val="100000"><a:alpha val="50%"/><a:hueOff val="60000"/></a:srgbClr></a:gs>
}

func ExampleTheme_Name() {
	doc, _ := markup.Parse(drawing.DefaultTheme())
	theme, _ := drawing.ParseTheme(doc)
	fmt.Println(theme.Name())
	// Output: Office Theme
}

func TestStrictPercentages(t *testing.T) {
	for in, want := range map[string]string{
		`<a:miter lim="800000"/>`:            `<a:miter lim="800%"/>`,
		`<a:srcRect l="-1000" t="0" r="5"/>`: `<a:srcRect l="-1%" t="0%" r="0.005%"/>`,
		`<a:alpha val="50%"/>`:               `<a:alpha val="50%"/>`,
		`<a:t>a val="1" &gt;</a:t><a:br/>`:   `<a:t>a val="1" &gt;</a:t><a:br/>`,
		`<a:rPr sz="1800" baseline="30000">`: `<a:rPr sz="1800" baseline="30%">`,
		`<a:rPr`:                             `<a:rPr`,
		`<a:rPr baseline="1`:                 `<a:rPr baseline="1`,
	} {
		if got := drawing.StrictPercentages(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
