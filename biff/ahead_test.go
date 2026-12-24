package biff_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The reader hands the cells it writes into each sheet part to the workbook,
// which then does not parse them again. They must be what parsing gives.
// XLS_CORPUS names more folders of workbooks to compare.
func TestCellsAsParsed(t *testing.T) {
	inputs := map[string][]byte{
		"mixed":   written(t, mixed(t)),
		"tabled":  written(t, tabled(t)),
		"written": written(t, awkward(t)),
		"records": biff.Records(t),
	}
	for _, dir := range append([]string{"testdata"}, filepath.SplitList(os.Getenv("XLS_CORPUS"))...) {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, err := os.ReadFile(path); err == nil && (strings.HasSuffix(path, ".xls") || bytes.HasPrefix(b, []byte{0xD0, 0xCF, 0x11, 0xE0})) {
					inputs[path] = b
				}
			}
			return nil
		})
	}
	limits := []diag.Limits{{}, {MaxFormulaLength: 8}, {MaxXMLAttributes: 12}, {MaxCells: 20}}
	compared := 0
	for name, in := range inputs {
		for i, lim := range limits {
			ahead, err := seen(in, lim, false)
			parsed, perr := seen(in, lim, true)
			if fmt.Sprint(err) != fmt.Sprint(perr) {
				t.Errorf("%s, limits %d: error %v, parsed %v", name, i, err, perr)
			} else if ahead != parsed {
				at := 0
				for at < len(ahead) && at < len(parsed) && ahead[at] == parsed[at] {
					at++
				}
				t.Errorf("%s, limits %d: differs from the parsed sheet at %d:\n%q\n%q", name, i, at,
					ahead[max(at-100, 0):min(at+100, len(ahead))], parsed[max(at-100, 0):min(at+100, len(parsed))])
			} else if err == nil {
				compared++
			}
		}
	}
	t.Logf("%d inputs, %d reads compared", len(inputs), compared)
}

// seen is all there is to see of a workbook, and the file it is written to
// when every sheet is written from its cells. With parse, the cells are
// read from the sheet parts, as if the reader had given none.
func seen(in []byte, lim diag.Limits, parse bool) (string, error) {
	biff.ParseSheets(parse)
	defer biff.ParseSheets(false)
	wb, _, err := biff.ReadBytes(in, biff.WithLimits(lim), biff.WithPassword(""))
	if err != nil {
		return "", err
	}
	defer wb.Close()
	var out strings.Builder
	for s := range wb.Sheets() {
		if s.Part() == nil || s.Kind() != spreadsheet.Worksheet {
			continue
		}
		fmt.Fprintln(&out, s.Name(), s.Err(), s.NumCells())
		for c := range s.Cells() {
			f, has := c.Formula()
			fmt.Fprintf(&out, "%s %+v %v %+v\n", c.Address(), c.Value(), has, f)
			for _, run := range c.RichText() {
				fmt.Fprintf(&out, " %q", run.Text)
				if run.Font != nil {
					fmt.Fprintf(&out, " %+v", *run.Font)
				}
			}
		}
		s.Touch()
	}
	var file bytes.Buffer
	_, err = wb.WriteFlatTo(&file)
	fmt.Fprintln(&out, err, wb.Defects())
	out.Write(file.Bytes())
	return out.String(), nil
}

// awkward holds what is spelled differently in XML.
func awkward(t testing.TB) *spreadsheet.Workbook {
	wb := spreadsheet.New()
	s := wb.Sheet("Sheet1")
	for i, text := range []string{"", " a ", "a\r\nb\tc", "<&>\"'", "\x01", "_x0041_", "_x005F_x0041_", "a_b", "é\ufffe"} {
		c := s.CellAt(i+1, 1)
		must(t, c.SetString(text))
		f := s.CellAt(i+1, 2)
		must(t, f.SetFormula(`"`+strings.ReplaceAll(text, `"`, `""`)+`"&A1`))
	}
	must(t, s.Cell("C1").SetNumber(math.Copysign(0, -1)))
	must(t, s.Cell("C2").SetBool(true))
	must(t, s.Cell("C3").SetError("#N/A"))
	must(t, s.Cell("C4").SetFormula("1/0"))
	must(t, s.Cell("D1").SetArrayFormula(span(t, "D1:D3"), "A1:A3"))
	_, err := wb.Recalculate()
	must(t, err)
	return wb
}

func must(t testing.TB, err error) {
	if err != nil {
		t.Helper()
		t.Log(err)
	}
}

func span(t testing.TB, ref string) spreadsheet.Range {
	r, err := spreadsheet.ParseRange(ref)
	must(t, err)
	return r
}
