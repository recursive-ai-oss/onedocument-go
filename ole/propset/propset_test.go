package propset_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
	"recursiveai.org/go/onedocument/opc"
)

func Example() {
	set := propset.NewSet(propset.SummaryInformation)
	if err := set.Set(2, propset.TypeLPSTR, "Accounts"); err != nil {
		panic(err)
	}
	stream, err := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()
	if err != nil {
		panic(err)
	}
	read, defects, err := propset.Read(stream)
	if err != nil {
		panic(err)
	}
	title, _ := read.Set(propset.SummaryInformation).Get(2)
	fmt.Println(title.Value, len(defects))
	// Output: Accounts 0
}

func ExampleReadDocumentProperties() {
	set := propset.NewSet(propset.SummaryInformation)
	_ = set.Set(4, propset.TypeLPSTR, "Ada")
	stream, _ := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()

	props, err := docprops.FromPackage(opc.New())
	if err != nil {
		panic(err)
	}
	var losses diag.LossReport
	if err := propset.ReadDocumentProperties(props, stream, nil, &losses); err != nil {
		panic(err)
	}
	author, _ := props.Get(docprops.Creator)
	fmt.Println(author, losses.Lossless())
	// Output: Ada true
}

func TestEveryTypeRoundTrips(t *testing.T) {
	guid, err := ole.ParseCLSID("{F29F85E0-4FF9-1068-AB91-08002B27B3D9}")
	if err != nil || guid != propset.SummaryInformation {
		t.Fatal(guid, err)
	}
	values := []propset.Property{
		{ID: 2, Type: propset.TypeInt16, Value: int16(-2)},
		{ID: 3, Type: propset.TypeVector | propset.TypeLPSTR, Value: []any{"a", "bcde", ""}},
		{ID: 4, Type: propset.TypeVector | propset.TypeVariant, Value: []any{
			propset.TypedValue{Type: propset.TypeLPSTR, Value: "Sheets"}, propset.TypedValue{Type: propset.TypeInt32, Value: int32(3)}}},
		{ID: 5, Type: propset.TypeArray | propset.TypeInt8, Value: propset.Array{
			Dimensions: []propset.Dimension{{Size: 3, Offset: -1}}, Items: []any{int8(1), int8(2), int8(3)}}},
		{ID: 6, Type: propset.TypeClipboard, Value: propset.Clipboard{Format: 3, Data: []byte{1}}},
		{ID: 7, Type: propset.TypeDecimal, Value: propset.Decimal{Scale: 2, Sign: 0x80, High: 1, Low: 2}},
		{ID: 8, Type: propset.TypeVersionedStream, Value: propset.VersionedStream{VersionID: guid, Name: "prop8"}},
	}
	for _, page := range []int{1200, 1252, 932, 936, 949, 950, 65001, 10000} {
		set := propset.NewSet(propset.UserDefinedProperties)
		set.CodePage = page
		for _, p := range values {
			if err := set.Set(p.ID, p.Type, p.Value); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := set.SetNamed("name", propset.TypeBool, true); err != nil {
			t.Fatal(err)
		}
		b, err := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		s, defects, err := propset.Read(b)
		if err != nil || len(defects) != 0 {
			t.Fatal(page, defects, err)
		}
		if s.Version != 1 || !reflect.DeepEqual(s.Sets[0].Properties, set.Properties) || s.Sets[0].CodePage != page {
			t.Fatalf("%d: %v %#v", page, s.Version, s.Sets[0].Properties)
		}
		if p, ok := s.Sets[0].Named("NAME"); !ok || p.Value != true {
			t.Fatal(page, p, ok)
		}
	}
}

func TestDoubleByteCodePages(t *testing.T) {
	for page, text := range map[int]string{932: "日本語ﾃｽﾄ", 936: "中文€", 949: "한글", 950: "中文"} {
		set := propset.NewSet(propset.SummaryInformation)
		set.CodePage = page
		_ = set.Set(2, propset.TypeLPSTR, text+" 🙂")
		b, _ := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()
		s, _, err := propset.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		if p, _ := s.Sets[0].Get(2); p.Value != text+" ?" {
			t.Errorf("%d: %q", page, p.Value)
		}
	}
}

// Writers of the binary formats may leave the strings of a vector unpadded
// ([MS-OSHARED] 2.3.3.1.5).
func TestUnpaddedVector(t *testing.T) {
	le := binary.LittleEndian
	value := le.AppendUint32(le.AppendUint32(nil, 0x101E), 2)
	for _, s := range []string{"ab\x00", "cdef\x00"} {
		value = append(le.AppendUint32(value, uint32(len(s))), s...)
	}
	b := propertyStream([]byte{2, 0, 0, 0, 0xE4, 0x04, 0, 0}, value)
	s, defects, err := propset.Read(b)
	if err != nil || len(defects) != 0 {
		t.Fatal(defects, err)
	}
	p, _ := s.Sets[0].Get(2)
	if !reflect.DeepEqual(p.Value, []any{"ab", "cdef"}) {
		t.Fatalf("%#v", p.Value)
	}
}

// propertyStream builds a stream of one set from a code page value and the
// value of property 2.
func propertyStream(codePage, value []byte) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(le.AppendUint16(nil, 0xFFFE), 0)
	b = le.AppendUint32(b, 2)
	b = append(b, make([]byte, 16)...)
	b = le.AppendUint32(b, 1)
	b = append(b, propset.SummaryInformation[:]...)
	b = le.AppendUint32(b, 48)
	b = le.AppendUint32(b, uint32(24+len(codePage)+len(value)))
	b = le.AppendUint32(b, 2)
	b = le.AppendUint32(le.AppendUint32(b, 1), 24)
	b = le.AppendUint32(le.AppendUint32(b, 2), uint32(24+len(codePage)))
	return append(append(b, codePage...), value...)
}

