package vba

import (
	"encoding/binary"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/ole/propset"
)

// Where a binary file keeps its project ([MS-DOC] 2.1.9, [MS-XLS] 2.1.7).
const (
	docStorage = "/Macros"
	xlsStorage = "/_VBA_PROJECT_CUR"
)

// pidSignature is PIDDSI_DIGSIG, the property of the document summary that
// holds the VBA signature of a binary workbook or presentation ([MS-OSHARED]
// 2.3.2.4).
const pidSignature = 24

// readStream returns a stream of at most MaxPartSize bytes, or nil.
func readStream(f *ole.File, path string, lim diag.Limits) ([]byte, error) {
	e, ok := f.Stat(path)
	if !ok || e.Storage {
		return nil, nil
	}
	if e.Size > lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: lim.MaxPartSize, Location: diag.Location{Part: path}}
	}
	return f.ReadFile(path)
}

// summarySignature finds the signature property, and with remove takes it out.
func summarySignature(f *ole.File, lim diag.Limits, remove bool) (bool, error) {
	b, err := readStream(f, propset.DocumentSummaryStreamName, lim)
	if err != nil || b == nil {
		return false, err
	}
	s, _, err := propset.Read(b, propset.WithLimits(lim))
	if err != nil {
		return false, nil // no property can be read from it
	}
	set := s.Set(propset.DocumentSummaryInformation)
	if set == nil {
		return false, nil
	}
	if _, ok := set.Get(pidSignature); !ok {
		return false, nil
	}
	if !remove {
		return true, nil
	}
	set.Remove(pidSignature)
	if b, err = s.Marshal(); err != nil {
		return true, err
	}
	return true, f.SetStream(propset.DocumentSummaryStreamName, b)
}

// wordVariables are the document variables that hold the VBA signatures of a
// Word file ([MS-DOC] 2.9.298).
var wordVariables = []struct {
	name string
	kind SignatureKind
}{{"Sign", LegacySignature}, {"SigAgile", AgileSignature}, {"SigV3", V3Signature}}

// stwUser is the StwUser structure of the table stream, which holds the
// document variables of a Word file ([MS-DOC] 2.9.298).
type stwUser struct {
	doc, table []byte
	tableName  string
	// pair is where the FIB keeps fcStwUser and lcbStwUser.
	pair, fc, lcb, extra int
	// names holds each name with its extra bytes, values each Xst.
	names, values [][]byte
	damaged       bool
}

// readStwUser returns nil when the file is encrypted or its information block
// has no place for variables.
func readStwUser(f *ole.File, lim diag.Limits) (*stwUser, error) {
	doc, err := readStream(f, "/WordDocument", lim)
	if err != nil || len(doc) < 34 || u16(doc[0x0A:])&0x0100 != 0 {
		return nil, err
	}
	u := &stwUser{doc: doc, tableName: "/0Table", extra: 4}
	if u16(doc[0x0A:])&0x0200 != 0 {
		u.tableName = "/1Table"
	}
	// The pairs of the FIB follow its counted words and longs (2.5.1).
	at := 34 + 2*int(u16(doc[32:]))
	if at+2 > len(doc) {
		return nil, nil
	}
	at += 2 + 4*int(u16(doc[at:]))
	const index = 60
	if at+2 > len(doc) || u16(doc[at:]) <= index || at+2+8*index+8 > len(doc) {
		return nil, nil
	}
	u.pair = at + 2 + 8*index
	fc, lcb := uint64(u32(doc[u.pair:])), uint64(u32(doc[u.pair+4:]))
	if u.table, err = readStream(f, u.tableName, lim); err != nil || u.table == nil {
		return nil, err
	}
	if lcb == 0 {
		return u, nil
	}
	if lcb < 6 || fc+lcb > uint64(len(u.table)) {
		u.damaged = true
		return u, nil
	}
	u.fc, u.lcb = int(fc), int(lcb)
	b := u.table[u.fc : u.fc+u.lcb]
	count := int(u16(b[2:]))
	u.extra = int(u16(b[4:]))
	pos := 6
	take := func(n int) []byte {
		if pos+2 > len(b) {
			return nil
		}
		end := pos + 2 + 2*int(u16(b[pos:])) + n
		if end > len(b) {
			return nil
		}
		e := b[pos:end]
		pos = end
		return e
	}
	u.damaged = u16(b) != 0xFFFF
	for i := 0; i < count && !u.damaged; i++ {
		e := take(u.extra)
		u.names, u.damaged = append(u.names, e), e == nil
	}
	for i := 0; i < count && !u.damaged; i++ {
		e := take(0)
		u.values, u.damaged = append(u.values, e), e == nil
	}
	if u.damaged {
		u.names, u.values = nil, nil
	}
	return u, nil
}

