package onedocument_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/mailmerge"
	"recursiveai.org/go/onedocument/markdown/mddoc"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/redact"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
	"recursiveai.org/go/onedocument/xml2003/sheetml"
	"recursiveai.org/go/onedocument/xml2003/wordml"
)

func made(t *testing.T, write func(*bytes.Buffer) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func rowsBook(t *testing.T, sheets, rows int) *spreadsheet.Workbook {
	t.Helper()
	wb := spreadsheet.New()
	for s := 1; s < sheets; s++ {
		if _, err := wb.AddSheet(fmt.Sprintf("More%d", s)); err != nil {
			t.Fatal(err)
		}
	}
	for s := range sheets {
		for i := 1; i <= rows; i++ {
			wb.SheetAt(s).CellAt(i, 1).SetNumber(float64(i))
			wb.SheetAt(s).CellAt(i, 2).SetString("secret")
		}
	}
	return wb
}

func lines(t *testing.T, n int) *document.Document {
	t.Helper()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for range n {
		if _, err := body.AddParagraph("a secret line"); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// Every reader and service that takes a context looks at it as it works, and
// gives back its error.
func TestCancel(t *testing.T) {
	type operation struct {
		name  string
		input func(n int) []byte
		run   func(context.Context, []byte) error
	}
	xml := `<?xml version="1.0"?>`
	operations := []operation{
		{"biff", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := biff.Write(b, rowsBook(t, 1, n)); return err })
		}, func(ctx context.Context, in []byte) error {
			_, _, err := biff.ReadBytesContext(ctx, in)
			return err
		}},
		{"xlsb", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := xlsb.Write(b, rowsBook(t, 1, n)); return err })
		}, func(ctx context.Context, in []byte) error {
			_, _, err := xlsb.ReadBytesContext(ctx, in)
			return err
		}},
		{"csv", func(n int) []byte { return []byte(strings.Repeat("1,two\n", n)) }, func(ctx context.Context, in []byte) error {
			_, _, err := csv.ReadBytesContext(ctx, in)
			return err
		}},
		{"ods", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := ods.Write(b, rowsBook(t, 1, n)); return err })
		}, func(ctx context.Context, in []byte) error {
			_, _, err := ods.ReadBytesContext(ctx, in)
			return err
		}},
		{"odt", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := odt.Write(b, lines(t, n)); return err })
		}, func(ctx context.Context, in []byte) error {
			_, _, err := odt.ReadBytesContext(ctx, in)
			return err
		}},
		{"odp", func(n int) []byte {
			p := presentation.New()
			for range n/100 + 1 {
				s, err := p.AddSlide(p.Layout("Title and Content"))
				if err != nil {
					t.Fatal(err)
				}
				if err := s.SetTitle(strings.Repeat("line\n", min(n, 100))); err != nil {
					t.Fatal(err)
				}
			}
			return made(t, func(b *bytes.Buffer) error { _, err := odp.Write(b, p); return err })
		}, func(ctx context.Context, in []byte) error {
			_, _, err := odp.ReadBytesContext(ctx, in)
			return err
		}},
		{"sheetml", func(n int) []byte {
			return []byte(xml + `<Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet" xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet"><Worksheet ss:Name="A"><Table>` +
				strings.Repeat(`<Row><Cell><Data ss:Type="Number">1</Data></Cell></Row>`, n) + `</Table></Worksheet></Workbook>`)
		}, func(ctx context.Context, in []byte) error {
			_, _, err := sheetml.ReadBytesContext(ctx, in)
			return err
		}},
		{"wordml", func(n int) []byte {
			return []byte(xml + `<w:wordDocument xmlns:w="http://schemas.microsoft.com/office/word/2003/wordml"><w:body>` +
				strings.Repeat(`<w:p><w:r><w:t>line</w:t></w:r></w:p>`, n) + `</w:body></w:wordDocument>`)
		}, func(ctx context.Context, in []byte) error {
			_, _, err := wordml.ReadBytesContext(ctx, in)
			return err
		}},
		{"rtf", func(n int) []byte { return []byte(`{\rtf1 ` + strings.Repeat(`line\par `, n) + `}`) }, func(ctx context.Context, in []byte) error {
			_, _, err := rtfdoc.ReadBytesContext(ctx, in)
			return err
		}},
		{"html", func(n int) []byte { return []byte(strings.Repeat("<p>line</p>", n)) }, func(ctx context.Context, in []byte) error {
			_, _, err := htmldoc.ReadBytesContext(ctx, in)
			return err
		}},
		{"markdown", func(n int) []byte { return []byte(strings.Repeat("line\n\n", n)) }, func(ctx context.Context, in []byte) error {
			_, _, err := mddoc.ReadBytesContext(ctx, in)
			return err
		}},
		{"inspect", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := rowsBook(t, n/100+1, 1).WriteTo(b); return err })
		}, func(ctx context.Context, in []byte) error {
			_, err := inspect.InspectContext(ctx, in)
			return err
		}},
		{"sanitize", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := rowsBook(t, n/100+1, 1).WriteTo(b); return err })
		}, func(ctx context.Context, in []byte) error {
			out, report, err := inspect.SanitizeContext(ctx, in)
			if err != nil && (out != nil || report != nil) {
				t.Error("a cancelled sanitising handed out a result")
			}
			return err
		}},
		{"redact", func(n int) []byte {
			return made(t, func(b *bytes.Buffer) error { _, err := lines(t, n).WriteTo(b); return err })
		}, func(ctx context.Context, in []byte) error {
			out, _, err := redact.RedactContext(ctx, in, redact.Plan{Matches: []redact.Match{{Literal: "secret"}}})
			if err != nil && out != nil {
				t.Error("a cancelled redaction handed out a file")
			}
			return err
		}},
		{"mail merge", func(n int) []byte { return bytes.Repeat([]byte{0}, n/20+1) }, func(ctx context.Context, in []byte) error {
			records := make([]map[string]any, len(in))
			for i := range records {
				records[i] = map[string]any{"Name": "Ada"}
			}
			_, err := mailmerge.MergeContext(ctx, lines(t, 1), records)
			return err
		}},
	}
	for _, o := range operations {
		t.Run(o.name, func(t *testing.T) {
			small, large := o.input(1), o.input(1000)
			err := stop.Verify(func(ctx context.Context) error { return o.run(ctx, small) },
				func(ctx context.Context) error { return o.run(ctx, large) })
			if err != nil {
				t.Error(err)
			}
		})
	}
}

// A cancelled rewrite of a file leaves no target, wherever it is cancelled.
func TestCancelLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.xlsx")
	if err := rowsBook(t, 3, 3).SaveFile(in); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func(context.Context, string) error{
		"sanitize": func(ctx context.Context, out string) error {
			_, err := onedocument.SanitizeContext(ctx, in, out)
			return err
		},
		"redact": func(ctx context.Context, out string) error {
			_, err := onedocument.RedactContext(ctx, in, out, redact.Plan{Matches: []redact.Match{{Literal: "secret"}}})
			return err
		},
	} {
		count := stop.NewCounter(-1)
		if err := run(count, filepath.Join(dir, name+"-whole.xlsx")); err != nil {
			t.Fatal(name, err)
		}
		out := filepath.Join(dir, name+".xlsx")
		for after := range count.Looks() {
			if err := run(stop.NewCounter(after), out); !errors.Is(err, context.Canceled) {
				t.Fatal(name, after, err)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(name, after, "a file was left")
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Error(left)
	}
}
