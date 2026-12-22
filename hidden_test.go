package onedocument_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/redact"
)

const memo = `{\rtf1\ansi{\info{\author Sandpiper}}\pard Marmalade {\v Curlew}{Quillfeather}\par}`

func TestSanitizeAndRedactOtherFormats(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "memo.rtf")
	if err := os.WriteFile(in, []byte(memo), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := onedocument.Inspect(in)
	if err != nil || !found.Converted || found.Format != format.RTF || len(found.Findings) == 0 {
		t.Fatal(err, found)
	}
	out := filepath.Join(dir, "memo.docx")
	report, err := onedocument.Sanitize(in, out)
	if err != nil || !report.Converted || report.OutputFormat != format.DOCX {
		t.Fatal(err, report)
	}
	text, err := onedocument.ExtractText(out)
	if err != nil || !strings.Contains(text, "Marmalade") || strings.Contains(text, "Curlew") {
		t.Fatal(err, text)
	}
	plan := redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}, Mark: "-"}
	if r, err := onedocument.Redact(in, out, plan); err != nil || !r.Verified || !r.Converted {
		t.Fatal(err, r)
	}
	if text, err := onedocument.ExtractText(out); err != nil || strings.Contains(text, "Quillfeather") {
		t.Fatal(err, text)
	}
	// The result is a package, whatever the source was.
	if _, err := onedocument.Sanitize(in, filepath.Join(dir, "clean.rtf")); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
	if _, err := onedocument.Redact(in, filepath.Join(dir, "clean.rtf"), plan); !errors.Is(err, diag.ErrUnsupported) {
		t.Error(err)
	}
}

func ExampleRedact() {
	dir, _ := os.MkdirTemp("", "example")
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "memo.rtf"), filepath.Join(dir, "memo.docx")
	_ = os.WriteFile(in, []byte(memo), 0o600)
	_, err := onedocument.Redact(in, out, redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}, Mark: "[gone]"})
	if errors.Is(err, redact.ErrNotVerified) {
		// Nothing was written.
		return
	}
	text, _ := onedocument.ExtractText(out)
	fmt.Println(strings.TrimSpace(text))
	// Output: Marmalade Curlew[gone]
}

func ExampleSanitize() {
	dir, _ := os.MkdirTemp("", "example")
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "memo.rtf"), filepath.Join(dir, "memo.docx")
	_ = os.WriteFile(in, []byte(memo), 0o600)
	report, err := onedocument.Sanitize(in, out)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(report.InputFormat, report.OutputFormat)
	// Output: rtf docx
}

func ExampleInspect() {
	dir, _ := os.MkdirTemp("", "example")
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "memo.rtf")
	_ = os.WriteFile(in, []byte(memo), 0o600)
	found, err := onedocument.Inspect(in)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range found.Findings {
		fmt.Println(f.Category)
	}
	// Output:
	// properties
	// hidden-text
}

func ExampleConverter() {
	found, err := inspect.Inspect([]byte(memo), inspect.WithConverter(onedocument.Converter()))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(found.Converted)
	// Output: true
}
