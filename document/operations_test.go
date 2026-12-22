package document_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/textops"
)

func opsDoc(t *testing.T, lines ...string) *document.Document {
	t.Helper()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range lines {
		if _, err := body.AddParagraph(s); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func ExampleDocument_Replace() {
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("pay 12 EUR")
	report, _ := d.Replace(textops.Query{Find: `(\d+) EUR`, Regexp: true}, "€$1")
	text, _ := d.ExtractText()
	fmt.Println(len(report.Items), strings.TrimSpace(text))
	// Output: 1 pay €12
}

func ExampleDocument_Append() {
	a := document.New()
	body, _ := a.Body()
	body.AddParagraph("first")
	b := document.New()
	body, _ = b.Body()
	body.AddParagraph("second")
	a.Append(b, document.MergeOptions{})
	text, _ := a.ExtractText()
	fmt.Println(strings.Fields(text))
	// Output: [first second]
}

func TestReplaceAcrossRuns(t *testing.T) {
	d := opsDoc(t, "Hel")
	body, _ := d.Body()
	for p := range body.Paragraphs() {
		if p.Text() == "Hel" {
			if _, err := p.AddRun("lo world"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := d.Replace(textops.Query{Find: "llo w"}, "XY"); err != nil {
		t.Fatal(err)
	}
	if text, _ := d.ExtractText(); strings.TrimSpace(text) != "HeXYorld" {
		t.Errorf("got %q", text)
	}
}

func TestMergeLeavesSource(t *testing.T) {
	a, b := opsDoc(t, "a"), opsDoc(t, "b")
	var before, after bytes.Buffer
	b.WriteTo(&before)
	if _, err := a.Insert(b, 0, document.MergeOptions{}); err != nil {
		t.Fatal(err)
	}
	b.WriteTo(&after)
	if !bytes.Equal(before.Bytes(), after.Bytes()) {
		t.Error("the source changed")
	}
	if text, _ := a.ExtractText(); strings.Join(strings.Fields(text), " ") != "b a" {
		t.Errorf("got %q", text)
	}
}
