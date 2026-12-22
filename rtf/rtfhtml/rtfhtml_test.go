package rtfhtml_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/rtf"
	"recursiveai.org/go/onedocument/rtf/rtfhtml"
	"recursiveai.org/go/onehtml"
)

func ExampleConvert() {
	res, err := rtfhtml.Convert([]byte(`{\rtf1 A {\b bold} word\par}`), rtfhtml.Options{})
	if err != nil {
		fmt.Println(err)
		return
	}
	_, body, _ := strings.Cut(res.HTML, "<body>\n")
	body, _, _ = strings.Cut(body, "</body>")
	fmt.Print(body)
	// Output:
	// <p>A <b>bold</b> word</p>
}

// quoted writes s as the text of an RTF destination.
func quoted(s string) string {
	var b bytes.Buffer
	w := rtf.NewWriter(&b)
	w.Text(s)
	w.Close()
	return b.String()
}

// Every value of the file is put where it goes without ending that place: the
// page has only the elements and attributes the converter writes.
func TestNoBreakout(t *testing.T) {
	allowed := map[string][]string{"html": nil, "head": nil, "meta": {"charset"}, "body": nil, "p": {"style"}, "span": {"style"},
		"a": {"href", "id"}, "img": {"src", "width", "height", "alt"}, "b": nil, "sup": nil, "div": {"id"}, "br": nil}
	for _, v := range []string{`</style><script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `' onclick='x`,
		`\"; }</style>`, "--><script>", "]]><script>", "a\nb\x00c", `javascript:alert(1)`} {
		q := quoted(v)
		png := `89504e470d0a1a0a0000000d4948445200000004000000020802000000f0caea34`
		src := `{\rtf1{\fonttbl{\f0 ` + q + `;}}{\stylesheet{\s1 ` + q + `;}}` +
			`\pard\s1\f0 ` + q + `{\*\bkmkstart ` + q + `}{\field{\*\fldinst HYPERLINK "` + q + `"}{\fldrslt link}}` +
			`{\field{\*\fldinst HYPERLINK \\l "` + q + `"}{\fldrslt anchor}}` +
			`{\pict{\*\picprop{\sp{\sn wzDescription}{\sv ` + q + `}}}\pngblip ` + png + `}` +
			`{\footnote ` + q + `}{\pntext ` + q + `}\par}`
		res, err := rtfhtml.Convert([]byte(src), rtfhtml.Options{})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := onehtml.ParseBytes([]byte(res.HTML))
		if err != nil {
			t.Fatal(err)
		}
		var walk func(n onehtml.Node)
		walk = func(n onehtml.Node) {
			switch n.Kind() {
			case onehtml.CommentNode:
				t.Errorf("%q: a comment", v)
			case onehtml.ElementNode:
				attrs, ok := allowed[n.Name()]
				if !ok {
					t.Errorf("%q: an element %s", v, n.Name())
				}
				for a := range n.Attrs() {
					if !slices.Contains(attrs, a.Name()) {
						t.Errorf("%q: an attribute %s of %s", v, a.Name(), n.Name())
					}
					if a.Name() == "href" && strings.HasPrefix(a.Value(), "javascript:") {
						t.Errorf("%q: link %q", v, a.Value())
					}
				}
			}
			for c := range n.Children() {
				walk(c)
			}
		}
		walk(doc.Root())
	}
}

func TestLimits(t *testing.T) {
	long := []byte(`{\rtf1 ` + strings.Repeat("word ", 1000) + `}`)
	if _, err := rtfhtml.Convert(long, rtfhtml.Options{MaxOutput: 100}); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("output: %v", err)
	}
	picture := []byte(`{\rtf1{\pict\pngblip 89504e470d0a1a0a}}`)
	for _, o := range []rtfhtml.Options{{MaxPictureBytes: 4}, {MaxTotalPictureBytes: 4}} {
		res, err := rtfhtml.Convert(picture, o)
		if err != nil || len(res.Images) != 0 || len(res.Defects) == 0 {
			t.Errorf("%+v: %v %v", o, res.Images, err)
		}
	}
}

func FuzzConvert(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		rtfhtml.Convert(data, rtfhtml.Options{MaxOutput: 1 << 20})
	})
}

var seeds = []string{
	`{\rtf1{\*\listtable{\list{\listlevel\levelnfc0{\leveltext\'02\'00.;}}\listid1}}{\*\listoverridetable{\listoverride\listid1\ls1}}\pard\ls1\ilvl3 a\par\ls1\ilvl0 b\par}`,
	`{\rtf1\trowd\clvmgf\cellx100\clmgf\cellx50\pard\intbl\itap3 a\nestcell{\*\nesttableprops\trowd\cellx9\nestrow}\cell\cell\row}`,
	`{\rtf1{\field{\*\fldinst HYPERLINK "http://x"}{\fldrslt a\par b}}{\footnote\chftn n}{\shp{\*\shpinst{\shptxt t}}}{\mmath{\*\moMath{\mr x}}}}`,
}
