package officecrypt

import (
	"io"
	"slices"

	"recursiveai.org/go/onedocument/internal/cfbio"
)

// EncryptXLS writes the unencrypted BIFF8 workbook of the given size in r to w
// with a password: RC4 CryptoAPI with 128-bit keys, unless the options say
// otherwise. Every record is kept, a FILEPASS record is added and the
// positions the workbook stores are moved by its length. The other streams of
// the file are kept as they are, document properties included.
//
// [WithScheme], [WithKeyBits], [WithRandom] and [WithLimits] apply. The
// workbook is held in memory. Excel 16 refuses to open a workbook under [XOR]
// that holds drawing objects (pictures, shapes, charts or comments), although
// it follows the specification; use RC4 for those.
func EncryptXLS(w io.Writer, r io.ReaderAt, size int64, password string, opts ...Option) error {
	c := newConfig(opts)
	if c.properties {
		return invalid("encrypting the document properties of a workbook is not supported")
	}
	filePass, cipher, err := newFilePass(password, opts...)
	if err != nil {
		return err
	}
	f, err := cfbio.NewReader(r, size, c.lim)
	if err != nil {
		return err
	}
	if !has(f, streamWorkbook) {
		return unsupported("only a BIFF8 workbook can be encrypted")
	}
	book, err := f.ReadFile(streamWorkbook)
	if err != nil {
		return err
	}
	out, err := insertFilePass(book, filePass)
	if err != nil {
		return err
	}
	encrypted := false
	encrypt := func(record uint16, offset int, data []byte) error {
		if encrypted {
			cipher.EncryptRecord(record, int64(offset), data)
		}
		encrypted = encrypted || record == recFilePass
		return nil
	}
	if err := biffRecords(out, encrypt); err != nil {
		return err
	}
	replace := map[string][]byte{streamWorkbook: out}
	for _, path := range sideStreams(f) {
		side, err := f.ReadFile(path)
		if err != nil {
			return err
		}
		if err := biffRecords(side, encrypt); err != nil {
			return err
		}
		replace[path] = side
	}
	return f.Rewrite(w, replace)
}

// insertFilePass adds the FILEPASS record after the first BOF, and after the
// WriteProtect record that may follow it ([MS-XLS] 2.1.7.20), and moves the
// stream positions that records hold.
func insertFilePass(book, data []byte) ([]byte, error) {
	at := -1
	err := biffRecords(book, func(record uint16, offset int, d []byte) error {
		switch {
		case record == recFilePass:
			return invalid("the workbook is already encrypted")
		case offset == 0 && record != recBOF:
			return unsupported("only a BIFF8 workbook can be encrypted")
		case offset == 0 || record == recWriteProtect && at == offset:
			at = offset + 4 + len(d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, damagedErr("the workbook stream is empty")
	}
	record := le.AppendUint16(le.AppendUint16(nil, recFilePass), uint16(len(data)))
	record = append(record, data...)
	out := slices.Concat(book[:at], record, book[at:])
	move := func(b []byte) {
		if p := le.Uint32(b); int64(p) >= int64(at) {
			le.PutUint32(b, p+uint32(len(record)))
		}
	}
	err = biffRecords(out, func(kind uint16, _ int, d []byte) error {
		switch {
		case kind == recBoundSheet8 && len(d) >= 4:
			move(d) // lbPlyPos
		case kind == recIndex:
			// ibXF and the positions of the DBCell records (2.4.144).
			for i := 12; i+4 <= len(d); i += 4 {
				move(d[i:])
			}
		case kind == recExtSST:
			// ISSTInf.ib after the count of strings in a bucket (2.4.107).
			for i := 2; i+8 <= len(d); i += 8 {
				move(d[i:])
			}
		}
		return nil
	})
	return out, err
}
