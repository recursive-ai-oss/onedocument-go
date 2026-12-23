package document_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/officecrypt"
)

func TestMergeStyles(t *testing.T) {
	make := func(text, rPr string) *document.Document {
		return open(t, parts(t, map[string]string{
			"body":   `<w:p><w:pPr><w:pStyle w:val="A"/></w:pPr><w:r><w:t>` + text + `</w:t></w:r></w:p>`,
			"styles": `<w:style w:type="paragraph" w:styleId="A"><w:name w:val="Accent"/><w:rPr>` + rPr + `</w:rPr></w:style>`,
		}))
	}
	for _, c := range []struct {
		choice       document.StyleConflict
		bold, italic []bool
	}{
		{document.KeepDestinationStyles, []bool{true, true}, []bool{false, false}},
		{document.UseSourceStyles, []bool{false, false}, []bool{true, true}},
		{document.KeepBothStyles, []bool{true, false}, []bool{false, true}},
	} {
		d := make("d", "<w:b/>")
		if _, err := d.Append(make("s", "<w:i/>"), document.MergeOptions{Styles: c.choice}); err != nil {
			t.Fatal(err)
		}
		var bold, italic []bool
		for _, p := range paragraphs(t, open(t, save(t, d))) {
			for r := range p.Runs() {
				bold, italic = append(bold, r.Format().Bold), append(italic, r.Format().Italic)
			}
		}
		if !slices.Equal(bold, c.bold) || !slices.Equal(italic, c.italic) {
			t.Errorf("choice %d: bold %v, italic %v", c.choice, bold, italic)
		}
	}
}

func TestMergeListsAndLosses(t *testing.T) {
	listed := func(format, defaults string) *document.Document {
		return open(t, parts(t, map[string]string{
			"body": `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>item</w:t></w:r></w:p>` +
				`<w:p><w:sdt><w:sdtPr><w:dataBinding w:xpath="/a" w:storeItemID="{0}"/></w:sdtPr><w:sdtContent><w:r><w:t>bound</w:t></w:r></w:sdtContent></w:sdt></w:p>`,
			"numbering": `<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="` + format +
				`"/><w:lvlText w:val="%1."/></w:lvl></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>`,
			"styles": `<w:docDefaults><w:rPrDefault><w:rPr>` + defaults + `</w:rPr></w:rPrDefault></w:docDefaults>`,
		}))
	}
	labels := func(d *document.Document) []string {
		var out []string
		for _, p := range paragraphs(t, open(t, save(t, d))) {
			if l, ok := p.ListLabel(); ok {
				out = append(out, l.Text)
			}
		}
		return out
	}
	for _, c := range []struct {
		format  string
		restart bool
		want    string
	}{{"decimal", false, "1. 2."}, {"decimal", true, "1. 1."}, {"upperLetter", false, "1. A."}} {
		d := listed("decimal", "")
		report, err := d.Append(listed(c.format, `<w:b/>`), document.MergeOptions{RestartNumbering: c.restart})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(labels(d), " "); got != c.want {
			t.Errorf("%+v: labels %q", c, got)
		}
		var codes []string
		for _, l := range report.Losses {
			codes = append(codes, l.Code)
		}
		slices.Sort(codes)
		if want := []string{"merge.data-binding", "merge.document-defaults"}; !slices.Equal(codes, want) {
			t.Errorf("losses %v", codes)
		}
	}
}

func TestProtectionPasswords(t *testing.T) {
	for _, edit := range []string{"readOnly", "comments", "trackedChanges", "forms"} {
		d := opsDoc(t, "text")
		if err := d.Protect("secret", document.Protection{Edit: edit}, officecrypt.WithSpinCount(10)); err != nil {
			t.Fatal(err)
		}
		got := open(t, save(t, d))
		p, ok := got.Protection()
		if !ok || p.Edit != edit || !p.HasPassword {
			t.Fatalf("%s: %+v", edit, p)
		}
		for password, want := range map[string]bool{"secret": true, "Secret": false} {
			if err := got.CheckPassword(password); (err == nil) != want {
				t.Errorf("%s %q: %v", edit, password, err)
			}
		}
		if err := got.Unprotect(); err != nil {
			t.Fatal(err)
		}
		if _, ok := open(t, save(t, got)).Protection(); ok {
			t.Error(edit, "still protected")
		}
	}
}
