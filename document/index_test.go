package document_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/document"
)

// Adding and finding many items does not walk the document once for each.
func TestItemsInBulk(t *testing.T) {
	d := document.New()
	body, _ := d.Body()
	start := time.Now()
	const n = 1500
	var comments []*document.Comment
	for i := range n {
		p, err := body.AddParagraph("text")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.AddBookmark(fmt.Sprintf("mark%d", i)); err != nil {
			t.Fatal(err)
		}
		c, err := p.AddComment(document.CommentInfo{Author: "A"}, "c")
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 1 {
			if c, err = comments[i-1].Reply(document.CommentInfo{Author: "B"}, "r"); err != nil {
				t.Fatal(err)
			}
		}
		comments = append(comments, c)
		if _, err := p.AddContentControl(document.ControlDefinition{Tag: "t"}, "x"); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range comments {
		if b, ok := d.Bookmark(fmt.Sprintf("MARK%d", i)); !ok || !strings.EqualFold(b.Name, fmt.Sprintf("mark%d", i)) {
			t.Fatal("bookmark", i, ok)
		}
		parent, ok := c.Parent()
		if ok != (i%2 == 1) || ok && parent.ID() != comments[i-1].ID() {
			t.Fatal("parent", i, ok)
		}
	}
	// Far above what the work takes, and far below what a walk for each does.
	if took := time.Since(start); took > 40*time.Second {
		t.Error("took", took)
	}
	t.Log(time.Since(start))
}

// Lookups follow removals and renames made after the index was built.
func TestItemsAfterEdits(t *testing.T) {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("one")
	first, err := p.AddBookmark("a")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Bookmark("a"); ok {
		t.Error("a removed bookmark is found")
	}
	if _, err := p.AddBookmark("a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Bookmark("a"); !ok {
		t.Error("the new bookmark is not found")
	}
	for n := range p.Node().Elements() {
		if n.LocalName() == "bookmarkStart" {
			if err := n.SetAttr("http://schemas.openxmlformats.org/wordprocessingml/2006/main", "name", "b"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, ok := d.Bookmark("b"); !ok {
		t.Error("a renamed bookmark is not found")
	}
	if _, ok := d.Bookmark("a"); ok {
		t.Error("the old name is found")
	}
}

func TestRejectDropsDefinitions(t *testing.T) {
	body := `<w:p><w:r><w:t>kept</w:t></w:r><w:ins w:id="9" w:author="A"><w:r><w:footnoteReference w:id="1"/></w:r><w:r><w:commentReference w:id="0"/></w:r></w:ins></w:p>`
	data := parts(t, map[string]string{
		"body":      body,
		"footnotes": `<w:footnote w:id="1"><w:p><w:r><w:t>note</w:t></w:r></w:p></w:footnote>`,
		"comments":  `<w:comment w:id="0"><w:p><w:r><w:t>remark</w:t></w:r></w:p></w:comment>`,
	})
	d := open(t, data)
	if len(d.Footnotes()) != 1 || len(d.Comments()) != 1 {
		t.Fatal("the input lacks its note or comment")
	}
	if err := d.RejectAll(); err != nil {
		t.Fatal(err)
	}
	if n, c := len(d.Footnotes()), len(d.Comments()); n != 0 || c != 0 {
		t.Error("left behind", n, c)
	}
}

func TestSetTextDropsLinks(t *testing.T) {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("see ")
	if _, err := p.AddHyperlink("there", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	rels, _ := p.Part().Relationships()
	before := 0
	for r := range rels.All() {
		if r.External {
			before++
		}
	}
	if err := p.SetText("nothing"); err != nil {
		t.Fatal(err)
	}
	for r := range rels.All() {
		if r.External {
			t.Error("the relationship stays", r.Target)
		}
	}
	if before != 1 {
		t.Error("links before", before)
	}
}
