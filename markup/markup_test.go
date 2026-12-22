package markup_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsX = "urn:example:unknown"
)

// planted holds the things an edit must not disturb: odd spacing and quoting,
// comments, CDATA, unknown elements and attributes, AlternateContent and extLst.
const planted = "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\r\n" +
	`<w:document xmlns:w="` + nsW + `" xmlns:x='` + nsX + `'  xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="x">` +
	`<!-- kept --><w:body>` +
	`<w:p x:secret="a&amp;b"  w:rsidR='00AA'><w:r><w:t xml:space="preserve">one &#x41; </w:t></w:r></w:p>` +
	`<mc:AlternateContent><mc:Choice Requires="x"><x:new/></mc:Choice><mc:Fallback><w:p/></mc:Fallback></mc:AlternateContent>` +
	`<x:unknown  a="1" ><![CDATA[<raw>]]><?pi data?></x:unknown >` +
	`<w:extLst><w:ext uri="u"/></w:extLst>` +
	`<w:sectPr />` +
	`</w:body></w:document>` + "\n"

func parse(t testing.TB, s string, opts ...markup.Option) *markup.Document {
	t.Helper()
	d, err := markup.Parse([]byte(s), opts...)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return d
}

func utf16le(s string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, r := range s { // the fixtures stay in the basic plane
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestUneditedIsTheInput(t *testing.T) {
	for _, in := range [][]byte{[]byte(planted), []byte("\xEF\xBB\xBF" + planted), utf16le(planted), []byte("<a></a>")} {
		d, err := markup.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(d.Bytes(), in) || d.Modified() {
			t.Errorf("unedited output differs: %q", d.Bytes())
		}
	}
}

func TestEditsTouchOnlyWhatChanged(t *testing.T) {
	d := parse(t, planted)
	body := d.Root().Child(nsW, "body")
	p := body.Child(nsW, "p")
	text := p.Child(nsW, "r").Child(nsW, "t")
	if got := text.Text(); got != "one A " {
		t.Fatalf("Text = %q", got)
	}
	if v, ok := p.Attr(nsX, "secret"); !ok || v != "a&b" {
		t.Fatalf("Attr = %q, %v", v, ok)
	}
	must(t, text.SetText("two <&> \r"))
	must(t, p.SetAttr(nsW, "rsidR", `q'"`))
	must(t, p.SetAttr(nsW, "new", "n\n"))
	must(t, body.Child(nsW, "sectPr").SetAttr("", "k", "v"))

	want := planted
	for _, r := range [][2]string{
		{`>one &#x41; </w:t>`, `>two &lt;&amp;&gt; &#13;</w:t>`},
		{`w:rsidR='00AA'>`, `w:rsidR='q&apos;&quot;' w:new="n&#10;">`},
		{`<w:sectPr />`, `<w:sectPr k="v" />`},
	} {
		want = strings.Replace(want, r[0], r[1], 1)
	}
	if got := string(d.Bytes()); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	again := parse(t, string(d.Bytes()))
	if v, _ := again.Root().Child(nsW, "body").Child(nsW, "p").Attr(nsW, "rsidR"); v != `q'"` {
		t.Errorf("rsidR = %q", v)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStructuralEdits(t *testing.T) {
	const in = `<a xmlns="urn:a" xmlns:p="urn:p"><b><c/></b> <d x="1">t</d></a>`
	d := parse(t, in)
	a := d.Root()
	b, c, dd := a.Child("urn:a", "b"), a.Child("urn:a", "b").Child("urn:a", "c"), a.Child("urn:a", "d")

	if _, err := c.AppendXML(`<p:e>x</p:e><f/>`); err != nil {
		t.Fatal(err)
	}
	if got := c.Child("urn:a", "f"); got.IsZero() {
		t.Error("an inserted element did not take the default namespace in scope")
	}
	must(t, b.InsertBefore(dd))
	if _, err := b.InsertXMLAfter("<g/>"); err != nil {
		t.Fatal(err)
	}
	if _, err := dd.ReplaceXML("<h/>"); err != nil {
		t.Fatal(err)
	}
	must(t, b.Unwrap())
	want := `<a xmlns="urn:a" xmlns:p="urn:p"><h/><c><p:e>x</p:e><f/></c><g/> </a>`
	if got := string(d.Bytes()); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	must(t, c.Remove())
	must(t, a.SetText(""))
	if got, want := string(d.Bytes()), `<a xmlns="urn:a" xmlns:p="urn:p"></a>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestRefusedEditsLeaveTheDocumentAlone(t *testing.T) {
	const in = `<a xmlns:p="urn:1"><b xmlns:p="urn:2"><p:c/></b><d/></a>`
	d := parse(t, in)
	a := d.Root()
	b, dd := a.Child("", "b"), a.Child("", "d")
	c := b.FirstElement()
	errs := map[string]error{
		"moving out of a prefix scope": dd.AppendChild(c),
		"unwrapping a prefix scope":    b.Unwrap(),
		"moving into itself":           c.AppendChild(b),
		"removing the root":            a.Remove(),
		"changing a declaration":       a.SetAttr(markup.XMLNSNamespace, "p", "urn:3"),
		"unbound namespace":            a.SetAttr("urn:none", "x", "1"),
		"bad attribute name":           a.SetAttr("", "1x", "1"),
		"control character":            a.SetText("\x00"),
		"a second root":                second(d.Node().AppendXML("<z/>")),
		"before the root, a text":      second(a.InsertXMLBefore("text")),
		"malformed fragment":           second(a.AppendXML("<z>")),
		"unbound prefix in a fragment": second(a.AppendXML("<q:z/>")),
		"editing the zero node":        markup.Node{}.SetText("x"),
	}
	for name, err := range errs {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got := string(d.Bytes()); got != in {
		t.Errorf("document changed: %s", got)
	}
}

func second(_ markup.Node, err error) error { return err }

func TestUTF16Edit(t *testing.T) {
	d, err := markup.Parse(utf16le(`<a>é</a>`))
	must(t, err)
	must(t, d.Root().SetText("ü"))
	if want := utf16le(`<a>ü</a>`); !bytes.Equal(d.Bytes(), want) {
		t.Errorf("got %q, want %q", d.Bytes(), want)
	}
}

func TestStrictNamespacesMatch(t *testing.T) {
	d := parse(t, `<w:document xmlns:w="http://purl.oclc.org/ooxml/wordprocessingml/main" w:a="1"/>`)
	r := d.Root()
	if !r.Is(nsW, "document") || r.Name() != (markup.Name{Space: nsW, Local: "document"}) {
		t.Errorf("Name = %v", r.Name())
	}
	if v, _ := r.Attr(nsW, "a"); v != "1" {
		t.Error("attribute not found through the Transitional namespace")
	}
	if r.NamespaceURI() != "http://purl.oclc.org/ooxml/wordprocessingml/main" {
		t.Errorf("NamespaceURI = %s", r.NamespaceURI())
	}
}

func TestCompatibility(t *testing.T) {
	const in = `<r xmlns="urn:r" xmlns:k="urn:known" xmlns:u="urn:u" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"` +
		` mc:Ignorable="u" mc:ProcessContent="u:wrap">` +
		`<u:skip><a/></u:skip><u:wrap><b/></u:wrap>` +
		`<mc:AlternateContent><mc:Choice Requires="u"><c/></mc:Choice><mc:Choice Requires="k"><d/></mc:Choice><mc:Fallback><e/></mc:Fallback></mc:AlternateContent>` +
		`<mc:AlternateContent><mc:Choice Requires="u"><f/></mc:Choice><mc:Fallback><g/></mc:Fallback></mc:AlternateContent></r>`
	d := parse(t, in)
	c := markup.Consumer{Understands: func(ns string) bool { return ns == "urn:r" || ns == "urn:known" }}
	var got []string
	for e := range c.Children(d.Root()) {
		got = append(got, e.LocalName())
	}
	if strings.Join(got, "") != "bdg" {
		t.Errorf("children = %v", got)
	}
	m := parse(t, `<r xmlns:u="urn:u" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:MustUnderstand="u"/>`)
	if ns := c.MustUnderstand(m.Root()); len(ns) != 1 || ns[0] != "urn:u" {
		t.Errorf("MustUnderstand = %q", ns)
	}
	a := parse(t, `<r xmlns:u="urn:u" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="u" u:x="1" y="2"><a>t</a></r>`)
	var seen []string
	for attr := range c.Attrs(a.Root()) {
		seen = append(seen, attr.Name.Local)
	}
	if strings.Join(seen, ",") != "y" {
		t.Errorf("attributes = %v", seen)
	}
}

var rejected = []struct{ in, code string }{
	{``, "xml.no-root"},
	{`<a>`, "xml.unexpected-end"},
	{`<a`, "xml.unexpected-end"},
	{`<a></b>`, "xml.mismatched-end-tag"},
	{`<a/><b/>`, "xml.misplaced-content"},
	{`x<a/>`, "xml.misplaced-content"},
	{`<!DOCTYPE a [<!ENTITY x "y">]><a/>`, "xml.dtd-refused"},
	{`<a>&x;</a>`, "xml.invalid-reference"},
	{`<a>&#0;</a>`, "xml.invalid-reference"},
	{`<a>& </a>`, "xml.invalid-reference"},
	{"<a>\x01</a>", "xml.invalid-character"},
	{"<a>\xff</a>", "xml.invalid-encoding"},
	{"<a>\uFFFE</a>", "xml.invalid-character"},
	{`<a>]]></a>`, "xml.invalid-character"},
	{`<a b="<"/>`, "xml.invalid-character"},
	{`<a b="1" b="2"/>`, "xml.duplicate-attribute"},
	{`<a xmlns:p="u" xmlns:q="u" p:b="1" q:b="2"/>`, "xml.duplicate-attribute"},
	{`<a xmlns="u" xmlns="v"/>`, "xml.duplicate-attribute"},
	{`<a b=1/>`, "xml.syntax"},
	{`<a b="1"c="2"/>`, "xml.syntax"},
	{`<a><!-- -- --></a>`, "xml.syntax"},
	{`<1a/>`, "xml.invalid-name"},
	{`<a:b:c/>`, "xml.invalid-name"},
	{`<p:a/>`, "xml.unbound-prefix"},
	{`<a p:b="1"/>`, "xml.unbound-prefix"},
	{`<a xmlns:p=""/>`, "xml.invalid-namespace-declaration"},
	{`<a xmlns:xml="u"/>`, "xml.invalid-namespace-declaration"},
	{` <?xml version="1.0"?><a/>`, "xml.invalid-declaration"},
	{`<?xml version="2.0"?><a/>`, "xml.invalid-declaration"},
	{`<?xml version="1.0" encoding="latin1"?><a/>`, "xml.unsupported-encoding"},
	{"\x00\x00\xfe\xff", "xml.unsupported-encoding"},
}

func TestMalformedIsRefused(t *testing.T) {
	for _, c := range rejected {
		check := func(how string, err error) {
			var e *diag.Error
			if !errors.As(err, &e) || !errors.Is(err, diag.ErrFormat) || e.Defect.Code != c.code {
				t.Errorf("%s %q: err = %v, want %s", how, c.in, err, c.code)
			}
		}
		_, err := markup.Parse([]byte(c.in))
		check("Parse", err)
		check("Reader", drain(markup.NewReader(iotest.OneByteReader(strings.NewReader(c.in)))))
	}
}

func drain(r *markup.Reader) error {
	for {
		if _, err := r.Next(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func TestLimits(t *testing.T) {
	cases := []struct {
		name, in string
		lim      diag.Limits
		stream   bool // the streaming reader enforces it too
	}{
		{"MaxXMLDepth", strings.Repeat("<a>", 4) + strings.Repeat("</a>", 4), diag.Limits{MaxXMLDepth: 3}, true},
		{"MaxXMLDepth", strings.Repeat("<a>", 100000), diag.Limits{}, true},
		{"MaxXMLAttributes", `<a b="" c="" d=""/>`, diag.Limits{MaxXMLAttributes: 2}, true},
		{"MaxXMLNameLength", `<abcde/>`, diag.Limits{MaxXMLNameLength: 4}, true},
		{"MaxXMLNodes", `<a><b/><b/></a>`, diag.Limits{MaxXMLNodes: 2}, false},
		{"MaxPartSize", `<abcdefgh/>`, diag.Limits{MaxPartSize: 4}, false},
		{"MaxPartSize", "<a>" + strings.Repeat("x", 200<<10) + "</a>", diag.Limits{MaxPartSize: 100 << 10}, true},
	}
	for _, c := range cases {
		check := func(how string, err error) {
			var e *diag.LimitError
			if !errors.As(err, &e) || !errors.Is(err, diag.ErrLimit) || e.Limit != c.name {
				t.Errorf("%s %s: err = %v", how, c.name, err)
			}
		}
		_, err := markup.Parse([]byte(c.in), markup.WithLimits(c.lim))
		check("Parse", err)
		if c.stream {
			check("Reader", drain(markup.NewReader(strings.NewReader(c.in), markup.WithLimits(c.lim))))
		}
	}
	d := parse(t, `<a><b/></a>`, markup.WithLimits(diag.Limits{MaxXMLDepth: 3}))
	if _, err := d.Root().FirstElement().AppendXML("<c><d/></c>"); err == nil {
		t.Error("an insertion went past the depth limit")
	}
}

// events renders what a Reader reports, to compare reading in pieces with
// reading at once.
func events(t *testing.T, src io.Reader) string {
	t.Helper()
	var b strings.Builder
	r := markup.NewReader(src)
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return b.String()
		}
		must(t, err)
		switch ev {
		case markup.StartElement:
			v, _ := r.Attr("", "a")
			b.WriteString("<" + r.Space() + " " + string(r.Local()) + " " + string(v))
			b.WriteString(strings.Repeat(".", r.Depth()) + ">")
		case markup.EndElement:
			b.WriteString("</" + string(r.Local()) + strings.Repeat(".", r.Depth()) + ">")
		case markup.CharData:
			b.Write(r.Text())
		}
	}
}

func TestReader(t *testing.T) {
	long := strings.Repeat("y", 150<<10) // forces the buffer to grow
	in := "\xEF\xBB\xBF" + `<a xmlns="urn:a" a="1&#10;2"><b/>t&amp;<![CDATA[<]]><c a="` + long + `">é</c></a>`
	want := "<urn:a a 1\n2.><urn:a b ..></b..>t&<<urn:a c " + long + "..>é</c..></a.>"
	for name, src := range map[string]io.Reader{
		"whole":  strings.NewReader(in),
		"halves": iotest.HalfReader(strings.NewReader(in)),
		"utf16":  iotest.HalfReader(bytes.NewReader(utf16le(in[3:]))),
	} {
		if got := events(t, src); got != want {
			t.Errorf("%s: got %.200q", name, got)
		}
	}
}

func TestReaderElementAndSkip(t *testing.T) {
	const in = `<s xmlns="urn:s" xmlns:p="urn:p"><skip><x/>t</skip><row p:a="1"><c/><c x="2">v</c></row><after/></s>`
	r := markup.NewReader(iotest.OneByteReader(strings.NewReader(in)))
	var seen []string
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		must(t, err)
		if ev != markup.StartElement {
			continue
		}
		switch string(r.Local()) {
		case "skip":
			must(t, r.Skip())
		case "row":
			row, err := r.Element()
			must(t, err)
			if got := string(row.XML()); got != `<row p:a="1"><c/><c x="2">v</c></row>` {
				t.Errorf("Element XML = %s", got)
			}
			if v, _ := row.Attr("urn:p", "a"); v != "1" || !row.Is("urn:s", "row") || row.Text() != "v" {
				t.Errorf("the element lost its namespaces: %v", row.Name())
			}
		default:
			seen = append(seen, string(r.Local()))
		}
	}
	if strings.Join(seen, ",") != "s,after" {
		t.Errorf("seen %v", seen)
	}
}

func TestReaderDoesNotAllocatePerElement(t *testing.T) {
	sheet := func(rows int) []byte {
		return []byte(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			strings.Repeat(`<row r="1"><c r="A1" t="s"><v>12&#48;</v></c><c r="B1"/></row>`, rows) + `</sheetData></worksheet>`)
	}
	count := func(data []byte) float64 {
		src := bytes.NewReader(data)
		return testing.AllocsPerRun(5, func() {
			src.Reset(data)
			r := markup.NewReader(src)
			for {
				ev, err := r.Next()
				if err != nil {
					return
				}
				switch ev {
				case markup.StartElement:
					r.Is("http://schemas.openxmlformats.org/spreadsheetml/2006/main", "c")
					r.Attr("", "r")
				case markup.CharData:
					r.Text()
				}
			}
		})
	}
	small, large := count(sheet(100)), count(sheet(10000))
	if large > small+10 {
		t.Errorf("allocations grow with the document: %v for 100 rows, %v for 10000", small, large)
	}
}

func TestOffsetsLeaveOutTheByteOrderMark(t *testing.T) {
	const in = "\xEF\xBB\xBF<a><b/></a>"
	r := markup.NewReader(strings.NewReader(in))
	for range 2 {
		_, err := r.Next()
		must(t, err)
	}
	if got, want := r.Offset(), parse(t, in).Root().FirstElement().Offset(); got != 3 || want != 3 {
		t.Errorf("offsets = %d and %d", got, want)
	}
}

func TestLineEndsAreNormalisedOnReading(t *testing.T) {
	const in = "<a><![CDATA[x\r\ny]]><!--c\r\nd\re--><?p\r\ne\r\nf?></a>"
	d := parse(t, in)
	var got []string
	for n := d.Root().FirstChild(); !n.IsZero(); n = n.Next() {
		got = append(got, n.Text())
	}
	if want := []string{"x\ny", "c\nd\ne", "e\nf"}; !slices.Equal(got, want) {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if string(d.Bytes()) != in || string(d.Root().XML()) != in {
		t.Errorf("the bytes changed: %q", d.Bytes())
	}
}

func TestWriter(t *testing.T) {
	var b bytes.Buffer
	w := markup.NewWriter(&b)
	w.Declaration()
	w.Start("a")
	w.Attr("x", "<\"\n\x00")
	w.Start("b")
	w.AttrInt("n", -5)
	w.End()
	w.Start("c")
	w.Text("&\r")
	w.Raw([]byte("<d/>"))
	must(t, w.Close())
	want := `<a x="&lt;&quot;&#10;` + "\uFFFD" + `"><b n="-5"/><c>&amp;&#13;<d/></c></a>`
	if _, got, _ := strings.Cut(b.String(), "\r\n"); got != want {
		t.Errorf("got %s", got)
	}
	parse(t, b.String())

	w = markup.NewWriter(io.Discard)
	w.End()
	if w.Close() == nil {
		t.Error("an unmatched End was not reported")
	}
}

var seeds = []string{
	planted, `<a/>`, `<a xmlns="u" xmlns:p="v" p:x="&lt;&#x10FFFF;"><p:b><![CDATA[x]]></p:b><!--c--><?p d?></a>`,
	"\xEF\xBB\xBF<a>\r\n</a>", string(utf16le("<a b='é'/>")),
	// One input beyond each limit set by fuzzLimits.
	strings.Repeat("<a>", 33), `<a b="1" c="" d="" e="" f="" g="" h="" i="" j=""/>`,
	"<" + strings.Repeat("n", 65) + "/>", "<a>" + strings.Repeat("<b/>", 600) + "</a>",
	"<a>" + strings.Repeat("x", 70<<10) + "</a>",
}

var fuzzLimits = diag.Limits{MaxXMLDepth: 32, MaxXMLAttributes: 8, MaxXMLNameLength: 64, MaxXMLNodes: 512, MaxPartSize: 64 << 10}

func addSeeds(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	for _, c := range rejected {
		f.Add([]byte(c.in))
	}
}

// FuzzTokens checks that the tokenizer behind the Reader agrees with itself
// however the input is cut up, and that its tokens tile the input.
func FuzzTokens(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		read := func(src io.Reader) (string, error) {
			var b strings.Builder
			r := markup.NewReader(src, markup.WithLimits(fuzzLimits))
			last := markup.Event(0)
			var lastRaw string
			for {
				ev, err := r.Next()
				if err != nil {
					if err == io.EOF {
						err = nil
					}
					return b.String(), err
				}
				// The end of an empty element repeats its tag.
				if !(ev == markup.EndElement && last == markup.StartElement && string(r.Raw()) == lastRaw && strings.HasSuffix(lastRaw, "/>")) {
					b.Write(r.Raw())
				}
				last, lastRaw = ev, string(r.Raw())
			}
		}
		whole, err1 := read(bytes.NewReader(data))
		pieces, err2 := read(iotest.HalfReader(bytes.NewReader(data)))
		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("reading in pieces disagrees: %v / %v", err1, err2)
		}
		if err1 == nil {
			if whole != pieces {
				t.Fatalf("tokens differ: %q / %q", whole, pieces)
			}
			if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) && !bytes.HasPrefix(data, []byte{0xFE, 0xFF}) &&
				!bytes.Contains(data, []byte{0}) && whole != string(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))) {
				t.Fatalf("tokens do not tile the input: %q", whole)
			}
		}
	})
}