// Many properties that point at one large value would take memory far beyond
// the size of the stream.
func TestSharedValuesAreBounded(t *testing.T) {
	le := binary.LittleEndian
	const n, size = 1000, 1 << 16
	b := propertyStream(nil, nil)[:48]
	table := 8 + 8*n
	b = le.AppendUint32(le.AppendUint32(b, uint32(table+8+size)), n)
	for i := range n {
		b = le.AppendUint32(le.AppendUint32(b, uint32(i+2)), uint32(table))
	}
	b = le.AppendUint32(le.AppendUint32(b, 0x41), size)
	b = append(b, make([]byte, size)...)
	s, defects, err := propset.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s.Sets[0].Properties); got > 5 {
		t.Fatal("values decoded:", got)
	}
	if len(defects) == 0 || defects[0].Kind() != diag.KindLimit {
		t.Fatal(defects)
	}
	if _, _, err := propset.Read(b, propset.WithLimits(diag.Limits{MaxPartSize: 100})); !errors.Is(err, diag.ErrLimit) {
		t.Fatal(err)
	}
}

func TestHugeCounts(t *testing.T) {
	le := binary.LittleEndian
	code := []byte{2, 0, 0, 0, 0xB0, 0x04, 0, 0}
	for _, head := range [][]uint32{{0x1003, 0xFFFFFFFF}, {0x2003, 3, 1, 0xFFFFFFFF, 0},
		{0x2003, 3, 0xFFFFFFFF}, {0x100C, 0x7FFFFFFF}, {0x41, 0xFFFFFFFF}, {0x1F, 0x80000000}} {
		var value []byte
		for _, v := range head {
			value = le.AppendUint32(value, v)
		}
		s, defects, err := propset.Read(propertyStream(code, value))
		if err != nil || len(s.Sets[0].Properties) != 0 || len(defects) == 0 {
			t.Fatal(head, defects, err)
		}
	}
}

