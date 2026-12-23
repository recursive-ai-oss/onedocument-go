package calc_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/calc"
)

// The files of testdata/excel hold formulas and what desktop Excel answered;
// see its README.

type recorded struct {
	file, id, entry, formula string
	a1, r1c1                 string // the formula as Excel read it back
	answer                   string
	origin                   calc.Cell
}

func readTSV(t testing.TB, path string) [][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for line := range strings.Lines(string(data)) {
		rows = append(rows, strings.Split(strings.TrimRight(line, "\r\n"), "\t"))
	}
	return rows
}

func recordedFiles(t testing.TB) map[string][]recorded {
	t.Helper()
	paths, err := filepath.Glob("testdata/excel/*.tsv")
	if err != nil || len(paths) == 0 {
		t.Fatal("no recorded answers", err)
	}
	files := map[string][]recorded{}
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".tsv")
		if name == "function-prefixes" {
			continue
		}
		for i, row := range readTSV(t, p) {
			// The formulas of a workbook were entered 60 rows apart in
			// column B.
			files[name] = append(files[name], recorded{
				file: name, id: row[0], entry: row[1], formula: row[2], a1: row[3], r1c1: row[4], answer: row[5],
				origin: calc.Cell{Row: 60*i + 1, Column: 2},
			})
		}
	}
	return files
}

func (r recorded) parse() (*calc.Formula, error) {
	if r.entry == "r1c1" {
		return calc.Parse(r.formula, calc.R1C1(r.origin))
	}
	return calc.Parse(r.formula)
}

func (r recorded) key() string { return r.file + " " + r.id }