func (u *stwUser) name(i int) string {
	return utf16Text(u.names[i][2 : len(u.names[i])-u.extra])
}

func (u *stwUser) valuesOf(name string) [][]byte {
	var out [][]byte
	for i := range u.names {
		if u.name(i) == name {
			out = append(out, u.values[i])
		}
	}
	return out
}

// removeSignatures takes the signature variables out and reports whether
// there were any.
func (u *stwUser) removeSignatures() bool {
	found := false
	for i := len(u.names) - 1; i >= 0; i-- {
		for _, k := range wordVariables {
			if u.name(i) == k.name {
				found = true
				u.names, u.values = slices.Delete(u.names, i, i+1), slices.Delete(u.values, i, i+1)
				break
			}
		}
	}
	return found
}

// write puts the variables back: where they were when they still fit, so that
// nothing else moves, and otherwise at the end of the table stream.
func (u *stwUser) write(f *ole.File) error {
	var out []byte
	if len(u.names) > 0 {
		out = binary.LittleEndian.AppendUint16([]byte{0xFF, 0xFF}, uint16(len(u.names)))
		out = binary.LittleEndian.AppendUint16(out, uint16(u.extra))
		for _, e := range append(slices.Clone(u.names), u.values...) {
			out = append(out, e...)
		}
	}
	table := slices.Clone(u.table)
	clear(table[u.fc : u.fc+u.lcb])
	at := u.fc
	if len(out) > u.lcb {
		at = len(table)
		table = append(table, out...)
	} else {
		copy(table[at:], out)
	}
	doc := slices.Clone(u.doc)
	binary.LittleEndian.PutUint32(doc[u.pair:], uint32(at))
	binary.LittleEndian.PutUint32(doc[u.pair+4:], uint32(len(out)))
	if err := f.SetStream(u.tableName, table); err != nil {
		return err
	}
	return f.SetStream("/WordDocument", doc)
}

// removeWordSignatures takes the signatures of a Word file out. Variables
// that cannot be read hold no signature an application could see.
func removeWordSignatures(f *ole.File, lim diag.Limits) error {
	u, err := readStwUser(f, lim)
	if err != nil || u == nil || !u.removeSignatures() {
		return err
	}
	return u.write(f)
}

var errVariables = diag.NewError(diag.ErrFormat, "vba.word-variables", diag.Location{Part: "/WordDocument"},
	"the document variables are damaged")

func storeWord(f *ole.File, signatures []StoredSignature, lim diag.Limits) error {
	u, err := readStwUser(f, lim)
	if err != nil {
		return err
	}
	// Older versions of Word lay the file out differently (2.5.1, nFib).
	if u == nil || u16(u.doc[2:]) < 0x00C1 {
		return errForm
	}
	if u.damaged {
		return errVariables
	}
	if u.lcb == 0 {
		u.extra = 4
	}
	u.removeSignatures()
	for _, k := range wordVariables {
		for _, s := range signatures {
			if s.Kind != k.kind {
				continue
			}
			value := wrapWord(s.Data)
			if value == nil || len(u.names) >= 0x7FF0 {
				return errForm
			}
			u.names = append(u.names, variableName(k.name, u.extra))
			u.values = append(u.values, value)
		}
	}
	if len(u.names) == 0 && u.lcb == 0 {
		return nil
	}
	return u.write(f)
}

func variableName(name string, extra int) []byte {
	out := binary.LittleEndian.AppendUint16(nil, uint16(len(name)))
	for _, c := range []byte(name) {
		out = append(out, c, 0)
	}
	return append(out, make([]byte, extra)...)
}

// Records of a workbook stream ([MS-XLS] 2.3).
const (
	biffBOF        = 0x0809
	biffEOF        = 0x000A
	biffFilePass   = 0x002F
	biffBoundSheet = 0x0085
	biffObProj     = 0x00D3
	biffObNoMacros = 0x01BD
	biffIndex      = 0x020B
	biffExtSST     = 0x00FF
)

var workbookStreams = []string{"/Workbook", "/Book"}

