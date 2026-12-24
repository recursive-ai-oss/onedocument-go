package pptbin

import (
	"encoding/binary"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/internal/zipio"
)

var le = binary.LittleEndian

const (
	streamDocument = "PowerPoint Document"
	streamUser     = "Current User"
	streamPictures = "Pictures"

	encryptedToken = 0xF3D1C4DF // CurrentUserAtom.headerToken (2.3.2)
)

// The record types of 2.13.24 that are used.
const (
	rtDocument        = 0x03E8
	rtDocumentAtom    = 0x03E9
	rtSlide           = 0x03EE
	rtSlideAtom       = 0x03EF
	rtNotes           = 0x03F0
	rtNotesAtom       = 0x03F1
	rtEnvironment     = 0x03F2
	rtSlidePersist    = 0x03F3
	rtMainMaster      = 0x03F8
	rtSlideShow       = 0x03F9
	rtVbaInfo         = 0x03FF
	rtVbaInfoAtom     = 0x0400
	rtExObjList       = 0x0409
	rtDrawingGroup    = 0x040B
	rtDrawing         = 0x040C
	rtNamedShows      = 0x0410
	rtNamedShow       = 0x0411
	rtNamedSlides     = 0x0412
	rtList            = 0x07D0
	rtFontCollection  = 0x07D5
	rtSound           = 0x07E4
	rtColorScheme     = 0x07F0
	rtExObjRef        = 0x0BC1
	rtPlaceholder     = 0x0BC3
	rtOutlineRef      = 0x0F9E
	rtTextHeader      = 0x0F9F
	rtTextChars       = 0x0FA0
	rtStyleText       = 0x0FA1
	rtMasterTextProp  = 0x0FA2
	rtTextMasterStyle = 0x0FA3
	rtCFException     = 0x0FA4
	rtPFException     = 0x0FA5
	rtTextRuler       = 0x0FA6
	rtTextBytes       = 0x0FA8
	rtSIDefault       = 0x0FA9
	rtSpecialInfo     = 0x0FAA
	rtDefaultRuler    = 0x0FAB
	rtStyleText9      = 0x0FAC
	rtOutlineProps9   = 0x0FAE
	rtOutlineHeader9  = 0x0FAF
	rtFontEntity      = 0x0FB7
	rtCString         = 0x0FBA
	rtExOleObjAtom    = 0x0FC3
	rtHandout         = 0x0FC9
	rtExOleEmbed      = 0x0FCC
	rtExOleLink       = 0x0FCE
	rtHyperlinkAtom   = 0x0FD3
	rtHyperlink       = 0x0FD7
	rtSlideNumberMC   = 0x0FD8
	rtHeadersFooters  = 0x0FD9
	rtHFAtom          = 0x0FDA
	rtTextInteractive = 0x0FDF
	rtExControl       = 0x0FEE
	rtSlideList       = 0x0FF0
	rtInteractive     = 0x0FF2
	rtInteractiveAtom = 0x0FF3
	rtUserEdit        = 0x0FF5
	rtDateMC          = 0x0FF7
	rtGenericDateMC   = 0x0FF8
	rtHeaderMC        = 0x0FF9
	rtFooterMC        = 0x0FFA
	rtExVideo         = 0x1005
	rtExAviMovie      = 0x1006
	rtExMciMovie      = 0x1007
	rtExMidi          = 0x100D
	rtExCdAudio       = 0x100E
	rtExWavEmbedded   = 0x100F
	rtExWavLink       = 0x1010
	rtStorage         = 0x1011 // ExOleObjStg and VbaProjectStg
	rtAnimationInfo   = 0x1014
	rtRtfDateMC       = 0x1015
	rtProgTags        = 0x1388
	rtProgBinaryTag   = 0x138A
	rtBinaryTagData   = 0x138B
	rtPersistDir      = 0x1772
	rtComment10       = 0x2EE0
	rtComment10Atom   = 0x2EE1
	rtBuildList       = 0x2B02
	rtTimeNode        = 0xF144 // ExtTimeNodeContainer (2.8.15)
)

