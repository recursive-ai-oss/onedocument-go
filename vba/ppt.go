package vba

import (
	"encoding/binary"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/ole"
)

// Records of a PowerPoint Document stream ([MS-PPT] 2.13.24).
const (
	pptDocument         = 0x03E8
	pptEndDocument      = 0x03EA
	pptVBAInfo          = 0x03FF
	pptVBAInfoAtom      = 0x0400
	pptDocInfoList      = 0x07D0
	pptSlideList        = 0x0FF0
	pptUserEdit         = 0x0FF5
	pptStorage          = 0x1011
	pptPersistDirectory = 0x1772

	// The headerToken of an encrypted presentation (2.3.2).
	pptEncryptedToken = 0xF3D1C4DF
)

// What follows the document's own information in its container (2.4.1).
var afterDocInfo = []uint16{0x0FD9, 0x0401, 0x0410, 0x0402, 0x0406, 0x1770, 0x0428, pptEndDocument}

type pptRecord struct {
	at, end int
	verInst uint16
	kind    uint16
}

func (r pptRecord) instance() uint16 { return r.verInst >> 4 }

// pptRecords returns the records that lie one after another in b[from:to].
func pptRecords(b []byte, from, to int) []pptRecord {
	var out []pptRecord
	for at := from; at+8 <= to; {
		n := uint64(u32(b[at+4:]))
		if n > uint64(to-at-8) {
			break
		}
		end := at + 8 + int(n)
		out = append(out, pptRecord{at, end, u16(b[at:]), u16(b[at+2:])})
		at = end
	}
	return out
}

type presentation struct {
	lim     diag.Limits
	doc     []byte
	current []byte
	top     []pptRecord
	info    []int             // offsets of the VBAInfoAtoms
	edit    int               // offset of the newest UserEditAtom, or -1
	persist map[uint32]uint32 // persist identifiers to offsets
	// projects are the storage records that hold a project.
	projects []pptRecord
	active   int // index in projects, or -1
	source   *ole.File
}

// readPresentation returns nil when the file has no presentation stream.
func readPresentation(f *ole.File, lim diag.Limits) (*presentation, error) {
	doc, err := readStream(f, "/PowerPoint Document", lim)
	if err != nil || doc == nil {
		return nil, err
	}
	current, err := readStream(f, "/Current User", lim)
	if err != nil {
		return nil, err
	}
	if len(current) >= 16 && u32(current[12:]) == pptEncryptedToken {
		return nil, diag.NewError(diag.ErrUnsupported, "encryption.vba-encrypted", diag.Location{}, "the presentation is encrypted; decrypt it first")
	}
	p := &presentation{lim: lim, doc: doc, current: current, top: pptRecords(doc, 0, len(doc)), edit: -1, active: -1,
		persist: map[uint32]uint32{}}

	// Containers are walked with a list, not by recursion.
	work := slices.Clone(p.top)
	for len(work) > 0 {
		r := work[len(work)-1]
		work = work[:len(work)-1]
		switch {
		case r.kind == pptVBAInfoAtom && r.end-r.at >= 20:
			p.info = append(p.info, r.at)
		case r.verInst&0xF == 0xF:
			work = append(work, pptRecords(doc, r.at+8, r.end)...)
		}
	}
	slices.Sort(p.info)
	p.persistDirectory()

	budget := limits.Expanded(lim, int64(len(doc)))
	for _, r := range p.top {
		if r.kind != pptStorage {
			continue
		}
		data := doc[r.at+8 : r.end]
		if r.instance() == 1 {
			if len(data) < 4 {
				continue
			}
			if data, err = zipio.InflateZlib(data[4:], min(lim.MaxPartSize, max(budget, 1))); err != nil {
				if _, over := err.(*diag.LimitError); over {
					return nil, err
				}
				continue
			}
		}
		budget -= int64(len(data))
		inner, err := ole.OpenBytes(data, ole.WithLimits(lim))
		if err != nil || !hasProject(inner, "") {
			continue
		}
		p.projects = append(p.projects, r)
		// The last one saved, unless the document names another.
		if p.active < 0 || p.isNamed(r) || !p.isNamed(p.projects[p.active]) {
			p.active, p.source = len(p.projects)-1, inner
		}
	}
	return p, nil
}

// isNamed reports whether the document's VBAInfoAtom points at the record.
func (p *presentation) isNamed(r pptRecord) bool {
	if len(p.info) == 0 {
		return false
	}
	at, ok := p.persist[u32(p.doc[p.info[len(p.info)-1]+8:])]
	return ok && int(at) == r.at
}

// persistDirectory follows the chain of edits from the newest, whose entries
// win ([MS-PPT] 2.1.2).
func (p *presentation) persistDirectory() {
	if len(p.current) < 20 {
		return
	}
	body := func(at int, kind uint16) []byte {
		if at < 0 || at+8 > len(p.doc) || u16(p.doc[at+2:]) != kind {
			return nil
		}
		n := uint64(u32(p.doc[at+4:]))
		if n > uint64(len(p.doc)-at-8) {
			return nil
		}
		return p.doc[at+8 : at+8+int(n)]
	}
	at := int(u32(p.current[16:]))
	for previous := len(p.doc); at < previous; {
		edit := body(at, pptUserEdit)
		if len(edit) < 28 {
			return
		}
		if p.edit < 0 {
			p.edit = at
		}
		dir := body(int(u32(edit[12:])), pptPersistDirectory)
		for len(dir) >= 4 {
			head := u32(dir)
			first, count := head&0xFFFFF, int(head>>20)
			dir = dir[4:]
			for i := 0; i < count && len(dir) >= 4; i++ {
				if _, ok := p.persist[first+uint32(i)]; !ok && len(p.persist) <= len(p.doc)/8 {
					p.persist[first+uint32(i)] = u32(dir)
				}
				dir = dir[4:]
			}
		}
		previous, at = at, int(u32(edit[8:]))
		if at == 0 {
			return
		}
	}
}

