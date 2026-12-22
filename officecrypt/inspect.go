package officecrypt

import (
	"io"

	"recursiveai.org/go/onedocument/internal/cfbio"
)

// Inspect says whether the file of the given size in r is encrypted and how,
// without a password. It reads encrypted Office Open XML files and binary
// .doc, .xls and .ppt files; anything that is not a compound file is
// [Unencrypted].
//
// A file whose scheme cannot be opened is described, not refused. Damage is an
// error as for [Open].
func Inspect(r io.ReaderAt, size int64, opts ...Option) (Info, error) {
	c := newConfig(opts)
	compound, err := isCompound(r, size)
	if err != nil || !compound {
		return Info{}, err
	}
	f, err := cfbio.NewReader(r, size, c.lim)
	if err != nil {
		return Info{}, err
	}
	return inspectCompound(f, &c)
}

// prefix reads at most n bytes from the start of a stream; nil if there is no
// such stream.
func prefix(f *cfbio.Reader, path string, n int) ([]byte, error) {
	if e, ok := f.Stat(path); !ok || e.Storage {
		return nil, nil
	}
	s, err := f.Open(path)
	if err != nil {
		return nil, err
	}
	b := make([]byte, min(int64(n), s.Size()))
	if got, err := s.ReadAt(b, 0); got < len(b) {
		return nil, err
	}
	return b, nil
}

func inspectCompound(f *cfbio.Reader, c *config) (Info, error) {
	_, haveInfo := f.Stat(streamInfo)
	_, havePackage := f.Stat(streamPackage)
	switch {
	case haveInfo && havePackage:
		enc, err := readInfo(f, c)
		if err != nil {
			return Info{}, err
		}
		return enc.info(), nil
	case isRightsManaged(f):
		return Info{Scheme: RightsManaged}, nil
	}
	for _, name := range []string{"Workbook", "Book"} {
		// FILEPASS comes among the first records, if at all.
		b, err := prefix(f, name, 64<<10)
		if err != nil || b != nil {
			if err != nil {
				return Info{}, err
			}
			return inspectWorkbook(b)
		}
	}
	fib, err := prefix(f, "WordDocument", 18)
	if err != nil {
		return Info{}, err
	}
	if len(fib) == 18 {
		flags, lKey := le.Uint16(fib[10:]), le.Uint32(fib[14:])
		switch {
		case flags&0x0100 == 0: // fEncrypted
			return Info{}, nil
		case flags&0x8000 != 0: // fObfuscated
			return (&XORCipher{}).Info(), nil
		}
		table := "0Table"
		if flags&0x0200 != 0 { // fWhichTblStm
			table = "1Table"
		}
		if lKey > maxLKey {
			return Info{}, damagedErr("the encryption header is too long")
		}
		header, err := prefix(f, table, int(lKey))
		if err != nil {
			return Info{}, err
		}
		h, err := parseBinaryHeader(header)
		if err != nil {
			return Info{}, err
		}
		return h.info, nil
	}
	// The CurrentUserAtom: record header, size, then the token.
	user, err := prefix(f, "Current User", 16)
	if err != nil {
		return Info{}, err
	}
	if len(user) < 16 || le.Uint32(user[12:]) != encryptedPresent || !has(f, streamSlides) {
		return Info{}, nil
	}
	if user, err = f.ReadFile(streamUser); err != nil {
		return Info{}, err
	}
	doc, err := f.ReadFile(streamSlides)
	if err != nil {
		return Info{}, err
	}
	p, err := persistObjects(user, doc, len(doc)/4)
	if err != nil {
		return Info{}, err
	}
	h, err := parseBinaryHeader(p.session)
	if err != nil {
		return Info{}, err
	}
	return h.info, nil
}

func inspectWorkbook(b []byte) (Info, error) {
	for n := 0; len(b) >= 4 && n < 64; n++ {
		record, size := le.Uint16(b), int(le.Uint16(b[2:]))
		if size > len(b)-4 || record == recEOF {
			break
		}
		if record != recFilePass {
			b = b[4+size:]
			continue
		}
		data := b[4 : 4+size]
		switch {
		case size == 4 || size >= 6 && le.Uint16(data) == 0:
			return (&XORCipher{}).Info(), nil
		case size > 2 && le.Uint16(data) == 1:
			h, err := parseBinaryHeader(data[2:])
			if err != nil {
				return Info{}, err
			}
			return h.info, nil
		}
		return Info{}, damagedErr("the FILEPASS record is damaged")
	}
	return Info{}, nil
}
