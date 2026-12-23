package onedocument_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// letter saves a document of one paragraph.
func letter(path, text string) error {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		return err
	}
	if _, err := body.AddParagraph(text); err != nil {
		return err
	}
	return d.SaveFile(path)
}

// files makes one small file of each kind in a new folder and returns it.
func files(dir string) error {
	if err := letter(filepath.Join(dir, "a.docx"), "hello"); err != nil {
		return err
	}
	wb := spreadsheet.New()
	if err := wb.SheetAt(0).Cell("A1").SetString("hello"); err != nil {
		return err
	}
	if err := wb.SaveFile(filepath.Join(dir, "a.xlsx")); err != nil {
		return err
	}
	p, err := presentation.New()
	if err != nil {
		return err
	}
	if err := p.SaveFile(filepath.Join(dir, "a.pptx")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "a.csv"), []byte("hello;b\r\n1;2\r\n"), 0o644)
}

func folder() (string, func()) {
	dir, err := os.MkdirTemp("", "onedocument")
	if err == nil {
		err = files(dir)
	}
	if err != nil {
		panic(err)
	}
	return dir, func() { os.RemoveAll(dir) }
}

func ExampleOpen() {
	dir, remove := folder()
	defer remove()
	f, err := onedocument.Open(filepath.Join(dir, "a.xlsx"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	fmt.Println(f.Format(), f.Kind(), f.Document() == nil)
	fmt.Println(f.Workbook().SheetAt(0).Cell("A1").Text())
	// Output:
	// xlsx spreadsheet true
	// hello
}

func ExampleConvert() {
	dir, remove := folder()
	defer remove()
	out := filepath.Join(dir, "b.csv")
	report, err := onedocument.Convert(filepath.Join(dir, "a.xlsx"), out)
	if err != nil {
		fmt.Println(err)
		return
	}
	data, err := os.ReadFile(out)
	fmt.Println(strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")), report.Lossless(), err)
	// Output:
	// hello true <nil>
}

func ExampleExtractText() {
	dir, remove := folder()
	defer remove()
	text, err := onedocument.ExtractText(filepath.Join(dir, "a.docx"))
	fmt.Println(strings.TrimSpace(text), err)
	// Output:
	// hello <nil>
}

func ExampleConvert_pdf() {
	dir, remove := folder()
	defer remove()
	out := filepath.Join(dir, "b.pdf")
	// Without this option the fonts of the machine are used.
	_, err := onedocument.Convert(filepath.Join(dir, "a.xlsx"), out, onedocument.WithFonts(exampleFonts()))
	if err != nil {
		fmt.Println(err)
		return
	}
	data, err := os.ReadFile(out)
	fmt.Println(strings.HasPrefix(string(data), "%PDF-"), err)
	// Output:
	// true <nil>
}

func ExampleRenderTemplate() {
	dir, remove := folder()
	defer remove()
	path := filepath.Join(dir, "letter.docx")
	if err := letter(path, "Dear {{ name }},"); err != nil {
		fmt.Println(err)
		return
	}
	out := filepath.Join(dir, "ada.docx")
	if _, err := onedocument.RenderTemplate(path, map[string]any{"name": "Ada"}, out); err != nil {
		fmt.Println(err)
		return
	}
	text, err := onedocument.ExtractText(out)
	fmt.Println(strings.TrimSpace(text), err)
	// Output:
	// Dear Ada, <nil>
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConversions(t *testing.T) {
	dir, remove := folder()
	defer remove()
	at := func(name string) string { return filepath.Join(dir, name) }
	for _, c := range []struct {
		in, out string
		want    format.Format
	}{
		{"a.docx", "b.dotx", format.DOTX}, {"a.docx", "b.docm", format.DOCM}, {"a.docx", "b.xml", format.FlatDOCX},
		{"b.xml", "c.docx", format.DOCX}, {"a.xlsx", "b.xltx", format.XLTX}, {"a.xlsx", "b.tsv", format.TSV},
		{"a.csv", "c.xlsx", format.XLSX}, {"a.pptx", "b.ppsx", format.PPSX}, {"a.pptx", "b.xml", format.FlatPPTX},
	} {
		if _, err := onedocument.Convert(at(c.in), at(c.out)); err != nil {
			t.Errorf("%s to %s: %v", c.in, c.out, err)
			continue
		}
		f, err := onedocument.Open(at(c.out))
		if err != nil {
			// A sheet of one cell is not recognised as delimited text.
			if c.want != format.TSV {
				t.Errorf("%s: %v", c.out, err)
			}
			continue
		}
		if f.Format() != c.want {
			t.Errorf("%s is %v", c.out, f.Format())
		}
		f.Close()
	}
	for in, out := range map[string]string{"a.docx": "x.xlsx", "a.xlsx": "x.pptx", "a.pptx": "x.zzz", "a.csv": "x.doc"} {
		if _, err := onedocument.Convert(at(in), at(out)); !errors.Is(err, diag.ErrUnsupported) {
			t.Errorf("%s to %s: %v", in, out, err)
		}
		if _, err := os.Stat(at(out)); err == nil {
			t.Errorf("%s was written", out)
		}
	}
}

func TestSaveKeepsWhatWasOpened(t *testing.T) {
	dir, remove := folder()
	defer remove()
	for _, name := range []string{"a.docx", "a.xlsx", "a.pptx", "a.csv"} {
		path := filepath.Join(dir, name)
		before := read(t, path)
		f, err := onedocument.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		// Writing another format leaves the file in its own.
		if f.Kind() == format.Word {
			if _, err := f.Write(&bytes.Buffer{}, format.DOTX); err != nil || f.Document().Format() != format.DOCX {
				t.Error(err, f.Document().Format())
			}
		}
		if _, err := f.Save(); err != nil {
			t.Fatal(name, err)
		}
		if _, err := f.Save(); err != nil {
			t.Fatal(name, "again:", err)
		}
		if name == "a.csv" && !bytes.Contains(read(t, path), []byte("hello;b")) {
			t.Errorf("the delimiter changed: %q (was %q)", read(t, path), before)
		}
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestWrongOrDamagedInput(t *testing.T) {
	dir, remove := folder()
	defer remove()
	docx := read(t, filepath.Join(dir, "a.docx"))
	for name, c := range map[string]struct {
		data []byte
		opts []onedocument.Option
		want error
	}{
		"nothing":        {nil, nil, diag.ErrFormat},
		"noise":          {[]byte{1, 2, 3, 4, 5}, nil, diag.ErrFormat},
		"cut short":      {docx[:40], nil, diag.ErrFormat},
		"PDF":            {[]byte("%PDF-1.7\n"), nil, diag.ErrUnsupported},
		"wrong format":   {docx, []onedocument.Option{onedocument.WithFormat(format.XLSX)}, diag.ErrFormat},
		"limit":          {docx, []onedocument.Option{onedocument.WithLimits(diag.Limits{MaxParts: 1})}, diag.ErrLimit},
		"forced on junk": {[]byte("junk"), []onedocument.Option{onedocument.WithFormat(format.PPTX)}, diag.ErrFormat},
	} {
		if _, err := onedocument.OpenBytes(c.data, c.opts...); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := onedocument.Open(filepath.Join(dir, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	f, err := onedocument.OpenBytes([]byte("plain words\r\n"), onedocument.WithFormat(format.CSV))
	if err != nil {
		t.Fatal(err)
	}
	if text, err := f.Text(); err != nil || !strings.Contains(text, "plain words") {
		t.Error(text, err)
	}
	if _, err := f.Save(); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestEncryptedFiles(t *testing.T) {
	dir, remove := folder()
	defer remove()
	var sealed bytes.Buffer
	if err := encrypt(&sealed, read(t, filepath.Join(dir, "a.docx")), "secret"); err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"", "wrong"} {
		if _, err := onedocument.OpenBytes(sealed.Bytes(), onedocument.WithPassword(password)); !errors.Is(err, diag.ErrPassword) {
			t.Errorf("%q: %v", password, err)
		}
	}
	path := filepath.Join(dir, "sealed.docx")
	if err := os.WriteFile(path, sealed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := onedocument.Open(path, onedocument.WithPassword("secret"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if text, err := f.Text(); f.Format() != format.DOCX || !strings.Contains(text, "hello") || err != nil {
		t.Error(f.Format(), text, err)
	}
	if _, err := f.Save(); !errors.Is(err, diag.ErrInvalid) {
		t.Error("saved over an encrypted file:", err)
	}
	if _, err := f.SaveFile(path); !errors.Is(err, diag.ErrInvalid) {
		t.Error("saved over an encrypted file:", err)
	}
	if _, err := f.SaveFile(filepath.Join(dir, "open.docx")); err != nil {
		t.Error(err)
	}
}

func TestCancellation(t *testing.T) {
	dir, remove := folder()
	defer remove()
	at := func(name string) string { return filepath.Join(dir, name) }
	ctx, cancel := context.WithCancel(context.Background())
	f, err := onedocument.OpenContext(ctx, at("a.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cancel()
	// Cancelling after the fact does not spoil what was opened.
	if text, err := f.Text(); err != nil || !strings.Contains(text, "hello") {
		t.Error(text, err)
	}
	before := read(t, at("a.xlsx"))
	entries, _ := os.ReadDir(dir)
	_, e1 := onedocument.OpenContext(ctx, at("a.docx"))
	_, e2 := f.SaveContext(ctx)
	_, e3 := f.SaveFileContext(ctx, at("new.csv"))
	_, e4 := onedocument.ConvertContext(ctx, at("a.docx"), at("new.dotx"))
	_, e5 := onedocument.ExtractTextContext(ctx, at("a.pptx"))
	_, e6 := onedocument.RenderTemplateContext(ctx, at("a.docx"), nil, at("new.docx"))
	_, e7 := f.WriteContext(ctx, &bytes.Buffer{}, format.XLSX)
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("call %d: %v", i+1, err)
		}
	}
	if after, _ := os.ReadDir(dir); len(after) != len(entries) || !bytes.Equal(before, read(t, at("a.xlsx"))) {
		t.Error("a cancelled call changed the folder")
	}
}

func TestAOneColumnFileIsReadByItsName(t *testing.T) {
	dir, remove := folder()
	defer remove()
	for name, data := range map[string]string{"list.csv": "one\r\ntwo\r\n", "list.TSV": "one\n"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if text, err := onedocument.ExtractText(path); err != nil || !strings.Contains(text, "one") {
			t.Error(name, text, err)
		}
		if _, err := onedocument.OpenBytes([]byte(data)); !errors.Is(err, diag.ErrFormat) {
			t.Error(name, err)
		}
	}
	binary := filepath.Join(dir, "junk.csv")
	if err := os.WriteFile(binary, []byte{1, 0, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := onedocument.Open(binary); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
}

// What is read can be written back, but for the formats that are only read.
func TestWhatIsReadIsWritten(t *testing.T) {
	readOnly := []format.Format{format.DOC, format.XLSLegacy, format.PPT, format.WordML2003, format.SpreadsheetML2003}
	for f := range format.All() {
		if onedocument.CanOpen(f) && !onedocument.CanSave(f) && !slices.Contains(readOnly, f) {
			t.Errorf("%v is read and not written", f)
		}
	}
}

func encrypt(w *bytes.Buffer, data []byte, password string) error {
	return officecrypt.Encrypt(w, bytes.NewReader(data), int64(len(data)), password, officecrypt.WithSpinCount(10))
}

// A sheet of Excel 4 and earlier is a bare record stream.
func TestOpenBareWorkbookStream(t *testing.T) {
	stream := []byte{0x09, 0, 4, 0, 0, 0, 0x10, 0, 0x0A, 0, 0, 0}
	f, err := onedocument.OpenBytes(stream)
	if err != nil {
		t.Fatal(err)
	}
	if f.Workbook() == nil {
		t.Fatal("not read as a workbook")
	}
}
