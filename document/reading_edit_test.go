package document_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/textops"
)

func TestMergeReportsWhatItDid(t *testing.T) {
	style := func(size string) string {
		return `<w:style w:type="paragraph" w:styleId="Note"><w:name w:val="Note"/><w:rPr><w:sz w:val="` + size + `"/></w:rPr></w:style>`
	}
	body := `<w:p><w:pPr><w:pStyle w:val="Note"/></w:pPr><w:bookmarkStart w:id="1" w:name="here"/>` +
		`<w:ins w:id="2" w:author="%s"><w:r><w:t>x</w:t></w:r></w:ins><w:bookmarkEnd w:id="1"/></w:p>`
	dst := open(t, parts(t, map[string]string{"body": fmt.Sprintf(body, "Ann"), "styles": style("20")}))
	src := open(t, parts(t, map[string]string{"body": fmt.Sprintf(body, "Bob"), "styles": style("30")}))
	report, err := dst.Append(src, document.MergeOptions{Styles: document.KeepBothStyles})
	if err != nil {
		t.Fatal(err)
	}
	want := []document.MergeResolution{
		{"merge.style-conflict", "Note", "kept both"},
		{"merge.bookmark-renamed", "here", "here_2"},
		{"merge.revision-author", "Bob", "added"},
	}
	if !reflect.DeepEqual(report.Resolutions, want) {
		t.Errorf("%+v", report.Resolutions)
	}
	if report.Copied != (document.MergeCounts{Styles: 1, Revisions: 1}) {
		t.Errorf("%+v", report.Copied)
	}
}

