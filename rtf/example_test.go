package rtf_test

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onedocument/rtf"
)

func ExampleParse() {
	file, err := rtf.Parse([]byte(`{\rtf1{\*\generator Someone;}Hello\par}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	for g := range file.Groups() {
		name, starred := g.Destination()
		fmt.Println(name, starred)
	}
	fmt.Printf("%s\n", file.Bytes())
	// Output:
	// rtf false
	// generator true
	// {\rtf1{\*\generator Someone;}Hello\par}
}

func ExampleScanner() {
	s := rtf.NewScanner([]byte(`{\b bold}`))
	for {
		t, ok := s.Next()
		if !ok {
			break
		}
		fmt.Printf("%s %q\n", t.Kind, t.Raw)
	}
	// Output:
	// group start "{"
	// control word "\\b "
	// text "bold"
	// group end "}"
}

func ExampleWriter() {
	var b bytes.Buffer
	w := rtf.NewWriter(&b)
	w.OpenGroup()
	w.WordParam("rtf", 1)
	w.Word("ansi")
	w.Text(" café {1}")
	w.Word("par")
	if err := w.Close(); err != nil {
		fmt.Println(err)
	}
	fmt.Println(b.String())
	// Output:
	// {\rtf1\ansi  caf\u233? \{1\}\par}
}

func ExampleEncapsulateHTML() {
	body := rtf.EncapsulateHTML("<p>Fish &amp; chips</p>")
	fmt.Println(rtf.Detect(body))
	back, err := rtf.Deencapsulate(body)
	fmt.Println(back.Content, err)
	// Output:
	// html
	// <p>Fish &amp; chips</p> <nil>
}

func ExampleEncapsulateText() {
	back, err := rtf.Deencapsulate(rtf.EncapsulateText("one\r\n\ttwo"))
	fmt.Printf("%s %q %v\n", back.Kind, back.Content, err)
	// Output:
	// text "one\r\n\ttwo" <nil>
}

func ExampleCompress() {
	small := rtf.Compress([]byte(`{\rtf1\ansi\ansicpg1252\pard hello world}`))
	res, err := rtf.Decompress(small, rtf.DecompressOptions{})
	fmt.Printf("%s %v %v\n", res.Data, res.CRCVerified, err)
	// Output:
	// {\rtf1\ansi\ansicpg1252\pard hello world} true <nil>
}

func ExampleStore() {
	res, err := rtf.Decompress(rtf.Store([]byte("data")), rtf.DecompressOptions{})
	fmt.Printf("%s %v %v\n", res.Data, res.CRCVerified, err)
	// Output:
	// data false <nil>
}

func ExampleDecodeCodePage() {
	codePage, _ := rtf.CharsetCodePage(204)
	fmt.Println(codePage, rtf.DecodeCodePage(codePage, []byte{0xc6}))
	// Output:
	// 1251 Ж
}

func ExampleIsRTF() {
	fmt.Println(rtf.IsRTF([]byte(`{\rtf1}`)), rtf.IsRTF([]byte("plain")))
	// Output:
	// true false
}
