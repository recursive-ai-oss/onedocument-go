package officecrypt

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
)

// The streams of the binary formats that are encrypted or say how.
const (
	streamWorkbook   = "Workbook" // BIFF8
	streamBook       = "Book"     // BIFF5
	streamDocument   = "WordDocument"
	streamData       = "Data"
	streamSlides     = "PowerPoint Document"
	streamUser       = "Current User"
	streamPictures   = "Pictures"
	streamRevisions  = "Revision Log"
	storagePivot     = "_SX_DB_CUR"
	summaryOffice    = "encryption"       // Word and Excel
	summarySlides    = "EncryptedSummary" // PowerPoint
	recWriteProtect  = 0x0086
	recIndex         = 0x020B
	recExtSST        = 0x00FF
	fibEncrypted     = 0x0100
	fibWhichTable    = 0x0200
	fibObfuscated    = 0x8000
	encryptedPresent = 0xF3D1C4DF // the headerToken of an encrypted presentation
)

// Binary is what [DecryptBinary] read from a binary .xls, .doc or .ppt file.
type Binary struct {
	Info Info
	// Streams holds the decrypted streams by their path in the compound file.
	// Each is as long as it was and keeps every position: the FILEPASS record,
	// the FIB flags and the encryption header stay where they are, and whoever
	// reads on ignores them. Encrypted document properties are under the names
	// of the streams they come from, such as "\x05SummaryInformation". Streams
	// that were not encrypted are not listed.
	Streams map[string][]byte
	// Defects lists what had to be repaired to read the compound file.
	Defects []diag.Defect
}

// DecryptBinary decrypts the streams of the encrypted binary .xls, .doc or
// .ppt file of the given size in r. An empty password tries the ones Office
// uses by itself. [WithLimits] applies; each stream is held in memory and may
// be no longer than MaxPartSize.
//
// The errors are those of [Open]; a file that is not encrypted is
// [ErrNotEncrypted]. Nothing detects changed ciphertext.
func DecryptBinary(r io.ReaderAt, size int64, password string, opts ...Option) (*Binary, error) {
	c := newConfig(opts)
	compound, err := isCompound(r, size)
	if err != nil {
		return nil, err
	}
	if !compound {
		return nil, ErrNotEncrypted
	}
	f, err := cfbio.NewReader(r, size, c.lim)
	if err != nil {
		return nil, err
	}
	out := &Binary{Streams: map[string][]byte{}, Defects: f.Defects()}
	switch {
	case has(f, streamInfo):
		return nil, invalid("an encrypted package is opened with Open")
	case has(f, streamWorkbook):
		err = out.workbook(f, streamWorkbook, password)
	case has(f, streamBook):
		err = out.workbook(f, streamBook, password)
	case has(f, streamDocument):
		err = out.document(f, password)
	case has(f, streamSlides):
		err = out.presentation(f, password)
	default:
		err = ErrNotEncrypted
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func has(f *cfbio.Reader, path string) bool {
	e, ok := f.Stat(path)
	return ok && !e.Storage
}

// read returns the stream at path, which has to be there.
func read(f *cfbio.Reader, path string) ([]byte, error) {
	if !has(f, path) {
		return nil, damagedErr("a stream of the encrypted file is missing")
	}
	return f.ReadFile(path)
}

// summary adds the document properties that a CryptoAPI file encrypted into a
// stream of their own (2.3.5.4).
func (b *Binary) summary(f *cfbio.Reader, c *rc4Cipher, name string) error {
	if !b.Info.PropertiesEncrypted || !has(f, name) {
		return nil
	}
	data, err := f.ReadFile(name)
	if err != nil {
		return err
	}
	streams, err := c.DecryptSummary(data)
	if err != nil {
		return err
	}
	for _, s := range streams {
		b.Streams[s.Name] = s.Data
	}
	return nil
}

// biffRecords calls f for each record of a stream with the offset of its
// header and its data, which f may change in place.
func biffRecords(b []byte, f func(record uint16, offset int, data []byte) error) error {
	for off := 0; off+4 <= len(b); {
		record, n := le.Uint16(b[off:]), int(le.Uint16(b[off+2:]))
		if n > len(b)-off-4 {
			return diag.NewError(diag.ErrFormat, "encryption.truncated-record", diag.At("", int64(off)), "a record runs past the end of its stream")
		}
		if err := f(record, off, b[off+4:off+4+n]); err != nil {
			return err
		}
		off += 4 + n
	}
	return nil
}

// sideStreams are the streams of a workbook that are encrypted like it, each
// with offsets of its own ([MS-XLS] 2.2.10).
func sideStreams(f *cfbio.Reader) []string {
	var out []string
	if has(f, streamRevisions) {
		out = append(out, streamRevisions)
	}
	for _, e := range f.List(storagePivot) {
		if !e.Storage {
			out = append(out, storagePivot+"/"+e.Name)
		}
	}
	return out
}

func (b *Binary) workbook(f *cfbio.Reader, name, password string) error {
	data, err := read(f, name)
	if err != nil {
		return err
	}
	var c recordCipher
	decrypt := func(record uint16, offset int, d []byte) error {
		switch {
		case c != nil:
			c.DecryptRecord(record, int64(offset), d)
		case record == recFilePass:
			c, err = parseFilePass(d, password)
			return err
		}
		return nil
	}
	if err := biffRecords(data, decrypt); err != nil {
		return err
	}
	if c == nil {
		return ErrNotEncrypted
	}
	b.Info, b.Streams[name] = c.Info(), data
	for _, path := range sideStreams(f) {
		side, err := f.ReadFile(path)
		if err != nil {
			return err
		}
		if err := biffRecords(side, decrypt); err != nil {
			return err
		}
		b.Streams[path] = side
	}
	if full, ok := c.(*rc4Cipher); ok {
		return b.summary(f, full, summaryOffice)
	}
	return nil
}

func (b *Binary) document(f *cfbio.Reader, password string) error {
	word, err := read(f, streamDocument)
	if err != nil {
		return err
	}
	if len(word) < fibClear {
		return damagedErr("the file information block is truncated")
	}
	flags, lKey := le.Uint16(word[10:]), le.Uint32(word[14:])
	if flags&fibEncrypted == 0 {
		return ErrNotEncrypted
	}
	tableName := "0Table"
	if flags&fibWhichTable != 0 {
		tableName = "1Table"
	}
	table, err := read(f, tableName)
	if err != nil {
		return err
	}
	obfuscated := flags&fibObfuscated != 0
	if !obfuscated && (lKey > maxLKey || int(lKey) > len(table)) {
		return damagedErr("the encryption header is truncated")
	}
	c, err := openDOC(lKey, obfuscated, table, password)
	if err != nil {
		return err
	}
	b.Info = c.Info()
	c.DecryptStream(wordDocumentStream, 0, word)
	c.DecryptStream(tableStream, 0, table)
	b.Streams[streamDocument], b.Streams[tableName] = word, table
	if has(f, streamData) {
		data, err := f.ReadFile(streamData)
		if err != nil {
			return err
		}
		c.DecryptStream(dataStream, 0, data)
		b.Streams[streamData] = data
	}
	if full, ok := c.(*rc4Cipher); ok {
		return b.summary(f, full, summaryOffice)
	}
	return nil
}
