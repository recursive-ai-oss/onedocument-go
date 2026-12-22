package ole

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"path"
	"strings"

	"recursiveai.org/go/onedocument/internal/codepage"
	"recursiveai.org/go/onedocument/opc"
)

// Embedding is an object to put into a document: the content of its part and
// what the document says about it. [NewEmbedding] makes one from a file.
type Embedding struct {
	// ProgID is the programmatic identifier of the application that opens the
	// object, such as "Excel.Sheet.12" or "Package".
	ProgID string
	// Data is a compound file holding an object, or, for an Office document
	// embedded as it is, the document. It is retained.
	Data []byte
	// Preview is a PNG or JPEG picture (spreadsheets also take TIFF, BMP, EMF
	// and WMF) that stands for the object until it is
	// opened; when it is nil a plain grey one is used.
	Preview []byte
}

// officeDocuments are the documents that Office embeds as they are.
var officeDocuments = map[string]struct{ progID, contentType string }{
	".docx": {"Word.Document.12", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	".docm": {"Word.DocumentMacroEnabled.12", "application/vnd.ms-word.document.macroEnabled.12"},
	".xlsx": {"Excel.Sheet.12", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	".xlsm": {"Excel.SheetMacroEnabled.12", "application/vnd.ms-excel.sheet.macroEnabled.12"},
	".xlsb": {"Excel.SheetBinaryMacroEnabled.12", "application/vnd.ms-excel.sheet.binary.macroEnabled.12"},
	".pptx": {"PowerPoint.Show.12", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
	".pptm": {"PowerPoint.ShowMacroEnabled.12", "application/vnd.ms-powerpoint.presentation.macroEnabled.12"},
}

var le = binary.LittleEndian

const zipMagic = "PK\x03\x04"

// NewEmbedding makes the object for a file. An Office document of the XML
// formats, told by the extension of name, is embedded as it is; any other file
// is wrapped in a package object, which opens it with whatever program the
// reader's system has for the name. Only the last element of name is kept.
func NewEmbedding(name string, data []byte) (Embedding, error) {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0) {
		return Embedding{}, badCall("ole.embedding", "a file needs a name")
	}
	if doc, ok := officeDocuments[strings.ToLower(path.Ext(name))]; ok && bytes.HasPrefix(data, []byte(zipMagic)) {
		return Embedding{ProgID: doc.progID, Data: data}, nil
	}
	if len(data) > 1<<30 {
		return Embedding{}, badCall("ole.embedding", "a file over 1 GB cannot be packaged")
	}
	file, err := packageObject(name, data)
	if err != nil {
		return Embedding{}, err
	}
	return Embedding{ProgID: "Package", Data: file}, nil
}

// packageObject builds the compound file of a Windows Packager object around a
// file.
func packageObject(name string, data []byte) ([]byte, error) {
	ansi := append(codepage.Encode(1252, name), 0)
	var native []byte
	native = le.AppendUint16(native, 2)
	native = append(native, ansi...) // the label
	native = append(native, ansi...) // the path the file had
	native = le.AppendUint16(native, 0)
	native = le.AppendUint16(native, 3) // an embedded file
	native = le.AppendUint32(native, uint32(len(ansi)))
	native = append(native, ansi...)
	native = le.AppendUint32(native, uint32(len(data)))
	native = append(native, data...)
	native = le.AppendUint16(native, 0)

	lp := func(b []byte, s string) []byte {
		b = le.AppendUint32(b, uint32(len(s)+1))
		return append(append(b, s...), 0)
	}
	// The CompObjStream of [MS-OLEDS] 2.3.8, without Unicode strings.
	compObj := le.AppendUint32(le.AppendUint32(nil, 0xFFFE0001), 0x0A03)
	compObj = le.AppendUint32(compObj, 0xFFFFFFFF)
	compObj = append(compObj, packageClass[:]...)
	compObj = lp(compObj, "OLE Package")
	compObj = le.AppendUint32(compObj, 0)
	compObj = lp(compObj, "Package")
	compObj = le.AppendUint32(compObj, 0x71B239F4)
	compObj = append(compObj, make([]byte, 12)...)

	// The OLEStream of an embedded object (2.3.3).
	ole := le.AppendUint32(nil, 0x02000001)
	ole = append(ole, make([]byte, 16)...)

	f := New()
	if err := f.SetStorage("/", Metadata{Class: packageClass}); err != nil {
		return nil, err
	}
	for _, part := range []struct {
		name string
		data []byte
	}{{nativeStream, append(le.AppendUint32(nil, uint32(len(native))), native...)}, {compObjStream, compObj}, {oleStream, ole}} {
		if err := f.AddStream(part.name, part.data); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	_, err := f.WriteTo(&out)
	return out.Bytes(), err
}

// Package reports whether the data is an Office document embedded as it is,
// rather than a compound file.
func (e Embedding) Package() bool { return bytes.HasPrefix(e.Data, []byte(zipMagic)) }

func (e Embedding) relationship(strict bool) string {
	base := transitionalRels
	if strict {
		base = strictRels
	}
	if e.Package() {
		return base + "/package"
	}
	return base + "/oleObject"
}

// RelationshipType is the type of the relationship that leads from a part to
// the part of the object.
func (e Embedding) RelationshipType(strict bool) string { return e.relationship(strict) }

// AddPart adds the part of the object to the package, under a free name in the
// directory dir such as "/word/embeddings". The caller relates it to the part
// that shows the object, with [Embedding.RelationshipType]; the document,
// spreadsheet and presentation packages do all of it.
func (e Embedding) AddPart(pkg *opc.Package, dir string) (*opc.Part, error) {
	if len(e.Data) == 0 {
		return nil, badCall("ole.embedding", "the embedding has no data")
	}
	stem, ext, contentType := "oleObject", ".bin", ObjectContentType
	if e.Package() {
		stem = "package"
		ext, contentType = ".zip", "application/zip"
		for x, doc := range officeDocuments {
			if doc.progID == e.ProgID {
				ext, contentType = x, doc.contentType
			}
		}
	}
	return pkg.Add(freeName(pkg, dir, stem, ext), contentType, e.Data)
}

// greyPicture is a 1 by 1 grey PNG.
var greyPicture, _ = hex.DecodeString("89504e470d0a1a0a0000000d49484452000000010000000108000000003a" +
	"7e9b550000000a4944415478da6338000000c200c1ffd62ddc0000000049454e44ae426082")

// Picture returns the preview of the embedding, or the plain grey picture when
// it has none. The slice must not be modified.
func (e Embedding) Picture() []byte {
	if e.Preview != nil {
		return e.Preview
	}
	return greyPicture
}
