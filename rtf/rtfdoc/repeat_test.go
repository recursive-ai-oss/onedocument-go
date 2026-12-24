package rtfdoc_test

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/rtf/rtfdoc"
)

type counter int

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

// TestRepeatedPicture shows one picture of a saved file at thirty places. A
// read of its part expands it anew each time, and it still counts as one.
func TestRepeatedPicture(t *testing.T) {
	// Bytes that do not compress, so that the saved file opens.
	noise := make([]byte, 8<<20)
	_, _ = rand.NewChaCha8([32]byte{}).Read(noise)
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x00\x00\x00\x00:~\x9bU"), noise...)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	d := document.New()
	body, err := d.Body()
	check(err)
	p, err := body.AddParagraph("")
	check(err)
	_, err = p.AddPicture(document.Picture{Data: png})
	check(err)
	var one bytes.Buffer
	_, err = d.WriteTo(&one)
	check(err)

	pkg, err := opc.OpenBytes(one.Bytes())
	check(err)
	main := pkg.MainPart()
	xml, err := main.Data()
	check(err)
	start, end := bytes.Index(xml, []byte("<w:p>")), bytes.LastIndex(xml, []byte("</w:p>"))+len("</w:p>")
	if start < 0 || end < start {
		t.Fatalf("no paragraph in %s", xml)
	}
	main.SetData(append(append(append([]byte{}, xml[:start]...), bytes.Repeat(xml[start:end], 30)...), xml[end:]...))
	var many bytes.Buffer
	_, err = pkg.WriteTo(&many)
	check(err)
	d, err = document.OpenBytes(many.Bytes())
	check(err)

	var out counter
	loss, err := rtfdoc.Write(&out, d)
	check(err)
	// Once and seven times more, in hexadecimal.
	if out > 135<<20 || out < 120<<20 || loss.Lossless() {
		t.Errorf("%d bytes, losses %v", out, loss.Losses())
	}
}
