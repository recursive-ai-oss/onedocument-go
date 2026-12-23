package bench

// The rows: each is one job done by this library and by the others on the same
// input. Every contender's output is checked once before it is timed.

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gomutex/godocx/packager"
	lukas "github.com/lukasjarosch/go-docx"
	"github.com/yuin/goldmark"
	gmtext "github.com/yuin/goldmark/text"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markdown/mddoc"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/template"
)

// contender is one library doing the job of a row.
type contender struct {
	name string
	// setup, when set, gives each run a state of its own, outside the timing.
	setup func() (any, error)
	// run is what is timed.
	run func(state any) (any, error)
	// check says what is wrong with what run returned.
	check func(out any) error
}

type row struct {
	name       string
	contenders func(testing.TB) []contender
}

var rows = map[string]row{}

func addRow(name string, contenders func(testing.TB) []contender) {
	rows[name] = row{name, contenders}
}

func benchmark(b *testing.B, name string) {
	for _, c := range rows[name].contenders(b) {
		b.Run(c.name, func(b *testing.B) {
			once(b, c)
			b.ReportAllocs()
			if c.setup == nil {
				for b.Loop() {
					if _, err := c.run(nil); err != nil {
						b.Fatal(err)
					}
				}
				return
			}
			for b.Loop() {
				b.StopTimer()
				state, err := c.setup()
				if err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				if _, err := c.run(state); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// once runs a contender and checks what it did.
func once(tb testing.TB, c contender) {
	var state any
	var err error
	if c.setup != nil {
		if state, err = c.setup(); err != nil {
			tb.Fatal(err)
		}
	}
	// Twice, for the contenders that change their state.
	for range 2 {
		out, err := c.run(state)
		if err != nil {
			tb.Fatalf("%s: %v", c.name, err)
		}
		if err := c.check(out); err != nil {
			tb.Fatalf("%s: %v", c.name, err)
		}
		if c.setup != nil {
			break
		}
	}
}

// TestRows runs the correctness checks without timing anything.
func TestRows(t *testing.T) {
	for name, r := range rows {
		t.Run(name, func(t *testing.T) {
			for _, c := range r.contenders(t) {
				t.Run(c.name, func(t *testing.T) { once(t, c) })
			}
		})
	}
}

func same(want string) func(any) error {
	return func(out any) error {
		if got := fmt.Sprint(out); got != want {
			return fmt.Errorf("got %s, want %s", got, want)
		}
		return nil
	}
}

var tags = regexp.MustCompile(`<[^>]*>`)

// partText is the character data of the parts of a package whose names start
// with prefix.
func partText(pkg []byte, prefix string) (string, error) {
	z, err := zip.NewReader(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range z.File {
		if !strings.HasPrefix(f.Name, prefix) || !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return "", err
		}
		b.Write(tags.ReplaceAll(data, nil))
	}
	return b.String(), nil
}

// holds checks that the text of an output package has every one of want.
func holds(prefix string, want ...string) func(any) error {
	return func(out any) error {
		text, err := partText(out.([]byte), prefix)
		if err != nil {
			return err
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				return fmt.Errorf("the output lacks %q", w)
			}
		}
		return nil
	}
}

func written(w io.WriterTo) (any, error) {
	var b bytes.Buffer
	_, err := w.WriteTo(&b)
	return b.Bytes(), err
}

const appended = "Appended by the benchmark."

func init() {
	addRow("DOCXEdit", func(testing.TB) []contender {
		in := cached("docx", wordDocument)
		check := holds("word/document", appended, fmt.Sprintf("marker-%d", paragraphs-1), "Cell 4.3")
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) {
				d, err := document.OpenBytes(in)
				if err != nil {
					return nil, err
				}
				body, err := d.Body()
				if err != nil {
					return nil, err
				}
				if _, err := body.AddParagraph(appended); err != nil {
					return nil, err
				}
				return written(d)
			}},
			{name: "gomutex", check: check, run: func(any) (any, error) {
				// packager.Unpack is what OpenDocument does with a file's bytes.
				data := in
				d, err := packager.Unpack(&data)
				if err != nil {
					return nil, err
				}
				d.AddParagraph(appended)
				var b bytes.Buffer
				err = d.Write(&b)
				return b.Bytes(), err
			}},
		}
	})

	addRow("DOCXTemplate", func(testing.TB) []contender {
		double := cached("template2", func() []byte { return templateDocument("{{ ", " }}") })
		single := cached("template1", func() []byte { return templateDocument("{", "}") })
		data := templateData()
		check := func(out any) error {
			text, err := partText(out.([]byte), "word/document")
			if err != nil {
				return err
			}
			if strings.ContainsAny(text, "{}") || strings.Count(text, "value-") != 3*templateParagraphs {
				return fmt.Errorf("%d values filled of %d", strings.Count(text, "value-"), 3*templateParagraphs)
			}
			return nil
		}
		return []contender{
			{name: "ours", check: check, run: func(any) (any, error) {
				t, err := template.New(double)
				if err != nil {
					return nil, err
				}
				var b bytes.Buffer
				_, err = t.Render(&b, data)
				return b.Bytes(), err
			}},
			{name: "lukasjarosch", check: check, run: func(any) (any, error) {
				d, err := lukas.OpenBytes(single)
				if err != nil {
					return nil, err
				}
				if err := d.ReplaceAll(lukas.PlaceholderMap(data)); err != nil {
					return nil, err
				}
				var b bytes.Buffer
				err = d.Write(&b)
				return b.Bytes(), err
			}},
		}
	})

	// Information only: goldmark parses, and this library also builds a Word
	// document from what it parsed.
	addRow("MarkdownImport", func(testing.TB) []contender {
		in := cached("md", markdownText)
		nonZero := func(out any) error {
			if out.(int) < 400 {
				return fmt.Errorf("%d blocks", out)
			}
			return nil
		}
		return []contender{
			{name: "ours", check: nonZero, run: func(any) (any, error) {
				f, err := mddoc.Parse(in)
				if err != nil {
					return nil, err
				}
				d := f.Document
				body, err := d.Body()
				if err != nil {
					return nil, err
				}
				n := 0
				for range body.Blocks() {
					n++
				}
				return n, nil
			}},
			{name: "goldmark", check: nonZero, run: func(any) (any, error) {
				n := goldmark.New().Parser().Parse(gmtext.NewReader(in))
				return n.ChildCount(), nil
			}},
		}
	})

	addRow("PPTXEdit", func(tb testing.TB) []contender {
		in := testdata(tb, "deck.pptx")
		return []contender{{name: "ours", check: holds("ppt/slides/", "Edited title", "marker-99"), run: func(any) (any, error) {
			p, err := presentation.OpenBytes(in)
			if err != nil {
				return nil, err
			}
			for s := range p.Slide(0).AllShapes() {
				if err := s.SetText("Edited title"); err != nil {
					return nil, err
				}
				break
			}
			return written(p)
		}}}
	})
}

// testdata reads a file of testdata, whose making its README describes.
func testdata(tb testing.TB, name string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// The rows that go from a file to a file, which have no competitor in Go: the
// .NET program under floor does the same jobs.

type conversion struct {
	row, in, out string
}

var conversions = []conversion{
	{"ODSRead", "sheet.ods", "xlsx"},
	{"ODTRead", "text.odt", "docx"},
	{"RTFRead", "text.rtf", "docx"},
	{"DOCRead", "text.doc", "docx"},
	{"PPTRead", "deck.ppt", "pptx"},
	{"PDFDOCX", "report.docx", "pdf"},
	{"PDFXLSX", "report.xlsx", "pdf"},
	{"PDFPPTX", "deck.pptx", "pdf"},
}

var texts = []struct{ row, in, marker string }{
	{"TextDOCX", "report.docx", "marker-1999"},
	{"TextXLSX", "report.xlsx", "sku-0000999"},
	{"TextPPTX", "deck.pptx", "marker-99"},
}

// fileInputs writes the files the file rows read into dir.
func fileInputs(tb testing.TB, dir string) {
	files := map[string][]byte{
		"report.docx": cached("docx", wordDocument),
		"report.xlsx": cached("xlsx-report", func() []byte { return valueWorkbook(1000) }),
	}
	for _, name := range []string{"sheet.ods", "text.odt", "text.rtf", "text.doc", "deck.ppt", "deck.pptx"} {
		files[name] = testdata(tb, name)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			tb.Fatal(err)
		}
	}
}

// fonts is the folder of fonts that both sides render with.
func fontsDir() string {
	if d := os.Getenv("BENCH_FONTS"); d != "" {
		return d
	}
	return "/usr/share/fonts/truetype/liberation"
}

var pages = regexp.MustCompile(`/Type\s*/Page[^s]`)

func checkOutput(out string) func(any) error {
	return func(any) error {
		data, err := os.ReadFile(out)
		if err != nil {
			return err
		}
		switch filepath.Ext(out) {
		case ".pdf":
			if !bytes.HasPrefix(data, []byte("%PDF-")) || len(data) < 10_000 {
				return fmt.Errorf("not a PDF of any size: %d bytes", len(data))
			}
			return nil
		case ".docx":
			return holds("word/document", "marker-1999")(data)
		case ".pptx":
			return holds("ppt/slides/", "marker-99")(data)
		}
		return holds("xl/", "sku-0000999")(data)
	}
}

func init() {
	for _, c := range conversions {
		addRow(c.row, func(tb testing.TB) []contender {
			dir := tb.TempDir()
			fileInputs(tb, dir)
			in, out := filepath.Join(dir, c.in), filepath.Join(dir, "out."+c.out)
			var opts []onedocument.Option
			if c.out == "pdf" {
				fonts := layout.NewFonts()
				if err := fonts.AddDir(fontsDir()); err != nil {
					tb.Fatal(err)
				}
				opts = append(opts, onedocument.WithFonts(fonts))
			}
			return []contender{{name: "ours", check: checkOutput(out), run: func(any) (any, error) {
				_, err := onedocument.Convert(in, out, opts...)
				return nil, err
			}}}
		})
	}
	for _, t := range texts {
		addRow(t.row, func(tb testing.TB) []contender {
			dir := tb.TempDir()
			fileInputs(tb, dir)
			in := filepath.Join(dir, t.in)
			return []contender{{name: "ours", run: func(any) (any, error) {
				return onedocument.ExtractText(in)
			}, check: func(out any) error {
				if !strings.Contains(out.(string), t.marker) {
					return fmt.Errorf("the text lacks %q", t.marker)
				}
				return nil
			}}}
		})
	}
}

func BenchmarkXLSXStreamRead(b *testing.B)    { benchmark(b, "XLSXStreamRead") }
func BenchmarkXLSXStreamWrite(b *testing.B)   { benchmark(b, "XLSXStreamWrite") }
func BenchmarkXLSXEdit(b *testing.B)          { benchmark(b, "XLSXEdit") }
func BenchmarkXLSRead(b *testing.B)           { benchmark(b, "XLSRead") }
func BenchmarkRecalcCold(b *testing.B)        { benchmark(b, "RecalcCold") }
func BenchmarkRecalcIncremental(b *testing.B) { benchmark(b, "RecalcIncremental") }
func BenchmarkDOCXEdit(b *testing.B)          { benchmark(b, "DOCXEdit") }
func BenchmarkDOCXTemplate(b *testing.B)      { benchmark(b, "DOCXTemplate") }
func BenchmarkMarkdownImport(b *testing.B)    { benchmark(b, "MarkdownImport") }
func BenchmarkPPTXEdit(b *testing.B)          { benchmark(b, "PPTXEdit") }
func BenchmarkXLSBRead(b *testing.B)          { benchmark(b, "XLSBRead") }
func BenchmarkXLSBEdit(b *testing.B)          { benchmark(b, "XLSBEdit") }
func BenchmarkODSRead(b *testing.B)           { benchmark(b, "ODSRead") }
func BenchmarkODTRead(b *testing.B)           { benchmark(b, "ODTRead") }
func BenchmarkRTFRead(b *testing.B)           { benchmark(b, "RTFRead") }
func BenchmarkDOCRead(b *testing.B)           { benchmark(b, "DOCRead") }
func BenchmarkPPTRead(b *testing.B)           { benchmark(b, "PPTRead") }
func BenchmarkTextDOCX(b *testing.B)          { benchmark(b, "TextDOCX") }
func BenchmarkTextXLSX(b *testing.B)          { benchmark(b, "TextXLSX") }
func BenchmarkTextPPTX(b *testing.B)          { benchmark(b, "TextPPTX") }
func BenchmarkPDFDOCX(b *testing.B)           { benchmark(b, "PDFDOCX") }
func BenchmarkPDFXLSX(b *testing.B)           { benchmark(b, "PDFXLSX") }
func BenchmarkPDFPPTX(b *testing.B)           { benchmark(b, "PDFPPTX") }
