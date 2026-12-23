package onedocument_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// A template is filled and written in any format its kind converts to.
func ExampleRenderTemplate_pdf() {
	dir, remove := folder()
	defer remove()
	path := filepath.Join(dir, "invoice.docx")
	if err := letter(path, "Total: {{ total }}"); err != nil {
		fmt.Println(err)
		return
	}
	out := filepath.Join(dir, "invoice.pdf")
	// Without this option the fonts of the machine are used.
	_, err := onedocument.RenderTemplate(path, map[string]any{"total": 12}, out, onedocument.WithFonts(exampleFonts()))
	if err != nil {
		fmt.Println(err)
		return
	}
	text, err := os.ReadFile(out)
	fmt.Println(strings.HasPrefix(string(text), "%PDF-"), err)
	// Output:
	// true <nil>
}

func TestRenderTemplateConverts(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "t.docx")
	if err := letter(doc, "Dear {{ name }},"); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"name": "Ada", "qty": 2}
	fonts := onedocument.WithFonts(exampleFonts())
	for name, start := range map[string]string{
		"out.pdf": "%PDF-", "out.png": "\x89PNG", "out.txt": "Dear Ada,", "out.odt": "PK", "out.xml": "<?xml",
	} {
		out := filepath.Join(dir, name)
		if _, err := onedocument.RenderTemplate(doc, data, out, fonts); err != nil {
			t.Error(name, err)
			continue
		}
		if got, err := os.ReadFile(out); err != nil || !strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(string(got), "\ufeff")), start) {
			t.Errorf("%s: %.40q %v", name, got, err)
		}
	}
	if _, err := onedocument.RenderTemplate(doc, data, filepath.Join(dir, "out.csv"), fonts); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("a document as CSV:", err)
	}

	// A converted workbook holds the results of its formulas.
	sheet := filepath.Join(dir, "t.xlsx")
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	if err := errors.Join(s.Cell("A1").SetString("{{ qty }}"), s.Cell("B1").SetFormula("=A1*10"), wb.SaveFile(sheet)); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.csv")
	if _, err := onedocument.RenderTemplate(sheet, data, out); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(out); err != nil || strings.TrimSpace(strings.TrimPrefix(string(got), "\ufeff")) != "2,20" {
		t.Errorf("%q %v", got, err)
	}
}

// What is made from an encrypted template follows the rule of WithPassword.
func TestFromEncryptedTemplate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.docx")
	if err := letter(path, "Dear {{ name }},"); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := officecrypt.EncryptBytes(plain, "secret", officecrypt.WithSpinCount(1000))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"name": "Ada"}
	if _, err := onedocument.RenderTemplate(path, data, filepath.Join(dir, "no.docx")); !errors.Is(err, diag.ErrPassword) {
		t.Error("without a password:", err)
	}
	password, open := onedocument.WithPassword("secret"), onedocument.WithoutEncryption()
	for _, test := range []struct {
		name      string
		opts      []onedocument.Option
		encrypted bool
		refused   bool
	}{
		{"kept.docx", nil, true, false},
		{"kept", nil, true, false},
		{"kept.odt", nil, true, false},
		{"open.docx", []onedocument.Option{open}, false, false},
		{"words.txt", nil, false, false},
		{"pages.pdf", []onedocument.Option{onedocument.WithFonts(exampleFonts())}, false, false},
		{"words.md", nil, false, true},
		{"flat.xml", nil, false, true},
		{"open.md", []onedocument.Option{open}, false, false},
	} {
		out := filepath.Join(dir, test.name)
		_, err := onedocument.RenderTemplate(path, data, out, append(test.opts, password)...)
		if test.refused {
			if !errors.Is(err, diag.ErrUnsupported) {
				t.Error(test.name, err)
			}
			continue
		}
		if err != nil {
			t.Error(test.name, err)
			continue
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Error(test.name, err)
			continue
		}
		// An encrypted package is a compound file; an encrypted OpenDocument
		// package is a zip whose text needs the password.
		if filepath.Ext(test.name) == ".odt" {
			if _, err := onedocument.OpenBytes(got); !errors.Is(err, diag.ErrPassword) {
				t.Error(test.name, "is not encrypted:", err)
			}
		} else if enc := bytes.HasPrefix(got, []byte{0xD0, 0xCF}); enc != test.encrypted {
			t.Error(test.name, "encrypted:", enc)
		}
	}
}
