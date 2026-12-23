package onedocument_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/template"
)

// One template is filled once and saved in two formats.
func Example_oneTemplateTwoFormats() {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "letter-template.docx")
	if err := letter(path, "Dear {{ name }},"); err != nil {
		fmt.Println(err)
		return
	}

	t, err := template.Open(path)
	if err != nil {
		fmt.Println(err)
		return
	}
	var filled bytes.Buffer
	if _, err := t.Render(&filled, map[string]any{"name": "Ada"}); err != nil {
		fmt.Println(err)
		return
	}
	f, err := onedocument.OpenBytes(filled.Bytes(), onedocument.WithFonts(exampleFonts()))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	for _, name := range []string{"letter.docx", "letter.pdf"} {
		if _, err := f.SaveFile(filepath.Join(dir, name)); err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(name)
	}
	// Output:
	// letter.docx
	// letter.pdf
}
