package scrub_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/scrub"
)

// Dropping every relationship of a part reads the part once, not once each.
func TestDropRelWorkIsLinear(t *testing.T) {
	const n = 10000
	const r = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	var links, rels strings.Builder
	for i := range n {
		fmt.Fprintf(&links, `<w:hyperlink r:id="r%d"/>`, i)
		fmt.Fprintf(&rels, `<Relationship Id="r%d" Type="%s/hyperlink" Target="a" TargetMode="External"/>`, i, r)
	}
	const space = "http://schemas.openxmlformats.org/package/2006"
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + space + `/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + space + `/relationships"><Relationship Id="rId1" Type="` + r + `/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/_rels/document.xml.rels", `<Relationships xmlns="` + space + `/relationships">` + rels.String() + `</Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="` + scrub.NSW + `" xmlns:r="` + r + `"><w:body><w:p>` + links.String() + `</w:p></w:body></w:document>`},
	} {
		f, _ := z.Create(p[0])
		io.WriteString(f, p[1])
	}
	z.Close()
	d, err := scrub.Open(b.Bytes(), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	main := d.Pkg.MainPart()
	var ids []string
	for rel := range d.Rels(main).All() {
		ids = append(ids, rel.ID)
	}
	d.Root(main)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	// Every other one first, so that the rest are looked up among the removed.
	for i := range 2 {
		for _, id := range ids[i:] {
			d.DropRel(main, id)
		}
	}
	runtime.ReadMemStats(&after)
	// Reading the part for each would allocate gigabytes.
	if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
		t.Errorf("%d bytes allocated to drop %d relationships", used, n)
	}
	if d.Rels(main).Len() != 0 || len(slices.Collect(d.Rels(main).All())) != 0 {
		t.Error("relationships left")
	}
	if len(scrub.Find(d.Root(main), scrub.NSW, "hyperlink")) != 0 {
		t.Error("elements left")
	}
}
