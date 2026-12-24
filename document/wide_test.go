package document_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

// Past a few elements, sections, marks of a paragraph and cells of a row are
// looked up in what is read once. The answers are those of reading each time.
func TestManySectionsDivideTheBody(t *testing.T) {
	for _, n := range []int{3, 40} {
		body := ""
		for i := range n {
			body += `<w:p><w:r><w:t>a` + strconv.Itoa(i) + `</w:t></w:r></w:p><w:p><w:pPr><w:sectPr/></w:pPr><w:r><w:t>b` + strconv.Itoa(i) + `</w:t></w:r></w:p>`
		}
		d := open(t, parts(t, map[string]string{"body": body}))
		sections, err := d.Sections()
		if err != nil {
			t.Fatal(err)
		}
		if len(sections) != n+1 {
			t.Fatalf("%d sections", len(sections))
		}
		for i, s := range sections {
			var got []string
			for b := range s.Blocks() {
				if p, ok := b.(document.Paragraph); ok {
					got = append(got, p.Text())
				}
			}
			want := []string{"a" + strconv.Itoa(i), "b" + strconv.Itoa(i)}
			if i == n {
				want = nil
			}
			if !slices.Equal(got, want) {
				t.Errorf("section %d of %d: %v", i, n, got)
			}
			if _, ok := s.Header(document.DefaultHeader); ok {
				t.Error("a header out of nothing")
			}
		}
	}
}

func TestBookmarksOfALongParagraph(t *testing.T) {
	for _, n := range []int{3, 200} {
		body := `<w:p>`
		for i := range n {
			id := strconv.Itoa(i)
			body += `<w:bookmarkStart w:id="` + id + `" w:name="m` + id + `"/><w:r><w:t>` + id + `;</w:t></w:r><w:bookmarkEnd w:id="` + id + `"/>`
		}
		d := open(t, parts(t, map[string]string{"body": body + `</w:p>`}))
		marks, err := d.Bookmarks()
		if err != nil {
			t.Fatal(err)
		}
		if len(marks) != n {
			t.Fatalf("%d bookmarks", len(marks))
		}
		at := 0
		for i, m := range marks {
			want := strconv.Itoa(i) + ";"
			from, to, ok := m.Range()
			if !ok || from.Offset != at || to.Offset != at+len(want) || m.Text() != want {
				t.Errorf("bookmark %d of %d: %d to %d %q", i, n, from.Offset, to.Offset, m.Text())
			}
			at += len(want)
		}
	}
}

func TestCellsOfAWideRow(t *testing.T) {
	body := `<w:tbl><w:tr>` + strings.Repeat(`<w:tc><w:p/></w:tc>`, 100) + `<w:tblPrEx><w:shd w:val="clear" w:fill="FF0000"/></w:tblPrEx></w:tr></w:tbl>`
	d := open(t, parts(t, map[string]string{"body": body}))
	sections, err := d.Sections()
	if err != nil {
		t.Fatal(err)
	}
	for b := range sections[0].Blocks() {
		for row := range b.(document.Table).Rows() {
			for c := range row.Cells() {
				if got := c.Format().Fill; string(got) != "FF0000" {
					t.Fatalf("fill %q", got)
				}
			}
		}
	}
}

// A marker between paragraphs gives the next one, or the end of the one
// before.
func TestBookmarkAroundParagraphs(t *testing.T) {
	body := `<w:p><w:r><w:t>one</w:t></w:r></w:p><w:bookmarkStart w:id="0" w:name="m"/><w:p><w:r><w:t>two</w:t></w:r></w:p><w:bookmarkEnd w:id="0"/><w:p/>`
	d := open(t, parts(t, map[string]string{"body": body}))
	marks, err := d.Bookmarks()
	if err != nil || len(marks) != 1 {
		t.Fatal(marks, err)
	}
	from, to, ok := marks[0].Range()
	if !ok || from.Paragraph.Text() != "two" || from.Offset != 0 || to.Paragraph.Text() != "two" || to.Offset != 3 {
		t.Errorf("%q %d to %q %d", from.Paragraph.Text(), from.Offset, to.Paragraph.Text(), to.Offset)
	}
}
