package docs_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/biff"
	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout/pages"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
	"recursiveai.org/go/onedocument/sign"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// The key and certificates the code about signatures uses.
var (
	key        crypto.Signer
	cert, root *x509.Certificate
	crl        []byte
)

// names are the sheets and names of a workbook that has none.
var names noNames

type noNames struct{}

func (noNames) TokenSheet(int) (calc.SheetSpec, bool) { return calc.SheetSpec{}, false }

func (noNames) TokenName(int) (calc.SheetSpec, string, bool) { return calc.SheetSpec{}, "", false }

func (noNames) TokenExternName(int, int) (calc.SheetSpec, string, bool) {
	return calc.SheetSpec{}, "", false
}

func (noNames) TokenTable(int) (string, []string, bool) { return "", nil, false }

// column is A1:A3 holding 1, 2 and 3.
type column struct{}

func (column) Cell(c calc.Cell) calc.Value {
	if c.Column == 1 && c.Row <= 3 {
		return calc.NumberValue(float64(c.Row))
	}
	return calc.Value{}
}

func (g column) Cells(a calc.Area, visit func(int, int, calc.Value) bool) {
	for row := a.Row1; row <= min(a.Row2, 3) && a.Column1 == 1; row++ {
		if !visit(row, 1, g.Cell(calc.Cell{Row: row, Column: 1})) {
			return
		}
	}
}

