package ole

import (
	"bytes"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/codepage"
)

// The names of the streams of an object ([MS-OLEDS] 2.3).
const (
	oleStream          = "\x01Ole"
	compObjStream      = "\x01CompObj"
	nativeStream       = "\x01Ole10Native"
	presentationStream = "\x02OlePres000"
	packageStream      = "Package"
)

// ObjectKind says how an object holds its data.
type ObjectKind uint8

// The kinds.
const (
	// EmbeddedObject holds the data of an application.
	EmbeddedObject ObjectKind = iota + 1
	// LinkedObject names a file elsewhere and holds only a picture of it.
	LinkedObject
	// PackageObject wraps a file of any type.
	PackageObject
)

// String returns "embedded", "linked" or "package".
func (k ObjectKind) String() string {
	switch k {
	case EmbeddedObject:
		return "embedded"
	case LinkedObject:
		return "linked"
	case PackageObject:
		return "package"
	}
	return "unknown"
}

// ObjectInfo is what an object says about itself. A text it does not state is empty.
type ObjectInfo struct {
	Kind    ObjectKind
	ClassID CLSID
	// UserType is the name of the kind of object for people, and ProgID the
	// programmatic identifier of the application, such as "Excel.Sheet.12".
	UserType, ProgID string
	// LinkTarget is the path or address a linked object names, as written. It
	// is never followed.
	LinkTarget string
}

var (
	fileMoniker  = mustCLSID("00000303-0000-0000-c000-000000000046")
	packageClass = mustCLSID("0003000c-0000-0000-c000-000000000046")
)

// classes are the programmatic identifiers of well-known classes.
var classes = map[CLSID]string{
	packageClass: "Package",
	mustCLSID("00020906-0000-0000-c000-000000000046"): "Word.Document.8",
	mustCLSID("f4754c9b-64f5-4b40-8af4-679732ac0607"): "Word.Document.12",
	mustCLSID("00020810-0000-0000-c000-000000000046"): "Excel.Sheet.5",
	mustCLSID("00020820-0000-0000-c000-000000000046"): "Excel.Sheet.8",
	mustCLSID("00020830-0000-0000-c000-000000000046"): "Excel.Sheet.12",
	mustCLSID("00020803-0000-0000-c000-000000000046"): "MSGraph.Chart.8",
	mustCLSID("64818d10-4f9b-11cf-86ea-00aa00b929e8"): "PowerPoint.Show.8",
	mustCLSID("cf4f55f4-8f87-4d47-80bb-5808164bb3f8"): "PowerPoint.Show.12",
	mustCLSID("0002ce02-0000-0000-c000-000000000046"): "Equation.3",
}

// Info describes the object, from its \1Ole and \1CompObj streams and its
// class. A damaged stream gives less detail.
func (o ObjectStorage) Info() ObjectInfo {
	out := ObjectInfo{Kind: EmbeddedObject, ClassID: o.ClassID}
	if b, ok := o.stream(compObjStream); ok {
		out.UserType, out.ProgID = readCompObj(b)
	}
	if out.ProgID == "" {
		out.ProgID = classes[o.ClassID]
	}
	linked := false
	if b, ok := o.stream(oleStream); ok {
		linked, out.LinkTarget = readOleStream(b)
	}
	switch {
	case linked:
		out.Kind = LinkedObject
	case out.ProgID == "Package" || o.ClassID == packageClass:
		out.Kind = PackageObject
	}
	return out
}

// reader takes fields from a structure; after a field that does not fit, ok is
// false and every further one is empty.
type reader struct {
	b  []byte
	ok bool
}