// FuzzTree checks that a parsed document survives a rewrite of every element
// and an edit.
func FuzzTree(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := markup.Parse(data, markup.WithLimits(fuzzLimits))
		if err != nil {
			return
		}
		if !bytes.Equal(d.Bytes(), data) {
			t.Fatal("unedited output differs")
		}
		var all []markup.Node
		all = append(all, d.Root())
		for e := range d.Root().Descendants() {
			all = append(all, e)
		}
		for i, e := range all {
			e.Name()
			e.Text()
			for a := range e.Attrs() {
				e.Attr(a.Name.Space, a.Name.Local)
			}
			switch i % 4 {
			case 0:
				_ = e.SetAttr("", "fuzz", e.QName())
			case 1:
				_, _ = e.AppendXML("<z/>")
			case 2:
				_ = e.Unwrap()
			case 3:
				_ = e.SetText(">]]")
			}
		}
		// The edits may pass a limit set on what is read, so read back with
		// the defaults.
		if _, err := markup.Parse(d.Bytes()); err != nil {
			t.Fatalf("the edited document does not parse: %v\n%q\n%q", err, data, d.Bytes())
		}
	})
}

func benchSheet() []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for range 10000 {
		b.WriteString(`<row r="1" spans="1:4"><c r="A1" s="1"><v>123.5</v></c><c r="B1" t="s"><v>7</v></c><c r="C1" t="inlineStr"><is><t>plain text &amp; more</t></is></c><c r="D1"><f>A1*2</f><v>247</v></c></row>`)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return []byte(b.String())
}

func BenchmarkTokenize(b *testing.B) {
	data := benchSheet()
	src := bytes.NewReader(data)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		src.Reset(data)
		if err := drain(markup.NewReader(src)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParse(b *testing.B) {
	data := benchSheet()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := markup.Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}

func TestVersionAndEdited(t *testing.T) {
	d, err := markup.Parse([]byte(`<a><b/><c/></a>`))
	if err != nil {
		t.Fatal(err)
	}
	b := d.Root().FirstElement()
	if d.Version() != 0 || d.Root().Edited() {
		t.Fatal("a parsed document counts as edited")
	}
	if err := b.SetAttr("", "x", "1"); err != nil {
		t.Fatal(err)
	}
	first := d.Version()
	if first == 0 || !b.Edited() || !d.Root().Edited() || b.NextElement().Edited() {
		t.Errorf("after an edit: version %d, %v %v %v", first, b.Edited(), d.Root().Edited(), b.NextElement().Edited())
	}
	if err := b.SetAttr("", "x", "2"); err != nil {
		t.Fatal(err)
	}
	if d.Version() <= first {
		t.Error("the version did not grow with a second edit")
	}
}
