package diag_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func ExampleLossReport() {
	var report diag.LossReport
	report.Add("txt.picture", diag.Omitted, diag.Location{Part: "/word/document.xml"}, "pictures are not text")
	report.Add("txt.picture", diag.Omitted, diag.Location{}, "pictures are not text")
	for _, l := range report.Losses() {
		fmt.Println(l.Code, l.Kind, l.Count, len(l.Locations))
	}
	// Output: txt.picture omitted 2 1
}

func TestLossReport(t *testing.T) {
	var a, b diag.LossReport
	var none *diag.LossReport
	none.Add("x.y", diag.Omitted, diag.Location{}, "discarded")
	if !none.Lossless() || !a.Lossless() {
		t.Fatal("empty reports must be lossless")
	}
	for i := range 20 {
		a.Add("x.y", diag.Approximated, diag.At("/p", int64(i)), "first")
		b.Add("x.y", diag.Approximated, diag.At("/q", int64(i)), "second")
	}
	b.Add("x.y", diag.Omitted, diag.Location{}, "another kind")
	a.Merge(&b)
	a.Merge(none)
	got := a.Losses()
	if len(got) != 2 || got[0].Count != 40 || got[0].Message != "first" ||
		len(got[0].Locations) != diag.MaxLossLocations || got[1].Count != 1 {
		t.Fatalf("losses = %+v", got)
	}
}
