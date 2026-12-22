package document_test

import (
	"fmt"
	"time"

	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_Fields() {
	d, p := example("Page ")
	p.AddField(` PAGE \* roman `, "ii")
	fields, _ := d.Fields()
	for _, f := range fields {
		format, _ := f.Code().Switch("*")
		fmt.Println(f.Type(), format, f.Result())
		f.SetResult("iii")
	}
	fmt.Println(p.Text())
	// Output:
	// PAGE roman ii
	// Page iii
}

func ExampleDocument_Bookmarks() {
	d, p := example("Terms and conditions")
	p.AddBookmark("terms")
	p.AddHyperlink(" (see above)", "#terms")
	marks, _ := d.Bookmarks()
	for _, b := range marks {
		fmt.Printf("%s: %s\n", b.Name, b.Text())
	}
	for _, l := range p.Hyperlinks() {
		fmt.Printf("%q -> %s\n", l.Text(), l.Target().Anchor)
	}
	// Output:
	// terms: Terms and conditions
	// " (see above)" -> terms
}

func ExampleDocument_AddFootnote() {
	d, p := example("A claim.")
	d.AddFootnote(document.Position{Paragraph: p, Offset: p.Len()}, "The source.")
	for _, note := range d.Footnotes() {
		fmt.Println(note.ID(), note.Text())
	}
	sections, _ := d.Sections()
	fmt.Println(sections[0].FootnoteNumbering().Format)
	// Output:
	// 1 The source.
	// decimal
}

func ExampleDocument_Comments() {
	d, p := example("Ship on Friday.")
	when := time.Date(2024, 5, 1, 9, 0, 0, 0, time.UTC)
	c, _ := p.AddComment(document.CommentInfo{Author: "Ann", Date: when}, "Which Friday?")
	c.Reply(document.CommentInfo{Author: "Bo", Date: when}, "This one.")
	c.SetDone(true)
	for _, c := range d.Comments() {
		_, reply := c.Parent()
		fmt.Printf("%s: %s (on %q, reply %v, done %v)\n", c.Info().Author, c.Text(), c.AnchorText(), reply, c.Done())
	}
	// Output:
	// Ann: Which Friday? (on "Ship on Friday.", reply false, done true)
	// Bo: This one. (on "Ship on Friday.", reply true, done false)
}

func ExampleDocument_ContentControls() {
	d, p := example("Status: ")
	p.AddContentControl(document.ControlDefinition{Type: document.DropDownControl, Tag: "status",
		Items: []document.ListItem{{Display: "Open", Value: "o"}, {Display: "Closed", Value: "c"}}}, "Open")
	controls, _ := d.ContentControls()
	for _, c := range controls {
		c.Select(1)
		fmt.Println(c.Tag(), c.Type(), c.Level(), c.Text())
	}
	fmt.Println(p.Text())
	// Output:
	// status dropDown inline Closed
	// Status: Closed
}

func ExampleDocument_Protect() {
	d, _ := example("Do not change.")
	d.Protect("readOnly", document.ProtectOptions{Password: "sample"})
	p, _ := d.Protection()
	fmt.Println(p.Edit, p.Enforced, p.HasPassword, d.CheckProtectionPassword("sample") == nil)
	// Output:
	// readOnly true true true
}

func ExampleDocument_Settings() {
	d := document.New()
	d.SetSettings(document.SettingsProperties{TrackRevisions: document.Set(true)})
	d.SetVariable("client", "Acme")
	fmt.Println(d.Settings().TrackRevisions)
	for name, value := range d.Variables() {
		fmt.Println(name, value)
	}
	// Output:
	// true
	// client Acme
}

func ExampleRun_Unset() {
	_, p := example("")
	r, _ := p.AddRun("text")
	r.SetFormat(document.RunProperties{Bold: document.Set(true), Italic: document.Set(true)})
	r.Unset(document.RunBold)
	fmt.Println(r.Direct().Bold.IsSet(), r.Direct().Italic.IsSet())
	// Output:
	// false true
}
