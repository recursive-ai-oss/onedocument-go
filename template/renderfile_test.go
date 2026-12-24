package template_test

import (
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/template"
)

type panics struct{}

func (panics) MarshalText() ([]byte, error) { panic("no text") }

func TestRenderFilePanicKeepsTheFile(t *testing.T) {
	tm, err := template.ParseText("{{ name }}")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the data was not read")
			}
		}()
		tm.RenderFile(path, map[string]any{"name": panics{}})
	}()
	if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
		t.Errorf("the file holds %q, %v", b, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("left: %v, %v", entries, err)
	}
}