// emptyRecord blanks a storage record where it lies, so that no offset moves.
func emptyRecord(doc []byte, r pptRecord) {
	body := doc[r.at+8 : r.end]
	clear(body)
	if r.instance() != 1 {
		return
	}
	if empty := zipio.DeflateZlib(nil); len(body) >= 4+len(empty) {
		copy(body[4:], empty)
	} else {
		binary.LittleEndian.PutUint16(doc[r.at:], 0)
	}
}

// remove empties every project storage and says there are no macros.
func (p *presentation) remove(f *ole.File) error {
	if len(p.projects) == 0 {
		return nil
	}
	doc := slices.Clone(p.doc)
	for _, r := range p.projects {
		emptyRecord(doc, r)
	}
	for _, at := range p.info {
		binary.LittleEndian.PutUint32(doc[at+12:], 0) // fHasMacros
	}
	return f.SetStream("/PowerPoint Document", doc)
}

func pptAppend(doc []byte, verInst, kind uint16, body []byte) []byte {
	doc = binary.LittleEndian.AppendUint16(doc, verInst)
	doc = binary.LittleEndian.AppendUint16(doc, kind)
	doc = binary.LittleEndian.AppendUint32(doc, uint32(len(body)))
	return append(doc, body...)
}

// set stores a project as a new persist object by appending an edit, as
// PowerPoint's own saving does ([MS-PPT] 2.1.2), and empties the old copies.
func (p *presentation) set(f *ole.File, project []byte) error {
	cannot := diag.NewError(diag.ErrUnsupported, "unsupported.vba-presentation", diag.Location{},
		"the presentation has no edit chain to add the project to")
	if p.edit < 0 {
		return cannot
	}
	doc := slices.Clone(p.doc)
	edit := slices.Clone(doc[p.edit+8 : p.edit+8+int(u32(doc[p.edit+4:]))])
	documentID := u32(edit[16:])
	highest := u32(edit[20:])
	for id := range p.persist {
		highest = max(highest, id)
	}
	var id uint32
	if p.active >= 0 {
		for n, at := range p.persist {
			if int(at) == p.projects[p.active].at && (id == 0 || n < id) {
				id = n
			}
		}
	}
	if id == 0 {
		highest++
		id = highest
	}
	if id > 0xFFFFE || documentID > 0xFFFFF {
		return cannot
	}
	for _, r := range p.projects {
		emptyRecord(doc, r)
	}

	var directory []byte
	entry := func(id uint32, at int) {
		directory = binary.LittleEndian.AppendUint32(directory, id|1<<20)
		directory = binary.LittleEndian.AppendUint32(directory, uint32(at))
	}
	entry(id, len(doc))
	body := binary.LittleEndian.AppendUint32(nil, uint32(len(project)))
	doc = pptAppend(doc, 1<<4, pptStorage, append(body, zipio.DeflateZlib(project)...))

	for _, at := range p.info {
		binary.LittleEndian.PutUint32(doc[at+8:], id)
		binary.LittleEndian.PutUint32(doc[at+12:], 1)
	}
	if len(p.info) == 0 {
		at, ok := p.persist[documentID]
		i := slices.IndexFunc(p.top, func(r pptRecord) bool { return ok && r.at == int(at) && r.kind == pptDocument })
		if i < 0 {
			return cannot
		}
		entry(documentID, len(doc))
		doc = pptAppend(doc, p.top[i].verInst, pptDocument, p.withVBAInfo(p.top[i], id))
	}

	binary.LittleEndian.PutUint32(edit[8:], uint32(p.edit))
	binary.LittleEndian.PutUint32(edit[12:], uint32(len(doc)))
	binary.LittleEndian.PutUint32(edit[20:], highest)
	doc = pptAppend(doc, 0, pptPersistDirectory, directory)
	current := slices.Clone(p.current)
	binary.LittleEndian.PutUint32(current[16:], uint32(len(doc)))
	doc = pptAppend(doc, 0, pptUserEdit, edit)
	if err := f.SetStream("/PowerPoint Document", doc); err != nil {
		return err
	}
	return f.SetStream("/Current User", current)
}

// withVBAInfo is the content of the document container with a VBAInfoContainer
// added to its information list (2.4.4, 2.4.10, 2.4.11).
func (p *presentation) withVBAInfo(document pptRecord, id uint32) []byte {
	atom := binary.LittleEndian.AppendUint32(nil, id)
	atom = binary.LittleEndian.AppendUint32(atom, 1) // fHasMacros
	atom = binary.LittleEndian.AppendUint32(atom, 2) // version
	info := pptAppend(nil, 0x001F, pptVBAInfo, pptAppend(nil, 2, pptVBAInfoAtom, atom))
	var out []byte
	done := false
	kids := pptRecords(p.doc, document.at+8, document.end)
	for _, r := range kids {
		if !done && r.kind == pptDocInfoList {
			out = pptAppend(out, r.verInst, r.kind, append(slices.Clone(p.doc[r.at+8:r.end]), info...))
			done = true
			continue
		}
		if !done && (slices.Contains(afterDocInfo, r.kind) || r.kind == pptSlideList && r.instance() != 1) {
			out = pptAppend(out, 0x000F, pptDocInfoList, info)
			done = true
		}
		out = append(out, p.doc[r.at:r.end]...)
	}
	if !done {
		out = pptAppend(out, 0x000F, pptDocInfoList, info)
	}
	return out
}
