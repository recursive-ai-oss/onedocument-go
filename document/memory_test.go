package document_test

import (
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

// Runs that look alike share their resolved formatting.
func TestMemoryOfRunFormats(t *testing.T) {
	const n = 20_000
	d := document.New()
	s, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Node().PrependXML("<w:p>" + strings.Repeat("<w:r><w:t>x </w:t></w:r>", n) + "</w:p>"); err != nil {
		t.Fatal(err)
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	runs := 0
	for p := range s.Paragraphs() {
		for r := range p.Runs() {
			_ = r.Format()
			runs++
		}
	}
	per := (heap() - before) / n
	runtime.KeepAlive(d)
	t.Logf("%d bytes a run", per)
	if runs < n || per > 200 {
		t.Errorf("%d runs, %d bytes each", runs, per)
	}
}

// Paragraphs that look alike share their resolved formatting.
func TestMemoryOfParagraphFormats(t *testing.T) {
	const n = 20_000
	d := document.New()
	s, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Node().PrependXML(strings.Repeat("<w:p/>", n)); err != nil {
		t.Fatal(err)
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	paragraphs := 0
	for p := range s.Paragraphs() {
		_ = p.Format()
		paragraphs++
	}
	per := (heap() - before) / n
	runtime.KeepAlive(d)
	t.Logf("%d bytes a paragraph", per)
	if paragraphs < n || per > 300 {
		t.Errorf("%d paragraphs, %d bytes each", paragraphs, per)
	}
}