// beforeObProj are the records of the globals substream that come before
// ObProj ([MS-XLS] 2.1.7.20.3).
var beforeObProj = []uint16{biffBOF, 0x0086, 0x0060, 0x00E1, 0x00C1, 0x00E2, 0x005C, 0x005B, 0x0042, 0x0161, 0x01C0, 0x013D}

// editWorkbook takes the records that say a workbook has a project out of its
// globals, or with add puts ObProj in, and corrects the stream positions that
// move ([MS-XLS] 2.4.28, 2.4.107, 2.4.144).
func editWorkbook(b []byte, add bool) ([]byte, error) {
	type record struct {
		at, end int
		kind    uint16
	}
	var records []record
	for at := 0; at+4 <= len(b); {
		end := at + 4 + int(u16(b[at+2:]))
		if end > len(b) {
			return nil, diag.NewError(diag.ErrFormat, "vba.workbook-cut-short", diag.Location{}, "a record runs past the workbook stream")
		}
		records = append(records, record{at, end, u16(b[at:])})
		at = end
	}
	globals := slices.IndexFunc(records, func(r record) bool { return r.kind == biffEOF })
	if globals < 0 {
		return nil, diag.NewError(diag.ErrFormat, "vba.workbook-cut-short", diag.Location{}, "the workbook globals have no end")
	}
	// The change of length at each offset of the old stream.
	type change struct{ at, by int }
	var changes []change
	drop := map[int]bool{}
	insert, present := -1, false
	for i, r := range records[:globals] {
		switch {
		case r.kind == biffFilePass:
			return nil, diag.NewError(diag.ErrUnsupported, "encryption.vba-encrypted", diag.Location{}, "the workbook is encrypted; decrypt it first")
		case r.kind == biffObProj && add:
			present = true
		case r.kind == biffObProj, r.kind == biffObNoMacros:
			drop[i] = true
			changes = append(changes, change{r.end, r.at - r.end})
		}
		if slices.Contains(beforeObProj, r.kind) && (i == 0 || records[i-1].kind != biffBoundSheet) {
			insert = i
		}
	}
	var added []byte
	if add && !present {
		if insert < 0 {
			return nil, diag.NewError(diag.ErrFormat, "vba.workbook-cut-short", diag.Location{}, "the workbook globals have no beginning")
		}
		added = []byte{biffObProj, 0, 0, 0}
		changes = append(changes, change{records[insert].end, len(added)})
	}
	if len(changes) == 0 {
		return b, nil
	}
	move := func(field []byte) {
		old := int(u32(field))
		if old == 0 {
			return
		}
		n := old
		for _, c := range changes {
			if c.at <= old {
				n += c.by
			}
		}
		binary.LittleEndian.PutUint32(field, uint32(n))
	}
	out := make([]byte, 0, len(b)+len(added))
	for i, r := range records {
		if drop[i] {
			continue
		}
		start := len(out)
		out = append(out, b[r.at:r.end]...)
		body := out[start+4:]
		switch r.kind {
		case biffBoundSheet:
			if len(body) >= 4 {
				move(body)
			}
		case biffIndex:
			for at := 12; at+4 <= len(body); at += 4 {
				move(body[at:])
			}
		case biffExtSST:
			for at := 2; at+8 <= len(body); at += 8 {
				move(body[at:])
			}
		}
		if added != nil && i == insert {
			out = append(out, added...)
		}
	}
	return append(out, b[records[len(records)-1].end:]...), nil
}

// workbookRecords edits every workbook stream of the file.
func workbookRecords(f *ole.File, lim diag.Limits, add bool) error {
	for _, name := range workbookStreams {
		b, err := readStream(f, name, lim)
		if err != nil {
			return err
		}
		if b == nil {
			continue
		}
		out, err := editWorkbook(b, add)
		if err != nil {
			return err
		}
		if !slices.Equal(out, b) {
			if err := f.SetStream(name, out); err != nil {
				return err
			}
		}
	}
	return nil
}

// graft puts the whole of src into the storage at path of dst, in place of
// what is there.
func graft(dst *ole.File, path string, src *ole.File) error {
	dst.Remove(path)
	if err := dst.SetStorage(path, src.Root().Metadata); err != nil {
		return err
	}
	for e := range src.Entries() {
		if e.Storage {
			if err := dst.SetStorage(path+e.Path, e.Metadata); err != nil {
				return err
			}
			continue
		}
		data, err := src.ReadFile(e.Path)
		if err != nil {
			return err
		}
		if err := dst.SetStream(path+e.Path, data); err != nil {
			return err
		}
	}
	return nil
}
