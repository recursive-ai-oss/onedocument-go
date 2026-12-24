package sheetml_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/xml2003/sheetml"
)

func TestLongNumberFormatIsReported(t *testing.T) {
	code := `0&quot;` + strings.Repeat("a", 300) + `&quot;`
	data := file(`<Style ss:ID="s1"><NumberFormat ss:Format="`+code+`"/></Style>`,
		table(`<Row><Cell ss:StyleID="s1"><Data ss:Type="Number">1</Data></Cell></Row>`))
	w, loss, err := sheetml.ReadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.SheetAt(0).Cell("A1").Style().NumberFormat; got != "" || loss.Lossless() {
		t.Errorf("format %q, losses %v", got, loss.Losses())
	}
}
