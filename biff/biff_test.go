package biff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binarycrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// data packs values: int as two bytes, uint32 as four, float64 as eight.
func data(values ...any) []byte {
	var out []byte
	for _, v := range values {
		switch v := v.(type) {
		case int:
			out = binary.LittleEndian.AppendUint16(out, uint16(v))
		case byte:
			out = append(out, v)
		case uint32:
			out = binary.LittleEndian.AppendUint32(out, v)
		case float64:
			out = binary.LittleEndian.AppendUint64(out, math.Float64bits(v))
		case string:
			out = append(out, v...)
		case []byte:
			out = append(out, v...)
		}
	}
	return out
}

func wide(s string) []byte {
	var out []byte
	for _, c := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, c)
	}
	return out
}

func stream(t testing.TB, records ...Record) []byte {
	var out []byte
	for _, r := range records {
		var err error
		if out, err = AppendRecord(out, r); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// workbook8 is the stream of a BIFF8 workbook with one sheet of the records.
func workbook8(t testing.TB, globals []Record, sheet ...Record) []byte {
	bof := func(kind int) Record { return Record{recBOF, data(0x600, kind, make([]byte, 12))} }
	bound := Record{recBoundSheet, data(uint32(0), byte(0), byte(0), byte(1), byte(0), "S")}
	head := append([]Record{bof(5)}, globals...)
	head = append(head, bound, Record{recEOF, nil})
	binary.LittleEndian.PutUint32(bound.Data, uint32(len(stream(t, head...))))
	all := append(append(head, bof(0x10)), sheet...)
	return stream(t, append(all, Record{recEOF, nil})...)
}

func read(t *testing.T, b []byte, opts ...Option) *spreadsheet.Workbook {
	t.Helper()
	w, _, err := ReadBytes(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func check(t *testing.T, w *spreadsheet.Workbook, ref, want string) {
	t.Helper()
	c := w.SheetAt(0).Cell(ref)
	got := c.DisplayText()
	if f, ok := c.Formula(); ok {
		got = "=" + f.Text + " " + got
	}
	if got != want {
		t.Errorf("%s = %q, want %q", ref, got, want)
	}
}

// A string cut by a Continue record takes a new option byte there, and may
// change between one and two bytes a character.
func TestStringAcrossContinue(t *testing.T) {
	sst := []Record{
		{recSST, data(uint32(2), uint32(2), 5, byte(0), "ab")},
		{recContinue, data(byte(1), wide("cé"))},
		{recContinue, data(byte(0), "e", 1, byte(0), "z")},
	}
	w := read(t, workbook8(t, sst,
		Record{recLabelSST, data(0, 0, 0, uint32(0))},
		Record{recLabelSST, data(0, 1, 0, uint32(1))},
		Record{recRK, data(1, 0, 0, uint32(1234<<2|3))},
		Record{recMulRk, data(2, 0, 0, uint32(5<<2|2), 0, uint32(6<<2|2), 1)},
	))
	for ref, want := range map[string]string{"A1": "abcée", "B1": "z", "A2": "12.34", "A3": "5", "B3": "6"} {
		check(t, w, ref, want)
	}
}

func TestSharedAndArrayFormulas(t *testing.T) {
	formula := func(row, col int, value float64, rgce []byte) Record {
		return Record{recFormula, data(row, col, 0, value, 0, uint32(0), len(rgce), rgce)}
	}
	exp := func(row, col int) []byte { return data(byte(1), row, col) }
	// B1:B2 is A1*2 shared; C1:C2 an array of A1:A2.
	shared := data(byte(0x4C), 0, 0xC0FF, byte(0x1E), 2, byte(0x05))
	array := data(byte(0x25), 0, 1, 0, 0)
	w := read(t, workbook8(t, nil,
		formula(0, 1, 2, exp(0, 1)),
		Record{recSharedFormula, data(0, 1, byte(1), byte(1), 0, len(shared), shared)},
		formula(0, 2, 1, exp(0, 2)),
		Record{recArray, data(0, 1, byte(2), byte(2), 0, uint32(0), len(array), array)},
		formula(1, 1, 4, exp(0, 1)),
		formula(1, 2, 2, exp(0, 2)),
	))
	for ref, want := range map[string]string{"B1": "=A1*2 2", "B2": "=A2*2 4", "C1": "=$A$1:$A$2 1", "C2": "2"} {
		check(t, w, ref, want)
	}
}

// The versions before BIFF8 have narrower references and functions.
func TestBIFF2(t *testing.T) {
	rgce := data(byte(0x25), 0xC000, 0xC001, byte(0), byte(0), byte(0x42), byte(1), byte(4))
	w := read(t, stream(t,
		Record{recBOF2, data(2, 0x10)},
		Record{recInteger2, data(0, 0, make([]byte, 3), 7)},
		Record{recNumber2, data(1, 0, make([]byte, 3), 0.5)},
		Record{recLabel2, data(0, 1, make([]byte, 3), byte(2), "\xe9!")},
		Record{recFormula, data(2, 0, make([]byte, 3), 7.5, byte(0), byte(len(rgce)), rgce)},
		Record{recEOF, nil},
	))
	for ref, want := range map[string]string{"A1": "7", "B1": "é!", "A3": "=SUM(A1:A2) 7.5"} {
		check(t, w, ref, want)
	}
}

func TestEncrypted(t *testing.T) {
	pass, cipher, err := binarycrypt.NewFilePass("secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	plain := workbook8(t, []Record{{recFilePass, pass}}, Record{recNumber, data(0, 0, 0, 42.0)})
	// The position of the sheet stays clear; every other record is encrypted.
	for c := (cursor{b: plain}); ; {
		offset := c.pos
		r, ok := c.one()
		if !ok {
			break
		}
		if r.typ != recFilePass {
			cipher.EncryptRecord(r.typ, int64(offset), r.data)
		}
	}
	check(t, read(t, plain, WithPassword("secret")), "A1", "42")
	if _, _, err := ReadBytes(plain, WithPassword("wrong")); !errors.Is(err, diag.ErrPassword) {
		t.Errorf("wrong password: %v", err)
	}
}

func TestDamageAndLimits(t *testing.T) {
	whole := workbook8(t, nil, Record{recNumber, data(0, 0, 0, 1.0)}, Record{recNumber, data(0, 1, 0, 2.0)})
	cut := read(t, whole[:len(whole)-7])
	check(t, cut, "A1", "1")
	if len(cut.Defects()) == 0 {
		t.Error("a cut file has no defect")
	}
	for name, limit := range map[string]diag.Limits{"cells": {MaxCells: 1}, "part": {MaxPartSize: 40}} {
		if _, _, err := ReadBytes(whole, WithLimits(limit)); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := ReadBytes([]byte("not a workbook")); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("text: %v", err)
	}
}

// Room is made ahead for the cells a sheet says it has, within what its bytes
// could hold.
func TestDimensionsAreNotTakenAtTheirWord(t *testing.T) {
	// Every row and column, in a stream of a few hundred bytes.
	claim := Record{recDimensions, data(uint32(0), uint32(65536), 0, 256, 0)}
	file := workbook8(t, nil, claim, Record{recNumber, data(0, 0, 0, 1.0)})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w := read(t, file)
	runtime.ReadMemStats(&after)
	check(t, w, "A1", "1")
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Errorf("reading allocated %d bytes", n)
	}
}

func TestRecords(t *testing.T) {
	in := stream(t, Record{1, []byte("ab")}, Record{recContinue, nil})
	r := NewReader(bytes.NewReader(in), diag.Limits{})
	var out []byte
	for {
		rec, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		out, _ = AppendRecord(out, rec)
	}
	if !bytes.Equal(in, out) {
		t.Errorf("got %x, want %x", out, in)
	}
	if _, err := NewReader(bytes.NewReader(in[:3]), diag.Limits{}).Next(); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("cut header: %v", err)
	}
}

func FuzzRead(f *testing.F) {
	number := Record{recNumber, data(0, 0, 15, 1.5)}
	f.Add(workbook8(f, []Record{{recSST, data(uint32(1), uint32(1), 1, byte(0), "a")}},
		number, Record{recLabelSST, data(0, 1, 0, uint32(0))}, Record{recMergeCells, data(1, 0, 1, 0, 1)}))
	f.Add(stream(f, Record{recBOF2, data(2, 0x10)}, Record{recInteger2, data(0, 0, make([]byte, 3), 7)}, Record{recEOF, nil}))
	limits := diag.Limits{MaxCells: 1 << 16, MaxPartSize: 1 << 22, MaxTotalSize: 1 << 23, MaxSpinCount: 1000, MaxParts: 100}
	f.Fuzz(func(t *testing.T, b []byte) {
		w, _, err := ReadBytes(b, WithLimits(limits))
		if err == nil {
			if _, err := w.ExtractText(); err != nil && !errors.Is(err, diag.ErrLimit) {
				t.Error(err)
			}
		}
	})
}
