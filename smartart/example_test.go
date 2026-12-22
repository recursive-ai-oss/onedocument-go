package smartart_test

import (
	"bytes"
	"fmt"
	"log"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/smartart"
)

// deck makes a package with one slide part that shows a diagram.
func deck() []byte {
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkg := opc.New()
	add := func(name, kind, content string) *opc.Part {
		p, err := pkg.Add(name, kind, []byte(content))
		if err != nil {
			log.Fatal(err)
		}
		return p
	}
	slide := add("/ppt/slides/slide1.xml", "application/xml",
		`<p:sld xmlns:p="urn:p" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="`+rel+`">`+
			`<p:graphicFrame><p:xfrm><a:off x="0" y="0"/><a:ext cx="7620000" cy="3810000"/></p:xfrm>`+
			`<dgm:relIds xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" r:dm="rId1" r:lo="rId2"/>`+
			`</p:graphicFrame></p:sld>`)
	rels, err := slide.Relationships()
	if err != nil {
		log.Fatal(err)
	}
	rels.Add(rel+"/diagramData", add("/ppt/diagrams/data1.xml", "application/xml", data("Plan", "Build")))
	rels.Add(rel+"/diagramLayout", add("/ppt/diagrams/layout1.xml", "application/xml", rowLayout))
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
	return out.Bytes()
}

// Read the diagrams of a presentation, add a step and lay the diagram out.
func Example() {
	pkg, err := opc.OpenBytes(deck())
	if err != nil {
		log.Fatal(err)
	}
	frames, err := smartart.Find(pkg)
	if err != nil {
		log.Fatal(err)
	}
	diagram, err := frames[0].Diagram()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := diagram.Root().Insert(2, "Ship"); err != nil {
		log.Fatal(err)
	}
	result, err := diagram.Shapes(0, 0) // the size of the frame
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Source, result.Reason)
	for _, s := range result.Shapes {
		fmt.Printf("%s at %.0f, %.0f wide\n", s.Text(), float64(s.Box.X)/float64(layout.Point),
			float64(s.Box.Width)/float64(layout.Point))
	}
	// pkg.SaveFile would now keep the edit.
	// Output:
	// laid out missing
	// Plan at 0, 150 wide
	// Build at 225, 150 wide
	// Ship at 450, 150 wide
}

// Keep a drawing in the file for readers that do not lay diagrams out.
func ExampleDiagram_StoreDrawing() {
	pkg, err := opc.OpenBytes(deck())
	if err != nil {
		log.Fatal(err)
	}
	frames, err := smartart.Find(pkg)
	if err != nil {
		log.Fatal(err)
	}
	diagram, err := frames[0].Diagram()
	if err != nil {
		log.Fatal(err)
	}
	if err := diagram.StoreDrawing(0, 0); err != nil {
		log.Fatal(err)
	}
	stored := func() int {
		d, err := frames[0].Diagram()
		if err != nil {
			log.Fatal(err)
		}
		shapes, err := d.Stored()
		if err != nil {
			log.Fatal(err)
		}
		return len(shapes)
	}
	fmt.Println("stored shapes:", stored())
	// An edit drops the drawing, which would show the old diagram.
	if err := diagram.Root().Children()[0].SetText("Design"); err != nil {
		log.Fatal(err)
	}
	fmt.Println("stored shapes:", stored(), "drawing part:", pkg.Part("/ppt/diagrams/drawing1.xml") != nil)
	// Output:
	// stored shapes: 2
	// stored shapes: 0 drawing part: false
}
