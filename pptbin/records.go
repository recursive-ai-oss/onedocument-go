package pptbin

import (
	"bytes"
	"cmp"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	art "recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/officeart"
)

// RecordName returns what [MS-PPT] 2.13.24 calls a record type, such as
// "RT_Slide", or for the drawing records what [MS-ODRAW] calls it. It is ""
// for a type neither defines.
func RecordName(recType int) string {
	i, ok := slices.BinarySearchFunc(recordNames[:], recType, func(e struct {
		id   uint16
		name string
	}, t int) int {
		return cmp.Compare(int(e.id), t)
	})
	if !ok {
		return officeart.Record{Type: recType}.Name()
	}
	return recordNames[i].name
}

// RecordAt returns the record that starts at an offset of the "PowerPoint
// Document" stream, decrypted, with the records it holds. The offsets within
// it count from its start. It fails with [diag.ErrFormat] where no whole
// record starts.
func (f *File) RecordAt(offset uint32) (officeart.Record, error) {
	fail := func() (officeart.Record, error) {
		return officeart.Record{}, formatError("ppt.no-record", int(offset), "no record starts there")
	}
	if int64(offset) >= int64(len(f.stream)) {
		return fail()
	}
	_, n, ok := art.Next(f.stream[offset:])
	if !ok {
		return fail()
	}
	records, _, err := officeart.Parse(bytes.Clone(f.stream[offset : int(offset)+n]))
	if err != nil {
		return officeart.Record{}, err
	}
	if len(records) == 0 {
		return fail()
	}
	return records[0], nil
}

// PersistObject returns the record of the persist object with the identifier,
// one of those [File.Persist] lists (see [MS-PPT] 2.1.2), as [File.RecordAt]
// does. It fails with [diag.ErrInvalid] for an identifier the file does not
// list.
func (f *File) PersistObject(id uint32) (officeart.Record, error) {
	offset, ok := f.persist[id]
	if !ok {
		return officeart.Record{}, diag.NewError(diag.ErrInvalid, "ppt.no-persist-object", diag.Location{}, "there is no persist object of that identifier")
	}
	return f.RecordAt(offset)
}
