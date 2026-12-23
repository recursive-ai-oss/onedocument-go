package spreadsheet_test

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func wantCells(t *testing.T, s *spreadsheet.Sheet, block string, want ...string) {
	t.Helper()
	g, err := spreadsheet.ParseRange(block)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for row := g.From.Row; row <= g.To.Row; row++ {
		var line []string
		for col := g.From.Column; col <= g.To.Column; col++ {
			line = append(line, s.CellAt(row, col).DisplayText())
		}
		got = append(got, strings.Join(line, "|"))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s\nwant:\n%s", block, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func partData(t testing.TB, wb *spreadsheet.Workbook, name string) string {
	t.Helper()
	p := wb.Package().Part(name)
	if p == nil {
		t.Fatalf("no part %s", name)
	}
	data, err := p.Data()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const (
	cacheName = "/xl/pivotCache/pivotCacheDefinition1.xml"
	tableName = "/xl/pivotTables/pivotTable1.xml"
)

// A formula that asks a pivot table is calculated again after a refresh.
func TestPivotDataRecalculates(t *testing.T) {
	wb, summary := salesBook()
	if _, err := addSales(summary); err != nil {
		t.Fatal(err)
	}
	summary.Cell("E1").SetFormula(`GETPIVOTDATA("Sales",A1,"Region","West")`)
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	wb = reopen(t, wb)
	cell := wb.Sheet("Summary").Cell("E1")
	wb.Sheet("Data").Cell("C4").SetNumber(1000)
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	if v, _ := cell.Number(); v != 350 {
		t.Errorf("before the refresh: %v, want 350", v)
	}
	if _, err := wb.RefreshPivotTables(); err != nil {
		t.Fatal(err)
	}
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	if v, _ := cell.Number(); v != 1050 {
		t.Errorf("after the refresh: %v, want 1050", v)
	}
}

func TestPivotGrowingOverCellsChangesNothing(t *testing.T) {
	wb, summary := salesBook()
	table, err := addSales(summary)
	if err != nil {
		t.Fatal(err)
	}
	summary.Cell("B5").SetString("notes")
	wb.Sheet("Data").Cell("A5").SetString("North") // one more row than before
	before := save(t, wb)
	_, err = table.Refresh()
	var overlap *spreadsheet.PivotOverlapError
	if !errors.As(err, &overlap) || !errors.Is(err, diag.ErrInvalid) {
		t.Fatalf("error = %v, want a PivotOverlapError", err)
	}
	if overlap.Range.String() != "A1:B5" || overlap.Sheet != "Summary" {
		t.Errorf("overlap = %s %s", overlap.Sheet, overlap.Range)
	}
	if !bytes.Equal(before, save(t, wb)) {
		t.Error("the failed refresh changed the workbook")
	}
	// The anchor of a new table must be free too.
	summary.Cell("H1").SetString("taken")
	_, err = summary.AddPivotTable(spreadsheet.Ref{Row: 1, Column: 8}, spreadsheet.PivotOptions{
		Source:      spreadsheet.PivotSource{Sheet: "Data", Range: "A1:C5"},
		PivotLayout: spreadsheet.PivotLayout{Data: []spreadsheet.PivotData{{Field: "Sales"}}},
	})
	if !errors.As(err, &overlap) || summary.Cell("H1").Text() != "taken" {
		t.Errorf("adding over a filled anchor: %v", err)
	}
	before = save(t, wb)
	// Adding a table over filled cells is refused in the same way.
	_, err = addSales(wb.Sheet("Data"))
	if !errors.As(err, &overlap) {
		t.Errorf("adding over the source: %v", err)
	}
	if !bytes.Equal(before, save(t, wb)) {
		t.Error("the refused table changed the workbook")
	}
}

func TestPivotSetLayout(t *testing.T) {
	wb, summary := salesBook()
	table, err := addSales(summary)
	if err != nil {
		t.Fatal(err)
	}
	first := save(t, wb)
	if err := table.SetLayout(table.Layout()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, save(t, wb)) {
		t.Error("setting the layout a table has changed the file")
	}
	// Sales has only numbers, so its cache lists no items until it is put on
	// an axis.
	if strings.Contains(partData(t, wb, cacheName), `<n v="50"/>`) {
		t.Fatal("the numbers are listed already")
	}
	l := spreadsheet.PivotLayout{
		Rows: []spreadsheet.PivotField{{Name: "Sales", Hidden: []string{"50"}}},
		Data: []spreadsheet.PivotData{{Field: "Sales", Function: spreadsheet.PivotCount, ShowAs: spreadsheet.ShowRankDescending, BaseField: "Sales"}},
	}
	if err := table.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	wb = reopen(t, wb)
	summary = wb.Sheet("Summary")
	table = summary.PivotTables()[0]
	wantCells(t, summary, "A1:B5", "Row Labels|Count of Sales", "100|1", "200|1", "300|1", "Grand Total|")
	if !strings.Contains(partData(t, wb, cacheName), `<n v="50"/>`) {
		t.Error("the cache does not list the items of the field on the axis")
	}
	got := table.Layout()
	if len(got.Rows) != 1 || strings.Join(got.Rows[0].Hidden, ",") != "50" || got.Data[0].ShowAs != spreadsheet.ShowRankDescending {
		t.Errorf("layout = %+v", got)
	}
	got.Data[0].ShowAs = spreadsheet.ShowRunningTotal
	got.Data[0].Function = spreadsheet.PivotSum
	got.Data[0].Name = "Running"
	if err := table.SetLayout(got); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A1:B4", "Row Labels|Running", "100|100", "200|300", "300|600")
	if strings.Contains(partData(t, wb, tableName), "pivotShowAs") {
		t.Error("the extension of the old calculation is still there")
	}
}

func TestPivotFieldsAndItems(t *testing.T) {
	wb, summary := salesBook()
	table, err := addSales(summary)
	if err != nil {
		t.Fatal(err)
	}
	if err := table.AddCalculatedItem("Region", spreadsheet.CalculatedField{Name: "Gap", Formula: "West-East"}); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A2:B5", "East|300", "Gap|50", "West|350", "Grand Total|700")
	if err := table.RemoveCalculatedItem("Region", "Gap"); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A2:B5", "East|300", "West|350", "Grand Total|650", "|")
	if strings.Contains(partData(t, wb, cacheName), "calculatedItem") {
		t.Error("the calculated item is still in the cache")
	}
	if err := table.AddCalculatedField(spreadsheet.CalculatedField{Name: "Double", Formula: "Sales*2"}); err != nil {
		t.Fatal(err)
	}
	l := table.Layout()
	l.Data = []spreadsheet.PivotData{{Field: "Double"}}
	if err := table.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A1:B2", "Row Labels|Sum of Double", "East|600")
	if err := table.RemoveCalculatedField("Double"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(table.Fields(), ","); got != "Region,Product,Sales" {
		t.Errorf("fields = %s", got)
	}

	// Numbers grouped into ranges, then not.
	l = table.Layout()
	l.Rows = []spreadsheet.PivotField{{Name: "Sales"}}
	l.Data = []spreadsheet.PivotData{{Field: "Sales", Function: spreadsheet.PivotCount}}
	if err := table.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if err := table.Group(spreadsheet.PivotGroup{Field: "Sales", Start: 0, End: 300, Interval: 150}); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A2:B5", "0-149|2", "150-299|1", "300-449|1", "Grand Total|4")
	wb = reopen(t, wb)
	summary = wb.Sheet("Summary")
	table = summary.PivotTables()[0]
	if err := table.Ungroup("Sales"); err != nil {
		t.Fatal(err)
	}
	wantCells(t, summary, "A2:B3", "50|1", "100|1")

	if err := table.Remove(); err != nil {
		t.Fatal(err)
	}
	wb = reopen(t, wb)
	for p := range wb.Package().Parts() {
		if strings.Contains(p.Name(), "pivot") {
			t.Errorf("part %s is left", p.Name())
		}
	}
	if _, ok := wb.Sheet("Summary").Dimension(); ok {
		t.Error("the cells of the removed table are left")
	}
	if d := wb.Defects(); len(d) > 0 {
		t.Errorf("defects: %v", d)
	}
}

func TestPivotKeepsUnknownMarkup(t *testing.T) {
	wb, summary := salesBook()
	if _, err := addSales(summary); err != nil {
		t.Fatal(err)
	}
	wb = reopen(t, wb)
	const ext = `<extLst><ext uri="{X}"><z:kept xmlns:z="urn:z"/></ext></extLst>`
	edit := func(name, before, after string) {
		data := partData(t, wb, name)
		if !strings.Contains(data, before) {
			t.Fatalf("%s has no %q:\n%s", name, before, data)
		}
		wb.Package().Part(name).SetData([]byte(strings.Replace(data, before, after, 1)))
	}
	edit(cacheName, `<cacheField name="Region"`, `<cacheField caption="The region" name="Region"`)
	edit(cacheName, `</pivotCacheDefinition>`, ext+`</pivotCacheDefinition>`)
	edit(tableName, `</pivotTableDefinition>`, ext+`</pivotTableDefinition>`)
	edit(tableName, `<pivotField `, `<pivotField insertBlankRow="1" `)
	wb = reopen(t, wb)
	wb.Sheet("Data").Cell("A2").SetString("South")
	if _, err := wb.RefreshPivotTables(spreadsheet.RefreshedBy("someone")); err != nil {
		t.Fatal(err)
	}
	cache, table := partData(t, wb, cacheName), partData(t, wb, tableName)
	for _, want := range []string{`caption="The region"`, ext, `refreshedBy="someone"`, `<s v="South"/>`} {
		if !strings.Contains(cache, want) {
			t.Errorf("the cache has no %s:\n%s", want, cache)
		}
	}
	for _, want := range []string{`insertBlankRow="1"`, ext} {
		if !strings.Contains(table, want) {
			t.Errorf("the table has no %s:\n%s", want, table)
		}
	}
}

// Each limit refuses the file that exceeds it.
func TestPivotLimits(t *testing.T) {
	want := func(t *testing.T, name string, err error) {
		t.Helper()
		var limit *diag.LimitError
		if !errors.As(err, &limit) || limit.Limit != name {
			t.Errorf("error = %v, want the %s limit", err, name)
		}
	}
	// crafted refreshes a workbook whose pivot part has been edited.
	crafted := func(t *testing.T, part, before, after string) error {
		wb, summary := salesBook()
		if _, err := addSales(summary); err != nil {
			t.Fatal(err)
		}
		data := partData(t, wb, part)
		if !strings.Contains(data, before) {
			t.Fatalf("%s has no %q:\n%s", part, before, data)
		}
		wb.Package().Part(part).SetData([]byte(strings.Replace(data, before, after, 1)))
		_, err := wb.RefreshPivotTables()
		return err
	}
	t.Run("records", func(t *testing.T) {
		want(t, "PivotRecords", crafted(t, cacheName, `ref="A1:C5"`, `ref="A1:Z1048575"`))
	})
	t.Run("groups", func(t *testing.T) {
		want(t, "PivotGroups", crafted(t, cacheName, `name="Sales" numFmtId="0">`,
			`name="Sales" numFmtId="0"><fieldGroup base="2"><rangePr groupInterval="1e-9"/></fieldGroup>`))
	})
	t.Run("fields on an axis", func(t *testing.T) {
		wb := spreadsheet.New()
		s := wb.SheetAt(0)
		var rows []spreadsheet.PivotField
		for c := 1; c <= 130; c++ {
			name := "F" + strconv.Itoa(c)
			s.CellAt(1, c).SetString(name)
			s.CellAt(2, c).SetNumber(1)
			rows = append(rows, spreadsheet.PivotField{Name: name})
		}
		_, err := s.AddPivotTable(spreadsheet.Ref{Row: 5, Column: 1}, spreadsheet.PivotOptions{
			Source:      spreadsheet.PivotSource{Range: "A1:DZ2"},
			PivotLayout: spreadsheet.PivotLayout{Rows: rows},
		})
		want(t, "PivotFields", err)
	})
	t.Run("cells", func(t *testing.T) {
		wb := spreadsheet.New()
		s := wb.SheetAt(0)
		s.Cell("A1").SetString("A")
		s.Cell("B1").SetString("B")
		for r := 2; r <= 2200; r++ {
			s.CellAt(r, 1).SetNumber(float64(r))
			s.CellAt(r, 2).SetNumber(float64(r))
		}
		summary, _ := wb.AddSheet("Summary")
		_, err := summary.AddPivotTable(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.PivotOptions{
			Source: spreadsheet.PivotSource{Sheet: s.Name(), Range: "A1:B2200"},
			PivotLayout: spreadsheet.PivotLayout{Rows: []spreadsheet.PivotField{{Name: "A"}},
				Columns: []spreadsheet.PivotField{{Name: "B"}}, Data: []spreadsheet.PivotData{{Field: "A"}}},
		})
		want(t, "PivotCells", err)
	})
}

// FuzzPivotParts feeds the three parts of a pivot table to everything that
// reads them.
func FuzzPivotParts(f *testing.F) {
	wb, summary := salesBook()
	if _, err := addSales(summary); err != nil {
		f.Fatal(err)
	}
	base := save(f, wb)
	const recordsName = "/xl/pivotCache/pivotCacheRecords1.xml"
	cache, table, records := partData(f, wb, cacheName), partData(f, wb, tableName), partData(f, wb, recordsName)
	f.Add(cache, table, records)
	f.Add(strings.Replace(cache, `<sharedItems count="2">`, `<fieldGroup base="0"><rangePr groupInterval="1e-9" startNum="0" endNum="1e9"/></fieldGroup><sharedItems count="2">`, 1), table, records)
	f.Add(cache, strings.Replace(table, `<field x="0"/>`, `<field x="-2"/><field x="-2"/><field x="0"/><field x="0"/>`, 1), records)
	f.Add(cache, table, strings.Replace(records, `<x v="0"/>`, `<x v="99"/>`, 1))
	f.Fuzz(func(t *testing.T, cache, table, records string) {
		if len(cache)+len(table)+len(records) > 1<<16 {
			return
		}
		wb, err := spreadsheet.OpenBytes(base, spreadsheet.WithLimits(diag.Limits{}))
		if err != nil {
			t.Fatal(err)
		}
		wb.Package().Part(cacheName).SetData([]byte(cache))
		wb.Package().Part(tableName).SetData([]byte(table))
		wb.Package().Part(recordsName).SetData([]byte(records))
		s := wb.Sheet("Summary")
		for _, p := range s.PivotTables() {
			p.Layout()
			p.Source()
			p.Fields()
		}
		s.Cell("H1").Evaluate(`GETPIVOTDATA("Sales",A1,"Region","East")`)
		for _, p := range s.PivotTables() {
			p.SetLayout(p.Layout())
		}
		wb.RefreshPivotTables()
		save(t, wb)
	})
}