func (r *reader) take(n uint64) []byte {
	if !r.ok || n > uint64(len(r.b)) {
		r.ok = false
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) uint16() uint16 {
	if b := r.take(2); b != nil {
		return le.Uint16(b)
	}
	return 0
}

func (r *reader) uint32() uint32 {
	if b := r.take(4); b != nil {
		return le.Uint32(b)
	}
	return 0
}

// ansi reads a LengthPrefixedAnsiString ([MS-OLEDS] 2.1.4).
func (r *reader) ansi() string {
	return trimNUL(codepage.Text(1252, r.take(uint64(r.uint32()))))
}

// cstring reads a NUL-terminated ANSI string.
func (r *reader) cstring() string {
	i := bytes.IndexByte(r.b, 0)
	if i < 0 {
		r.ok = false
		return ""
	}
	return codepage.Text(1252, r.take(uint64(i + 1))[:i])
}

func unicodeText(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	return trimNUL(string(utf16.Decode(u)))
}

// clipboardFormat skips a ClipboardFormatOrAnsiString (2.3.1, 2.3.2) and
// returns the registered number or name of the format; width is that of a
// character of the name.
func (r *reader) clipboardFormat(width uint64) (format uint32, name string) {
	switch n := r.uint32(); n {
	case 0:
	case 0xFFFFFFFF, 0xFFFFFFFE:
		format = r.uint32()
	default:
		b := r.take(uint64(n) * width)
		if width == 1 {
			name = trimNUL(codepage.Text(1252, b))
		} else {
			name = unicodeText(b)
		}
	}
	return format, name
}

// readCompObj returns the display name and programmatic identifier of a
// CompObjStream (2.3.8).
func readCompObj(b []byte) (userType, progID string) {
	r := &reader{b, true}
	r.take(28)
	userType = r.ansi()
	r.clipboardFormat(1)
	// The third string is the programmatic identifier; one over 40 bytes
	// ends the structure.
	if n := r.uint32(); n > 0 && n <= 40 {
		progID = trimNUL(codepage.Text(1252, r.take(uint64(n))))
		if r.uint32() == 0x71B239F4 {
			// The length of this string is in bytes (2.1.5).
			if wide := unicodeText(r.take(uint64(r.uint32()))); wide != "" {
				userType = wide
			}
		}
	}
	return userType, progID
}

// readOleStream says whether an OLEStream (2.3.3) is that of a link, and where
// it points.
func readOleStream(b []byte) (linked bool, target string) {
	r := &reader{b, true}
	if r.uint32() != 0x02000001 {
		return false, ""
	}
	flags := r.uint32()
	r.take(8)
	// moniker reads a MONIKERSTREAM and the size that precedes it, which
	// counts itself.
	moniker := func() []byte {
		n := r.uint32()
		if n < 4 {
			return nil
		}
		return r.take(uint64(n - 4))
	}
	moniker() // reserved
	if !r.ok || flags&1 == 0 {
		return false, ""
	}
	relative, absolute := moniker(), moniker()
	if target = monikerPath(relative); target == "" {
		target = monikerPath(absolute)
	}
	return true, target
}

// monikerPath is the path of a file moniker ([MS-OSHARED] 2.3.7.8); other
// monikers give none.
func monikerPath(b []byte) string {
	r := &reader{b, true}
	if c := r.take(16); c == nil || CLSID(c) != fileMoniker {
		return ""
	}
	parents := int(r.uint16())
	path := trimNUL(codepage.Text(1252, r.take(uint64(r.uint32()))))
	if !r.ok {
		return ""
	}
	r.take(2 + 2 + 20)
	if size := r.uint32(); size >= 6 {
		n := r.uint32()
		r.uint16()
		if wide := r.take(uint64(n)); r.ok {
			path = unicodeText(wide)
		}
	}
	// A path holds far fewer parents than this.
	return strings.Repeat(`..\`, min(parents, 256)) + path
}

// NativeData returns the content of the \1Ole10Native stream (2.3.6): the data
// of an object in the format of the application.
func (o ObjectStorage) NativeData() ([]byte, bool) {
	b, ok := o.stream(nativeStream)
	if !ok || len(b) < 4 || uint64(le.Uint32(b)) > uint64(len(b)-4) {
		return nil, false
	}
	return b[4 : 4+le.Uint32(b)], true
}

// PackagedFile is the file a package object wraps.
type PackagedFile struct {
	// Label is the name the object shows, and Path the path the file had
	// where it was packaged. Both are as written.
	Label, Path string
	Data        []byte
}

// PackagedFile returns the file of a package object. It reports false for
// another object and for a damaged one. The layout is that of the Windows
// Packager, which no specification describes.
func (o ObjectStorage) PackagedFile() (PackagedFile, bool) {
	native, ok := o.NativeData()
	if !ok {
		return PackagedFile{}, false
	}
	r := &reader{native, true}
	if r.uint16() != 2 {
		return PackagedFile{}, false
	}
	out := PackagedFile{Label: r.cstring(), Path: r.cstring()}
	r.uint16()
	if r.uint16() != 3 { // 3 marks an embedded file, 1 a linked one
		return PackagedFile{}, false
	}
	r.take(uint64(r.uint32()))
	out.Data = r.take(uint64(r.uint32()))
	return out, r.ok
}

// Preview is the picture an object keeps of itself (2.3.4).
type Preview struct {
	// Format is a standard clipboard format, such as 3 for a Windows metafile,
	// 8 for a device-independent bitmap or 14 for an enhanced metafile; a
	// registered format has Name instead.
	Format uint32
	Name   string
	// Width and Height are as stored; for a metafile they are in hundredths of
	// a millimetre.
	Width, Height uint32
	Data          []byte
}

// Preview returns the first presentation stream of the object. It reports
// false when there is none or it is damaged.
func (o ObjectStorage) Preview() (Preview, bool) {
	b, ok := o.stream(presentationStream)
	if !ok {
		return Preview{}, false
	}
	r := &reader{b, true}
	var p Preview
	p.Format, p.Name = r.clipboardFormat(1)
	if n := r.uint32(); n > 4 {
		r.take(uint64(n - 4))
	}
	r.take(16) // aspect, index, advise flags, reserved
	p.Width, p.Height = r.uint32(), r.uint32()
	p.Data = r.take(uint64(r.uint32()))
	return p, r.ok && (p.Format != 0 || p.Name != "")
}

// trimNUL cuts the terminators off a string.
func trimNUL(s string) string { return strings.TrimRight(s, "\x00") }
