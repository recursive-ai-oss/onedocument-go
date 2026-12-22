package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
)

// The extension documents, in the order their schemas are read.
var extensionDocs = []string{"MS-DOCX", "MS-XLSX", "MS-PPTX", "MS-ODRAWXML", "MS-OFFMACRO2"}

type pin struct{ sum, name string }

func readPins(file string) ([]pin, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var pins []pin
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] != "#" {
			pins = append(pins, pin{f[0], f[1]})
		}
	}
	return pins, nil
}

func zipFiles(data []byte) (map[string][]byte, error) {
	lim := diag.Limits{}.WithDefaults()
	r, err := zipio.NewReader(bytes.NewReader(data), int64(len(data)), lim)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, e := range r.Entries() {
		b, err := e.ReadAll()
		if err != nil {
			return nil, err
		}
		files[e.Name] = b
	}
	return files, nil
}

// extract verifies the documents in dir against the pins and writes their
// schemas below out.
func extract(dir, pinFile, out string) error {
	pins, err := readPins(pinFile)
	if err != nil {
		return err
	}
	docs := map[string][]byte{}
	for _, p := range pins {
		data, err := os.ReadFile(filepath.Join(dir, p.name))
		if err != nil {
			return err
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != p.sum {
			return fmt.Errorf("%s: SHA-256 differs from the pin", p.name)
		}
		docs[p.name] = data
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	write := func(name string, data []byte) error {
		name = filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		return os.WriteFile(name, data, 0o644)
	}
	sets := map[string]string{"ECMA-376-1_": "strict", "ECMA-376-2_": "opc", "ECMA-376-4_": "transitional"}
	var names []string
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for prefix, set := range sets {
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			outer, err := zipFiles(docs[name])
			if err != nil {
				return err
			}
			for inner, data := range outer {
				if !strings.Contains(inner, "XMLSchema") {
					continue
				}
				schemas, err := zipFiles(data)
				if err != nil {
					return err
				}
				for file, data := range schemas {
					if err := write(path.Join(set, path.Base(file)), data); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, doc := range extensionDocs {
		var data []byte
		for _, name := range names {
			if strings.HasPrefix(name, doc+"-") {
				data = docs[name]
			}
		}
		if data == nil {
			return errors.New("no pinned document for " + doc)
		}
		schemas, err := documentSchemas(data)
		if err != nil {
			return fmt.Errorf("%s: %w", doc, err)
		}
		for i, s := range schemas {
			if err := write(path.Join("microsoft", doc, fmt.Sprintf("%02d-%s.xsd", i+1, fileName(s))), s); err != nil {
				return err
			}
		}
	}
	return nil
}

var (
	schemaStart     = regexp.MustCompile(`<(xsd|xs):schema\b`)
	schemaEnd       = regexp.MustCompile(`</(xsd|xs):schema>`)
	targetNamespace = regexp.MustCompile(`targetNamespace\s*=\s*"([^"]*)"`)
	nonWord         = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

func fileName(schema []byte) string {
	m := targetNamespace.FindSubmatch(schema)
	if m == nil {
		return "schema"
	}
	s := string(m[1])
	s = strings.TrimPrefix(s, "http://schemas.microsoft.com/office/")
	s = strings.TrimPrefix(s, "http://schemas.openxmlformats.org/")
	return strings.ToLower(nonWord.ReplaceAllString(s, "-"))
}

// documentSchemas returns the schemas printed in the paragraphs of style "Code"
// of a specification.
func documentSchemas(docx []byte) ([][]byte, error) {
	files, err := zipFiles(docx)
	if err != nil {
		return nil, err
	}
	doc, err := markup.Parse(files["word/document.xml"])
	if err != nil {
		return nil, err
	}
	var schemas [][]byte
	var current []string
	for p := range doc.Root().Descendants() {
		if !p.Is(nsWML, "p") {
			continue
		}
		style, _ := p.Child(nsWML, "pPr").Child(nsWML, "pStyle").Attr(nsWML, "val")
		var line strings.Builder
		for n := range p.Descendants() {
			switch {
			case n.Is(nsWML, "t"):
				line.WriteString(n.Text())
			case n.Is(nsWML, "tab") && n.Parent().Is(nsWML, "r"):
				line.WriteByte('\t')
			case n.Is(nsWML, "br"), n.Is(nsWML, "cr"):
				line.WriteByte('\n')
			}
		}
		text := line.String()
		if current == nil && !(style == "Code" && schemaStart.MatchString(text)) {
			continue
		}
		current = append(current, text)
		if schemaEnd.MatchString(text) {
			s, err := repair([]byte(strings.Join(current, "\n") + "\n"))
			if err != nil {
				return nil, err
			}
			schemas = append(schemas, s)
			current = nil
		}
	}
	if current != nil {
		return nil, errors.New("a schema is not closed")
	}
	return schemas, nil
}

// repair makes the one correction a printed schema needs: [MS-OFFMACRO2] leaves
// out the ">" that closes the root start tag of one of them.
func repair(s []byte) ([]byte, error) {
	if _, err := markup.Parse(s); err == nil {
		return s, nil
	}
	root := schemaStart.FindIndex(s)[0]
	next := bytes.IndexByte(s[root+1:], '<') + root + 1
	at := len(bytes.TrimRight(s[:next], " \r\n\t"))
	if s[at-1] != '>' {
		s = append(s[:at:at], append([]byte(">"), s[at:]...)...)
	}
	_, err := markup.Parse(s)
	return s, err
}
