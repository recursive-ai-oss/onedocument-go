package csv_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func read(t *testing.T, data string, opts ...csv.Option) (records [][]string, codes []string) {
	t.Helper()
	r := csv.NewReader(strings.NewReader(data), opts...)
	for r.Next() {
		records = append(records, r.Record())
	}
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	for _, d := range r.Defects() {
		codes = append(codes, d.Code)
	}
	return records, codes
}

func TestRead(t *testing.T) {
	long := strings.Repeat("x", 200_000)
	for name, c := range map[string]struct {
		in    string
		want  [][]string
		codes []string
		opts  []csv.Option
	}{
		"line ends":           {in: "a,b\r\nc,d\ne,f\rg,h", want: [][]string{{"a", "b"}, {"c", "d"}, {"e", "f"}, {"g", "h"}}},
		"trailing":            {in: "a,b\r\nc,", want: [][]string{{"a", "b"}, {"c", ""}}},
		"quotes":              {in: `"a,""b""",5" x` + "\n", want: [][]string{{`a,"b"`, `5" x`}}},
		"stray":               {in: "\"ab\"cd,e\n", want: [][]string{{"abcd", "e"}}, codes: []string{"csv.stray-quote"}},
		"open":                {in: "a,\"b\r\nc", want: [][]string{{"a", "b\r\nc"}}, codes: []string{"csv.quote-unterminated"}},
		"sep line":            {in: "sep=;\r\na;b,c\r\n", want: [][]string{{"a", "b,c"}}},
		"semicolon":           {in: "1,5;2,5\n3;4\n", want: [][]string{{"1,5", "2,5"}, {"3", "4"}}},
		"long field":          {in: "\"" + long + "\"," + long, want: [][]string{{long, long}}},
		"two byte delimiter":  {in: "a§b§é\n", want: [][]string{{"a", "b", "é"}}, opts: []csv.Option{csv.WithDelimiter('§')}},
		"windows-1252":        {in: "\x80,a\n", want: [][]string{{"€", "a"}}, codes: []string{"csv.encoding-assumed"}},
		"half a UTF-16 unit":  {in: "\xff\xfea\x00b", want: [][]string{{"a\uFFFD"}}, codes: []string{"csv.encoding-invalid"}},
		"bad UTF-8 with mark": {in: "\xef\xbb\xbfa\xff,b", want: [][]string{{"a\uFFFD", "b"}}, codes: []string{"csv.encoding-invalid"}},
	} {
		got, codes := read(t, c.in, c.opts...)
		if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(codes, c.codes) {
			t.Errorf("%s: %.80q %v", name, got, codes)
		}
	}
}

func TestRecordLimit(t *testing.T) {
	for _, in := range []string{"a,\"" + strings.Repeat("x", 5000), strings.Repeat(",", 5000)} {
		r := csv.NewReader(strings.NewReader(in), csv.WithMaxRecordSize(1000))
		for r.Next() {
		}
		if !errors.Is(r.Err(), diag.ErrLimit) {
			t.Errorf("%.20q: %v", in, r.Err())
		}
	}
}

func TestReadDoesNotAllocatePerField(t *testing.T) {
	data := strings.Repeat("alpha,12.5,\"q\"\"uoted\",\r\n", 2000)
	r := csv.NewReader(strings.NewReader(data))
	r.Next()
	if n := testing.AllocsPerRun(1000, func() { r.Next() }); n != 0 {
		t.Errorf("%v allocations per record", n)
	}
}

