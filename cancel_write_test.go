package onedocument_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/html/htmlsheet"
	"recursiveai.org/go/onedocument/html/htmlslides"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/markdown/mddoc"
	"recursiveai.org/go/onedocument/markdown/mdsheet"
	"recursiveai.org/go/onedocument/markdown/mdslides"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/textops"
	"recursiveai.org/go/onedocument/xlsb"
)

func deck(t *testing.T, slides int) *presentation.Presentation {
	t.Helper()
	p := presentation.New()
	for range slides {
		s, err := p.AddSlide(p.Layout("Title and Content"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetTitle("a secret line"); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

type fileWriter struct {
	name  string
	write func(ctx context.Context, n int, w io.Writer) error
	file  func(ctx context.Context, n int, path string) error
}

// writer makes the two forms of writing of a format, from a model of size n
// that is made once, since writing does not change it.
func writer[T, R any](name string, model func(int) T, write func(context.Context, io.Writer, T) (R, error), file func(context.Context, string, T) (R, error)) fileWriter {
	made := map[int]T{}
	sized := func(n int) T {
		if _, ok := made[n]; !ok {
			made[n] = model(n)
		}
		return made[n]
	}
	return fileWriter{name,
		func(ctx context.Context, n int, w io.Writer) error { _, err := write(ctx, w, sized(n)); return err },
		func(ctx context.Context, n int, path string) error { _, err := file(ctx, path, sized(n)); return err }}
}

// Every writer that takes a context looks at it as it works and gives back its
// error, and a cancelled write of a file leaves none, and no temporary one.
func TestCancelWriters(t *testing.T) {
	book := func(n int) *spreadsheet.Workbook { return rowsBook(t, 1, n) }
	text := func(n int) *document.Document { return lines(t, n) }
	// A slide is several steps, and slow to add.
	slides := func(n int) *presentation.Presentation { return deck(t, (n+1)/2) }
	type row struct{ N int }
	rows := func(n int) []row { return make([]row, n) }
	none := func(err error) (bool, error) { return false, err }
	writers := []fileWriter{
		writer("biff", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return biff.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return biff.WriteFileContext(c, p, wb)
		}),
		writer("xlsb", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return xlsb.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return xlsb.WriteFileContext(c, p, wb)
		}),
		writer("csv", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return csv.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return csv.WriteFileContext(c, p, wb)
		}),
		writer("ods", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return ods.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return ods.WriteFileContext(c, p, wb)
		}),
		writer("htmlsheet", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return htmlsheet.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return htmlsheet.WriteFileContext(c, p, wb)
		}),
		writer("mdsheet", book, func(c context.Context, w io.Writer, wb *spreadsheet.Workbook) (any, error) {
			return mdsheet.WriteContext(c, w, wb)
		}, func(c context.Context, p string, wb *spreadsheet.Workbook) (any, error) {
			return mdsheet.WriteFileContext(c, p, wb)
		}),
		writer("odt", text, func(c context.Context, w io.Writer, d *document.Document) (any, error) {
			return odt.WriteContext(c, w, d)
		}, func(c context.Context, p string, d *document.Document) (any, error) {
			return odt.WriteFileContext(c, p, d)
		}),
		writer("rtf", text, func(c context.Context, w io.Writer, d *document.Document) (any, error) {
			return rtfdoc.WriteContext(c, w, d)
		}, func(c context.Context, p string, d *document.Document) (any, error) {
			return rtfdoc.WriteFileContext(c, p, d)
		}),
		writer("htmldoc", text, func(c context.Context, w io.Writer, d *document.Document) (any, error) {
			return htmldoc.WriteContext(c, w, d)
		}, func(c context.Context, p string, d *document.Document) (any, error) {
			return htmldoc.WriteFileContext(c, p, d)
		}),
		writer("mddoc", text, func(c context.Context, w io.Writer, d *document.Document) (any, error) {
			return mddoc.WriteContext(c, w, d)
		}, func(c context.Context, p string, d *document.Document) (any, error) {
			return mddoc.WriteFileContext(c, p, d)
		}),
		writer("odp", slides, func(c context.Context, w io.Writer, p *presentation.Presentation) (any, error) {
			return odp.WriteContext(c, w, p)
		}, func(c context.Context, path string, p *presentation.Presentation) (any, error) {
			return odp.WriteFileContext(c, path, p)
		}),
		writer("htmlslides", slides, func(c context.Context, w io.Writer, p *presentation.Presentation) (any, error) {
			return htmlslides.WriteContext(c, w, p)
		}, func(c context.Context, path string, p *presentation.Presentation) (any, error) {
			return htmlslides.WriteFileContext(c, path, p)
		}),
		writer("mdslides", slides, func(c context.Context, w io.Writer, p *presentation.Presentation) (any, error) {
			return mdslides.WriteContext(c, w, p)
		}, func(c context.Context, path string, p *presentation.Presentation) (any, error) {
			return mdslides.WriteFileContext(c, path, p)
		}),
		writer("typed rows", rows, func(c context.Context, w io.Writer, r []row) (bool, error) {
			return none(spreadsheet.WriteContext(c, w, r))
		}, func(c context.Context, p string, r []row) (bool, error) {
			return none(spreadsheet.WriteFileContext(c, p, r))
		}),
		{name: "delimited rows", file: func(c context.Context, n int, p string) error {
			return csv.WriteRowsFileContext(c, p, rows(n))
		}},
	}
	for _, w := range writers {
		t.Run(w.name, func(t *testing.T) {
			size := 600
			if w.write != nil {
				if err := stop.Verify(func(ctx context.Context) error { return w.write(ctx, 1, io.Discard) },
					func(ctx context.Context) error { return w.write(ctx, size, io.Discard) }); err != nil {
					t.Error(err)
				}
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "out")
			if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
				t.Fatal(err)
			}
			count := stop.NewCounter(-1)
			if err := w.file(count, size, filepath.Join(dir, "whole")); err != nil {
				t.Fatal(err)
			}
			for _, after := range []int64{0, count.Looks() / 2, count.Looks() - 1} {
				if err := w.file(stop.NewCounter(after), size, path); !errors.Is(err, context.Canceled) {
					t.Fatal(after, err)
				}
				if b, err := os.ReadFile(path); err != nil || string(b) != "before" {
					t.Fatal(after, "the file was touched", err)
				}
				if left, _ := os.ReadDir(dir); len(left) != 2 {
					t.Fatal(after, "a temporary file was left", left)
				}
			}
		})
	}
}

