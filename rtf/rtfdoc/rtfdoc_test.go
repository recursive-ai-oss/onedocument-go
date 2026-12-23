package rtfdoc_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
)

func ExampleParse() {
	file, err := rtfdoc.Parse([]byte(`{\rtf1\ansi First line\par Second\par}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	body, _ := file.Document.Body()
	for p := range body.Paragraphs() {
		fmt.Println(p.Text())
	}
	// Output:
	// First line
	// Second
}

func ExampleFile_Write() {
	source := []byte(`{\rtf1{\*\generator Someone;}kept as it is\par}`)
	file, _ := rtfdoc.Parse(source)
	var out bytes.Buffer
	file.Write(&out)
	fmt.Println(bytes.Equal(out.Bytes(), source))
	// Output:
	// true
}

func ExampleWrite() {
	d := document.New()
	body, _ := d.Body()
	body.AddParagraph("Hello")
	var out bytes.Buffer
	loss, err := rtfdoc.Write(&out, d)
	fmt.Println(strings.HasPrefix(out.String(), `{\rtf1`), loss.Lossless(), err)
	// Output:
	// true true <nil>
}

// rich uses what the conversion has most code for.
const rich = `{\rtf1\ansi\deff0{\fonttbl{\f0\froman Times New Roman;}{\f1\fcharset128 M;}}{\colortbl;\red255\green0\blue0;}` +
	`{\stylesheet{\s0 Normal;}{\s1\sbasedon0\b heading 1;}{\*\cs2\i Strong;}}{\*\revtbl{Unknown;}{Ann;}}` +
	`{\*\listtable{\list{\listlevel\levelnfc0\levelstartat1{\leveltext\'02\'00.;}{\levelnumbers\'01;}\fi-360\li720}\listid7}}` +
	`{\*\listoverridetable{\listoverride\listid7\listoverridecount0\ls1}}{\info{\title T}{\creatim\yr2020\mo1\dy2}}` +
	`\sectd\titlepg{\header\pard head\par}{\headerf\pard first\par}\pard\s1\plain\b Title\par` +
	`\pard\plain\ls1\ilvl0{\listtext 1.\tab}item\par\pard\qc\cbpat1\brdrt\brdrs\brdrw15 boxed {\cs2\i strong} \cf1 red\par` +
	`\pard{\*\bkmkstart b}marked{\*\bkmkend b}{\*\atrfstart 1} noted{\*\atrfend 1}{\*\atnid AB}{\*\atnauthor A B}\chatn{\*\annotation{\*\atnref 1}\pard remark}` +
	`{\super\chftn}{\footnote\pard{\super\chftn} note\par}{\revised\revauth1 new}{\deleted\revauthdel1 old}` +
	`{\field{\*\fldinst HYPERLINK "http://example.com"}{\fldrslt link}}{\pict\pngblip\picwgoal300\pichgoal300 89504e470d0a1a0a}\par` +
	`\trowd\clvmgf\cellx2000\cellx4000\pard\intbl a\cell b\cell\row\trowd\clvmrg\cellx2000\cellx4000\pard\intbl\cell\pard\intbl\itap2 in\nestcell{\*\nesttableprops\trowd\cellx900\nestrow}\pard\intbl\cell\row` +
	`\pard{\mmath{\*\moMath{\mf{\mnum{\mr 1}}{\mden{\mr 2}}}}}end\par\sect\sectd\sbknone second\par}`

// What is written after a change reads back with the same content.
func TestRewrite(t *testing.T) {
	first, err := rtfdoc.Parse([]byte(rich))
	if err != nil {
		t.Fatal(err)
	}
	want := text(t, first.Document)
	var out bytes.Buffer
	loss, err := rtfdoc.Write(&out, first.Document)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range loss.Losses() {
		t.Errorf("lost: %s %s", l.Code, l.Message)
	}
	second, err := rtfdoc.Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got := text(t, second.Document); got != want {
		t.Errorf("read back:\n%s\nwant:\n%s\nfrom:\n%s", got, want, out.String())
	}
	for _, d := range second.Defects {
		t.Errorf("defect: %v", d)
	}
	// An edit makes the file write the document and not its source.
	body, _ := first.Document.Body()
	if _, err := body.AddParagraph("added"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if _, err := first.Write(&out); err != nil {
		t.Fatal(err)
	}
	if out.String() == rich || !strings.Contains(out.String(), "added") {
		t.Error("the edit is not written")
	}
}

// text is what a document says, story by story.
func text(t *testing.T, d *document.Document) string {
	t.Helper()
	stories, err := d.Stories()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, s := range stories {
		fmt.Fprintf(&b, "%d:", s.Kind())
		for p := range s.Paragraphs() {
			f := p.Format()
			fmt.Fprintf(&b, " [%s %v %v", f.StyleID, f.Alignment, f.NumID > 0)
			for r := range p.Runs() {
				if r.Text() != "" {
					rf := r.Format()
					fmt.Fprintf(&b, " %q/%v%v%s", r.Text(), rf.Bold, rf.Italic, rf.Color)
				}
			}
			b.WriteString("]")
		}
		b.WriteString("\n")
	}
	revisions, _ := d.Revisions()
	bookmarks, _ := d.Bookmarks()
	fields, _ := d.Fields()
	fmt.Fprintln(&b, len(revisions), len(bookmarks), len(fields), len(d.Comments()))
	return b.String()
}

func TestLimits(t *testing.T) {
	if _, err := rtfdoc.Parse([]byte(`{\rtf1` + strings.Repeat("{", 5000))); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("nesting: %v", err)
	}
	if _, err := rtfdoc.Parse([]byte(`{\rtf1 x}`), rtfdoc.WithLimits(diag.Limits{MaxPartSize: 4})); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("size: %v", err)
	}
	if _, err := rtfdoc.Parse([]byte("plain")); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("not RTF: %v", err)
	}
}

// Inputs that once cost a crash or far more time than their size.
func TestHostile(t *testing.T) {
	var styles strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&styles, `{\s%d\sbasedon%d x%d;}`, i, i+1, i)
	}
	cells := strings.Repeat(`\clvmrg\cellx100`, 200)
	row := strings.Repeat(`\cell`, 200) + `\row`
	for name, src := range map[string]string{
		"a tiny metafile size": `{\rtf1{\pict\emfblip\picw1\pich1\piccropl5 00}}`,
		"a long style chain":   `{\rtf1{\stylesheet` + styles.String() + `}x}`,
		"wide merged rows":     `{\rtf1\trowd` + cells + `\pard\intbl` + strings.Repeat(row, 20) + `}`,
		"many bookmarks":       `{\rtf1 ` + strings.Repeat(`{\*\bkmkstart a}text{\*\bkmkend a}`, 2000) + `}`,
	} {
		file, err := rtfdoc.Parse([]byte(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := rtfdoc.Write(io.Discard, file.Document); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(rich))
	f.Add([]byte(`{\rtf1{\field{\*\fldinst X}{\fldrslt a\par b}}\trowd\cellx-5\intbl\cell\row{\*\bkmkend q}{\*\atrfend 3}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := rtfdoc.Parse(data, rtfdoc.WithLimits(diag.Limits{MaxPartSize: 1 << 20, MaxXMLNodes: 1 << 18}))
		if err != nil {
			return
		}
		var out bytes.Buffer
		if _, err := rtfdoc.Write(&out, file.Document); err != nil {
			t.Errorf("write: %v", err)
		}
	})
}

// The characters after \u that stand in for it are left out. A control word
// for a character among them ends them, as Word reads it; any other token is
// one of them.
func TestUnicodeFallback(t *testing.T) {
	for src, want := range map[string]string{
		`\uc2 \u915\emdash ?z`: "\u0393?z",
		`\uc2 \u915\~?z`:       "\u0393z",
		`\uc1 \u915\emdash z`:  "\u0393z",
		`\uc2 \u915??z`:        "\u0393z",
	} {
		f, err := rtfdoc.Parse([]byte(`{\rtf1\ansi ` + src + `\par}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := text(t, f.Document); !strings.Contains(got, `"`+want+`"`) {
			t.Errorf("%s: %s, want %q", src, got, want)
		}
	}
}