func TestMergeReportsLists(t *testing.T) {
	numbering := `<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>`
	body := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>i</w:t></w:r></w:p>`
	file := parts(t, map[string]string{"body": body, "numbering": numbering})
	for restart, code := range map[bool]string{false: "merge.list-continued", true: "merge.list-restarted"} {
		report, err := open(t, file).Append(open(t, file), document.MergeOptions{RestartNumbering: restart})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Resolutions) != 1 || report.Resolutions[0].Code != code || report.Copied.Lists != 0 {
			t.Errorf("%+v %+v", report.Resolutions, report.Copied)
		}
	}
	report, err := open(t, parts(t, map[string]string{"body": `<w:p/>`})).Append(open(t, file), document.MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Resolutions) != 0 || report.Copied.Lists != 1 {
		t.Errorf("%+v %+v", report.Resolutions, report.Copied)
	}
}

func TestCommentSetInfo(t *testing.T) {
	d, p := example("text")
	c, err := p.AddComment(document.CommentInfo{Author: "Ann", Initials: "A", Date: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)}, "note")
	if err != nil {
		t.Fatal(err)
	}
	want := document.CommentInfo{Author: "Bob <b>", Date: time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := c.SetInfo(want); err != nil {
		t.Fatal(err)
	}
	if got := open(t, save(t, d)).Comments()[0].Info(); got != want {
		t.Errorf("%+v", got)
	}
}

func TestSectionColumnsAndChapterNumbers(t *testing.T) {
	d := document.New()
	sections, err := d.Sections()
	if err != nil {
		t.Fatal(err)
	}
	s := sections[0]
	for _, err := range []error{s.SetColumnSeparator(true), s.SetColumns(2, 300), s.SetChapterNumbering(1, "colon")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetColumns(3, 300); err != nil {
		t.Fatal(err)
	}
	sections, _ = open(t, save(t, d)).Sections()
	p := sections[0].Setup()
	if !p.ColumnSeparator || p.Columns != 3 || p.ChapterStyle != 1 || p.ChapterSeparator != "colon" {
		t.Errorf("%+v", p)
	}
	for _, err := range []error{sections[0].SetColumnSeparator(false), sections[0].SetChapterNumbering(0, "")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if p := sections[0].Setup(); p.ColumnSeparator || p.ChapterStyle != 0 || p.ChapterSeparator != "hyphen" {
		t.Errorf("%+v", p)
	}
	if err := sections[0].SetChapterNumbering(1, "dot"); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
}

func TestContentControlProperties(t *testing.T) {
	body := `<w:sdt><w:sdtPr><w:docPartObj><w:docPartGallery w:val="Quick Parts"/><w:docPartCategory w:val="General"/></w:docPartObj></w:sdtPr><w:sdtContent><w:p/></w:sdtContent></w:sdt>` +
		`<w:sdt><w:sdtPr><w:dropDownList w:lastValue="2"><w:listItem w:displayText="two" w:value="2"/></w:dropDownList></w:sdtPr><w:sdtContent><w:p/></w:sdtContent></w:sdt>` +
		`<w:sdt><w:sdtPr><w:text/></w:sdtPr><w:sdtContent><w:p/></w:sdtContent></w:sdt>`
	d := open(t, parts(t, map[string]string{"body": body}))
	controls, err := d.ContentControls()
	if err != nil {
		t.Fatal(err)
	}
	if g, c, ok := controls[0].Gallery(); !ok || g != "Quick Parts" || c != "General" {
		t.Error(g, c, ok)
	}
	if v, ok := controls[1].LastValue(); !ok || v != "2" {
		t.Error(v, ok)
	}
	text := controls[2]
	for _, err := range []error{text.SetMultiLine(true), text.SetTemporary(true), text.SetPlaceholderDocPart("DefaultPlaceholder")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := controls[1].SetMultiLine(true); !errors.Is(err, diag.ErrInvalid) {
		t.Error(err)
	}
	controls, _ = open(t, save(t, d)).ContentControls()
	text = controls[2]
	if !text.MultiLine() || !text.Temporary() || text.PlaceholderDocPart() != "DefaultPlaceholder" || text.Type() != document.PlainTextControl {
		t.Errorf("%s", text.Node().XML())
	}
	// The order of CT_SdtPr.
	if x := string(text.Node().XML()); strings.Index(x, "w:placeholder") > strings.Index(x, "w:temporary") {
		t.Error(x)
	}
}

func TestBindReportCounts(t *testing.T) {
	d := document.New()
	body, _ := d.Body()
	if _, err := body.AddContentControl(document.ControlDefinition{Type: document.PlainTextControl,
		Binding: document.Binding{XPath: "/ns1:coreProperties[1]/ns0:title[1]", StoreItemID: "{6C3C8BC8-F283-45AE-878A-BAB7291924A1}",
			PrefixMappings: "xmlns:ns0='http://purl.org/dc/elements/1.1/' xmlns:ns1='http://schemas.openxmlformats.org/package/2006/metadata/core-properties'"}}, "old"); err != nil {
		t.Fatal(err)
	}
	report, err := d.BindControls(map[string]any{"title": "new"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Updated != 1 || report.SectionItems != 0 {
		t.Errorf("%+v", report)
	}
}

func TestTrackWhatIsThere(t *testing.T) {
	d, p := example("one two")
	body, _ := d.Body()
	tbl, err := body.AddTable([][]string{{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	row, _ := tbl.Row(0)
	cells := slices.Collect(row.Cells())
	track, err := d.Track("Ann")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		track.MarkRowInserted(row), track.MarkRowInserted(row), track.MarkCellInserted(cells[1]),
		track.ChangeTableGrid(tbl, []document.Twips{1000, 2000}), track.ChangeTableGrid(tbl, []document.Twips{3000, 4000}),
		track.FormatTextFunc(p, 0, 3, func(r document.Run) error {
			return r.SetFormat(document.RunProperties{Bold: document.Set(true)})
		}),
		track.MoveText(p, 0, 3, p, 7, document.WithMoveName("shift")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := track.MoveText(p, 0, 1, p, 4, document.WithMoveName("shift")); !errors.Is(err, diag.ErrInvalid) {
		t.Error("name used twice:", err)
	}
	d = open(t, save(t, d))
	body, _ = d.Body()
	x := string(body.Node().XML())
	for want, n := range map[string]int{"<w:ins ": 1, "<w:cellIns ": 1, "<w:tblGridChange ": 1, `w:name="shift"`: 2,
		`<w:gridCol w:w="3000"/>`: 1, `w:date="1900-01-01T00:00:00Z"`: 2, "<w:rPrChange ": 2} {
		if got := strings.Count(x, want); got != n {
			t.Errorf("%s: %d times, want %d in %s", want, got, n, x)
		}
	}
}

func TestReplaceFormat(t *testing.T) {
	for _, tracked := range []bool{false, true} {
		d, p := example("the old word")
		opts := []document.SearchOption{document.ReplaceFormat(document.RunProperties{Italic: document.Set(true)})}
		if tracked {
			opts = append(opts, document.ReplaceTracked("Ann"))
		}
		if _, err := d.Replace(textops.Query{Find: "old"}, "new", opts...); err != nil {
			t.Fatal(err)
		}
		var italic []string
		for r := range p.Runs() {
			if r.Format().Italic {
				italic = append(italic, r.Text())
			}
		}
		if !reflect.DeepEqual(italic, []string{"new"}) {
			t.Errorf("tracked %v: %q", tracked, italic)
		}
	}
}

func ExampleFormatListNumber() {
	fmt.Println(document.FormatListNumber("upperRoman", 14), document.FormatListNumber("ordinal", 3))
	// Output: XIV 3rd
}

func ExampleTracker_MarkRowInserted() {
	d := document.New()
	body, _ := d.Body()
	tbl, _ := body.AddTable([][]string{{"new"}})
	row, _ := tbl.Row(0)
	track, _ := d.Track("Ann")
	err := track.MarkRowInserted(row)
	revisions, _ := d.Revisions()
	fmt.Println(err, len(revisions))
	// Output: <nil> 1
}

func TestListNumberExact(t *testing.T) {
	for _, c := range []struct {
		format string
		n      int
		want   bool
	}{{"decimal", 7, true}, {"lowerRoman", 9, true}, {"lowerRoman", 0, false}, {"upperLetter", 28, true},
		{"decimalEnclosedCircle", 20, true}, {"decimalEnclosedCircle", 21, false}, {"cardinalText", 3, false}, {"nonesuch", 1, false}} {
		if got := document.ListNumberExact(c.format, c.n); got != c.want {
			t.Errorf("%s %d: %v", c.format, c.n, got)
		}
	}
}
