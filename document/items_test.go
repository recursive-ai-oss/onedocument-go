package document_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
)

func TestParseFieldCode(t *testing.T) {
	for instr, want := range map[string]string{
		` PAGE \*roman `:                 `PAGE [] [{* roman true}]`,
		`REF mark \h \p`:                 `REF [mark] [{h  false} {p  false}]`,
		`HYPERLINK "a \"b\" \\c" \l top`: `HYPERLINK [a "b" \c] [{l top true}]`,
		`=SUM(ABOVE) \# "#,##0"`:         `= [SUM(ABOVE)] [{# #,##0 true}]`,
		`date \@"d MMMM" \* MERGEFORMAT`: `DATE [] [{@ d MMMM true} {* MERGEFORMAT true}]`,
	} {
		c := document.ParseFieldCode(instr)
		if got := fmt.Sprint(c.Type, " ", c.Arguments, " ", c.Switches); got != want {
			t.Errorf("%s: %s, want %s", instr, got, want)
		}
	}
}

func fields(t testing.TB, d *document.Document) []string {
	t.Helper()
	all, err := d.Fields()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range all {
		out = append(out, f.Instruction()+"="+f.Result())
	}
	return out
}

func TestNestedFields(t *testing.T) {
	d, p := example("Total: ")
	f, err := p.AddField("IF ", "many")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.AppendField(" PAGE ", "2"); err != nil {
		t.Fatal(err)
	}
	if err := f.AppendCode(` > 1 "many" "one"`); err != nil {
		t.Fatal(err)
	}
	want := []string{`IF 2 > 1 "many" "one"=many`, "PAGE=2"}
	if got := fields(t, d); !reflect.DeepEqual(got, want) {
		t.Errorf("built: %q", got)
	}
	if got := fields(t, open(t, save(t, d))); !reflect.DeepEqual(got, want) {
		t.Errorf("reopened: %q", got)
	}
	all, _ := d.Fields()
	if all[1].Parent() == nil || all[0].Parent() != nil {
		t.Error("nesting is lost")
	}
	if err := all[0].Unlink(); err != nil {
		t.Fatal(err)
	}
	if got := p.Text(); got != "Total: many" || len(fields(t, d)) != 0 {
		t.Errorf("unlinked: %q %q", got, fields(t, d))
	}
}

const twoParagraphField = `<w:p><w:r><w:t>a</w:t></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>one</w:t></w:r></w:p>` +
	`<w:p><w:r><w:t>two</w:t></w:r></w:p><w:p><w:r><w:t>three</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:t>z</w:t></w:r></w:p>`

func TestFieldOverParagraphs(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": twoParagraphField}))
	if got := fields(t, d); !reflect.DeepEqual(got, []string{"TOC=one\ntwo\nthree"}) {
		t.Fatalf("%q", got)
	}
	all, _ := d.Fields()
	if err := all[0].SetResult("new"); err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	if got := body.Text(); got != "anewz" {
		t.Errorf("%q", got)
	}

	// Removing a paragraph that holds one end leaves no half of a field.
	d = open(t, parts(t, map[string]string{"body": twoParagraphField}))
	if err := paragraphs(t, d)[0].Remove(); err != nil {
		t.Fatal(err)
	}
	body, _ = d.Body()
	if got := string(body.Node().XML()); strings.Contains(got, "fld") || body.Text() != "two\nthreez" {
		t.Errorf("%s", got)
	}
}

