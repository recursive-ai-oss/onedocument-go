package onedocument_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/mailmerge"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/vba"
	"recursiveai.org/go/onedocument/xlsb"
)

// A hub given a name of another kind of file must not write its own format
// under it.
func TestSaveUnderAnotherKindsName(t *testing.T) {
	for name, save := range map[string]func(string) error{
		"x.pdf":  func(p string) error { return document.New().SaveFile(p) },
		"x.xlsx": func(p string) error { return document.New().SaveFile(p) },
		"x.csv":  func(p string) error { return spreadsheet.New().SaveFile(p) },
		"x.xlsb": func(p string) error { return spreadsheet.New().SaveFile(p) },
		"x.docx": func(p string) error { return newDeck(t).SaveFile(p) },
		"x.bak":  func(p string) error { return newDeck(t).SaveFile(p) },
	} {
		path := filepath.Join(t.TempDir(), name)
		if err := save(path); !errors.Is(err, diag.ErrUnsupported) {
			t.Error(name, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error(name, "a file was written")
		}
	}
}

// The extension picks the kind within the family, and the model keeps its own.
func TestSaveNamesTheKind(t *testing.T) {
	dir := t.TempDir()
	d := document.New()
	p := newDeck(t)
	for name, save := range map[string]func(string) error{
		"a.dotx": func(s string) error { return d.SaveFile(s) },
		"a.DOCM": func(s string) error { return d.SaveFile(s) },
		"a.ppsx": func(s string) error { return p.SaveFile(s) },
		"a.xml":  func(s string) error { return d.SaveFile(s) },
	} {
		path := filepath.Join(dir, name)
		if err := save(path); err != nil {
			t.Fatal(name, err)
		}
		f, err := onedocument.Open(path)
		if err != nil {
			t.Fatal(name, err)
		}
		want := strings.ToLower(filepath.Ext(name))[1:]
		if name == "a.xml" {
			want = f.Format().String()
			if !f.Format().IsFlat() {
				t.Error("not flat:", want)
			}
		}
		if f.Format().String() != want {
			t.Error(name, "is", f.Format())
		}
		f.Close()
	}
	if d.Format().String() != "docx" || p.Format().String() != "pptx" {
		t.Error("the model changed its format", d.Format(), p.Format())
	}
}

// encrypted writes a protected document, workbook and presentation.
func encrypted(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := body.AddParagraph("hidden words"); err != nil {
		t.Fatal(err)
	}
	var doc, book, deck bytes.Buffer
	wb := spreadsheet.New()
	if err := wb.Sheet("Sheet1").Cell("A1").SetString("hidden words"); err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		to    *bytes.Buffer
		write func(*bytes.Buffer) error
	}{
		{&doc, func(b *bytes.Buffer) error { _, err := d.WriteTo(b); return err }},
		{&book, func(b *bytes.Buffer) error { _, err := wb.WriteTo(b); return err }},
		{&deck, func(b *bytes.Buffer) error { _, err := newDeck(t).WriteTo(b); return err }},
	} {
		if err := w.write(w.to); err != nil {
			t.Fatal(err)
		}
	}
	out := map[string]string{}
	for name, plain := range map[string][]byte{"docx": doc.Bytes(), "xlsx": book.Bytes(), "pptx": deck.Bytes()} {
		sealed, err := officecrypt.EncryptBytes(plain, "pw", officecrypt.WithSpinCount(1000))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = filepath.Join(dir, "in."+name)
		if err := os.WriteFile(out[name], sealed, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func isSealed(t *testing.T, path, password string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
		return
	}
	if _, err := officecrypt.Open(bytes.NewReader(data), int64(len(data)), password); err != nil {
		t.Error(filepath.Base(path), "is not encrypted with", password, err)
	}
}

func TestEncryptedWithoutPassword(t *testing.T) {
	files := encrypted(t)
	_, doc := document.OpenFile(files["docx"])
	_, book := spreadsheet.OpenFile(files["xlsx"])
	_, deck := presentation.OpenFile(files["pptx"])
	data, _ := os.ReadFile(files["xlsx"])
	_, memory := spreadsheet.OpenBytes(data)
	for _, err := range []error{doc, book, deck, memory} {
		if !errors.Is(err, diag.ErrPassword) {
			t.Error(err)
		}
	}
}

// hubModel is what the three typed models do alike.
type hubModel interface {
	SaveFile(string, ...officecrypt.SaveOption) error
	WriteTo(io.Writer) (int64, error)
	WriteFlatTo(io.Writer, ...officecrypt.SaveOption) (int64, error)
	Close() error
}

func TestProtectedModelStaysProtected(t *testing.T) {
	files := encrypted(t)
	open := map[string]func() (hubModel, error){
		"docx": func() (hubModel, error) {
			return document.OpenFile(files["docx"], document.WithPassword("pw"))
		},
		"xlsx": func() (hubModel, error) {
			return spreadsheet.OpenFile(files["xlsx"], spreadsheet.WithPassword("pw"))
		},
		"pptx": func() (hubModel, error) {
			return presentation.OpenFile(files["pptx"], presentation.WithPassword("pw"))
		},
	}
	for kind, f := range open {
		m, err := f()
		if err != nil {
			t.Fatal(kind, err)
		}
		dir := t.TempDir()
		path := func(name string) string { return filepath.Join(dir, name+"."+kind) }
		var stream bytes.Buffer
		if _, err := m.WriteTo(&stream); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path("stream"), stream.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		isSealed(t, path("stream"), "pw")
		if err := m.SaveFile(path("copy")); err != nil {
			t.Fatal(err)
		}
		isSealed(t, path("copy"), "pw")
		if err := m.SaveFile(path("changed"), officecrypt.WithEncryption("other", officecrypt.WithSpinCount(1000))); err != nil {
			t.Fatal(err)
		}
		isSealed(t, path("changed"), "other")
		if err := m.SaveFile(path("open"), officecrypt.WithoutEncryption()); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(path("open")); !bytes.HasPrefix(data, []byte("PK")) {
			t.Error(kind, "WithoutEncryption did not write a package")
		}
		if err := m.SaveFile(path("empty"), officecrypt.WithEncryption("")); !errors.Is(err, diag.ErrInvalid) {
			t.Error(kind, "empty password:", err)
		}
		if err := m.SaveFile(filepath.Join(dir, "flat.xml")); !errors.Is(err, diag.ErrUnsupported) {
			t.Error(kind, "flat:", err)
		}
		if _, err := m.WriteFlatTo(io.Discard); !errors.Is(err, diag.ErrUnsupported) {
			t.Error(kind, "flat stream:", err)
		}
		for _, name := range []string{"empty", "flat"} {
			if _, err := os.Stat(path(name)); err == nil {
				t.Error(kind, name, "was written")
			}
		}
		// Saving over the file that is open.
		if err := m.SaveFile(files[kind]); err != nil {
			t.Fatal(err)
		}
		isSealed(t, files[kind], "pw")
		m.Close()
	}
}

func TestProtectedFile(t *testing.T) {
	files := encrypted(t)
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	f, err := onedocument.Open(files["docx"], onedocument.WithPassword("pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, name := range []string{"a.docx", "a.odt"} {
		if _, err := f.SaveFile(path(name)); err != nil {
			t.Fatal(name, err)
		}
	}
	isSealed(t, path("a.docx"), "pw")
	if _, err := onedocument.Open(path("a.odt")); !errors.Is(err, diag.ErrPassword) {
		t.Error("odt:", err)
	}
	// The model saved by itself is protected too.
	if err := f.Document().SaveFile(path("model.docx")); err != nil {
		t.Fatal(err)
	}
	isSealed(t, path("model.docx"), "pw")
	for _, name := range []string{"a.rtf", "a.html", "a.md", "a.xml"} {
		if _, err := f.SaveFile(path(name)); !errors.Is(err, diag.ErrUnsupported) {
			t.Error(name, err)
		}
		if _, err := os.Stat(path(name)); err == nil {
			t.Error(name, "was written")
		}
		if _, err := f.SaveFile(path(name), onedocument.WithoutEncryption()); err != nil {
			t.Error(name, err)
		}
	}
	if _, err := onedocument.Convert(files["docx"], path("a.txt"), onedocument.WithPassword("pw")); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(path("a.txt")); !strings.Contains(string(text), "hidden words") {
		t.Errorf("text %q", text)
	}
	if _, err := f.SaveFile(path("b.txt"), onedocument.WithEncryption("pw")); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("encrypted text:", err)
	}
	if _, err := f.Save(); err != nil {
		t.Fatal(err)
	}
	isSealed(t, files["docx"], "pw")
	if !f.Encrypted() {
		t.Error("the file forgot its password")
	}
}

// A protected workbook written by the other workbook formats stays protected.
func TestProtectedWorkbookInOtherFormats(t *testing.T) {
	files := encrypted(t)
	dir := t.TempDir()
	for _, name := range []string{"a.xlsb", "a.xls", "a.ods"} {
		path := filepath.Join(dir, name)
		if _, err := onedocument.Convert(files["xlsx"], path, onedocument.WithPassword("pw")); err != nil {
			t.Fatal(name, err)
		}
		if _, err := onedocument.Open(path); !errors.Is(err, diag.ErrPassword) {
			t.Error(name, "opens without a password:", err)
		}
		f, err := onedocument.Open(path, onedocument.WithPassword("pw"))
		if err != nil {
			t.Fatal(name, err)
		}
		if !f.Encrypted() {
			t.Error(name, "is not remembered as encrypted")
		}
		again := filepath.Join(dir, "again-"+name+".xlsx")
		if err := f.Workbook().SaveFile(again); err != nil {
			t.Fatal(err)
		}
		isSealed(t, again, "pw")
		f.Close()
	}
	if _, err := onedocument.Convert(files["xlsx"], filepath.Join(dir, "a.csv"), onedocument.WithPassword("pw")); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("csv:", err)
	}
}

func TestRenderTemplateEncrypted(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "t.docx"), filepath.Join(dir, "o.docx")
	if err := document.New().SaveFile(in); err != nil {
		t.Fatal(err)
	}
	if _, err := onedocument.RenderTemplate(in, map[string]any{}, out, onedocument.WithEncryption("pw")); err != nil {
		t.Fatal(err)
	}
	isSealed(t, out, "pw")
}

