package onedocument

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// What a reader could not keep is told by the file, and by a conversion
// together with what the writer could not keep.
func TestLossesOfReading(t *testing.T) {
	was := codecs[format.CSV]
	defer func() { codecs[format.CSV] = was }()
	codecs[format.CSV] = codec{save: was.save, open: func(ctx context.Context, f *File, r io.ReaderAt, size int64) error {
		err := was.open(ctx, f, r, size)
		f.losses = &diag.LossReport{}
		f.losses.Add("test.read", diag.Omitted, diag.Location{}, "left out")
		return err
	}}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.csv")
	if err := os.WriteFile(in, []byte("a,b\n1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(in)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.Losses().Losses()); n != 1 {
		t.Errorf("the file reports %d losses, want 1", n)
	}
	f.Close()
	for out, want := range map[string][]string{"out.xlsx": {"test.read"}, "out.txt": {"test.read", "text.formatting"}} {
		report, err := Convert(in, filepath.Join(dir, out))
		if err != nil {
			t.Fatal(out, err)
		}
		var got []string
		for _, l := range report.Losses() {
			got = append(got, l.Code)
		}
		if len(got) != len(want) || got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
			t.Errorf("%s: losses %q, want %q", out, got, want)
		}
	}
}

func TestRenderWorkbookTemplate(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.xlsx"), filepath.Join(dir, "out.xlsx")
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	if err := s.Cell("A1").SetString("{{ name }}"); err != nil {
		t.Fatal(err)
	}
	if err := wb.SaveFile(in); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderTemplate(in, map[string]any{"name": "Ada"}, out); err != nil {
		t.Fatal(err)
	}
	got, err := spreadsheet.OpenFile(out)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	if text := got.SheetAt(0).Cell("A1").Text(); text != "Ada" {
		t.Errorf("A1 holds %q, want %q", text, "Ada")
	}
}