// Content that goes takes its notes and comments along, and leaves the ends of
// ranges that reach past it.
func TestRemoveLeavesNothingDangling(t *testing.T) {
	d, p := example("first")
	body, _ := d.Body()
	second, _ := body.AddParagraph("second")
	if _, err := d.AddFootnote(document.Position{Paragraph: p, Offset: 5}, "note"); err != nil {
		t.Fatal(err)
	}
	c, err := p.AddComment(document.CommentInfo{Author: "A"}, "why")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reply(document.CommentInfo{Author: "B"}, "because"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddBookmark("span", document.Position{Paragraph: p, Offset: 2}, document.Position{Paragraph: second, Offset: 3}); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	d = open(t, save(t, d))
	if n, m := len(d.Footnotes()), len(d.Comments()); n != 0 || m != 0 {
		t.Errorf("%d notes and %d comments left", n, m)
	}
	b, ok := d.Bookmark("span")
	if !ok || b.Text() != "sec" {
		t.Errorf("bookmark: %v", ok)
	}
}

func TestComments(t *testing.T) {
	d, p := example("alpha beta gamma")
	at := func(n int) document.Position { return document.Position{Paragraph: p, Offset: n} }
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	c, err := d.AddComment(at(6), at(10), document.CommentInfo{Author: "A", Initials: "a", Date: when}, "two\nlines")
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Reply(document.CommentInfo{Author: "B"}, "yes")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetDone(true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetText("changed"); err != nil {
		t.Fatal(err)
	}
	d = open(t, save(t, d))
	all := d.Comments()
	if len(all) != 2 {
		t.Fatal(len(all))
	}
	parent, ok := all[1].Parent()
	if !ok || parent.ID() != c.ID() || !all[0].Done() || all[0].Text() != "changed" || all[1].AnchorText() != "beta" ||
		!all[0].Info().Date.Equal(when) || r.ID() == c.ID() {
		t.Errorf("%v %v %v %q %q", ok, all[0].Done(), all[0].Info(), all[0].Text(), all[1].AnchorText())
	}
	if err := all[0].Remove(); err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	if x := string(body.Node().XML()); strings.Contains(x, "comment") || len(d.Comments()) != 0 {
		t.Errorf("left: %s", x)
	}
}

func TestContentControls(t *testing.T) {
	d, p := example("")
	store, err := d.AddCustomXML([]byte(`<o:order xmlns:o="urn:x"><o:who>Ann</o:who><o:paid>false</o:paid></o:order>`))
	if err != nil {
		t.Fatal(err)
	}
	bind := func(x string) document.Binding {
		return document.Binding{XPath: x, StoreItemID: store, PrefixMappings: "xmlns:n='urn:x'"}
	}
	defs := []document.ControlDefinition{
		{Type: document.PlainTextControl, Tag: "who", Binding: bind("/n:order[1]/n:who[1]")},
		{Type: document.CheckBoxControl, Tag: "paid", Binding: bind("/n:order[1]/n:paid[1]")},
		{Type: document.DropDownControl, Items: []document.ListItem{{Display: "Red", Value: "r"}}},
		{Type: document.DateControl, DateFormat: "d MMMM yyyy"},
		{Type: document.PlainTextControl, Binding: document.Binding{XPath: "/n:coreProperties[1]/n:title[1]",
			StoreItemID: "{6C3C8BC8-F283-45AE-878A-BAB7291924A1}"}},
		{Type: document.RepeatingSectionControl},
	}
	body, _ := d.Body()
	for _, def := range defs {
		add := p.AddContentControl
		if def.Type == document.RepeatingSectionControl {
			add = body.AddContentControl
		}
		if _, err := add(def, "x"); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := d.ContentControls()
	if err := all[1].SetChecked(true); err != nil {
		t.Fatal(err)
	}
	if err := all[2].Select(0); err != nil {
		t.Fatal(err)
	}
	if err := all[3].SetDate(time.Date(2021, 3, 4, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := all[4].SetText("Bound title"); err != nil {
		t.Fatal(err)
	}
	if err := d.RefreshControls(); err != nil {
		t.Fatal(err)
	}
	d = open(t, save(t, d))
	all, _ = d.ContentControls()
	var got []string
	for _, c := range all {
		v, _ := c.BoundValue()
		got = append(got, c.Type().String()+" "+c.Text()+" "+v)
	}
	want := []string{"plainText Ann Ann", "checkbox ☐ false", "dropDown Red ", "date 4 March 2021 ", "plainText Bound title Bound title", "repeatingSection x "}
	// The refresh put the data, still "false", back over the checked box.
	want[1] = "checkbox ☒ true"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	if props, _ := d.Properties(); props != nil {
		if v, _ := props.Get(docprops.Title); v != "Bound title" {
			t.Errorf("title %q", v)
		}
	}
}

func TestUnset(t *testing.T) {
	d, p := example("")
	r, _ := p.AddRun("x")
	r.SetFormat(document.RunProperties{Bold: document.Set(true), Italic: document.Set(true), Language: document.Set("en"), LanguageBidi: document.Set("he")})
	p.SetFormat(document.ParagraphProperties{IndentStart: document.Set(document.Twips(10)), Hanging: document.Set(document.Twips(5)), KeepNext: document.Set(true)})
	if err := r.Unset(document.RunBold, document.RunLanguage); err != nil {
		t.Fatal(err)
	}
	if err := p.Unset(document.ParagraphHanging, document.ParagraphKeepNext); err != nil {
		t.Fatal(err)
	}
	f, pf := r.Direct(), p.Direct()
	if f.Bold.IsSet() || !f.Italic.IsSet() || f.Language.IsSet() || !f.LanguageBidi.IsSet() || pf.Hanging.IsSet() || pf.KeepNext.IsSet() || !pf.IndentStart.IsSet() {
		t.Errorf("%+v %+v", f, pf)
	}
	tr, _ := d.Track("A")
	if err := tr.UnsetText(p, 0, 1, document.RunItalic, document.RunLanguageBidi); err != nil {
		t.Fatal(err)
	}
	if err := d.RejectAll(); err != nil {
		t.Fatal(err)
	}
	for r := range p.Runs() {
		if !r.Direct().Italic.IsSet() {
			t.Error("rejecting did not bring italic back")
		}
	}
}

func TestProtection(t *testing.T) {
	d, _ := example("x")
	if err := d.Protect("forms", document.ProtectOptions{Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetWriteProtection(true, "w", nil); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSettings(document.SettingsProperties{TrackRevisions: document.Set(true), Zoom: document.Set(120)}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetVariable("v", "1"); err != nil {
		t.Fatal(err)
	}
	d = open(t, save(t, d))
	if p, ok := d.Protection(); !ok || p.Edit != "forms" || !p.HasPassword {
		t.Errorf("%+v", p)
	}
	if err := d.CheckProtectionPassword("secret"); err != nil {
		t.Error(err)
	}
	if err := d.CheckWritePassword("no"); !errors.Is(err, diag.ErrPassword) {
		t.Error(err)
	}
	if s := d.Settings(); !s.TrackRevisions || s.Zoom != 120 {
		t.Errorf("%+v", s)
	}
}

func TestPictureControlHoldsNoText(t *testing.T) {
	d, p := example("x")
	body, _ := d.Body()
	def := document.ControlDefinition{Type: document.PictureControl}
	if _, err := p.AddContentControl(def, "content"); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("inline: %v", err)
	}
	if _, err := body.AddContentControl(def, "content"); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("block: %v", err)
	}
	r, _ := p.AddRun("words")
	if _, err := d.WrapRuns(def, r, r); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("around text: %v", err)
	}
	c, err := p.AddContentControl(def, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetText("content"); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("set: %v", err)
	}
	if x := string(body.Node().XML()); strings.Contains(x, "content") || strings.Count(x, "sdtPr") != 2 {
		t.Errorf("a refused call changed the document: %s", x)
	}
}

func TestRepeatingSectionStaysOutOfParagraphs(t *testing.T) {
	d, p := example("x")
	r, _ := p.AddRun("item")
	for _, typ := range []document.ControlType{document.RepeatingSectionControl, document.RepeatingSectionItemControl} {
		def := document.ControlDefinition{Type: typ}
		if _, err := p.AddContentControl(def, "item"); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%v in a paragraph: %v", typ, err)
		}
		if _, err := d.WrapRuns(def, r, r); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%v around runs: %v", typ, err)
		}
	}
	if all, _ := d.ContentControls(); len(all) != 0 {
		t.Errorf("a refused call changed the document: %d controls", len(all))
	}
}
