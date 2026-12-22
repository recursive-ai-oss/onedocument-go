package zipio

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

func read(t *testing.T, data []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data), int64(len(data)), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWriterHeadersAndRawCopy(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	const media = "application/vnd.oasis.opendocument.text"
	if err := w.Add(Header{Name: "mimetype", Method: Store}, []byte(media)); err != nil {
		t.Fatal(err)
	}
	s, err := w.Create(Header{Name: "streamed", Method: Deflate})
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(s, "hello hello hello")
	s.Close()
	if err := w.Add(Header{Name: "é", Method: Deflate, VersionNeeded: 45}, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	// The local header of a stored first entry: version 2.0, no flags, sizes
	// present, then the name and the content (ODF 1.3 Part 2, 3.3).
	le := binary.LittleEndian
	if le.Uint16(data[4:]) != 20 || le.Uint16(data[6:]) != 0 || le.Uint32(data[18:]) != uint32(len(media)) ||
		string(data[30:38+len(media)]) != "mimetype"+media {
		t.Errorf("local header = % x", data[:40])
	}
	r := read(t, data)
	e := r.Entries()
	if e[1].Flags&flagDescriptor == 0 || e[1].VersionNeeded != 20 || e[2].VersionNeeded != 45 || e[2].Flags&flagUTF8 == 0 {
		t.Errorf("headers: %+v %+v", e[1].Header, e[2].Header)
	}
	if got, err := e[1].ReadAll(); err != nil || string(got) != "hello hello hello" {
		t.Errorf("ReadAll = %q, %v", got, err)
	}

	// Copying every entry, data descriptor included, reproduces the archive.
	var c bytes.Buffer
	w = NewWriter(&c)
	for _, entry := range e {
		if err := w.Copy(entry); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	if !bytes.Equal(c.Bytes(), data) {
		t.Error("a raw copy changed the bytes")
	}
}

func TestChecksum(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.Add(Header{Name: "a", Method: Store}, []byte("abcdef"))
	w.Close()
	data := b.Bytes()
	data[31] = 'z' // the first byte of the content
	if _, err := read(t, data).Entries()[0].ReadAll(); err == nil {
		t.Error("a wrong CRC-32 was accepted")
	}
}
