package spreadsheet_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func newSheet(t *testing.T) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	w := spreadsheet.New()
	s, err := w.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	return w, s
}

func TestPrintSettingsRoundTrip(t *testing.T) {
	w, s := newSheet(t)
	want := spreadsheet.PageSetup{OverThenDown: true, BlackAndWhite: true, Draft: true, Errors: "dash", Comments: "atEnd",
		UseFirstPageNumber: true, FirstPageNumber: 0, DifferentFirst: true, DifferentOddEven: true,
		Header: "&Codd", Footer: "f", FirstHeader: "first & <last>", FirstFooter: "ff", EvenHeader: "eh", EvenFooter: "ef",
		NoScaleWithDocument: true, NoAlignWithMargins: true, FitToWidth: 1, FitToHeight: 1}
	if err := s.SetPageSetup(want); err != nil {
		t.Fatal(err)
	}
	s2 := reopen(t, w).Sheet("S")
	got := s2.PageSetup()
	got.Margins = nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	// The zero value takes everything back to the defaults.
	if err := s2.SetPageSetup(spreadsheet.PageSetup{}); err != nil {
		t.Fatal(err)
	}
	got = s2.PageSetup()
	got.Margins = nil
	if !reflect.DeepEqual(got, spreadsheet.PageSetup{FitToWidth: 1, FitToHeight: 1}) {
		t.Errorf("after clearing: %+v", got)
	}
	if err := s2.SetPageSetup(spreadsheet.PageSetup{Errors: "x"}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("bad errors setting: %v", err)
	}
}