func TestSetRefusesWrongValues(t *testing.T) {
	set := propset.NewSet(propset.SummaryInformation)
	for _, p := range []propset.Property{{ID: 1, Type: propset.TypeInt16, Value: int16(1)}, {ID: 2, Type: propset.TypeInt32, Value: 1},
		{ID: 2, Type: 0x0FFF}, {ID: 2, Type: propset.TypeArray | propset.TypeInt32,
			Value: propset.Array{Dimensions: []propset.Dimension{{Size: 2}}}}} {
		if err := set.Set(p.ID, p.Type, p.Value); !errors.Is(err, diag.ErrInvalid) {
			t.Error(p, err)
		}
	}
}

func TestDocumentPropertiesBothWays(t *testing.T) {
	props, _ := docprops.FromPackage(opc.New())
	when := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	for f, v := range map[docprops.Field]string{docprops.Title: "T <&>", docprops.AppVersion: "16.0300",
		docprops.TotalTime: "90", docprops.Slides: "4", docprops.HyperlinkBase: "http://example.com/"} {
		if err := props.Set(f, v); err != nil {
			t.Fatal(err)
		}
	}
	_ = props.SetTime(docprops.Created, when)
	_ = props.SetElement("LinksUpToDate", "false")
	_ = props.SetTitlesOfParts([]string{"One <1>", "Two"})
	_ = props.SetHeadingPairs([]docprops.HeadingPair{{Heading: "Slides", Count: 2}})
	for name, v := range map[string]any{"s": "x", "i": int32(1), "l": int64(5), "d": 1.5, "b": true, "t": when} {
		if err := props.SetCustom(name, v); err != nil {
			t.Fatal(err)
		}
	}
	summary, document, err := propset.MarshalDocumentProperties(props)
	if err != nil {
		t.Fatal(err)
	}
	pkg := opc.New()
	again, _ := docprops.FromPackage(pkg)
	var losses diag.LossReport
	if err := propset.ReadDocumentProperties(again, summary, document, &losses); err != nil || !losses.Lossless() {
		t.Fatal(err, losses.Losses())
	}
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	read, _ := opc.OpenBytes(out.Bytes())
	got, _ := docprops.FromPackage(read)
	for f := docprops.Title; f <= docprops.HiddenSlides; f++ {
		a, _ := props.Get(f)
		b, _ := got.Get(f)
		if a != b {
			t.Error(f, a, b)
		}
	}
	for name := range props.CustomNames() {
		a, _ := props.Custom(name)
		b, _ := got.Custom(name)
		ak, _ := props.CustomType(name)
		bk, _ := got.CustomType(name)
		if a != b || ak != bk {
			t.Error(name, a, ak, b, bk)
		}
	}
	if v, _ := got.Element("LinksUpToDate"); v != "false" {
		t.Error("LinksUpToDate", v)
	}
	if !slices.Equal(got.TitlesOfParts(), props.TitlesOfParts()) || !slices.Equal(got.HeadingPairs(), props.HeadingPairs()) {
		t.Error(got.TitlesOfParts(), got.HeadingPairs())
	}
}

func FuzzReadPropertyStream(f *testing.F) {
	set := propset.NewSet(propset.UserDefinedProperties)
	set.CodePage = 1252
	_, _ = set.SetNamed("n", propset.TypeVector|propset.TypeVariant, []any{propset.TypedValue{Type: propset.TypeLPSTR, Value: "x"}})
	b, _ := (&propset.Stream{Sets: []*propset.Set{set}}).Marshal()
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) {
		s, _, err := propset.Read(b)
		if err != nil {
			return
		}
		// What was read can be written, unless two sets or names shared bytes
		// in a way no writer makes.
		if out, err := s.Marshal(); err == nil {
			if _, _, err := propset.Read(out); err != nil {
				t.Fatal(err)
			}
		}
		props, _ := docprops.FromPackage(opc.New())
		_ = propset.ReadDocumentProperties(props, b, b, nil)
	})
}