// record is a record of the stream. [MS-PPT] records and those of the drawing
// layer have the same header (2.3.1).
type record = officeart.Record

func child(b []byte, typ int) []byte {
	r, _ := officeart.Child(b, typ)
	return r.Data
}

// instance returns the first record directly in b of the type and instance.
func instance(b []byte, typ, inst int) ([]byte, bool) {
	for r := range officeart.Records(b) {
		if r.Type == typ && r.Instance == inst {
			return r.Data, true
		}
	}
	return nil, false
}

func cstring(b []byte, inst int) string {
	d, _ := instance(b, rtCString, inst)
	return utf16String(d)
}

func utf16s(b []byte) []uint16 {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	return u
}

// utf16String reads a string that may end early at a null character.
func utf16String(b []byte) string {
	u := utf16s(b)
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// at returns the record at the offset, which has to be of the type. A type of
// zero takes any.
func (f *File) at(offset uint32, typ int) (record, bool) {
	if int64(offset) >= int64(len(f.stream)) {
		return record{}, false
	}
	r, _, ok := officeart.Next(f.stream[offset:])
	return r, ok && (typ == 0 || r.Type == typ)
}

// object returns the persist object with the identifier.
func (f *File) object(id uint32, typ int) (record, bool) {
	off, ok := f.persist[id]
	if !ok {
		return record{}, false
	}
	return f.at(off, typ)
}

// readEdits follows the chain of user edits from the newest one, which the
// Current User stream points to, and collects the persist directory (2.1.2).
// When that does not work, the last user edit of the stream is taken.
func (f *File) readEdits(user []byte) error {
	var first error
	if len(user) >= 20 {
		first = f.followEdits(le.Uint32(user[16:]))
	} else {
		first = formatError("ppt.current-user", 0, "the Current User stream is missing or cut short")
	}
	if first == nil {
		return nil
	}
	last := -1
	for off := 0; off+8 <= len(f.stream); {
		r, n, ok := officeart.Next(f.stream[off:])
		if !ok {
			break
		}
		if r.Type == rtUserEdit && len(r.Data) >= 28 {
			last = off
		}
		off += n
	}
	f.edits = nil
	clear(f.persist)
	if last < 0 {
		return first
	}
	if err := f.followEdits(uint32(last)); err != nil {
		return err
	}
	f.defect("ppt.edit-chain", diag.Repaired, last, "the newest user edit was found by searching the stream: "+first.Error())
	return nil
}

func (f *File) followEdits(offset uint32) error {
	f.edits = nil
	clear(f.persist)
	entries, limit := 0, len(f.stream)/4+1
	for at := offset; ; {
		r, ok := f.at(at, rtUserEdit)
		if !ok || len(r.Data) < 28 {
			return formatError("ppt.user-edit", int(at), "a user edit is missing")
		}
		e := UserEdit{Offset: at, OffsetLastEdit: le.Uint32(r.Data[8:]), OffsetPersistDirectory: le.Uint32(r.Data[12:]),
			DocumentPersistID: le.Uint32(r.Data[16:])}
		dir, ok := f.at(e.OffsetPersistDirectory, rtPersistDir)
		if !ok {
			return formatError("ppt.persist-directory", int(e.OffsetPersistDirectory), "a persist directory is missing")
		}
		// PersistDirectoryEntry (2.3.5): a first identifier and a count.
		for d := dir.Data; len(d) >= 4; {
			id, n := le.Uint32(d)&0xFFFFF, int(le.Uint32(d)>>20)
			d = d[4:]
			if n > len(d)/4 {
				return formatError("ppt.persist-directory", int(e.OffsetPersistDirectory), "a persist directory is cut short")
			}
			// Edits can share one directory, so entries are counted each time.
			if entries += n + 1; entries > limit {
				return formatError("ppt.persist-directory", int(e.OffsetPersistDirectory), "the persist directories have too many entries")
			}
			for i := range n {
				key := id + uint32(i)
				if _, seen := f.persist[key]; !seen {
					if len(f.persist) >= f.lim.MaxParts {
						return &diag.LimitError{Limit: "MaxParts", Max: int64(f.lim.MaxParts)}
					}
					f.persist[key] = le.Uint32(d[4*i:])
				}
			}
			d = d[4*n:]
		}
		f.edits = append(f.edits, e)
		if e.OffsetLastEdit == 0 {
			return nil
		}
		// Edits are appended, so the chain goes backwards and ends.
		if e.OffsetLastEdit >= at {
			f.defect("ppt.edit-chain", diag.Dropped, int(at), "the chain of user edits loops")
			return nil
		}
		at = e.OffsetLastEdit
	}
}

// readDocument reads the document container: sizes, fonts and the lists of
// masters, slides and notes (2.4).
func (f *File) readDocument() error {
	doc, ok := f.object(f.edits[0].DocumentPersistID, rtDocument)
	if !ok {
		return formatError("ppt.no-document", 0, "the document container is missing")
	}
	f.document = doc.Data
	atom := child(f.document, rtDocumentAtom)
	if len(atom) < 40 {
		return formatError("ppt.no-document", 0, "the document atom is missing")
	}
	i32 := func(at int) int32 { return int32(le.Uint32(atom[at:])) }
	f.slideSize = Size{i32(0), i32(4)}
	f.notesSize = Size{i32(8), i32(12)}
	f.notesMaster, f.handoutRef = le.Uint32(atom[24:]), le.Uint32(atom[28:])
	f.firstSlide = int(le.Uint16(atom[32:]))

	fonts := child(child(f.document, rtEnvironment), rtFontCollection)
	for r := range officeart.Records(fonts) {
		// FontEntityAtom (2.9.10): the instance is the index. A collection
		// with gaps keeps them empty.
		if r.Type != rtFontEntity || r.Instance > 128 {
			continue
		}
		for len(f.fonts) <= r.Instance {
			f.fonts = append(f.fonts, "")
		}
		f.fonts[r.Instance] = utf16String(r.Data[:min(64, len(r.Data))])
	}

	info := child(child(child(f.document, rtList), rtVbaInfo), rtVbaInfoAtom)
	if len(info) >= 12 && le.Uint32(info[4:]) != 0 {
		f.vbaRef = le.Uint32(info)
	}

	if err := f.readMasterList(); err != nil {
		return err
	}
	return f.readSlideLists()
}

func (f *File) checkCount(n int) error {
	if n >= f.lim.MaxParts {
		return &diag.LimitError{Limit: "MaxParts", Max: int64(f.lim.MaxParts)}
	}
	return nil
}

// claim counts the bytes of the object a list names. Objects of their own lie
// one after another in the stream, so those that add up to more than the stream
// are the same bytes named again, which would be converted again each time.
func (f *File) claim(c record) bool {
	if f.claimed += len(c.Data) + 8; f.claimed <= len(f.stream) {
		return true
	}
	f.defect("ppt.shared-object", diag.Dropped, 0, "entries of a list name the same data")
	return false
}

func (f *File) readMasterList() error {
	list, _ := instance(f.document, rtSlideList, 1)
	seen := map[uint32]bool{}
	for r := range officeart.Records(list) {
		// MasterPersistAtom (2.4.14.2).
		if r.Type != rtSlidePersist || len(r.Data) < 16 {
			continue
		}
		id := le.Uint32(r.Data)
		if seen[id] {
			f.defect("ppt.repeated-slide", diag.Dropped, 0, "a master is listed twice")
			continue
		}
		seen[id] = true
		if err := f.checkCount(len(f.masters)); err != nil {
			return err
		}
		c, ok := f.object(id, 0)
		if !ok || c.Type != rtMainMaster && c.Type != rtSlide {
			f.defect("ppt.missing-master", diag.Dropped, 0, "a master of the list is not there")
			continue
		}
		if !f.claim(c) {
			continue
		}
		f.masters = append(f.masters, MasterEntry{MasterID: le.Uint32(r.Data[12:]), Title: c.Type == rtSlide, persistID: id})
	}
	return nil
}

func (f *File) readSlideLists() error {
	list, _ := instance(f.document, rtSlideList, 0)
	seen := map[uint32]bool{}
	open := false // whether text records belong to the last slide
	start, off := 0, 0
	closeSlide := func() {
		if !open {
			return
		}
		for r := range officeart.Records(list[start:off]) {
			s := &f.slides[len(f.slides)-1]
			s.outline = append(s.outline, r)
		}
		open = false
	}
	for off+8 <= len(list) {
		r, n, _ := officeart.Next(list[off:])
		if r.Type != rtSlidePersist || len(r.Data) < 16 {
			off += n
			continue
		}
		closeSlide()
		off += n
		start = off
		id := le.Uint32(r.Data)
		if seen[id] {
			f.defect("ppt.repeated-slide", diag.Dropped, 0, "a slide is listed twice")
			continue
		}
		seen[id] = true
		if err := f.checkCount(len(f.slides)); err != nil {
			return err
		}
		c, ok := f.object(id, rtSlide)
		if !ok {
			f.defect("ppt.missing-slide", diag.Dropped, 0, "a slide of the list is not there")
			continue
		}
		if !f.claim(c) {
			continue
		}
		e := SlideEntry{SlideID: le.Uint32(r.Data[12:]), persistID: id}
		if atom := child(c.Data, rtSlideAtom); len(atom) >= 22 {
			e.MasterID, e.NotesID = le.Uint32(atom[12:]), le.Uint32(atom[16:])
		}
		f.slides = append(f.slides, e)
		open = true
	}
	off = len(list)
	closeSlide()

	list, _ = instance(f.document, rtSlideList, 2)
	clear(seen)
	for r := range officeart.Records(list) {
		if r.Type != rtSlidePersist || len(r.Data) < 16 {
			continue
		}
		id := le.Uint32(r.Data)
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := f.checkCount(len(f.notes)); err != nil {
			return err
		}
		c, ok := f.object(id, rtNotes)
		if !ok {
			f.defect("ppt.missing-notes", diag.Dropped, 0, "a notes slide of the list is not there")
			continue
		}
		if !f.claim(c) {
			continue
		}
		e := NotesEntry{NotesID: le.Uint32(r.Data[12:]), persistID: id}
		if atom := child(c.Data, rtNotesAtom); len(atom) >= 4 {
			e.SlideID = le.Uint32(atom)
		}
		f.notes = append(f.notes, e)
	}
	return nil
}

// storage returns the structured storage of an ExOleObjStg or VbaProjectStg
// persist object, inflated when it is compressed (2.10.34, 2.10.40).
func (f *File) storage(id uint32) ([]byte, error) {
	r, ok := f.object(id, rtStorage)
	if !ok {
		return nil, nil
	}
	if r.Instance == 0 {
		return r.Data, nil
	}
	if len(r.Data) < 4 {
		return nil, nil
	}
	size := int64(le.Uint32(r.Data))
	if size > f.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: f.lim.MaxPartSize}
	}
	return zipio.InflateZlib(r.Data[4:], size)
}

// progTag returns the data of the binary tag of that name in the programmable
// tags among the records of b (2.5.19 to 2.5.22).
func progTag(b []byte, name string) []byte {
	for tags := range officeart.Records(b) {
		if tags.Type != rtProgTags {
			continue
		}
		for r := range officeart.Records(tags.Data) {
			if r.Type == rtProgBinaryTag && utf16String(child(r.Data, rtCString)) == name {
				return child(r.Data, rtBinaryTagData)
			}
		}
	}
	return nil
}
