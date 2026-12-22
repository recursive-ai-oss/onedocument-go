package markup_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

func ExampleNewBytesReader() {
	r := markup.NewBytesReader([]byte(`<row r="2"><c t="s"/></row>`))
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			fmt.Println(err)
			return
		}
		if ev == markup.StartElement {
			fmt.Print(string(r.QName()), " at ", r.Offset())
			for name, value := range r.Attrs() {
				fmt.Printf(" %s=%s", name, value)
			}
			fmt.Println()
		}
	}
	// Output:
	// row at 0 r=2
	// c at 11 t=s
}

func ExampleNode_AppendFragment() {
	source, _ := markup.Parse([]byte(`<s:a xmlns:s="urn:s"><s:item n="1">one</s:item></s:a>`))
	target, _ := markup.Parse([]byte(`<box xmlns:s="urn:other"/>`))
	fragment, err := source.Root().FirstElement().AppendFragment(nil, target.Root(), &markup.Rewrite{
		Text: func(markup.Node) string { return "two" },
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = target.Root().AppendXML(string(fragment))
	fmt.Println(string(target.Bytes()), err)
	// Output:
	// <box xmlns:s="urn:other"><s:item n="1" xmlns:s="urn:s">two</s:item></box> <nil>
}

func ExampleWriter_Namespace() {
	var b bytes.Buffer
	w := markup.NewWriter(&b)
	w.Start("p:a")
	w.Namespace("p", "urn:p")
	w.CDATA("x ]]> y")
	w.Comment(" c ")
	w.ProcInst("go", "now")
	err := w.Close()
	fmt.Println(b.String(), err)
	// Output:
	// <p:a xmlns:p="urn:p"><![CDATA[x ]]]]><![CDATA[> y]]><!-- c --><?go now?></p:a> <nil>
}

func TestWriterRefusesWhatIsNotXML(t *testing.T) {
	for name, write := range map[string]func(w *markup.Writer){
		"attribute twice": func(w *markup.Writer) { w.Start("a"); w.Attr("x", "1"); w.AttrInt("x", 2) },
		"forbidden text":  func(w *markup.Writer) { w.Start("a"); w.Text("\x01") },
		"forbidden value": func(w *markup.Writer) { w.Start("a"); w.Attr("v", "\xff") },
		"element name":    func(w *markup.Writer) { w.Start("a b") },
		"two colons":      func(w *markup.Writer) { w.Start("a:b:c") },
		"attribute name":  func(w *markup.Writer) { w.Start("a"); w.Attr("1x", "") },
		"end too often":   func(w *markup.Writer) { w.Start("a"); w.End(); w.End() },
		"late attribute":  func(w *markup.Writer) { w.Start("a"); w.Text("t"); w.Attr("x", "") },
		"comment":         func(w *markup.Writer) { w.Comment("a--b") },
		"instruction":     func(w *markup.Writer) { w.ProcInst("XML", "") },
	} {
		w := markup.NewWriter(io.Discard)
		write(w)
		if err := w.Close(); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// arrivals lists what a Reader reads.
func arrivals(t *testing.T, r *markup.Reader) (out string) {
	t.Helper()
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%d@%d %q %v %v;", ev, r.Offset(), r.Raw(), r.SelfClosing(), r.IsCDATA())
	}
}

func TestReadersAgreeHoweverTheInputArrives(t *testing.T) {
	for _, in := range []string{
		"\xEF\xBB\xBF<?xml version=\"1.0\"?><a k=\"v\"><b/>t<![CDATA[x]]></a>",
		"<a>" + string(bytes.Repeat([]byte("long "), 100)) + "</a>",
	} {
		want := arrivals(t, markup.NewBytesReader([]byte(in)))
		for name, r := range map[string]*markup.Reader{
			"small buffer": markup.NewReader(bytes.NewReader([]byte(in)), markup.WithBufferSize(1)),
			"one byte":     markup.NewReader(iotest.OneByteReader(bytes.NewReader([]byte(in))), markup.WithBufferSize(16)),
		} {
			if got := arrivals(t, r); got != want {
				t.Errorf("%s:\n got %s\nwant %s", name, got, want)
			}
		}
	}
	if got := arrivals(t, markup.NewBytesReader([]byte("<x/>mid<y/>"), markup.WithFragment())); got == "" {
		t.Error("no fragment")
	}
}

func TestFragmentKeepsItsNamespaces(t *testing.T) {
	source := parse(t, `<a xmlns="urn:d" xmlns:q="urn:q" xmlns:w="urn:w" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"><b mc:Ignorable="w" q:k='it&apos;s'><q:skip><c/></q:skip>x]]<drop/>&gt;</b></a>`)
	target := parse(t, `<t xmlns:q="urn:q"/>`)
	got, err := source.Root().FirstElement().AppendFragment(nil, target.Root(), &markup.Rewrite{
		Keep: func(e markup.Node) bool { return e.LocalName() != "skip" && e.LocalName() != "drop" },
		Attr: func(_ markup.Node, a markup.Attribute) (string, bool) {
			if a.Name.Local == "k" {
				return "a'b", true
			}
			return a.Value, true
		},
	})
	must(t, err)
	const want = `<b mc:Ignorable="w" q:k='a&apos;b' xmlns="urn:d" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:w="urn:w">x]]&gt;</b>`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	_, err = target.Root().AppendXML(string(got))
	must(t, err)
}

func TestSpansAndRawValues(t *testing.T) {
	const in = "\xEF\xBB\xBF<a k='1 &amp; 2'><!--c--><?p  d?><![CDATA[<]]><e></e><f/></a>"
	root := parse(t, in).Root()
	var got []string
	for n := root.FirstChild(); !n.IsZero(); n = n.Next() {
		start, end, _ := n.Span()
		got = append(got, fmt.Sprintf("%s|%s|%v", in[start:end], n.InnerXML(), n.SelfClosing()))
	}
	if want := "[<!--c-->|c|false <?p  d?>|d|false <![CDATA[<]]>|<|false <e></e>||false <f/>||true]"; fmt.Sprint(got) != want {
		t.Errorf("got %s", got)
	}
	raw, quote, ok := root.RawAttr("", "k")
	if string(raw) != "1 &amp; 2" || quote != '\'' || !ok {
		t.Errorf("RawAttr = %q %q %v", raw, quote, ok)
	}
}