// The edits that take a context look at it as they work.
func TestCancelEdits(t *testing.T) {
	query := textops.Query{Find: "secret"}
	edits := map[string]func(ctx context.Context, n int) error{
		"replace in a document": func(ctx context.Context, n int) error {
			_, err := lines(t, n).ReplaceContext(ctx, query, "public")
			return err
		},
		"replace in a workbook": func(ctx context.Context, n int) error {
			_, err := rowsBook(t, 1, n).ReplaceContext(ctx, query, "public")
			return err
		},
		"replace in a presentation": func(ctx context.Context, n int) error {
			_, err := deck(t, (n+1)/2).ReplaceContext(ctx, query, "public")
			return err
		},
		"append": func(ctx context.Context, n int) error {
			_, err := lines(t, 1).AppendContext(ctx, lines(t, n), document.MergeOptions{})
			return err
		},
		"update fields": func(ctx context.Context, n int) error {
			d := lines(t, 0)
			body, err := d.Body()
			if err != nil {
				return err
			}
			for range n {
				p, err := body.AddParagraph("Figure ")
				if err != nil {
					return err
				}
				if _, err := p.AddSimpleField("SEQ Figure", "0"); err != nil {
					return err
				}
			}
			_, err = d.UpdateFieldsContext(ctx, document.UpdateOptions{})
			return err
		},
		"split a document": func(ctx context.Context, n int) error {
			var cuts []int
			for i := range min(n, 20) {
				cuts = append(cuts, i)
			}
			pieces, err := lines(t, n).SplitBeforeContext(ctx, cuts...)
			if err != nil && pieces != nil {
				t.Error("a cancelled split handed out pieces")
			}
			return err
		},
		"split a workbook": func(ctx context.Context, n int) error {
			_, _, err := rowsBook(t, 1, n).SplitContext(ctx)
			return err
		},
		"split a presentation": func(ctx context.Context, n int) error {
			_, err := deck(t, min(n, 20)).SplitEveryContext(ctx, 1)
			return err
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			if err := stop.Verify(func(ctx context.Context) error { return edit(ctx, 1) },
				func(ctx context.Context) error { return edit(ctx, 600) }); err != nil {
				t.Error(err)
			}
		})
	}
}

// A replacement that is cancelled leaves each paragraph whole, and reports the
// ones it replaced.
func TestCancelledReplaceIsReported(t *testing.T) {
	d := lines(t, 600)
	report, err := d.ReplaceContext(stop.NewCounter(3), textops.Query{Find: "secret"}, "public")
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for p := range body.Paragraphs() {
		if strings.Contains(p.Text(), "public") {
			changed++
		}
	}
	if changed == 0 || changed == 600 || changed != len(report.Items) {
		t.Errorf("changed %d, reported %d", changed, len(report.Items))
	}
}
