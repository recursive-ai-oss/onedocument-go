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

// wordSignature finds the document variable "Sign", which holds the VBA
// signature of a Word file ([MS-OSHARED] 2.3.2.3), in the StwUser structure of
// the table stream ([MS-DOC] 2.9.298), and with remove takes it out.
func wordSignature(f *ole.File, lim diag.Limits, remove bool) ([]byte, bool, error) {
	doc, err := readStream(f, "/WordDocument", lim)
	if err != nil || len(doc) < 34 || u16(doc[0x0A:])&0x0100 != 0 {
		return nil, false, err
	}
	tableName := "/0Table"
	if u16(doc[0x0A:])&0x0200 != 0 {
		tableName = "/1Table"
	}
	// The pairs of the FIB follow its counted words and longs (2.5.1).
	at := 34 + 2*int(u16(doc[32:]))
	if at+2 > len(doc) {
		return nil, false, nil
	}
	at += 2 + 4*int(u16(doc[at:]))
	const stwUser = 60
	if at+2 > len(doc) || u16(doc[at:]) <= stwUser || at+2+8*stwUser+8 > len(doc) {
		return nil, false, nil
	}
	pair := doc[at+2+8*stwUser:]
	fc, lcb := uint64(u32(pair)), uint64(u32(pair[4:]))
	table, err := readStream(f, tableName, lim)
	if err != nil || lcb < 6 || fc+lcb > uint64(len(table)) {
		return nil, false, err
	}
	b := table[fc : fc+lcb]
	if u16(b) != 0xFFFF {
		return nil, false, nil
	}
	count, extra := int(u16(b[2:])), int(u16(b[4:]))
	take := func(at, n int) ([]byte, int, bool) {
		if at+2 > len(b) {
			return nil, 0, false
		}
		end := at + 2 + 2*int(u16(b[at:])) + n
		if end > len(b) {
			return nil, 0, false
		}
		return b[at:end], end, true
	}
	var names, values [][]byte
	pos, ok := 6, true
	for range count {
		var e []byte
		if e, pos, ok = take(pos, extra); !ok {
			return nil, false, nil
		}
		names = append(names, e)
	}
	for range count {
		var e []byte
		if e, pos, ok = take(pos, 0); !ok {
			return nil, false, nil
		}
		values = append(values, e)
	}
	found := false
	var value []byte
	for i := len(names) - 1; i >= 0; i-- {
		n := names[i]
		if utf16Text(n[2:len(n)-extra]) == "Sign" {
			found = true
			value = values[i]
			names, values = slices.Delete(names, i, i+1), slices.Delete(values, i, i+1)
		}
	}
	if !found || !remove {
		return value, found, nil
	}
	var out []byte
	if len(names) > 0 {
		out = binary.LittleEndian.AppendUint16(slices.Clone(b[:2]), uint16(len(names)))
		out = append(out, b[4:6]...)
		for _, e := range append(names, values...) {
			out = append(out, e...)
		}
	}
	// The structure is rewritten where it was, so nothing else moves.
	table = slices.Clone(table)
	clear(table[fc : fc+lcb])
	copy(table[fc:], out)
	doc = slices.Clone(doc)
	binary.LittleEndian.PutUint32(doc[at+2+8*stwUser+4:], uint32(len(out)))
	if err := f.SetStream(tableName, table); err != nil {
		return value, true, err
	}
	return value, true, f.SetStream("/WordDocument", doc)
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
