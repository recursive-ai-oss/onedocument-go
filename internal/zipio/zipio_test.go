package zipio

import (
	"bytes"
	"encoding/binary"
	"errors"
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

	// A copy keeps every entry's name, place, compressed bytes and date; its
	// sizes move into the local header, so no data descriptor follows.
	c := read(t, copyAll(t, r))
	if len(c.Entries()) != len(e) {
		t.Fatalf("%d entries copied, want %d", len(c.Entries()), len(e))
	}
	for i, got := range c.Entries() {
		want := e[i]
		if got.Name != want.Name || got.Method != want.Method || got.CRC32 != want.CRC32 || got.DOSDate != want.DOSDate ||
			got.Flags != want.Flags&^flagDescriptor || got.VersionNeeded != want.VersionNeeded {
			t.Errorf("header %d: %+v, want %+v", i, got.Header, want.Header)
		}
		if !bytes.Equal(stored(t, got), stored(t, want)) {
			t.Errorf("%s: the stored bytes changed", got.Name)
		}
	}
	if again := copyAll(t, r); !bytes.Equal(again, copyAll(t, r)) {
		t.Error("two copies differ")
	}
}

func copyAll(t *testing.T, r *Reader) []byte {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b)
	for _, e := range r.Entries() {
		if err := w.Copy(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func stored(t *testing.T, e *Entry) []byte {
	t.Helper()
	r, err := e.OpenRaw()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// An entry stored as needing version 1.0 is copied as it is, except the
// OpenDocument mimetype, which must need 2.0 (ODF 1.3 Part 2, 3.3).
func TestCopyMimetypeVersion(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	for _, name := range []string{"mimetype", "other"} {
		if err := w.Add(Header{Name: name, Method: Store, VersionNeeded: 10}, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	c := read(t, copyAll(t, read(t, b.Bytes()))).Entries()
	if c[0].VersionNeeded != 20 || c[1].VersionNeeded != 10 {
		t.Errorf("versions needed = %d, %d", c[0].VersionNeeded, c[1].VersionNeeded)
	}
}

// A name that is not UTF-8 is kept byte for byte, streamed or not.
func TestLegacyName(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	s, err := w.Create(Header{Name: "caf\x82", Method: Deflate})
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(s, "content")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	e := read(t, b.Bytes()).Entries()[0]
	if got, err := e.ReadAll(); e.Name != "caf\x82" || e.Flags&flagUTF8 != 0 || string(got) != "content" || err != nil {
		t.Errorf("entry %q, flags %#x: %q, %v", e.Name, e.Flags, got, err)
	}
}

// Without a usable directory the entries are found from their local headers,
// streamed ones included.
func TestRecovery(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	s, _ := w.Create(Header{Name: "streamed", Method: Deflate})
	io.WriteString(s, "hello hello hello")
	s.Close()
	w.Add(Header{Name: "second", Method: Deflate}, []byte("second second"))
	w.Close()
	data := b.Bytes()
	r := read(t, data[:bytes.Index(data, []byte("PK\x01\x02"))])
	if len(r.Entries()) != 2 || len(r.Damage()) == 0 {
		t.Fatalf("%d entries, damage %v", len(r.Entries()), r.Damage())
	}
	for i, want := range []string{"hello hello hello", "second second"} {
		if got, err := r.Entries()[i].ReadAll(); string(got) != want || err != nil {
			t.Errorf("entry %d = %q, %v", i, got, err)
		}
	}
	if c := read(t, copyAll(t, r)); len(c.Entries()) != 2 || len(c.Damage()) != 0 {
		t.Errorf("the copy is damaged: %v", c.Damage())
	}
}

// The zip reader's limits are reported as ours.
func TestLimits(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.Add(Header{Name: "a", Method: Store}, []byte("0123456789"))
	w.Add(Header{Name: "b", Method: Store}, []byte("0123456789"))
	w.Close()
	for name, lim := range map[string]diag.Limits{"MaxParts": {MaxParts: 1}, "MaxTotalSize": {MaxTotalSize: 15}} {
		_, err := NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()), lim)
		var le *diag.LimitError
		if !errors.As(err, &le) || le.Limit != name {
			t.Errorf("%s: %v", name, err)
		}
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
