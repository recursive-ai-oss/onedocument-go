package officeart_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/officeart"
)

func record(version, instance, typ int, body ...[]byte) []byte {
	all := bytes.Join(body, nil)
	b := binary.LittleEndian.AppendUint16(nil, uint16(instance<<4|version))
	b = binary.LittleEndian.AppendUint16(b, uint16(typ))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(all)))
	return append(b, all...)
}

func words(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

// table is a property table of simple properties.
func table(pairs ...uint32) []byte {
	var b []byte
	for i := 0; i < len(pairs); i += 2 {
		b = binary.LittleEndian.AppendUint16(b, uint16(pairs[i]))
		b = binary.LittleEndian.AppendUint32(b, pairs[i+1])
	}
	return record(3, len(pairs)/2, 0xF00B, b)
}

func drawing() []byte {
	sp := func(id uint32, more ...[]byte) []byte {
		return record(0xF, 0, 0xF004, append([][]byte{record(2, 1, 0xF00A, words(id, 0))}, more...)...)
	}
	return record(0xF, 0, 0xF002, record(0, 3, 0xF008, words(2, 1025)),
		record(0xF, 0, 0xF003, sp(1024), sp(1025, table(385, 0x00332211, 447, 0x00100010))))
}

func ExampleReadDrawing() {
	d, _, err := officeart.ReadDrawing(drawing())
	if err != nil {
		panic(err)
	}
	s := d.Root.Children[0]
	c, _ := s.Properties.Color(385)
	fmt.Println(d.ID, s.ID, c.Red, c.Green, c.Blue, s.Properties.Flag(447, 0x10, false), s.Properties.Flag(447, 0x04, true))
	// Output: 3 1025 17 34 51 true true
}

func TestLimits(t *testing.T) {
	deep := record(0, 0, 1)
	for range 1000 {
		deep = record(0xF, 0, 0xF003, deep)
	}
	for name, c := range map[string]struct {
		data []byte
		lim  officeart.Limits
	}{
		"depth":   {deep, officeart.Limits{}},
		"records": {bytes.Repeat(record(0, 0, 1), 5), officeart.Limits{Records: 4}},
		"size":    {record(0, 0, 1, make([]byte, 9)), officeart.Limits{RecordSize: 8}},
	} {
		if _, _, err := officeart.Parse(c.data, officeart.WithLimits(c.lim)); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDamage(t *testing.T) {
	whole := record(0, 0, 1, []byte("ab"))
	for want, data := range map[string][]byte{
		"art.record-truncated": append(slices.Clone(whole), 1, 2),
		"art.record-overrun":   whole[:len(whole)-1],
	} {
		records, defects, err := officeart.Parse(data)
		if err != nil || len(records) != 1 || len(defects) != 1 || defects[0].Code != want {
			t.Errorf("%s: %v %v %v", want, records, defects, err)
		}
	}
	// A complex property that claims more than there is keeps what there is.
	bad := record(3, 1, 0xF00B, []byte{0x80, 0x83, 100, 0, 0, 0, 'a', 0})
	d, defects, err := officeart.ReadDrawing(record(0xF, 0, 0xF002, record(0xF, 0, 0xF003, record(0xF, 0, 0xF004, bad))))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := d.Root.Properties.Text(896); s != "a" || len(defects) != 1 || defects[0].Code != "art.property-overrun" {
		t.Errorf("%q %v", s, defects)
	}
}

// pictureStore is a drawing group with a PNG in its entry, one in the delay
// stream and one that is nowhere.
func pictureStore() (dgg, delay []byte) {
	blip := record(0, 0x6E0, 0xF01E, make([]byte, 16), []byte{0xFF}, []byte("png bytes"))
	entry := func(offset uint32, inline []byte) []byte {
		head := make([]byte, 36)
		head[0] = 6
		binary.LittleEndian.PutUint32(head[28:], offset)
		return record(2, 6, 0xF007, head, inline)
	}
	return record(0xF, 0, 0xF000, record(0xF, 3, 0xF001, entry(0, blip), entry(4, nil), entry(5000, nil))),
		append(make([]byte, 4), blip...)
}

func TestPictures(t *testing.T) {
	dgg, delay := pictureStore()
	g, _, err := officeart.ReadDrawingGroup(dgg, delay)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if p, defects := g.Picture(i); p == nil || p.Format != "png" || string(p.Data) != "png bytes" {
			t.Errorf("picture %d: %v %v", i, p, defects)
		}
	}
	for index, want := range map[int]string{3: "art.blip-missing", 4: "art.blip-index"} {
		if p, defects := g.Picture(index); p != nil || len(defects) != 1 || defects[0].Code != want {
			t.Errorf("picture %d: %v %v", index, p, defects)
		}
	}
}

func FuzzRead(f *testing.F) {
	dgg, delay := pictureStore()
	f.Add(drawing(), delay)
	f.Add(dgg, delay)
	limits := officeart.WithLimits(officeart.Limits{Records: 1000, RecordSize: 1 << 16})
	f.Fuzz(func(t *testing.T, b, delay []byte) {
		officeart.Parse(b, limits)
		officeart.ReadDrawing(b, limits)
		if g, _, err := officeart.ReadDrawingGroup(b, delay, limits); err == nil {
			for i := range g.Entries {
				g.Picture(i + 1)
			}
		}
	})
}
