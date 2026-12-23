package eot_test

import (
	"encoding/binary"
	"os"
	"testing"

	"recursiveai.org/go/onefont"

	"recursiveai.org/go/onedocument/internal/eot"
	"recursiveai.org/go/onedocument/internal/testfont"
)

func fixture(t testing.TB) []byte {
	data, err := os.ReadFile("testdata/noto-sans-black.fntdata")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// wrap puts a font in the structure as it is, with the flags given.
func wrap(font []byte, flags uint32) []byte {
	out := make([]byte, 82, 82+len(font))
	binary.LittleEndian.PutUint32(out, uint32(82+len(font)))
	binary.LittleEndian.PutUint32(out[4:], uint32(len(font)))
	binary.LittleEndian.PutUint32(out[12:], flags)
	binary.LittleEndian.PutUint16(out[34:], 0x504c)
	return append(out, font...)
}

// A compressed font written by PowerPoint: its outlines must be those its own
// metrics describe.
func TestCompressed(t *testing.T) {
	font, err := eot.Font(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	face, err := onefont.Parse(font)
	if err != nil {
		t.Fatal(err)
	}
	if name := face.Name(onefont.NameFamily); name != "Noto Sans Black" {
		t.Errorf("family %q", name)
	}
	table := func(tag string) []byte { return face.Table(onefont.MakeTag(tag)) }
	be := binary.BigEndian
	hmtx, loca, glyf := table("hmtx"), table("loca"), table("glyf")
	glyphs, metrics := int(be.Uint16(table("maxp")[4:])), int(be.Uint16(table("hhea")[34:]))
	outlines := 0
	for i := range glyphs {
		from, to := be.Uint32(loca[4*i:]), be.Uint32(loca[4*i+4:])
		if from == to {
			continue
		}
		outlines++
		bearing := 4*i + 2
		if i >= metrics {
			bearing = 4*metrics + 2*(i-metrics)
		}
		if be.Uint16(hmtx[bearing:]) != be.Uint16(glyf[from+2:]) {
			t.Errorf("glyph %d: the outline does not start at its side bearing", i)
		}
		if _, err := face.GlyphPath(onefont.GlyphID(i)); err != nil {
			t.Errorf("glyph %d: %v", i, err)
		}
	}
	if outlines < 100 {
		t.Errorf("%d outlines", outlines)
	}
}

func TestPlainAndObscured(t *testing.T) {
	font := testfont.Build("Test")
	obscured := make([]byte, len(font))
	for i, b := range font {
		obscured[i] = b ^ 0x50
	}
	for _, data := range [][]byte{wrap(font, 0), wrap(obscured, 0x10000000)} {
		got, err := eot.Font(data)
		if err != nil || string(got) != string(font) {
			t.Errorf("%d bytes, %v", len(got), err)
		}
	}
}

func TestDamaged(t *testing.T) {
	good := fixture(t)
	// The sizes, the offset of the second block and a compressed stream that
	// promises 16 MiB.
	start := len(good) - int(binary.LittleEndian.Uint32(good[4:]))
	for name, change := range map[string]func(b []byte) []byte{
		"short":        func(b []byte) []byte { return b[:81] },
		"truncated":    func(b []byte) []byte { return b[:len(b)/2] },
		"font size":    func(b []byte) []byte { binary.LittleEndian.PutUint32(b[4:], 1<<31); return b },
		"block offset": func(b []byte) []byte { b[start+4] = 0xff; return b },
		"promise": func(b []byte) []byte {
			copy(b[start+10:], []byte{0x7f, 0xff, 0xff, 0xff})
			return b
		},
		"cut stream": func(b []byte) []byte { b[start+4], b[start+5], b[start+6] = 0, 1, 0; return b },
	} {
		if _, err := eot.Font(change(append([]byte(nil), good...))); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

func FuzzFont(f *testing.F) {
	f.Add(fixture(f))
	f.Add(wrap(testfont.Build("Test"), 0))
	f.Fuzz(func(t *testing.T, data []byte) {
		if font, err := eot.Font(data); err == nil && len(font) > 2*eot.MaxFont {
			t.Errorf("%d bytes", len(font))
		}
	})
}