// checkList compares what a test found with the list kept in testdata, which
// gives a reason for every entry in the comment above it.
func checkList(t *testing.T, name string, got []string, detail map[string]string) {
	t.Helper()
	var want []string
	data, err := os.ReadFile("testdata/" + name)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			want = append(want, line)
		}
	}
	for _, k := range got {
		if !slices.Contains(want, k) {
			t.Errorf("new: %s: %s", k, detail[k])
		}
	}
	for _, k := range want {
		if !slices.Contains(got, k) {
			t.Errorf("listed in testdata/%s but now agrees: %s", name, k)
		}
	}
	if os.Getenv("CALC_LIST") != "" {
		var b strings.Builder
		for _, k := range got {
			b.WriteString(k + "\t" + detail[k] + "\n")
		}
		if err := os.WriteFile(name+".found", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecordedFormulasRoundTrip(t *testing.T) {
	total, parsed := 0, 0
	var failed []string
	detail := map[string]string{}
	for _, rows := range recordedFiles(t) {
		for _, r := range rows {
			total++
			f, err := r.parse()
			if err != nil {
				failed = append(failed, r.key())
				detail[r.key()] = r.formula + ": " + err.Error()
				continue
			}
			parsed++
			roundTrip(t, f)
		}
	}
	slices.Sort(failed)
	t.Logf("%d formulas, %d parsed and round-tripped, %d not formulas", total, parsed, len(failed))
	checkList(t, "not-formulas.txt", failed, detail)
}

// TestRecordedText compares how formulas print with how Excel read them back.
func TestRecordedText(t *testing.T) {
	a1Total, r1c1Total := 0, 0
	var differ []string
	detail := map[string]string{}
	for _, rows := range recordedFiles(t) {
		for _, r := range rows {
			f, err := r.parse()
			if err != nil || r.a1 == "" {
				continue
			}
			a1Total++
			r1c1Total++
			a1 := "=" + f.Format()
			r1 := "=" + f.Format(calc.R1C1(r.origin))
			if a1 != r.a1 || r1 != r.r1c1 {
				differ = append(differ, r.key())
				detail[r.key()] = a1 + " (Excel " + r.a1 + "), " + r1 + " (Excel " + r.r1c1 + ")"
			}
		}
	}
	slices.Sort(differ)
	t.Logf("%d formulas compared with Excel's A1 and R1C1 text, %d differ", a1Total, len(differ))
	checkList(t, "text-differences.txt", differ, detail)
}

// excelError maps the numbers in the answers (0x800A0000 plus the cell error
// number) to error values.
var excelError = map[string]calc.ErrorCode{
	"-2146826288": calc.ErrorNull,
	"-2146826281": calc.ErrorDiv0,
	"-2146826273": calc.ErrorValueError,
	"-2146826265": calc.ErrorRef,
	"-2146826259": calc.ErrorName,
	"-2146826252": calc.ErrorNum,
	"-2146826246": calc.ErrorNA,
	"-2146826245": calc.ErrorGettingData,
	"-2146826243": calc.ErrorSpill,
	"-2146826242": calc.ErrorConnect,
	"-2146826241": calc.ErrorBlocked,
	"-2146826240": calc.ErrorUnknown,
	"-2146826239": calc.ErrorField,
	"-2146826238": calc.ErrorCalc,
}

// parseAnswer reads "n:1", or "2x1|n:1\x1fn:2" for a block.
func parseAnswer(t testing.TB, answer string) (rows, cols int, values []calc.Value) {
	rows, cols = 1, 1
	if size, rest, ok := strings.Cut(answer, "|"); ok {
		if r, c, ok := strings.Cut(size, "x"); ok {
			if n, err := strconv.Atoi(r); err == nil {
				if m, err := strconv.Atoi(c); err == nil {
					rows, cols, answer = n, m, rest
				}
			}
		}
	}
	parts := []string{answer}
	if rows*cols > 1 {
		parts = strings.Split(answer, "\x1f")
	}
	for _, p := range parts {
		kind, text, _ := strings.Cut(p, ":")
		var v calc.Value
		switch kind {
		case "n":
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				t.Fatal(err)
			}
			v = calc.NumberValue(f)
		case "s":
			// The files write a line break as \n.
			v = calc.TextValue(strings.ReplaceAll(text, `\n`, "\n"))
		case "b":
			v = calc.BoolValue(text == "True")
		case "e":
			code, ok := excelError[text]
			if !ok {
				t.Fatal("unknown error number", text)
			}
			v = calc.ErrorValue(code)
		default:
			t.Fatalf("answer %q", answer)
		}
		values = append(values, v)
	}
	if len(values) != rows*cols {
		t.Fatalf("answer %q has %d values for %dx%d", answer, len(values), rows, cols)
	}
	return rows, cols, values
}

// sameValue compares numbers at 15 significant digits, everything else
// exactly.
func sameValue(got, want calc.Value) bool {
	if got.Kind() != want.Kind() {
		return false
	}
	switch got.Kind() {
	case calc.KindNumber:
		a, b := got.Num(), want.Num()
		return a == b || strconv.FormatFloat(a, 'e', 14, 64) == strconv.FormatFloat(b, 'e', 14, 64) ||
			math.Abs(a-b) < math.Abs(b)*5e-15
	case calc.KindText:
		return got.Str() == want.Str()
	case calc.KindBool:
		return got.Bool() == want.Bool()
	}
	return got.Err() == want.Err()
}

// usesOnlyWhatExists reports whether a formula needs no function that this
// package lacks: every name it calls or passes on is bound by the formula,
// registered, or meant not to exist.
func usesOnlyWhatExists(f *calc.Formula, functions *calc.Registry) bool {
	ok := true
	for _, p := range f.Precedents() {
		if name, isName := p.(*calc.NameNode); isName && !strings.HasPrefix(strings.ToUpper(name.Name), "NOSUCH") {
			ok = false
		}
	}
	calc.Walk(f.Root, func(n calc.Node) bool {
		if c, isCall := n.(*calc.CallNode); isCall && calc.StoragePrefix(c.Name) != "" {
			if _, have := functions.Lookup(c.Name); !have {
				ok = false
			}
		}
		return ok
	})
	return ok
}

// sheets gives a grid the sheets the recording workbooks had.
type sheets struct{ *grid }

func (sheets) Sheets() []string { return []string{"Sheet1", "Sheet2", "Sheet3", "My Sheet"} }

func TestRecordedAnswers(t *testing.T) {
	// The day the answers were recorded matters only to dates written
	// without a year.
	clock := calc.WithClock(func() time.Time { return time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC) })
	functions := calc.NewRegistry()
	files := recordedFiles(t)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	total, ran, agree := 0, 0, 0
	var misses []string
	detail := map[string]string{}
	for _, name := range names {
		rows := files[name]
		// Formulas refer to what other cells of their workbook show.
		sheet := &grid{}
		if name == "database" {
			for _, c := range readTSV(t, "testdata/excel/database.cells") {
				at := cellAt(c[0])
				v := calc.Value{}
				if len(c) > 1 && c[1] != "" {
					if n, err := strconv.ParseFloat(c[1], 64); err == nil {
						v = calc.NumberValue(n)
					} else if c[1] == "=TRUE" {
						v = calc.BoolValue(true)
					} else {
						v = calc.TextValue(c[1])
					}
				}
				sheet.set("", at.Row, at.Column, v)
			}
		}
		workbook := rows[0].a1 != ""
		if workbook {
			for _, r := range rows {
				if r.answer == "rejected" || r.answer == "" {
					continue
				}
				h, w, values := parseAnswer(t, r.answer)
				for i, v := range values {
					if h*w <= 1000 {
						sheet.set("", r.origin.Row+i/w, r.origin.Column+i%w, v)
					}
				}
			}
		}
		e := calc.NewEvaluator(sheets{sheet}, clock, calc.WithFunctions(functions))
		for _, r := range rows {
			total++
			f, err := r.parse()
			if err != nil || r.answer == "rejected" || r.answer == "" || !usesOnlyWhatExists(f, functions) {
				continue
			}
			ran++
			at := r.origin
			if !workbook {
				at = calc.Cell{Row: 1, Column: 2}
			}
			got, err := e.Eval(context.Background(), f, at)
			h, w, want := parseAnswer(t, r.answer)
			gh, gw, values := 1, 1, []calc.Value{got}
			if a := got.Array(); a != nil {
				gh, gw, values = a.Rows(), a.Columns(), values[:0]
				for i := range gh {
					for j := range gw {
						values = append(values, a.At(i, j))
					}
				}
			}
			if err == nil && gh == h && gw == w && slices.EqualFunc(values, want, sameValue) {
				agree++
				continue
			}
			misses = append(misses, r.key())
			excel := calc.ArrayValue(calc.ArrayOf(w, want...))
			detail[r.key()] = r.formula + " = " + clip(got.String()) + ", Excel " + clip(excel.String())
			if err != nil {
				detail[r.key()] += " (" + err.Error() + ")"
			}
		}
	}
	t.Logf("%d recorded formulas, %d use only what this package has, %d agree, %d differ", total, ran, agree, len(misses))
	checkList(t, "differences.txt", misses, detail)
}

func clip(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

func TestStoragePrefixes(t *testing.T) {
	// Functions the recorded list lacks: Excel saves them so, and [MS-XLSX]
	// 2.2.2 lists most of them.
	for _, name := range strings.Fields("BETA.INV FORMULATEXT HYPGEOM.DIST ISFORMULA MAXIFS MINIFS RANK.AVG RANK.EQ") {
		if got := calc.StoragePrefix(name); got != "_xlfn." {
			t.Errorf("StoragePrefix(%s) = %q, want _xlfn.", name, got)
		}
	}
	for _, row := range readTSV(t, "testdata/excel/function-prefixes.tsv") {
		want := ""
		if len(row) > 1 {
			want = row[1]
		}
		switch row[0] {
		case "COPILOT", "LONGTEXT", "PYTHON_STR", "PYTHON_TYPE", "PYTHON_TYPENAME", "QUERYSTRING":
			// The recording build did not know these; [MS-XLSX] 2.2.2 does.
			want = "_xlfn."
		}
		if got := calc.StoragePrefix(row[0]); got != want {
			t.Errorf("StoragePrefix(%s) = %q, want %q", row[0], got, want)
		}
	}
}