// Every block of Go in the pages and in the package comments is compiled and
// run as part of a test file.
func TestCodeIsTested(t *testing.T) {
	var tests strings.Builder
	blocks := map[string][]string{}
	fence := regexp.MustCompile("(?ms)^```go\n(.*?)^```")
	err := filepath.WalkDir("..", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".go") && filepath.Dir(path) != filepath.Join("..", "docs") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		switch {
		case strings.HasSuffix(path, "_test.go"):
			tests.WriteString(trimmed(text))
		case strings.HasSuffix(path, ".md"):
			for _, m := range fence.FindAllStringSubmatch(text, -1) {
				blocks[path] = append(blocks[path], m[1])
			}
		default:
			blocks[path] = append(blocks[path], commentCode(text)...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	all := tests.String()
	for path, list := range blocks {
		for _, b := range list {
			// The layout packages are imported under other names beside the
			// painting packages.
			found := strings.Contains(all, trimmed(b)) ||
				strings.Contains(all, trimmed(strings.NewReplacer("pages.Layout", "lpages.Layout", "slides.Layout", "lslides.Layout", "sheets.Layout", "lsheets.Layout").Replace(b)))
			if !found {
				t.Errorf("%s: no test holds this code:\n%s", path, b)
			}
		}
	}
}

// commentCode returns the blocks of Go in the package comment of a source
// file: the indented blocks that declare a variable.
func commentCode(source string) []string {
	var blocks []string
	var doc, block []string
	for _, line := range strings.Split(source, "\n") {
		if strings.HasPrefix(line, "//") {
			doc = append(doc, line)
			continue
		}
		if strings.HasPrefix(line, "package ") {
			break
		}
		doc = nil
	}
	for _, line := range append(doc, "// end") {
		code, indented := strings.CutPrefix(line, "//\t")
		if indented || line == "//" && block != nil {
			if indented {
				block = append(block, code)
			}
			continue
		}
		if b := strings.Join(block, "\n"); strings.Contains(b, ":=") && !strings.Contains(b, "…") {
			blocks = append(blocks, b)
		}
		block = nil
	}
	return blocks
}

// trimmed is text without indentation and blank lines.
func trimmed(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func TestCodeRuns(t *testing.T) {
	bench, err := filepath.Abs(filepath.Join("..", "bench", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := inputs(bench); err != nil {
		t.Fatal(err)
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	// Some of the code lays out with the fonts of the machine, and fails on one
	// that has none.
	_, err = pages.Layout(document.New())
	noFonts := errors.Is(err, diag.ErrUnsupported)
	for _, s := range snippets {
		stdout := os.Stdout
		os.Stdout = null
		err := s.run()
		os.Stdout = stdout
		if err != nil && !(noFonts && errors.Is(err, diag.ErrUnsupported)) {
			t.Errorf("%s: %v", s.name, err)
		}
	}
}

// inputs makes the files the code reads, in the working directory.
func inputs(bench string) error {
	write := func(name string, data []byte) error { return os.WriteFile(name, data, 0o600) }
	copied := func(from, to string) error {
		data, err := os.ReadFile(filepath.Join(bench, from))
		if err != nil {
			return err
		}
		return write(to, data)
	}
	paragraph := func(name, text, field string) (*document.Document, error) {
		d := document.New()
		body, err := d.Body()
		if err != nil {
			return nil, err
		}
		p, err := body.AddParagraph(text)
		if err != nil {
			return nil, err
		}
		if field != "" {
			if _, err := p.AddField(field, ""); err != nil {
				return nil, err
			}
		}
		return d, d.SaveFile(name)
	}
	report, err := paragraph("report.docx", "Draft report", "")
	if err != nil {
		return err
	}
	if _, err := paragraph("invoice-template.docx", "Dear {{ customer }},", ""); err != nil {
		return err
	}
	if _, err := paragraph("letter.docx", "Dear ", "MERGEFIELD Name"); err != nil {
		return err
	}
	if _, err := paragraph("memo.docx", "Ask Quillfeather.", ""); err != nil {
		return err
	}
	if _, err := odt.WriteFile("in.odt", report); err != nil {
		return err
	}
	if _, err := rtfdoc.WriteFile("in.rtf", report); err != nil {
		return err
	}

	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	if err := sheet.SetName("Sales"); err != nil {
		return err
	}
	sheet.Cell("A1").SetString("Region")
	sheet.Cell("B1").SetString("Sales")
	sheet.Cell("B2").SetNumber(100)
	if err := wb.SaveFile("book.xlsx"); err != nil {
		return err
	}
	if _, err := xlsb.WriteFile("book.xlsb", wb); err != nil {
		return err
	}
	if _, err := biff.WriteFile("old.xls", wb); err != nil {
		return err
	}
	if _, err := ods.WriteFile("in.ods", wb); err != nil {
		return err
	}

	deck := presentation.New()
	slide, err := deck.AddSlide(deck.Layout("Title and Content"))
	if err != nil {
		return err
	}
	if err := slide.SetTitle("Results"); err != nil {
		return err
	}
	if err := deck.SaveFile("deck.pptx"); err != nil {
		return err
	}
	if _, err := odp.WriteFile("in.odp", deck); err != nil {
		return err
	}

	if err := copied("text.doc", "old.doc"); err != nil {
		return err
	}
	if err := copied("deck.ppt", "old.ppt"); err != nil {
		return err
	}
	if err := write("data.csv", []byte("Region,Sales\nEast,100\n")); err != nil {
		return err
	}
	if err := write("old-word.xml", []byte(`<?xml version="1.0"?><w:wordDocument xmlns:w="http://schemas.microsoft.com/office/word/2003/wordml"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p></w:body></w:wordDocument>`)); err != nil {
		return err
	}
	if err := write("old-excel.xml", []byte(`<?xml version="1.0"?><Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet" xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet"><Worksheet ss:Name="S"><Table><Row><Cell><Data ss:Type="String">Hello</Data></Cell></Row></Table></Worksheet></Workbook>`)); err != nil {
		return err
	}
	if err := os.Mkdir("fonts", 0o700); err != nil {
		return err
	}
	if err := write("fonts/test.ttf", testfont.Build("Calibri")); err != nil {
		return err
	}
	if err := write("fonts/math.ttf", testfont.BuildMath("Test Math")); err != nil {
		return err
	}
	return authority(report)
}

// authority makes a root, a certificate under it for signing, the root's
// empty revocation list and a signed contract.
func authority(contract *document.Document) error {
	now := time.Now()
	issue := func(serial int64, name string, ca bool, parent *x509.Certificate, signer crypto.Signer) (*x509.Certificate, crypto.Signer, error) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
			SubjectKeyId: []byte{byte(serial)}}
		if ca {
			template.IsCA, template.BasicConstraintsValid = true, true
			template.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
			parent, signer = template, k
		}
		der, err := x509.CreateCertificate(rand.Reader, template, parent, k.Public(), signer)
		if err != nil {
			return nil, nil, err
		}
		c, err := x509.ParseCertificate(der)
		return c, k, err
	}
	ca, caKey, err := issue(1, "Root", true, nil, nil)
	if err != nil {
		return err
	}
	root = ca
	if cert, key, err = issue(2, "Ada", false, ca, caKey); err != nil {
		return err
	}
	crl, err = x509.CreateRevocationList(rand.Reader, &x509.RevocationList{Number: big.NewInt(1),
		ThisUpdate: now.Add(-time.Minute), NextUpdate: now.Add(time.Hour)}, ca, caKey)
	if err != nil {
		return err
	}
	var plain bytes.Buffer
	if _, err := contract.WriteTo(&plain); err != nil {
		return err
	}
	signed, err := sign.Sign(plain.Bytes(), key, cert)
	if err != nil {
		return err
	}
	return os.WriteFile("contract.docx", signed, 0o600)
}