func TestProtectionReading(t *testing.T) {
	w, s := newSheet(t)
	g, _ := spreadsheet.ParseRange("A1:B2")
	if err := s.AddProtectedRange("one", []spreadsheet.Range{g}, "pw"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddProtectedRange("two", []spreadsheet.Range{g}, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.SetFileSharing(true, "Ann", "secret"); err != nil {
		t.Fatal(err)
	}
	w = reopen(t, w)
	s = w.Sheet("S")
	want := []spreadsheet.ProtectedRange{{"one", []spreadsheet.Range{g}, true}, {"two", []spreadsheet.Range{g}, false}}
	if got := s.ProtectedRanges(); !reflect.DeepEqual(got, want) {
		t.Errorf("ranges: %+v", got)
	}
	for _, c := range []struct {
		err  error
		want error
	}{
		{s.CheckRangePassword("one", "pw"), nil},
		{s.CheckRangePassword("one", "no"), diag.ErrPassword},
		{s.CheckRangePassword("two", "any"), nil},
		{s.CheckRangePassword("three", ""), diag.ErrInvalid},
		{w.CheckFileSharingPassword("secret"), nil},
		{w.CheckFileSharingPassword("Secret"), diag.ErrPassword},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("got %v, want %v", c.err, c.want)
		}
	}
	if got, ok := w.FileSharing(); !ok || got != (spreadsheet.FileSharing{true, "Ann", true}) {
		t.Errorf("file sharing: %+v %v", got, ok)
	}
	w.RemoveFileSharing()
	if !s.RemoveProtectedRange("one") || !s.RemoveProtectedRange("two") || s.RemoveProtectedRange("two") {
		t.Error("removing ranges")
	}
	w = reopen(t, w)
	s = w.Sheet("S")
	if _, ok := w.FileSharing(); ok || len(s.ProtectedRanges()) != 0 {
		t.Error("not removed")
	}
}

// The verifiers of a file another program wrote: legacy 16-bit hashes of
// "password" (ECMA-376 Part 4, 14.7.1).
func TestRevisionsAndReservationPasswords(t *testing.T) {
	w, _ := newSheet(t)
	x := entries(t, save(t, w))["xl/workbook.xml"]
	i := strings.Index(x, "<sheets")
	if j := strings.Index(x, "<bookViews"); j >= 0 {
		i = j
	}
	pkg, err := opc.OpenBytes(save(t, w))
	must(t, err)
	pkg.Part("/xl/workbook.xml").SetData([]byte(x[:i] +
		`<fileSharing reservationPassword="83AF"/><workbookProtection lockRevision="1" revisionsPassword="83AF"/>` + x[i:]))
	var b bytes.Buffer
	_, err = pkg.WriteTo(&b)
	must(t, err)
	w, err = spreadsheet.OpenBytes(b.Bytes())
	must(t, err)
	for i := range 2 {
		p, _ := w.Protection()
		if !p.LockRevision || !p.HasRevisionsPassword {
			t.Fatalf("%d: %+v", i, p)
		}
		if err := w.CheckRevisionsPassword("password"); err != nil {
			t.Error(err)
		}
		if err := w.CheckRevisionsPassword("x"); !errors.Is(err, diag.ErrPassword) {
			t.Error(err)
		}
		// Locking the structure leaves the revisions password alone.
		if err := w.Protect("other", spreadsheet.WorkbookProtection{LockStructure: true, LockRevision: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.CheckFileSharingPassword("password"); err != nil {
		t.Error(err)
	}
	if err := w.CheckFileSharingPassword("x"); !errors.Is(err, diag.ErrPassword) {
		t.Error(err)
	}
}

func TestDataTableFormula(t *testing.T) {
	w, s := newSheet(t)
	s.Cell("A1").SetNumber(2)
	s.Cell("B1").SetNumber(3)
	// B4 = A1*B1, tried with A1 along the row and B1 down the column.
	s.Cell("B4").SetFormula("A1*B1")
	s.Cell("C4").SetNumber(5)
	s.Cell("D4").SetNumber(7)
	s.Cell("B5").SetNumber(10)
	if _, err := w.Recalculate(); err != nil {
		t.Fatal(err)
	}
	g, _ := spreadsheet.ParseRange("C5:D5")
	a1, _ := spreadsheet.ParseRef("A1")
	b1, _ := spreadsheet.ParseRef("B1")
	if err := s.Cell("C5").SetDataTableFormula(g, a1, b1); err != nil {
		t.Fatal(err)
	}
	did, err := w.Recalculate()
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Cell("D5").Number(); v != 70 || did.DataTableCells != 2 {
		t.Errorf("D5 = %v, %d cells", v, did.DataTableCells)
	}
	s2 := reopen(t, w).Sheet("S")
	f, ok := s2.Cell("C5").Formula()
	if !ok || f.Kind != spreadsheet.DataTableFormula || f.Range != g || f.RowInput != a1 || f.ColumnInput != b1 {
		t.Errorf("%+v", f)
	}
	if err := s.Cell("A1").SetDataTableFormula(g, a1, b1); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestRecalculationCounts(t *testing.T) {
	w, s := newSheet(t)
	s.Cell("A2").SetNumber(1)
	s.Cell("C1").SetFormula("C2+1")
	s.Cell("C2").SetFormula("C1/2")
	g, _ := spreadsheet.ParseRange("A1:A1")
	if err := s.Cell("A1").SetSpillFormula(g, "SEQUENCE(3)"); err != nil {
		t.Fatal(err)
	}
	c := w.Calculation()
	c.Iterative, c.IterateCount, c.MaxChange = true, 4, 0
	if err := w.SetCalculation(c); err != nil {
		t.Fatal(err)
	}
	did, err := w.Recalculate()
	if err != nil {
		t.Fatal(err)
	}
	if did.SpillErrors != 1 || did.IteratedCells != 2 || did.IterationRounds != 4 {
		t.Errorf("%+v", did)
	}
}

func TestFormattedText(t *testing.T) {
	_, s := newSheet(t)
	c := s.Cell("A1")
	c.SetNumber(1234567.891)
	if got, _ := c.FormattedText(numfmt.Options{GeneralWidth: 6}); got != "1E+06" {
		t.Errorf("narrow: %q", got)
	}
	got, res := c.FormattedText(numfmt.Options{MaxWidth: 2})
	if got != "##" || res.Status != numfmt.TooWide {
		t.Errorf("too wide: %q %v", got, res.Status)
	}
}

func TestCompressionLevel(t *testing.T) {
	size := func(opts ...spreadsheet.StreamWriterOption) int {
		var b bytes.Buffer
		sw := spreadsheet.NewStreamWriter(&b, opts...)
		sh, err := sw.NewSheet("S", spreadsheet.SheetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2000 {
			if err := sh.WriteRow(i, i*7); err != nil {
				t.Fatal(err)
			}
		}
		if err := sw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := spreadsheet.OpenBytes(b.Bytes()); err != nil {
			t.Fatal(err)
		}
		return b.Len()
	}
	stored, usual := size(spreadsheet.WithCompressionLevel(0)), size()
	if stored < 3*usual {
		t.Errorf("stored %d, default %d", stored, usual)
	}
	// The default is the documented level.
	if four := size(spreadsheet.WithCompressionLevel(4)); four != usual {
		t.Errorf("level 4 %d, default %d", four, usual)
	}
}
