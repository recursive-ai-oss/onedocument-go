package diag_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func TestLimitCodes(t *testing.T) {
	for limit, code := range map[string]string{
		"MaxXMLDepth": "limit.max-xml-depth", "MaxXMLNameLength": "limit.max-xml-name-length",
		"MaxPartSize": "limit.max-part-size", "MaxParts": "limit.max-parts",
	} {
		e := &diag.LimitError{Limit: limit}
		if got := e.Defect().Code; got != code {
			t.Errorf("%s: %s", limit, got)
		}
	}
}

func TestLogKeepsAtMostItsMaximum(t *testing.T) {
	log := diag.NewLog(2)
	for range 5 {
		log.Add(diag.Defect{Code: "a"})
	}
	if len(log.Defects()) != 2 || log.Omitted() != 3 {
		t.Errorf("%d kept, %d omitted", len(log.Defects()), log.Omitted())
	}
}

func ExampleError() {
	err := error(diag.NewError(diag.ErrFormat, "xml.syntax", diag.At("/word/document.xml", 12), "a tag is not closed"))
	var e *diag.Error
	fmt.Println(errors.Is(err, diag.ErrFormat), errors.As(err, &e), e.Defect.Code)
	fmt.Println(err)
	// Output:
	// true true xml.syntax
	// onedocument: xml.syntax: a tag is not closed (/word/document.xml at byte 12)
}

func ExampleLimits() {
	// Unset fields take their defaults.
	l := diag.Limits{MaxXMLDepth: 64}.WithDefaults()
	fmt.Println(l.MaxXMLDepth, l.MaxParts)
	// Output: 64 50000
}

func ExampleLog() {
	log := diag.NewLog(0)
	log.Add(diag.Defect{Code: "packaging.invalid-part-name", Severity: diag.Dropped, Message: "the entry is not a part"})
	for _, d := range log.Defects() {
		fmt.Println(d.Severity, d)
	}
	// Output: dropped packaging.invalid-part-name: the entry is not a part
}