// The zero value of a model holds nothing; what returns an error says so.
func TestZeroModels(t *testing.T) {
	var d document.Document
	var w spreadsheet.Workbook
	var p presentation.Presentation
	_, body := d.Body()
	_, sheet := w.AddSheet("a")
	_, slide := p.AddSlide(nil)
	_, write := d.WriteTo(io.Discard)
	path := filepath.Join(t.TempDir(), "a")
	for i, err := range []error{body, sheet, slide, write, w.SaveFile(path), p.SaveFile(path)} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Error(i, err)
		}
	}
}

// newDeck is a new presentation.
func newDeck(t *testing.T) *presentation.Presentation {
	t.Helper()
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// What is made from a protected model is protected like it, and what cannot be
// encrypted is refused until the protection is removed.
func TestProtectionFollows(t *testing.T) {
	files := encrypted(t)
	dir := t.TempDir()
	d, err := document.OpenFile(files["docx"], document.WithPassword("pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pieces, err := d.SplitBefore()
	if err != nil || len(pieces) != 1 || pieces[0].Encryption() == nil {
		t.Fatal("split:", len(pieces), err)
	}
	other := document.New()
	if _, err := other.Append(d, document.MergeOptions{}); err != nil || other.Encryption() != nil {
		t.Error("appending from a protected document:", err)
	}
	merged, err := mailmerge.Merge(d, []map[string]any{{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, made := range merged.Documents {
		if !bytes.HasPrefix(made, []byte{0xD0, 0xCF}) {
			t.Error("a merged document is in the clear")
		}
	}
	if _, err := rtfdoc.Write(io.Discard, d); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("rtf:", err)
	}
	wb, err := spreadsheet.OpenFile(files["xlsx"], spreadsheet.WithPassword("pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	if err := csv.SaveFile(filepath.Join(dir, "a.csv"), wb); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("csv:", err)
	}
	for name, save := range map[string]func(string) error{
		"a.xls":  func(p string) error { _, err := biff.SaveFile(p, wb, biff.WithPassword("")); return err },
		"a.xlsb": func(p string) error { _, err := xlsb.SaveFile(p, wb, xlsb.WithPassword("")); return err },
		"a.ods":  func(p string) error { _, err := ods.WriteFile(p, wb, ods.WithPassword("")); return err },
	} {
		path := filepath.Join(dir, name)
		if err := save(path); err != nil {
			t.Fatal(name, err)
		}
		if _, err := onedocument.ExtractText(path); err != nil {
			t.Error(name, "an empty password should write in the clear:", err)
		}
	}
	binary, err := xlsb.SaveFile(filepath.Join(dir, "b.xlsb"), wb)
	if err != nil {
		t.Fatal(binary, err)
	}
	if _, _, err := xlsb.ReadFile(filepath.Join(dir, "b.xlsb")); !errors.Is(err, diag.ErrPassword) {
		t.Error("xlsb:", err)
	}
	if _, _, err := xlsb.ReadFile(filepath.Join(dir, "b.xlsb"), xlsb.WithPassword("pw")); err != nil {
		t.Error("xlsb:", err)
	}
	project, err := vba.OpenFile(files["xlsx"], vba.WithPassword("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if err := project.SaveFile(filepath.Join(dir, "vba.xlsx")); err != nil {
		t.Fatal(err)
	}
	isSealed(t, filepath.Join(dir, "vba.xlsx"), "pw")
}
