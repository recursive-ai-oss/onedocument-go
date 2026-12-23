package bench

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteInputs writes, into the folder BENCH_INPUTS names, the files the
// other side of the comparison reads and, into BENCH_SOURCES, the sources from
// which the files under testdata are made.
func TestWriteInputs(t *testing.T) {
	write := func(dir, name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if dir := os.Getenv("BENCH_SOURCES"); dir != "" {
		write(dir, "text.docx", cached("docx", wordDocument))
		write(dir, "sheet.xlsx", cached("xlsx-report", func() []byte { return valueWorkbook(1000) }))
		write(dir, "deck.fodp", flatDeck(100))
	}
	dir := os.Getenv("BENCH_INPUTS")
	if dir == "" {
		return
	}
	fileInputs(t, dir)
	write(dir, "stream.xlsx", cached("xlsx-stream", func() []byte { return valueWorkbook(streamRows) }))
	write(dir, "edit.xlsx", cached("xlsx-edit", func() []byte { return valueWorkbook(editRows) }))
	write(dir, "values.xls", cached("xls", func() []byte { return xlsWorkbook(xlsRows) }))
	// What a reader of values.xls must have seen.
	write(dir, "values.digest", []byte(valueDigest(xlsRows).String()))
	write(dir, "values.xlsb", xlsbWorkbook(t))
	write(dir, "calc.xlsx", cached("calc", func() []byte { return calcWorkbook(calcRows) }))
	write(dir, "edit.docx", cached("docx", wordDocument))
	write(dir, "template.docx", cached("template2", func() []byte { return templateDocument("{{ ", " }}") }))
	write(dir, "import.md", cached("md", markdownText))
}
