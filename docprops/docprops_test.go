package docprops_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/opc"
)

func Example() {
	pkg := opc.New()
	props, err := docprops.FromPackage(pkg)
	if err != nil {
		panic(err)
	}
	_ = props.Set(docprops.Title, "Accounts")
	_ = props.SetTime(docprops.Created, time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC))
	_ = props.SetCustom("Reference", 42)

	var file bytes.Buffer
	if _, err := pkg.WriteTo(&file); err != nil {
		panic(err)
	}
	again, err := opc.OpenBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	read, err := docprops.FromPackage(again)
	if err != nil {
		panic(err)
	}
	title, _ := read.Get(docprops.Title)
	created, _ := read.Time(docprops.Created)
	ref, _ := read.Custom("reference")
	fmt.Println(title, created.Year(), ref)
	// Output: Accounts 2026 42
}

const coreRel = "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"

func withCore(t *testing.T, xml string) (*opc.Package, *opc.Part) {
	t.Helper()
	pkg := opc.New()
	part, err := pkg.Add("/docProps/core.xml", "application/vnd.openxmlformats-package.core-properties+xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	pkg.Relationships().Add(coreRel, part)
	return pkg, part
}

func TestEditKeepsUnknown(t *testing.T) {
	const src = `<c:coreProperties xmlns:c="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" ` +
		`xmlns:d="http://purl.org/dc/elements/1.1/" xmlns:x="urn:x"><!--kept--><x:own a="1"/><d:title>old</d:title></c:coreProperties>`
	pkg, part := withCore(t, src)
	props, err := docprops.FromPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err := props.Set(docprops.Title, "old"); err != nil {
		t.Fatal(err)
	}
	if data, _ := part.Data(); string(data) != src {
		t.Fatalf("an unchanged value rewrote the part: %s", data)
	}
	for f, v := range map[docprops.Field]string{docprops.Title: "new <1>"} {
		if err := props.Set(f, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := props.Set(docprops.Modified, "2026-01-02T03:04:05Z"); err != nil {
		t.Fatal(err)
	}
	data, _ := part.Data()
	for _, want := range []string{`<!--kept--><x:own a="1"/><d:title>new &lt;1&gt;</d:title>`,
		`xsi:type="dcterms:W3CDTF">2026-01-02T03:04:05Z</dcterms:modified>`, `xmlns:dcterms="http://purl.org/dc/terms/"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
	reread, err := docprops.FromPackage(pkg)
	if err != nil || len(reread.Defects()) != 0 {
		t.Fatal(err, reread.Defects())
	}
	if _, ok := reread.Time(docprops.Modified); !ok {
		t.Error("no date read back")
	}
	if err := props.Set(docprops.Title, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := props.Get(docprops.Title); ok {
		t.Error("title not removed")
	}
	if props.Set(docprops.Created, "tomorrow") == nil || props.Set(0, "x") == nil {
		t.Error("bad values accepted")
	}
}

func TestDamagedPartIsNotOverwritten(t *testing.T) {
	pkg, part := withCore(t, "<broken")
	props, err := docprops.FromPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(props.Defects()) != 1 || props.Set(docprops.Title, "x") == nil {
		t.Fatal("damaged part accepted")
	}
	if data, _ := part.Data(); string(data) != "<broken" {
		t.Fatalf("part rewritten: %s", data)
	}
}

func TestCustomTypes(t *testing.T) {
	pkg := opc.New()
	props, _ := docprops.FromPackage(pkg)
	when := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	values := []struct {
		name  string
		value any
		want  any
	}{{"s", "a&b", "a&b"}, {"b", true, true}, {"i", 7, int64(7)}, {"l", int64(1) << 40, int64(1) << 40},
		{"f", 1.5, 1.5}, {"t", when, when}}
	for _, v := range values {
		if err := props.SetCustom(v.name, v.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := props.SetCustom("S", "changed"); err != nil {
		t.Fatal(err)
	}
	for _, v := range values[1:] {
		if got, ok := props.Custom(v.name); !ok || got != v.want {
			t.Errorf("%s = %v", v.name, got)
		}
	}
	var names []string
	for n := range props.CustomNames() {
		names = append(names, n)
	}
	if got := strings.Join(names, ""); got != "sbilft" {
		t.Errorf("names = %s", got)
	}
	data, _ := pkg.Part("/docProps/custom.xml").Data()
	for _, want := range []string{`pid="2" name="s"><vt:lpwstr>changed`, `pid="7" name="t"><vt:filetime>`, `<vt:i8>`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
	if !props.RemoveCustom("B") || props.RemoveCustom("b") {
		t.Error("remove")
	}
	if props.SetCustom("x", struct{}{}) == nil {
		t.Error("unsupported type accepted")
	}
}

func TestElementsByNameAndCustomTypes(t *testing.T) {
	pkg := opc.New()
	props, err := docprops.FromPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err := props.SetElement("PresentationFormat", "Wide"); err != nil {
		t.Fatal(err)
	}
	if v, ok := props.Element("PresentationFormat"); v != "Wide" || !ok {
		t.Errorf("Element = %q, %v", v, ok)
	}
	if props.SetElement("a b", "x") == nil {
		t.Error("a bad name was taken")
	}
	for _, c := range []struct {
		value any
		want  string
	}{{int32(1), "i4"}, {int64(1), "i8"}, {1, "i4"}} {
		if err := props.SetCustom("n", c.value); err != nil {
			t.Fatal(err)
		}
		if got, _ := props.CustomType("n"); got != c.want {
			t.Errorf("%T is stored as %s", c.value, got)
		}
	}
}
