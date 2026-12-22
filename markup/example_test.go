package markup_test

import (
	"fmt"
	"io"
	"os"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

const nsMain = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"

func ExampleParse() {
	doc, err := markup.Parse([]byte(`<c xmlns="` + nsMain + `" r="A1" x:own="kept" xmlns:x="urn:x"><v>41</v></c>`))
	if err != nil {
		panic(err)
	}
	v := doc.Root().Child(nsMain, "v")
	fmt.Println(v.Text())
	if err := v.SetText("42"); err != nil {
		panic(err)
	}
	fmt.Println(strings.Replace(string(doc.Bytes()), nsMain, "…", 1))
	// Output:
	// 41
	// <c xmlns="…" r="A1" x:own="kept" xmlns:x="urn:x"><v>42</v></c>
}

func ExampleNode_AppendXML() {
	doc, _ := markup.Parse([]byte(`<list><item n="1"/></list>`))
	added, err := doc.Root().AppendXML(`<item n="` + markup.Escape(`<2>`) + `"/>`)
	if err != nil {
		panic(err)
	}
	n, _ := added.Attr("", "n")
	fmt.Println(n)
	fmt.Printf("%s\n", doc.Bytes())
	// Output:
	// <2>
	// <list><item n="1"/><item n="&lt;2&gt;"/></list>
}

func ExampleReader() {
	r := markup.NewReader(strings.NewReader(`<sheetData xmlns="` + nsMain + `"><row r="1"/><row r="2"/></sheetData>`))
	for {
		event, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		if event == markup.StartElement && r.Is(nsMain, "row") {
			n, _ := r.Attr("", "r")
			fmt.Printf("row %s\n", n)
		}
	}
	// Output:
	// row 1
	// row 2
}

func ExampleWriter() {
	w := markup.NewWriter(os.Stdout)
	w.Start("row")
	w.AttrInt("r", 1)
	w.Start("c")
	w.Text("a < b")
	if err := w.Close(); err != nil {
		panic(err)
	}
	// Output: <row r="1"><c>a &lt; b</c></row>
}

func ExampleConsumer() {
	doc, _ := markup.Parse([]byte(`<body xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:n="urn:new">` +
		`<mc:AlternateContent><mc:Choice Requires="n"><n:shape/></mc:Choice><mc:Fallback><picture/></mc:Fallback></mc:AlternateContent></body>`))
	for e := range (markup.Consumer{}).Children(doc.Root()) {
		fmt.Println(e.LocalName())
	}
	// Output: picture
}

func ExampleCanonical() {
	fmt.Println(markup.Canonical("http://purl.oclc.org/ooxml/drawingml/main"))
	// Output: http://schemas.openxmlformats.org/drawingml/2006/main
}

func ExampleDocument_Since() {
	doc, _ := markup.Parse([]byte(`<a><b/></a>`))
	_, mark := doc.Since(markup.Mark{})
	_, _ = doc.Root().AppendXML(`<c/>`)
	added, _ := doc.Since(mark)
	for n := range added {
		fmt.Println(n.LocalName())
	}
	// Output: c
}
