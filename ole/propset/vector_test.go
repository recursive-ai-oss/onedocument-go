package propset_test

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/ole/propset"
)

// vector builds the value of a vector of heading pairs, or of titles when
// titles is set, and returns it with what reading it should give.
func vector(length, count int, titles, padded bool, kind propset.Type) ([]byte, []any) {
	le := binary.LittleEndian
	var b []byte
	var want []any
	text := func(s string) {
		start := len(b)
		if kind == propset.TypeLPWSTR {
			b = le.AppendUint32(b, uint32(len(s)+1))
			for _, r := range s + "\x00" {
				b = le.AppendUint16(b, uint16(r))
			}
		} else {
			b = append(le.AppendUint32(b, uint32(len(s)+1)), s+"\x00"...)
		}
		for (padded || kind == propset.TypeLPWSTR) && (len(b)-start)%4 != 0 {
			b = append(b, 0)
		}
	}
	for i := range count {
		s := strings.Repeat("x", length+i)
		if titles {
			text(s)
			want = append(want, s)
			continue
		}
		b = le.AppendUint32(b, uint32(kind))
		text(s)
		b = le.AppendUint32(le.AppendUint32(b, 3), uint32(i+7))
		want = append(want, propset.TypedValue{Type: kind, Value: s}, propset.TypedValue{Type: propset.TypeInt32, Value: int32(i + 7)})
	}
	head := le.AppendUint32(le.AppendUint32(nil, uint32(propset.TypeVector|propset.TypeVariant)), uint32(2*count))
	if titles {
		head = le.AppendUint32(le.AppendUint32(nil, uint32(propset.TypeVector|kind)), uint32(count))
	}
	return append(head, b...), want
}

// vectorStream places the value off bytes past a multiple of four, followed by
// the given number of zero bytes and then, when next is set, another property.
func vectorStream(value []byte, off, slack int, next bool) []byte {
	le := binary.LittleEndian
	n := 2
	if next {
		n = 3
	}
	at := 8 + 8*n
	start := at + 8 + off
	set := le.AppendUint32(le.AppendUint32(nil, 0), uint32(n))
	set = le.AppendUint32(le.AppendUint32(set, 1), uint32(at))
	set = le.AppendUint32(le.AppendUint32(set, 12), uint32(start))
	if next {
		set = le.AppendUint32(le.AppendUint32(set, 22), uint32(start+len(value)+slack))
	}
	set = append(set, 2, 0, 0, 0, 0xE4, 4, 0, 0)
	set = append(append(set, make([]byte, off)...), value...)
	set = append(set, make([]byte, slack)...)
	if next {
		set = append(set, 11, 0, 0, 0, 0xFF, 0xFF, 0, 0)
	}
	le.PutUint32(set, uint32(len(set)))
	b := le.AppendUint16(le.AppendUint16(nil, 0xFFFE), 0)
	b = append(le.AppendUint32(b, 2), make([]byte, 16)...)
	b = append(le.AppendUint32(b, 1), propset.DocumentSummaryInformation[:]...)
	return append(le.AppendUint32(b, 48), set...)
}

// Padded ([MS-OLEPS] 2.15) and unpadded ([MS-OSHARED] 2.3.3.1.9 and
// 2.3.3.1.13) vectors are read wherever they stand.
func TestVectorForms(t *testing.T) {
	failed := map[string]int{}
	for _, kind := range []propset.Type{propset.TypeLPSTR, propset.TypeLPWSTR} {
		for _, titles := range []bool{false, true} {
			for _, padded := range []bool{false, true} {
				for off := range 4 {
					for length := range 9 {
						for count := 1; count <= 4; count++ {
							value, want := vector(length, count, titles, padded, kind)
							for _, slack := range []int{0, 1, 2, 3, 4, 41} {
								for _, next := range []bool{false, true} {
									s, defects, err := propset.Read(vectorStream(value, off, slack, next))
									if err != nil {
										t.Fatal(err)
									}
									p, _ := s.Sets[0].Get(12)
									if len(defects) != 0 || !reflect.DeepEqual(p.Value, any(want)) {
										failed[fmt.Sprintf("type %#x titles %v padded %v", kind, titles, padded)]++
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if len(failed) != 0 {
		t.Error("misread:", failed)
	}
}

func TestDamagedVectors(t *testing.T) {
	for _, titles := range []bool{false, true} {
		for _, padded := range []bool{false, true} {
			value, _ := vector(5, 2, titles, padded, propset.TypeLPSTR)
			for n := 4; n < len(value)-8; n++ {
				s, defects, err := propset.Read(vectorStream(value[:n], 0, 0, false))
				if err != nil {
					t.Fatal(err)
				}
				if p, ok := s.Sets[0].Get(12); ok || len(defects) != 1 || defects[0].Location.Offset == 0 {
					t.Error(titles, padded, n, p.Value, defects)
				}
			}
		}
	}
}
