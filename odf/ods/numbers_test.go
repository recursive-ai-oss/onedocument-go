package ods_test

import (
	"bytes"
	"regexp"
	"testing"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Format codes whose digits come in several runs are written as the one number
// a data style may hold, and read back as they were.
func TestNumberFormats(t *testing.T) {
	// The empty string marks a code that a data style cannot say in full.
	codes := map[string]string{
		"# ?/?":                "# ?/?",
		"# ??/??":              "# ??/??",
		"?/8":                  "?/8",
		"# ?/16":               "# ?/16",
		"# ??/100":             "# ??/100",
		"000-0000":             "000-0000",
		"000-00-0000":          "000-00-0000",
		"(###) ###-####":       "(#) ###-####", // the same display
		"0.00 0 0":             "",
		"0.0 0":                "",
		"0*-*+0":               "",
		"General General":      "",
		`0" x "?/? "of" 0 0/0`: "",
	}
	// Two numbers in one style, or two texts in a row, are not valid.
	twice := regexp.MustCompile(`</number:text><number:text>|<number:(number|fraction|scientific-number)[ />][^\x00]*<number:(number|fraction|scientific-number)[ />]`)
	style := regexp.MustCompile(`(?s)<number:[a-z]+-style .*?</number:[a-z]+-style>`)
	for code, want := range codes {
		wb := spreadsheet.New()
		c := wb.SheetAt(0).Cell("A1")
		c.SetNumber(5.25)
		s := c.Style()
		s.NumberFormat = code
		if err := c.SetStyle(s); err != nil {
			t.Fatal(err)
		}
		var file bytes.Buffer
		if _, err := ods.Write(&file, wb, ods.WithFormat(format.FODS)); err != nil {
			t.Fatal(err)
		}
		for _, x := range style.FindAllString(file.String(), -1) {
			if twice.MatchString(x) {
				t.Errorf("%s: %s", code, x)
			}
		}
		back, _, err := ods.ReadBytes(file.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if got := back.SheetAt(0).Cell("A1").Style().NumberFormat; want != "" && got != want {
			t.Errorf("%s: read back %s", code, got)
		}
	}
}