func TestParse(t *testing.T) {
	var p csv.ValueParser
	for in, want := range map[string]csv.Value{
		"1,234.5":        {Kind: csv.NumberValue, Number: 1234.5, Format: "#,##0.00"},
		"($5)":           {Kind: csv.NumberValue, Number: -5, Format: "$#,##0_);[Red]($#,##0)"},
		"5 %":            {Kind: csv.PercentValue, Number: 0.05, Format: "0%"},
		"2 January 2020": {Kind: csv.DateValue, Number: 43832, Format: "d-mmm-yy"},
		"1:45 PM":        {Kind: csv.TimeValue, Number: 49500.0 / 86400, Format: "h:mm AM/PM"},
		"007":            {Kind: csv.TextValue, Text: "007"},
		"1,23":           {Kind: csv.TextValue, Text: "1,23"},
		"2/29/2019":      {Kind: csv.TextValue, Text: "2/29/2019"},
		"Jan 2 2020":     {Kind: csv.TextValue, Text: "Jan 2 2020"},
		"=1+1":           {Kind: csv.TextValue, Text: "=1+1"},
		"1E308":          {Kind: csv.TextValue, Text: "1E308"},
	} {
		if got := p.Parse(in); got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestWriteEncodingsAndEscaping(t *testing.T) {
	for name, c := range map[string]struct {
		opts []csv.Option
		want string
	}{
		"default": {nil, "\xef\xbb\xbf\"'=1\",é,-2\r\n"},
		"latin-1": {[]csv.Option{csv.WithEncoding(csv.ISO88591), csv.AllowFormulas()}, "=1,\xe9,-2\r\n"},
		"utf-16be": {[]csv.Option{csv.WithEncoding(csv.UTF16BE), csv.AllowFormulas()},
			"\xfe\xff\x00=\x001\x00,\x00\xe9\x00,\x00-\x002\x00\r\x00\n"},
	} {
		var b bytes.Buffer
		w := csv.NewWriter(&b, c.opts...)
		w.Text("=1")
		w.Text("é")
		w.Number(-2)
		w.EndRecord()
		if err := w.Flush(); err != nil || b.String() != c.want {
			t.Errorf("%s: %q %v", name, b.String(), err)
		}
	}
}

func TestWorkbookRoundTrip(t *testing.T) {
	const in = "name,when,share\r\nAnn,2020-01-02,50%\r\n\r\n,,\"1,234\"\r\n"
	wb, _, err := csv.ReadBytes([]byte(in), csv.WithHeader())
	if err != nil {
		t.Fatal(err)
	}
	if defects := wb.Defects(); len(defects) != 1 { // the empty line is ragged
		t.Fatal(defects)
	}
	var b bytes.Buffer
	loss, err := csv.Write(&b, wb, csv.NoByteOrderMark())
	if err != nil {
		t.Fatal(err)
	}
	if want := "name,when,share\r\nAnn,1/2/2020,50%\r\n,,\r\n,,\"1,234\"\r\n"; b.String() != want {
		t.Errorf("wrote %q", b.String())
	}
	if loss.Lossless() {
		t.Error("cell styles are lost and were not reported")
	}
	if _, err := csv.Write(&b, spreadsheet.New()); err != nil {
		t.Error(err)
	}
}

type order struct {
	ID    int        `col:"Order"`
	When  *time.Time `col:"When"`
	Total float64    `col:",format=#,##0.00"`
	Code  string
}

func TestRows(t *testing.T) {
	var b bytes.Buffer
	want := []order{{ID: 1, Total: 2.5, Code: "+1"}, {ID: 9007199254740993, Code: "-1234567890123456"}}
	if err := csv.WriteRows(csv.NewWriter(&b), want); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "1,,2.5,\"'+1\"\r\n9007199254740993,,0,") {
		t.Errorf("wrote %q", got)
	}
	n := 0
	for o, err := range csv.RowsOf[order](csv.NewReader(&b)) {
		if err != nil {
			t.Fatal(err)
		}
		if o.ID != want[n].ID || o.Total != want[n].Total {
			t.Errorf("row %d: %+v", n, o)
		}
		n++
	}
	if n != 2 {
		t.Errorf("%d rows", n)
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{"a,b\r\n\"c\"\"\",d\r\n", "sep=;\na;b", "\xff\xfea\x00,\x00", "\"", "a\tb\n1\t2\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := csv.NewReader(bytes.NewReader(data), csv.WithMaxRecordSize(1<<16))
		var records [][]string
		for r.Next() {
			records = append(records, r.Record())
			var p csv.ValueParser
			p.DefaultYear = 2000
			for _, s := range records[len(records)-1] {
				p.Parse(s)
			}
		}
		if r.Err() != nil {
			return
		}
		// What is written reads back as it was.
		var b bytes.Buffer
		w := csv.NewWriter(&b, csv.AllowFormulas())
		for _, record := range records {
			if err := w.Write(record); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		again := csv.NewReader(&b, csv.WithDelimiter(','), csv.WithEncoding(csv.UTF8))
		for i := 0; again.Next(); i++ {
			if got := again.Record(); i >= len(records) || !reflect.DeepEqual(got, records[i]) {
				t.Fatalf("record %d read back as %q of %q", i, got, records)
			}
		}
	})
}

// Excel 16.0.20625 saves these four cells, C8 having only a fill, as eight
// records of three fields.
func TestWritePadsToUsedRange(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	style, err := wb.Styles().Add(spreadsheet.Style{NumberFormat: "0.00"})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.Cell("A1").SetNumber(1), s.Cell("B3").SetNumber(2), s.Cell("A6").SetString(""), s.Cell("C8").SetStyleIndex(style)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	var b strings.Builder
	if _, err := csv.WriteSheet(&b, s); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimPrefix(b.String(), "\ufeff"), "1,,\r\n,,\r\n,2,\r\n,,\r\n,,\r\n,,\r\n,,\r\n,,\r\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	b.Reset()
	_, err = csv.WriteSheet(&b, s, csv.WithLimits(diag.Limits{MaxCells: 23}))
	var limit *diag.LimitError
	if !errors.As(err, &limit) || b.Len() != 0 {
		t.Errorf("over the limit: %v, %d bytes written", err, b.Len())
	}
}
