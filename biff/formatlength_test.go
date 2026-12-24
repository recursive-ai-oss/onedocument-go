package biff_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// withCode is a workbook as another program might have written it, with a
// number format code of n characters on A1.
func withCode(t *testing.T, n int) *spreadsheet.Workbook {
	t.Helper()
	w := spreadsheet.New()
	c := w.SheetAt(0).Cell("A1")
	c.SetNumber(1)
	style := c.Style()
	style.NumberFormat = "0.000000"
	if err := c.SetStyle(style); err != nil {
		t.Fatal(err)
	}
	var in, out bytes.Buffer
	if _, err := w.WriteTo(&in); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(in.Bytes()), int64(in.Len()))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(&out)
	for _, f := range r.File {
		from, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(from)
		data = bytes.ReplaceAll(data, []byte(`"0.000000"`), []byte(`"0&quot;`+strings.Repeat("a", n-3)+`&quot;"`))
		to, _ := z.Create(f.Name)
		to.Write(data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = spreadsheet.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func reports(loss *diag.LossReport, code string) bool {
	for _, l := range loss.Losses() {
		if l.Code == code {
			return true
		}
	}
	return false
}

// A number format code too long for the form written is left out and reported,
// never written and never cut short.
func TestLongNumberFormatIsReported(t *testing.T) {
	numberFormat := func(w *spreadsheet.Workbook) string { return w.SheetAt(0).Cell("A1").Style().NumberFormat }
	for name, c := range map[string]struct {
		length int
		to     func(*spreadsheet.Workbook) (*spreadsheet.Workbook, *diag.LossReport, error)
		loss   string
	}{
		"too long to write xls": {300, throughXLS, "xls.number-format"},
		// The binary forms hold one character more than SpreadsheetML.
		"too long to read from xls":  {255, throughXLS, "xls.number-format"},
		"too long to write xlsb":     {300, throughXLSB, "xlsb.number-format"},
		"too long to read from xlsb": {255, throughXLSB, "xlsb.number-format"},
		"too long to read from ods":  {300, throughODS, "ods.number-format"},
	} {
		t.Run(name, func(t *testing.T) {
			w := withCode(t, c.length)
			if len(numberFormat(w)) != c.length {
				t.Fatalf("the source holds %q", numberFormat(w))
			}
			back, loss, err := c.to(w)
			if err != nil {
				t.Fatal(err)
			}
			if got := numberFormat(back); got != "" && got != "General" || !reports(loss, c.loss) {
				t.Errorf("format %q, losses %v", got, loss.Losses())
			}
		})
	}
}

// through writes a workbook in another form and reads it back, with the losses
// of both.
func through(w *spreadsheet.Workbook,
	write func(io.Writer, *spreadsheet.Workbook) (*diag.LossReport, error),
	read func([]byte) (*spreadsheet.Workbook, *diag.LossReport, error),
) (*spreadsheet.Workbook, *diag.LossReport, error) {
	var file bytes.Buffer
	loss, err := write(&file, w)
	if err != nil {
		return nil, nil, err
	}
	back, more, err := read(file.Bytes())
	if err != nil {
		return nil, nil, err
	}
	for _, l := range more.Losses() {
		loss.Add(l.Code, l.Kind, diag.Location{}, l.Message)
	}
	return back, loss, nil
}

func throughXLS(w *spreadsheet.Workbook) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return through(w,
		func(to io.Writer, w *spreadsheet.Workbook) (*diag.LossReport, error) { return biff.Write(to, w) },
		func(b []byte) (*spreadsheet.Workbook, *diag.LossReport, error) { return biff.ReadBytes(b) })
}

func throughXLSB(w *spreadsheet.Workbook) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return through(w,
		func(to io.Writer, w *spreadsheet.Workbook) (*diag.LossReport, error) { return xlsb.Write(to, w) },
		func(b []byte) (*spreadsheet.Workbook, *diag.LossReport, error) { return xlsb.ReadBytes(b) })
}

func throughODS(w *spreadsheet.Workbook) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return through(w,
		func(to io.Writer, w *spreadsheet.Workbook) (*diag.LossReport, error) { return ods.Write(to, w) },
		func(b []byte) (*spreadsheet.Workbook, *diag.LossReport, error) { return ods.ReadBytes(b) })
}
