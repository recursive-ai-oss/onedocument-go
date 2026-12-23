package shapes_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/shapes"
)

const shape = `<p:sp xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">` +
	`<p:spPr><a:prstGeom prst="ellipse"/><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></p:spPr></p:sp>`

func ExamplePaint() {
	doc, err := markup.Parse([]byte(shape))
	if err != nil {
		fmt.Println(err)
		return
	}
	painted, err := shapes.Paint(shapes.Source{}, doc.Root(), 100*layout.Point, 50*layout.Point,
		render.WithFonts(layout.NewFonts()))
	if err != nil {
		fmt.Println(err)
		return
	}
	var svg bytes.Buffer
	if err := painted.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(painted.Pages), len(painted.Conditions), strings.Contains(svg.String(), "<path"))
	// Output: 1 0 true
}

func TestNothingToPaint(t *testing.T) {
	if _, err := shapes.Paint(shapes.Source{}, markup.Node{}, layout.Point, layout.Point); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}
